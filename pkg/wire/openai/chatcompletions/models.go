package chatcompletions

import (
	"context"
	"strings"

	"crdx.org/oh/pkg/agent"
)

const completionsSuffix = "/chat/completions"

const modelsSuffix = "/models"

func (self *Client) ListModels(ctx context.Context) ([]agent.Model, error) {
	address, listable := resolveModelsAddress(self.URL)
	if !listable {
		return nil, nil
	}

	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}

	if err := self.buildObservedRequests().Get(ctx, address, self.buildHeaders("application/json"), &payload); err != nil {
		return nil, err
	}

	models := make([]agent.Model, 0, len(payload.Data))

	for _, listedModel := range payload.Data {
		if listedModel.ID != "" {
			models = append(models, agent.Model{ID: listedModel.ID})
		}
	}

	return models, nil
}

func resolveModelsAddress(turnAddress string) (string, bool) {
	prefix, found := strings.CutSuffix(turnAddress, completionsSuffix)
	if !found {
		return "", false
	}

	return prefix + modelsSuffix, true
}
