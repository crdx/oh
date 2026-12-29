package responses

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"

	"crdx.org/oh/internal/req"
	"crdx.org/oh/pkg/agent"
)

const (
	responsesSuffix = "/responses"
	modelsSuffix    = "/models"

	ClientVersion = "0.177.3"

	listedVisibility = "list"
	delegationMode   = "ultra"
	persistentMode   = "persistent"
)

func SupportsResponses(id string) bool {
	for segment := range strings.SplitSeq(id, "-") {
		switch segment {
		case "audio", "embedding", "image", "moderation", "realtime", "transcribe", "tts":
			return false
		}
	}

	return true
}

type reasoningLevel struct {
	Effort string `json:"effort"`
}

type listedModel struct {
	Slug          string           `json:"slug"`
	DisplayName   string           `json:"display_name"`
	Visibility    string           `json:"visibility"`
	Priority      int              `json:"priority"`
	ContextWindow int              `json:"context_window"`
	Levels        []reasoningLevel `json:"supported_reasoning_levels"`
}

func (self listedModel) isPickable() bool {
	return self.Slug != "" && (self.Visibility == "" || self.Visibility == listedVisibility)
}

func (self listedModel) listEfforts() []string {
	if len(self.Levels) == 0 {
		return nil
	}

	efforts := make([]string, 0, len(self.Levels))

	for _, level := range self.Levels {
		if level.Effort != "" && level.Effort != delegationMode && level.Effort != persistentMode {
			efforts = append(efforts, level.Effort)
		}
	}

	if len(efforts) == 0 {
		return nil
	}

	return efforts
}

func (self listedModel) takesEffort(effort string) bool {
	return len(self.Levels) == 0 || slices.Contains(self.listEfforts(), effort)
}

func (self listedModel) isInFamily(family string) bool {
	return slices.Contains(strings.Split(self.Slug, "-"), family)
}

type catalogue struct {
	Models []listedModel `json:"models"`

	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

func (self catalogue) findBestModel(effort string, avoidedFamily string) (string, bool) {
	for _, model := range self.Models {
		if model.isPickable() && model.takesEffort(effort) && !model.isInFamily(avoidedFamily) {
			return model.Slug, true
		}
	}

	return "", false
}

func fetchCatalogue(
	ctx context.Context, requests *req.Client, address string, header http.Header,
) (catalogue, error) {
	var listing catalogue
	err := requests.Get(ctx, address+"?client_version="+ClientVersion, header, &listing)
	slices.SortStableFunc(listing.Models, func(first listedModel, second listedModel) int {
		return cmp.Compare(first.Priority, second.Priority)
	})

	return listing, err
}

func (self *Client) ListModels(ctx context.Context) ([]agent.Model, error) {
	address, listable := resolveModelsAddress(self.URL)
	if !listable {
		return nil, nil
	}

	token, err := self.tokens.GetToken()
	if err != nil {
		return nil, err
	}

	listing, err := fetchCatalogue(ctx, self.buildObservedRequests(), address, self.buildHeaders(token))
	if err != nil {
		return nil, err
	}

	models := make([]agent.Model, 0, len(listing.Models)+len(listing.Data))

	for _, model := range listing.Models {
		if model.isPickable() {
			models = append(models, agent.Model{
				ID:                  model.Slug,
				Name:                model.DisplayName,
				EffortLevels:        model.listEfforts(),
				ContextWindowTokens: model.ContextWindow,
			})
		}
	}

	for _, model := range listing.Data {
		if model.ID != "" {
			models = append(models, agent.Model{ID: model.ID})
		}
	}

	return models, nil
}

func resolveModelsAddress(turnAddress string) (string, bool) {
	prefix, found := strings.CutSuffix(turnAddress, responsesSuffix)
	if !found {
		return "", false
	}

	return prefix + modelsSuffix, true
}
