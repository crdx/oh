package modelsdev

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"crdx.org/oh/pkg/agent"
)

func TestFetchOmitsModelsWithDatedVersionSuffixes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{
			"anthropic": {"models": {
				"claude-opus-4-5": {},
				"claude-opus-4-5-20251101": {},
				"dated-id-under-an-alias": {"id": "claude-sonnet-4-5-20250929"},
				"not-a-date": {"id": "claude-release-99999999"}
			}},
			"openai": {"models": {
				"gpt-snapshot-20250101": {}
			}}
		}`))
	}))
	defer server.Close()

	registry, err := Fetch(t.Context(), server.URL, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	anthropic := registry.GetProvider("anthropic")
	if len(anthropic) != 2 {
		t.Fatalf("expected only undated Anthropic models, got %v", anthropic)
	}
	if _, isFound := anthropic["claude-opus-4-5"]; !isFound {
		t.Error("expected the undated model to remain")
	}
	if _, isFound := anthropic["not-a-date"]; !isFound {
		t.Error("expected a non-date numeric suffix to remain")
	}
	if len(registry.GetProvider("openai")) != 0 {
		t.Errorf("expected dated models from every provider to be omitted, got %v", registry.GetProvider("openai"))
	}
}

func TestFetchTakesTheContextWindowFromTheInputShareOfTheBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{
			"openai": {"models": {
				"split-budget": {"limit": {"context": 1050000, "input": 922000, "output": 128000}},
				"whole-budget": {"limit": {"context": 400000, "output": 128000}}
			}}
		}`))
	}))
	defer server.Close()

	registry, err := Fetch(t.Context(), server.URL, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	openai := registry.GetProvider("openai")
	if got := openai["split-budget"].ContextWindowTokens; got != 922_000 {
		t.Errorf("got %d, want the input share 922000", got)
	}
	if got := openai["whole-budget"].ContextWindowTokens; got != 400_000 {
		t.Errorf("got %d, want the whole budget 400000", got)
	}
	if got := openai["split-budget"].MaxOutputTokens; got != 128_000 {
		t.Errorf("got %d, want the output limit 128000", got)
	}
}

func TestFetchTakesThePriceOfEachTokenKind(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{
			"anthropic": {"models": {
				"priced": {"cost": {"input": 3, "output": 15, "cache_read": 0.3, "cache_write": 3.75}},
				"free": {"cost": {"input": 0, "output": 0}},
				"unpriced": {},
				"empty-cost": {"cost": {}},
				"partial-zero": {"cost": {"input": 0}},
				"null-cost": {"cost": null},
				"negative-cost": {"cost": {"input": -1, "output": -2}}
			}}
		}`))
	}))
	defer server.Close()

	registry, err := Fetch(t.Context(), server.URL, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	anthropic := registry.GetProvider("anthropic")

	prices := anthropic["priced"].Prices
	if prices == nil {
		t.Fatal("expected the priced model to carry its prices")
	}
	if prices.Input != 3 || prices.Output != 15 || prices.CacheRead != 0.3 || prices.CacheWrite != 3.75 {
		t.Errorf("got %+v", *prices)
	}

	if prices := anthropic["free"].Prices; prices == nil || *prices != (agent.TokenPrices{}) {
		t.Errorf("expected an explicit zero quote for a free model, got %+v", prices)
	}
	for _, name := range []string{"unpriced", "empty-cost", "partial-zero", "null-cost", "negative-cost"} {
		if anthropic[name].Prices != nil {
			t.Errorf("%s: an absent or invalid quote became %+v", name, anthropic[name].Prices)
		}
	}
}

func TestFetchTakesTheLongPromptAndFastModePrices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{
			"openai": {"models": {
				"both": {
					"cost": {"input": 2, "output": 10, "cache_read": 0.1, "cache_write": 2.5, "tiers": [
						{"input": 4, "output": 15, "cache_read": 0.2, "cache_write": 5, "tier": {"type": "context", "size": 272000}}
					]},
					"experimental": {"modes": {"fast": {"cost": {"input": 5, "output": 25, "cache_read": 0.25, "cache_write": 6.25}}}}
				},
				"several-tiers": {"cost": {"input": 1, "output": 2, "tiers": [
					{"input": 3, "output": 6, "tier": {"type": "context", "size": 200000}},
					{"input": 2, "output": 4, "tier": {"type": "context", "size": 32000}},
					{"input": 9, "output": 9, "tier": {"type": "other", "size": 1}},
					{"input": 9, "output": 9, "tier": {"type": "context"}}
				]}},
				"free": {
					"cost": {"input": 0, "output": 0},
					"experimental": {"modes": {"fast": {"cost": {"input": 5}}}}
				},
				"neither": {"cost": {"input": 2, "output": 10}}
			}}
		}`))
	}))
	defer server.Close()

	registry, err := Fetch(t.Context(), server.URL, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for name, want := range map[string]agent.TokenPrices{
		"both": {
			Input: 2, Output: 10, CacheRead: 0.1, CacheWrite: 2.5,
			LongPrompt:     agent.LongPromptRates{AboveTokens: 272_000, Input: 4, Output: 15, CacheRead: 0.2, CacheWrite: 5},
			FastMultiplier: 2.5,
		},
		"several-tiers": {
			Input: 1, Output: 2,
			LongPrompt: agent.LongPromptRates{AboveTokens: 32_000, Input: 2, Output: 4},
		},
		"free":    {},
		"neither": {Input: 2, Output: 10},
	} {
		if prices := registry.GetProvider("openai")[name].Prices; prices == nil || *prices != want {
			t.Errorf("%s: got %+v, want %+v", name, prices, want)
		}
	}
}

