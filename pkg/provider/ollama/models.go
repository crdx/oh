package ollama

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"crdx.org/oh/pkg/agent"
)

const (
	modelsPath                 = "/api/tags"
	processesPath              = "/api/ps"
	defaultContextWindow       = 32_768
	maximumMaxOutputTokens     = 32_768
	outputContextWindowDivisor = 4
)

var Efforts = []string{"none", "low", "medium", "high"}

type listedModel struct {
	Name         string   `json:"name"`
	Capabilities []string `json:"capabilities"`
	Details      struct {
		ContextWindowTokens int `json:"context_length"`
	} `json:"details"`
}

func (self *Client) ListModels(ctx context.Context) ([]agent.Model, error) {
	var payload struct {
		Models []listedModel `json:"models"`
	}

	if err := self.requests.Get(ctx, self.EndpointURL+modelsPath, nil, &payload); err != nil {
		return nil, err
	}

	models := make([]agent.Model, 0, len(payload.Models))
	for _, listedModel := range payload.Models {
		if listedModel.Name == "" || !slices.Contains(listedModel.Capabilities, "completion") ||
			!slices.Contains(listedModel.Capabilities, "tools") {
			continue
		}

		contextWindowTokens := listedModel.Details.ContextWindowTokens
		if contextWindowTokens <= 0 {
			contextWindowTokens = defaultContextWindow
		}

		effortLevels := []string{"none"}
		if slices.Contains(listedModel.Capabilities, "thinking") {
			effortLevels = slices.Clone(Efforts)
		}

		models = append(models, agent.Model{
			ID:                  listedModel.Name,
			EffortLevels:        effortLevels,
			ContextWindowTokens: contextWindowTokens,
			MaxOutputTokens:     calculateMaxOutputTokens(contextWindowTokens),
		})
	}

	slices.SortFunc(models, func(first agent.Model, second agent.Model) int {
		return cmp.Compare(first.ID, second.ID)
	})

	return models, nil
}

func (self *Client) FetchContextWindow(ctx context.Context) (int, error) {
	var payload struct {
		Models []struct {
			Name          string `json:"name"`
			Model         string `json:"model"`
			ContextLength int    `json:"context_length"`
		} `json:"models"`
	}
	if err := self.requests.Get(ctx, self.EndpointURL+processesPath, nil, &payload); err != nil {
		return 0, err
	}

	for _, process := range payload.Models {
		name := cmp.Or(process.Name, process.Model)
		if strings.TrimSuffix(name, ":latest") == strings.TrimSuffix(self.Model, ":latest") {
			return max(0, process.ContextLength), nil
		}
	}
	return 0, nil
}

func calculateMaxOutputTokens(contextWindowTokens int) int {
	return max(1, min(contextWindowTokens/outputContextWindowDivisor, maximumMaxOutputTokens))
}
