package model

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/pkg/agent"
)

func useCachedModels(t *testing.T) {
	t.Helper()

	writeModelCache(t, modelCache{
		Version: cacheVersion,
		Providers: map[string]cachedModels{
			codexProvider: {Models: []agent.Model{{
				ID:              "gpt-5.6-sol",
				EffortLevels:    []string{"none", "low", "medium", "high", "xhigh", "max"},
				MaxOutputTokens: 128_000,
			}}},
			opencodeGoProvider: {Models: []agent.Model{{
				ID:              "deepseek-v4-pro",
				EffortLevels:    []string{"high", "max"},
				MaxOutputTokens: 384_000,
				Wire:            agent.CompletionsWire,
			}}},
			anthropicProvider: {Models: []agent.Model{{
				ID:              "claude-opus-5",
				EffortLevels:    []string{"low", "medium", "high", "xhigh", "max"},
				MaxOutputTokens: 128_000,
			}}},
		},
	})
}

func TestOnlyKnownFreeGoModelsBypassTheGoAllowance(t *testing.T) {
	free := &agent.TokenPrices{}
	paid := &agent.TokenPrices{Input: 1}
	for _, test := range []struct {
		choice Choice
		want   bool
	}{
		{choice: Choice{Provider: OpencodeGoProvider, ID: "step-5-preview-free"}, want: true},
		{choice: Choice{Provider: OpencodeGoProvider, ID: "another-preview-free"}, want: true},
		{choice: Choice{Provider: OpencodeGoProvider, ID: "free-new", Prices: free}, want: true},
		{choice: Choice{Provider: OpencodeGoProvider, ID: "unknown-price"}},
		{choice: Choice{Provider: OpencodeGoProvider, ID: "paid", Prices: paid}},
		{choice: Choice{Provider: OpencodeGoProvider, ID: "no-longer-free", Prices: paid}},
		{choice: Choice{Provider: CodexProvider, ID: "free", Prices: free}},
	} {
		if got := test.choice.IsGoQuotaExempt(); got != test.want {
			t.Errorf("%+v: exempt = %t, want %t", test.choice, got, test.want)
		}
		if got := IsGoQuotaExempt([]Choice{test.choice}, Selection{Provider: test.choice.Provider, Model: test.choice.ID}); got != test.want {
			t.Errorf("%+v: selection exempt = %t, want %t", test.choice, got, test.want)
		}
	}
}

func TestModelSelectionAcceptsQualifiedAndFuzzyNames(t *testing.T) {
	useCachedModels(t)

	for _, selection := range []string{
		"opencode-go/deepseek-v4-pro@high",
		"deepseek@hi",
		"deepseek-v4@high",
	} {
		provider, model, effort, err := parseModelSelection(selection)
		if err != nil {
			t.Errorf("%s: %v", selection, err)
			continue
		}
		if provider != opencodeGoProvider || model != "deepseek-v4-pro" || effort != "high" {
			t.Errorf("%s: got %s/%s@%s", selection, provider, model, effort)
		}
	}
}

func TestCodexSelectionsMayEnableFastMode(t *testing.T) {
	useCachedModels(t)

	for writtenSelection, wantEffort := range map[string]string{
		"codex/gpt-5.6-sol@high+fast": "high",
		"sol+fast":                    "max",
	} {
		selection, err := ParseSelection(ListChoices(modelCachePath()), writtenSelection, Defaults{})
		if err != nil {
			t.Errorf("%s: %v", writtenSelection, err)
			continue
		}
		if !selection.IsFast || selection.Effort != wantEffort {
			t.Errorf("%s: got %s", writtenSelection, selection)
		}
		if !strings.HasSuffix(selection.String(), "+fast") {
			t.Errorf("%s lost fast mode in its canonical spelling", selection)
		}
	}
}

func TestTheConfiguredDefaultsApplyOnlyWhereNoEffortIsWritten(t *testing.T) {
	useCachedModels(t)

	defaults := Defaults{Effort: "xhigh", IsFast: true}

	for writtenSelection, want := range map[string]string{
		"sol":                         "codex/gpt-5.6-sol@xhigh+fast",
		"sol@high":                    "codex/gpt-5.6-sol@high",
		"anthropic/claude-opus-5":     "anthropic/claude-opus-5@xhigh",
		"opencode-go/deepseek-v4-pro": "opencode-go/deepseek-v4-pro@max",
	} {
		selection, err := ParseSelection(ListChoices(modelCachePath()), writtenSelection, defaults)
		if err != nil {
			t.Errorf("%s: %v", writtenSelection, err)
			continue
		}
		if selection.String() != want {
			t.Errorf("%s: got %s, want %s", writtenSelection, selection, want)
		}
	}
}