func TestFetchTellsAModelThatThinksWithoutAnEffortFromOneNothingIsKnownAbout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{
			"opencode-go": {"models": {
				"graded": {"reasoning": true, "reasoning_options": [{"type": "effort", "values": ["low", "high"]}]},
				"toggled": {"reasoning": true, "reasoning_options": [{"type": "toggle"}]},
				"always": {"reasoning": true, "reasoning_options": []},
				"plain": {"reasoning": false},
				"undescribed": {}
			}}
		}`))
	}))
	defer server.Close()

	registry, err := Fetch(t.Context(), server.URL, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	models := registry.GetProvider("opencode-go")
	for name, want := range map[string]bool{
		"graded":      false,
		"toggled":     true,
		"always":      true,
		"plain":       false,
		"undescribed": false,
	} {
		if got := models[name].IsEffortless; got != want {
			t.Errorf("%s: effortless is %t, want %t", name, got, want)
		}
	}

	if got := models["graded"].EffortLevels; len(got) != 2 {
		t.Errorf("expected the graded model to keep its levels, got %v", got)
	}
}

func TestFetchTakesEachModelsWireFromThePackageItsProviderOrItselfNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{
			"opencode-go": {"npm": "@ai-sdk/openai-compatible", "models": {
				"inherits": {},
				"messages": {"provider": {"npm": "@ai-sdk/anthropic"}},
				"responses": {"provider": {"npm": "@ai-sdk/openai"}},
				"google": {"provider": {"npm": "@ai-sdk/google"}},
				"foreign": {"provider": {"npm": "@ai-sdk/amazon-bedrock"}},
				"blank": {"provider": {}}
			}},
			"elsewhere": {"npm": "@ai-sdk/mistral", "models": {
				"inherits-the-unknown": {},
				"names-its-own": {"provider": {"npm": "@ai-sdk/openai-compatible"}}
			}},
			"unpackaged": {"models": {
				"nothing-said": {}
			}}
		}`))
	}))
	defer server.Close()

	registry, err := Fetch(t.Context(), server.URL, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, test := range []struct {
		provider string
		model    string
		want     agent.Wire
	}{
		{"opencode-go", "inherits", agent.CompletionsWire},
		{"opencode-go", "messages", agent.MessagesWire},
		{"opencode-go", "responses", agent.ResponsesWire},
		{"opencode-go", "google", ""},
		{"opencode-go", "foreign", ""},
		{"opencode-go", "blank", agent.CompletionsWire},
		{"elsewhere", "inherits-the-unknown", ""},
		{"elsewhere", "names-its-own", agent.CompletionsWire},
		{"unpackaged", "nothing-said", ""},
	} {
		if got := registry.GetProvider(test.provider)[test.model].Wire; got != test.want {
			t.Errorf("%s/%s: got wire %q, want %q", test.provider, test.model, got, test.want)
		}
	}
}
