package backend

import (
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/provider/anthropic"
	"crdx.org/oh/pkg/provider/codex"
	"crdx.org/oh/pkg/provider/opencodego"

	"crdx.org/oh/internal/app/model"
)

const (
	anthropicLabel  = "Anthropic"
	openAILabel     = "OpenAI"
	opencodeGoLabel = "OpenCode Go"
)

type UsageSource struct {
	Provider string
	Label    string
	Reporter agent.UsageReporter
}

func ListUsageSources() []UsageSource {
	return []UsageSource{
		{
			Provider: model.AnthropicProvider,
			Label:    anthropicLabel,
			Reporter: buildAnthropicUsage(),
		},
		{
			Provider: model.CodexProvider,
			Label:    openAILabel,
			Reporter: buildCodexUsage(),
		},
		{
			Provider: model.OpencodeGoProvider,
			Label:    opencodeGoLabel,
			Reporter: buildOpencodeGoUsage(),
		},
	}
}

func buildAnthropicUsage() agent.UsageReporter {
	if !IsLoggedIn(model.AnthropicProvider) {
		return nil
	}

	client, err := anthropic.New(
		anthropic.OpenStoredCredentials(), listingModel, listingEffort, listingMaxOutputTokens,
	)
	if err != nil {
		return nil
	}

	return client
}

func buildCodexUsage() agent.UsageReporter {
	if !IsLoggedIn(model.CodexProvider) {
		return nil
	}

	client, err := codex.New(codex.OpenStoredCredentials(), listingModel, listingEffort)
	if err != nil {
		return nil
	}

	return client
}

func buildOpencodeGoUsage() agent.UsageReporter {
	key, err := opencodego.ReadStoredKey()
	if err != nil {
		return nil
	}

	client, err := opencodego.New(
		opencodego.EndpointURL, key, listingModel, listingWire, listingEffort, listingMaxOutputTokens,
	)
	if err != nil {
		return nil
	}

	client.UsageURL = opencodego.UsageEndpointURL

	return client
}