func TestAnAutomaticEffortIsHighOrAbove(t *testing.T) {
	for _, test := range []struct {
		wantedEffort Effort
		available    []string
		want         string
	}{
		{wantedEffort: "medium", available: []string{"medium", "xhigh"}, want: "xhigh"},
		{wantedEffort: "medium", available: []string{"medium", "max"}, want: "max"},
		{wantedEffort: "medium", available: []string{"medium", "high", "xhigh"}, want: "high"},
		{wantedEffort: "low", available: []string{"low", "medium", "high", "xhigh", "max"}, want: "high"},
		{wantedEffort: "none", available: []string{"none", "low", "medium", "high"}, want: "high"},
		{wantedEffort: "", available: []string{"low", "high"}, want: "high"},
		{wantedEffort: "high", available: []string{"medium", "high", "xhigh"}, want: "high"},
		{wantedEffort: "xhigh", available: []string{"high", "xhigh", "max"}, want: "xhigh"},
		{wantedEffort: "xhigh", available: []string{"high", "max"}, want: "max"},
	} {
		got := Defaults{Effort: test.wantedEffort}.ChooseEffort(test.available)
		if got != test.want {
			t.Errorf("%q of %v: got %q, want %q", test.wantedEffort, test.available, got, test.want)
		}
	}
}

func TestAnAutomaticEffortFallsBackToWhatTheModelOffers(t *testing.T) {
	for _, test := range []struct {
		wantedEffort Effort
		available    []string
		want         string
	}{
		{wantedEffort: "none", available: []string{"none", "minimal"}, want: "none"},
		{wantedEffort: "medium", available: []string{"none", "minimal"}, want: "minimal"},
		{wantedEffort: "high", available: []string{"low", "medium"}, want: "medium"},
		{wantedEffort: "max", available: []string{"none", "low", "medium"}, want: "medium"},
	} {
		got := Defaults{Effort: test.wantedEffort}.ChooseEffort(test.available)
		if got != test.want {
			t.Errorf("%q of %v: got %q, want %q", test.wantedEffort, test.available, got, test.want)
		}
	}
}

func TestFastModeIsRefusedWhereItCannotBeProvided(t *testing.T) {
	useCachedModels(t)

	for _, writtenSelection := range []string{
		"anthropic/claude-opus-5@high+fast",
		"opencode-go/deepseek-v4-pro@high+fast",
	} {
		if _, err := ParseSelection(ListChoices(modelCachePath()), writtenSelection, Defaults{}); err == nil ||
			!strings.Contains(err.Error(), "does not support fast mode") {
			t.Errorf("%s: got %v", writtenSelection, err)
		}
	}
}

func TestUnknownModelModesAreRefused(t *testing.T) {
	useCachedModels(t)

	for _, writtenSelection := range []string{"sol+", "sol+slow", "sol+fast+fast"} {
		if _, err := ParseSelection(ListChoices(modelCachePath()), writtenSelection, Defaults{}); err == nil {
			t.Errorf("expected %s to be refused", writtenSelection)
		}
	}
}

