package modelsdev

import (
	"context"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/req"
	"crdx.org/oh/pkg/agent"
)

const Endpoint = "https://models.dev/api.json"

const fetchTimeout = 60 * time.Second

type Registry map[string]map[string]agent.Model

var wiresByPackage = map[string]agent.Wire{
	"@ai-sdk/openai-compatible": agent.CompletionsWire,
	"@ai-sdk/openai":            agent.ResponsesWire,
	"@ai-sdk/anthropic":         agent.MessagesWire,
}

func wireOf(packageName string) agent.Wire {
	return wiresByPackage[packageName]
}

type entry struct {
	ID   string `json:"id"`
	Name string `json:"name"`

	Provider struct {
		Package string `json:"npm"`
	} `json:"provider"`

	IsReasoning bool `json:"reasoning"`

	ReasoningOptions []struct {
		Type   string   `json:"type"`
		Values []string `json:"values"`
	} `json:"reasoning_options"`

	Limit struct {
		ContextWindowTokens int `json:"context"`
		MaxInputTokens      int `json:"input"`
		MaxOutputTokens     int `json:"output"`
	} `json:"limit"`

	Cost *struct {
		Input      *float64    `json:"input"`
		Output     *float64    `json:"output"`
		CacheRead  float64     `json:"cache_read"`
		CacheWrite float64     `json:"cache_write"`
		Tiers      []priceTier `json:"tiers"`
	} `json:"cost"`

	Experimental struct {
		Modes struct {
			Fast struct {
				Cost struct {
					Input float64 `json:"input"`
				} `json:"cost"`
			} `json:"fast"`
		} `json:"modes"`
	} `json:"experimental"`
}

const contextTier = "context"

type priceTier struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`

	Tier struct {
		Type string `json:"type"`
		Size int    `json:"size"`
	} `json:"tier"`
}

func (self entry) getContextWindowTokens() int {
	if self.Limit.MaxInputTokens > 0 {
		return self.Limit.MaxInputTokens
	}

	return self.Limit.ContextWindowTokens
}

func (self entry) getEffortLevels() []string {
	for _, option := range self.ReasoningOptions {
		if option.Type == "effort" && len(option.Values) > 0 {
			return slices.Clone(option.Values)
		}
	}

	return nil
}

func (self entry) getPrices() *agent.TokenPrices {
	if self.Cost == nil {
		return nil
	}

	prices := agent.TokenPrices{
		CacheRead:  self.Cost.CacheRead,
		CacheWrite: self.Cost.CacheWrite,
	}
	if self.Cost.Input != nil {
		prices.Input = *self.Cost.Input
	}
	if self.Cost.Output != nil {
		prices.Output = *self.Cost.Output
	}
	if !prices.IsKnown() && (prices != (agent.TokenPrices{}) || self.Cost.Input == nil || self.Cost.Output == nil) {
		return nil
	}
	prices.LongPrompt = self.getLongPromptRates()
	if prices.Input > 0 {
		prices.FastMultiplier = max(self.Experimental.Modes.Fast.Cost.Input, 0) / prices.Input
	}

	return &prices
}

func (self entry) getLongPromptRates() agent.LongPromptRates {
	var rates agent.LongPromptRates
	for _, tier := range self.Cost.Tiers {
		if tier.Tier.Type != contextTier || tier.Tier.Size <= 0 || tier.Input <= 0 {
			continue
		}
		if rates.AboveTokens > 0 && rates.AboveTokens <= tier.Tier.Size {
			continue
		}
		rates = agent.LongPromptRates{
			AboveTokens: tier.Tier.Size,
			Input:       tier.Input,
			Output:      tier.Output,
			CacheRead:   tier.CacheRead,
			CacheWrite:  tier.CacheWrite,
		}
	}

	return rates
}

func (self entry) getWire(providerPackage string) agent.Wire {
	if self.Provider.Package != "" {
		return wireOf(self.Provider.Package)
	}

	return wireOf(providerPackage)
}

func (self entry) buildModel(name string, providerPackage string) agent.Model {
	id := self.ID
	if id == "" {
		id = name
	}

	return agent.Model{
		ID:                  id,
		Name:                self.Name,
		EffortLevels:        self.getEffortLevels(),
		IsEffortless:        self.IsReasoning && len(self.getEffortLevels()) == 0,
		ContextWindowTokens: self.getContextWindowTokens(),
		MaxOutputTokens:     self.Limit.MaxOutputTokens,
		Prices:              self.getPrices(),
		Wire:                self.getWire(providerPackage),
	}
}

func hasDatedVersionSuffix(id string) bool {
	_, after, ok := strings.CutLast(id, "-")
	if !ok {
		return false
	}

	_, err := time.Parse("20060102", after)

	return err == nil
}

func Fetch(ctx context.Context, address string, observer req.Observer) (Registry, error) {
	requests := req.New(fetchTimeout)
	if observer != nil {
		requests.Observe(observer)
	}

	if address == "" {
		address = Endpoint
	}

	var payload map[string]struct {
		Package string           `json:"npm"`
		Models  map[string]entry `json:"models"`
	}

	if err := requests.Get(ctx, address, nil, &payload); err != nil {
		return nil, err
	}

	registry := make(Registry, len(payload))

	for providerName, describedProvider := range payload {
		models := make(map[string]agent.Model, len(describedProvider.Models))
		for modelName, describedModel := range describedProvider.Models {
			model := describedModel.buildModel(modelName, describedProvider.Package)
			if hasDatedVersionSuffix(model.ID) {
				continue
			}

			models[modelName] = model
		}

		registry[providerName] = models
	}

	return registry, nil
}

func (self Registry) GetProvider(name string) map[string]agent.Model {
	return self[name]
}
