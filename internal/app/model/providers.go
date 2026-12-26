package model

import (
	"slices"

	"crdx.org/oh/pkg/provider/anthropic"
	"crdx.org/oh/pkg/provider/codex"
	"crdx.org/oh/pkg/provider/opencodego"
)

const (
	CodexProvider      = "codex"
	OpencodeGoProvider = "opencode-go"
	AnthropicProvider  = "anthropic"
	OllamaProvider     = "ollama"
)

type provider struct {
	name                 string
	label                string
	registryName         string
	registryFallbackName string
	usagePage            string
	isDrivable           func(id string) bool
	loadCredentials      func() error
}

var providers = []provider{
	{
		name:            CodexProvider,
		label:           "Codex",
		registryName:    "openai",
		usagePage:       codex.UsagePage,
		isDrivable:      codex.SupportsResponses,
		loadCredentials: func() error { _, err := codex.LoadStoredCredentials(); return err },
	},
	{
		name:                 OpencodeGoProvider,
		label:                "OpenCode Go",
		registryName:         "opencode-go",
		registryFallbackName: "opencode",
		usagePage:            opencodego.UsagePage,
		loadCredentials:      func() error { _, err := opencodego.ReadStoredKey(); return err },
	},
	{
		name:            AnthropicProvider,
		label:           "Anthropic",
		registryName:    "anthropic",
		usagePage:       anthropic.UsagePage,
		isDrivable:      anthropic.SupportsAdaptiveThinking,
		loadCredentials: func() error { _, err := anthropic.LoadStoredCredentials(); return err },
	},
	{
		name:  OllamaProvider,
		label: "Ollama",
	},
}

func ListProviderNames() []string {
	return listProviderNames(func(provider) bool { return true })
}

func ListLoginProviderNames() []string {
	return listProviderNames(func(candidate provider) bool { return candidate.loadCredentials != nil })
}

func GetProviderUsagePage(name string) string {
	return findProvider(name).usagePage
}

func LoadProviderCredentials(name string) error {
	if load := findProvider(name).loadCredentials; load != nil {
		return load()
	}
	return nil
}

func isDrivable(providerName string, id string) bool {
	if isDrivable := findProvider(providerName).isDrivable; isDrivable != nil {
		return isDrivable(id)
	}
	return true
}

func registryNamesOf(providerName string) (string, string) {
	found := findProvider(providerName)
	return found.registryName, found.registryFallbackName
}

func listRegistryNames() []string {
	var names []string
	for _, candidate := range providers {
		for _, name := range []string{candidate.registryName, candidate.registryFallbackName} {
			if name != "" {
				names = append(names, name)
			}
		}
	}
	return names
}

func listProviderNames(isIncluded func(provider) bool) []string {
	var names []string
	for _, candidate := range providers {
		if isIncluded(candidate) {
			names = append(names, candidate.name)
		}
	}
	return names
}

func findProvider(name string) provider {
	if index := slices.IndexFunc(providers, func(candidate provider) bool { return candidate.name == name }); index >= 0 {
		return providers[index]
	}
	return provider{}
}