func TestNewSessionQueriesCarryFastMode(t *testing.T) {
	choices := []Choice{{Provider: codexProvider, ID: "gpt-5.6-sol", EffortLevels: []string{"medium", "high"}}}
	selection, err := ResolveQuery("sol+fast", choices, Defaults{Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if !selection.IsFast || selection.String() != "codex/gpt-5.6-sol@high+fast" {
		t.Errorf("got %s", selection)
	}
}

func TestModelSelectionReachesAnthropic(t *testing.T) {
	useCachedModels(t)

	for _, selection := range []string{
		"anthropic/claude-opus-5@high",
		"opus@hi",
		"claude-opus-5@high",
	} {
		provider, model, effort, err := parseModelSelection(selection)
		if err != nil {
			t.Errorf("%s: %v", selection, err)
			continue
		}
		if provider != anthropicProvider || model != "claude-opus-5" || effort != "high" {
			t.Errorf("%s: got %s/%s@%s", selection, provider, model, effort)
		}
	}
}

func TestAnthropicOffersEveryEffortLevelTheModelTakes(t *testing.T) {
	useCachedModels(t)

	for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
		_, _, resolved, err := parseModelSelection("anthropic/claude-opus-5@" + effort)
		if err != nil {
			t.Errorf("%s: %v", effort, err)
			continue
		}
		if resolved != effort {
			t.Errorf("expected %s, got %s", effort, resolved)
		}
	}
}

func TestASelectionWithoutAnEffortSettlesOnTheHighestOffered(t *testing.T) {
	useCachedModels(t)

	for selection, want := range map[string]string{
		"anthropic/claude-opus-5": "max",
		"deepseek":                "max",
		"sol":                     "max",
	} {
		_, _, effort, err := parseModelSelection(selection)
		if err != nil {
			t.Errorf("%s: %v", selection, err)
			continue
		}
		if effort != want {
			t.Errorf("expected %s to select %s, got %s", selection, want, effort)
		}
	}
}

func TestASelectionWithAnEmptyEffortIsRefused(t *testing.T) {
	useCachedModels(t)

	if _, _, _, err := parseModelSelection("sol@"); err == nil {
		t.Error("expected a selection naming no effort after @ to be refused")
	}
}

func listedModels() []Choice {
	return []Choice{
		{Provider: anthropicProvider, ID: "claude-opus-4-5"},
		{Provider: anthropicProvider, ID: "claude-opus-4-5-20251101"},
		{Provider: anthropicProvider, ID: "claude-opus-5"},
		{Provider: anthropicProvider, ID: "claude-sonnet-5"},
		{Provider: codexProvider, ID: "gpt-5.6-sol"},
	}
}

func TestACloserReadingOfAQueryWinsOutright(t *testing.T) {
	for query, want := range map[string]string{
		"anthropic/claude-opus-5":  "claude-opus-5",
		"claude-opus-5":            "claude-opus-5",
		"claude-opus-4-5":          "claude-opus-4-5",
		"opus-5":                   "claude-opus-5",
		"claude-opus-4-5-20251101": "claude-opus-4-5-20251101",
		"sonnet":                   "claude-sonnet-5",
		"sol":                      "gpt-5.6-sol",
		"gpt":                      "gpt-5.6-sol",
		"gp56":                     "gpt-5.6-sol",
	} {
		choice, err := matchModel(query, listedModels())
		if err != nil {
			t.Errorf("%s: %v", query, err)

			continue
		}

		if choice.ID != want {
			t.Errorf("expected %s to find %s, got %s", query, want, choice.ID)
		}
	}
}

func TestABareQueryBorrowsNoLettersFromTheProviderName(t *testing.T) {
	choices := []Choice{
		{Provider: anthropicProvider, ID: "claude-opus-5"},
		{Provider: anthropicProvider, ID: "claude-sonnet-5"},
	}

	choice, err := matchModel("opus5", choices)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if choice.ID != "claude-opus-5" {
		t.Errorf("got %s", choice.ID)
	}
}

func TestAQualifiedQueryIsStillReadLoosely(t *testing.T) {
	choices := []Choice{
		{Provider: opencodeGoProvider, ID: "deepseek-v4-pro"},
		{Provider: anthropicProvider, ID: "claude-opus-5"},
	}

	choice, err := matchModel("opencode/deepseek", choices)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if choice.ID != "deepseek-v4-pro" {
		t.Errorf("got %s", choice.ID)
	}
}

func TestAQueryReadTheSameWayBySeveralModelsIsAmbiguous(t *testing.T) {
	_, err := matchModel("claude-opus", listedModels())
	if err == nil {
		t.Fatal("expected a query opening three model names to be refused")
	}

	if !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("expected the ambiguity to be named, got %v", err)
	}
}

func TestAModelOffersOnlyTheEffortLevelsItTakes(t *testing.T) {
	useCachedModels(t)

	wanted := map[string][]string{
		"gpt-5.6-sol":     {"none", "low", "medium", "high", "xhigh", "max"},
		"deepseek-v4-pro": {"high", "max"},
		"claude-opus-5":   {"low", "medium", "high", "xhigh", "max"},
	}

	for _, choice := range ListChoices(modelCachePath()) {
		want, isKnown := wanted[choice.ID]
		if !isKnown {
			t.Errorf("no effort levels pinned for %s", choice.ID)

			continue
		}

		if !slices.Equal(choice.EffortLevels, want) {
			t.Errorf("expected %s to take %v, got %v", choice.ID, want, choice.EffortLevels)
		}
	}
}

func TestAnEffortTheModelDoesNotTakeIsRefused(t *testing.T) {
	useCachedModels(t)

	if _, _, _, err := parseModelSelection("sol@minimal"); err == nil {
		t.Error("expected an effort gpt-5.6-sol does not take to be refused before the turn")
	}
}

func TestOffAsksForNone(t *testing.T) {
	useCachedModels(t)

	for _, selection := range []string{"sol@off", "sol@of", "sol@o", "sol@none", "sol@n"} {
		_, _, effort, err := parseModelSelection(selection)
		if err != nil {
			t.Errorf("%s: %v", selection, err)

			continue
		}

		if effort != "none" {
			t.Errorf("expected %s to ask for none, got %q", selection, effort)
		}
	}
}

func TestOffIsNotOfferedToAModelThatCannotStopReasoning(t *testing.T) {
	useCachedModels(t)

	for _, selection := range []string{"opus@off", "deepseek@off"} {
		if _, _, _, err := parseModelSelection(selection); err == nil {
			t.Errorf("expected %s to be refused, since that model takes no none level", selection)
		}
	}
}

func TestAmbiguousModelSelectionShowsEveryMatch(t *testing.T) {
	choices := []Choice{
		{Provider: opencodeGoProvider, ID: "deepseek-v4", EffortLevels: []string{"high"}},
		{Provider: opencodeGoProvider, ID: "deepseek-v4-pro", EffortLevels: []string{"high"}},
	}

	_, err := matchModel("deepseek", choices)
	if err == nil {
		t.Fatal("expected an ambiguous model to be rejected")
	}
	for _, match := range []string{"opencode-go/deepseek-v4", "opencode-go/deepseek-v4-pro"} {
		if !strings.Contains(err.Error(), match) {
			t.Errorf("error does not show %q: %v", match, err)
		}
	}
}

func TestSessionQueriesMatchScatteredLettersWithinAProvider(t *testing.T) {
	choices := []Choice{
		{Provider: codexProvider, ID: "gpt-6-luna", EffortLevels: []string{"high"}},
		{Provider: opencodeGoProvider, ID: "gpt-6-luna", EffortLevels: []string{"high"}},
	}

	for query, want := range map[string]string{
		"codex/luna":       codexProvider,
		"opencode-go/luna": opencodeGoProvider,
		"CODEX/LUNA":       codexProvider,
	} {
		selection, err := ResolveQuery(query, choices, Defaults{})
		if err != nil {
			t.Errorf("%s: %v", query, err)
			continue
		}
		if selection.Provider != want || selection.Model != "gpt-6-luna" {
			t.Errorf("%s: got %s/%s, want %s/gpt-6-luna", query, selection.Provider, selection.Model, want)
		}
	}

	if _, err := ResolveQuery("luna", choices, Defaults{}); err == nil ||
		!strings.Contains(err.Error(), "ambiguous; matches: codex/gpt-6-luna, opencode-go/gpt-6-luna") {
		t.Errorf("expected both providers to be named as ambiguous, got %v", err)
	}
	if _, err := ResolveQuery("codex/moon", choices, Defaults{}); err == nil ||
		!strings.Contains(err.Error(), "does not match any known model") {
		t.Errorf("expected an unmatched query to be refused, got %v", err)
	}
}

func TestSessionQueriesPreferContiguousMatchesOverScatteredLetters(t *testing.T) {
	choices := []Choice{
		{Provider: codexProvider, ID: "gpt-6-luna", EffortLevels: []string{"high"}},
		{Provider: codexProvider, ID: "luna", EffortLevels: []string{"high"}},
	}

	selection, err := ResolveQuery("codex/luna", choices, Defaults{})
	if err != nil {
		t.Fatal(err)
	}
	if selection.Model != "luna" {
		t.Errorf("got %s, want the contiguous model name", selection.Model)
	}
}

func TestExactModelSelectionWinsOverFuzzyMatches(t *testing.T) {
	choices := []Choice{
		{Provider: opencodeGoProvider, ID: "deepseek-v4", EffortLevels: []string{"high"}},
		{Provider: opencodeGoProvider, ID: "deepseek-v4-pro", EffortLevels: []string{"high"}},
	}

	choice, err := matchModel("deepseek-v4", choices)
	if err != nil {
		t.Fatal(err)
	}
	if choice.ID != "deepseek-v4" {
		t.Errorf("got model %q", choice.ID)
	}
}

func TestEveryListedPriceIsReadFromTheCacheEvenWhenTheModelCannotBeChosen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.json")
	prices := agent.TokenPrices{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75}
	err := StoreSimulated(path, AnthropicProvider, []agent.Model{
		{ID: "claude-sonnet-4-6", Prices: &prices},
		{ID: "claude-haiku-4-6"},
		{ID: "quoted-free", Prices: &agent.TokenPrices{}},
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []PricedModel{
		{Provider: AnthropicProvider, ID: "claude-sonnet-4-6", Prices: prices},
		{Provider: AnthropicProvider, ID: "quoted-free"},
	}
	if got := ListPrices(path); !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
	if ListPrices(filepath.Join(t.TempDir(), "absent.json")) != nil {
		t.Error("an absent model cache should quote no prices")
	}
}

func useAnEffortlessModel(t *testing.T) {
	t.Helper()

	writeModelCache(t, modelCache{
		Version: cacheVersion,
		Providers: map[string]cachedModels{
			opencodeGoProvider: {Models: []agent.Model{
				{ID: "minimax-m3", IsEffortless: true, MaxOutputTokens: 128_000, Wire: agent.MessagesWire},
				{ID: "kimi-k2.7-code", MaxOutputTokens: 128_000, Wire: agent.CompletionsWire},
			}},
			anthropicProvider: {Models: []agent.Model{
				{ID: "claude-haiku-5", IsEffortless: true, MaxOutputTokens: 128_000},
			}},
		},
	})
}

func TestAnEffortlessModelIsChosenWithoutAnEffort(t *testing.T) {
	useAnEffortlessModel(t)

	for _, writtenSelection := range []string{"opencode-go/minimax-m3", "minimax"} {
		for _, defaults := range []Defaults{{}, {Effort: "max"}, {Effort: "low", IsFast: true}} {
			selection, err := ParseSelection(ListChoices(modelCachePath()), writtenSelection, defaults)
			if err != nil {
				t.Fatalf("%s with %+v: %v", writtenSelection, defaults, err)
			}

			want := Selection{Provider: opencodeGoProvider, Model: "minimax-m3"}
			if selection != want {
				t.Errorf("%s with %+v: got %+v, want %+v", writtenSelection, defaults, selection, want)
			}
			if selection.String() != "opencode-go/minimax-m3" {
				t.Errorf("%s: written back as %q", writtenSelection, selection.String())
			}
		}
	}
}

func TestAnEffortlessModelRefusesAnEffort(t *testing.T) {
	useAnEffortlessModel(t)

	for _, writtenSelection := range []string{"opencode-go/minimax-m3@high", "minimax@max"} {
		_, err := ParseSelection(ListChoices(modelCachePath()), writtenSelection, Defaults{})
		if err == nil || !strings.Contains(err.Error(), "minimax-m3 takes no effort level") {
			t.Errorf("%s: expected the effort to be refused, got %v", writtenSelection, err)
		}
	}

	choices := ListChoices(modelCachePath())
	if _, err := ResolveQuery("minimax@high", choices, Defaults{}); err == nil ||
		!strings.Contains(err.Error(), "takes no effort level") {
		t.Errorf("expected a new session query to refuse the effort too, got %v", err)
	}
}

func TestANewSessionQueryChoosesAnEffortlessModelWithoutAnEffort(t *testing.T) {
	useAnEffortlessModel(t)

	selection, err := ResolveQuery("minimax", ListChoices(modelCachePath()), Defaults{Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}

	if selection != (Selection{Provider: opencodeGoProvider, Model: "minimax-m3"}) {
		t.Errorf("got %+v", selection)
	}
}

func TestOnlyAModelKnownToTakeNoEffortIsChosenWithoutOne(t *testing.T) {
	useAnEffortlessModel(t)

	for _, writtenSelection := range []string{"kimi", "claude-haiku-5", "anthropic/claude-haiku-5"} {
		if _, err := ParseSelection(ListChoices(modelCachePath()), writtenSelection, Defaults{}); err == nil {
			t.Errorf("%s: expected a model with unknown effort levels to be refused", writtenSelection)
		}
	}
}

func TestASelectionWithAnEffortIsWrittenWithIt(t *testing.T) {
	for selection, want := range map[Selection]string{
		{Provider: codexProvider, Model: "gpt-5.6-sol", Effort: "high"}:               "codex/gpt-5.6-sol@high",
		{Provider: codexProvider, Model: "gpt-5.6-sol", Effort: "high", IsFast: true}: "codex/gpt-5.6-sol@high+fast",
		{Provider: opencodeGoProvider, Model: "minimax-m3"}:                           "opencode-go/minimax-m3",
	} {
		if got := selection.String(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
