package model

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"crdx.org/oh/pkg/agent"
)

func TestRoundRobinSelectionsResolveEveryEntry(t *testing.T) {
	useCachedModels(t)

	selections, err := ParseRoundRobin(ListChoices(modelCachePath()), seenModelsPath(), []string{
		"opencode/deepseek@hi",
		"anth/opus-5@max",
	}, Defaults{})
	if err != nil {
		t.Fatal(err)
	}

	wanted := []string{
		"opencode-go/deepseek-v4-pro@high",
		"anthropic/claude-opus-5@max",
	}
	for i, selection := range selections {
		if selection.String() != wanted[i] {
			t.Errorf("selection %d is %s, want %s", i, selection, wanted[i])
		}
	}
}

func TestRoundRobinSelectionsNameASupersededModelExactly(t *testing.T) {
	useCachedModels(t)

	if err := recordSeenModels(seenModelsPath(), map[string][]agent.Model{CodexProvider: {
		{ID: "gpt-5.5-sol", EffortLevels: []string{"low", "medium", "high", "xhigh"}, MaxOutputTokens: 128_000},
	}}); err != nil {
		t.Fatal(err)
	}

	selections, err := ParseRoundRobin(ListChoices(modelCachePath()), seenModelsPath(), []string{
		"codex/gpt-5.5-sol@high",
		"opencode/deepseek@hi",
	}, Defaults{})
	if err != nil {
		t.Fatal(err)
	}

	wanted := []string{
		"codex/gpt-5.5-sol@high",
		"opencode-go/deepseek-v4-pro@high",
	}
	for i, selection := range selections {
		if selection.String() != wanted[i] {
			t.Errorf("selection %d is %s, want %s", i, selection, wanted[i])
		}
	}

	if _, err := ParseRoundRobin(ListChoices(modelCachePath()), seenModelsPath(), []string{"gpt-5.5"}, Defaults{}); err == nil {
		t.Error("expected a superseded model named in part to be refused")
	}
}

func TestRoundRobinSelectionsKeepCanonicalDuplicates(t *testing.T) {
	useCachedModels(t)

	selections, err := ParseRoundRobin(ListChoices(modelCachePath()), seenModelsPath(), []string{
		"opencode-go/deepseek-v4-pro@high",
		"opencode/deepseek@hi",
	}, Defaults{})
	if err != nil {
		t.Fatal(err)
	}
	if len(selections) != 2 || selections[0] != selections[1] {
		t.Errorf("got %v, want the same selection twice", selections)
	}
}

func TestRepeatedRoundRobinSelectionsWeightTheRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "round-robin.json")
	frequent := Selection{Provider: CodexProvider, Model: "frequent", Effort: "high"}
	occasional := Selection{Provider: AnthropicProvider, Model: "occasional", Effort: "high"}
	selections := []Selection{frequent, frequent, occasional}

	var selected []Selection
	for range len(selections) * 2 {
		selection, err := ReserveAvailableRoundRobin(path, selections, isAvailable)
		if err != nil {
			t.Fatal(err)
		}
		selected = append(selected, selection)
	}

	want := []Selection{frequent, frequent, occasional, frequent, frequent, occasional}
	if !slices.Equal(selected, want) {
		t.Errorf("got %v, want %v", selected, want)
	}
}

func TestUnavailableSelectionsAreSkippedWithoutLosingTheirWeight(t *testing.T) {
	path := filepath.Join(t.TempDir(), "round-robin.json")
	frequent := Selection{Provider: CodexProvider, Model: "frequent", Effort: "high"}
	available := Selection{Provider: AnthropicProvider, Model: "available", Effort: "high"}
	selections := []Selection{frequent, frequent, available}
	isAvailable := func(selection Selection) bool { return selection == available }

	for range 2 {
		selected, err := ReserveAvailableRoundRobin(path, selections, isAvailable)
		if err != nil {
			t.Fatal(err)
		}
		if selected != available {
			t.Errorf("got %s, want %s", selected, available)
		}
	}

	selected, err := ReserveAvailableRoundRobin(path, selections, func(Selection) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if selected != frequent {
		t.Errorf("got %s, want %s after recovery", selected, frequent)
	}
}

func TestARotationWithNothingAvailableKeepsItsOrdinaryPosition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "round-robin.json")
	selections := []Selection{
		{Provider: CodexProvider, Model: "first", Effort: "high"},
		{Provider: AnthropicProvider, Model: "second", Effort: "high"},
	}

	for i := range selections {
		selected, err := ReserveAvailableRoundRobin(path, selections, func(Selection) bool { return false })
		if err != nil {
			t.Fatal(err)
		}
		if selected != selections[i] {
			t.Errorf("got %s, want %s", selected, selections[i])
		}
	}
}

func TestNormalAndFastRoundRobinSelectionsAreDistinct(t *testing.T) {
	useCachedModels(t)

	selections, err := ParseRoundRobin(ListChoices(modelCachePath()), seenModelsPath(), []string{"sol@high", "sol@high+fast"}, Defaults{})
	if err != nil {
		t.Fatal(err)
	}
	if len(selections) != 2 || selections[0].IsFast || !selections[1].IsFast {
		t.Errorf("got %v", selections)
	}
}

func TestOneRoundRobinSelectionNeedsNoState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "round-robin.json")
	selection := Selection{Provider: CodexProvider, Model: "only", Effort: "high"}

	selected, err := ReserveAvailableRoundRobin(path, []Selection{selection}, isAvailable)
	if err != nil {
		t.Fatal(err)
	}
	if selected != selection {
		t.Errorf("got %s, want %s", selected, selection)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected no state, got %v", err)
	}
}

func TestPreviewingARotationNeverSpendsItsSlot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "round-robin.json")
	frequent := Selection{Provider: CodexProvider, Model: "frequent", Effort: "high"}
	occasional := Selection{Provider: AnthropicProvider, Model: "occasional", Effort: "high"}
	selections := []Selection{frequent, frequent, occasional}

	for index, want := range selections {
		for range 2 {
			opening, err := PreviewAvailableRoundRobin(path, selections, isAvailable)
			if err != nil || opening.Selection != want {
				t.Fatalf("wanted %s, got %s and %v", want, opening.Selection, err)
			}
			if index == 0 {
				if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
					t.Fatalf("a preview created state: %v", err)
				}
			}
		}
		opening, err := PreviewAvailableRoundRobin(path, selections, isAvailable)
		if err != nil {
			t.Fatal(err)
		}
		if err := opening.AdvanceRotation(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAPreviewSkipsLimitedSelectionsWithoutChangingTheirWeight(t *testing.T) {
	path := filepath.Join(t.TempDir(), "round-robin.json")
	limited := Selection{Model: "limited"}
	available := Selection{Model: "available"}
	selections := []Selection{limited, limited, available}
	for _, test := range []struct {
		isAvailable func(Selection) bool
		want        Selection
	}{
		{func(candidate Selection) bool { return candidate == available }, available},
		{func(Selection) bool { return false }, limited},
		{isAvailable, limited},
		{isAvailable, available},
	} {
		preview, err := PreviewAvailableRoundRobin(path, selections, test.isAvailable)
		if err != nil || preview.Selection != test.want {
			t.Fatalf("wanted %s, got %s and %v", test.want, preview.Selection, err)
		}
		if err := preview.AdvanceRotation(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSavingAnOlderModelPreviewDoesNotRewindTheRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "round-robin.json")
	selections := []Selection{{Model: "first"}, {Model: "second"}, {Model: "third"}}
	preview := func(want Selection) OpeningSelection {
		t.Helper()
		opening, err := PreviewAvailableRoundRobin(path, selections, isAvailable)
		if err != nil || opening.Selection != want {
			t.Fatalf("wanted %s, got %s and %v", want, opening.Selection, err)
		}
		return opening
	}

	older := preview(selections[0])
	if err := preview(selections[0]).AdvanceRotation(); err != nil {
		t.Fatal(err)
	}
	if err := preview(selections[1]).AdvanceRotation(); err != nil {
		t.Fatal(err)
	}
	if err := older.AdvanceRotation(); err != nil {
		t.Fatal(err)
	}
	preview(selections[2])
}

func TestConcurrentRoundRobinReservationsShareTheStateLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "round-robin.json")
	selections := []Selection{
		{Provider: CodexProvider, Model: "first", Effort: "high"},
		{Provider: AnthropicProvider, Model: "second", Effort: "high"},
	}
	const calls = 20

	selected := make(chan Selection, calls)
	var wait sync.WaitGroup
	for range calls {
		wait.Go(func() {
			selection, err := ReserveAvailableRoundRobin(path, selections, isAvailable)
			if err != nil {
				t.Error(err)
				return
			}
			selected <- selection
		})
	}
	wait.Wait()
	close(selected)

	counts := map[Selection]int{}
	for selection := range selected {
		counts[selection]++
	}
	for _, selection := range selections {
		if counts[selection] != calls/len(selections) {
			t.Errorf("selected %s %d times", selection, counts[selection])
		}
	}
}

func TestRoundRobinSelectionsValidateEntriesThatAreNotFirst(t *testing.T) {
	useCachedModels(t)

	_, err := ParseRoundRobin(ListChoices(modelCachePath()), seenModelsPath(), []string{
		"sol@high",
		"nothing-like-this@high",
	}, Defaults{})
	if err == nil || !strings.Contains(err.Error(), "nothing-like-this") {
		t.Fatalf("expected the invalid selection to be named, got %v", err)
	}
}

func TestRoundRobinStateFromANewerOhIsRefusedBeforeItsShapeIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rotation.json")
	stored := `{"version":99,"last":"codex/gpt@high"}`
	if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}

	selections := []Selection{
		{Provider: "codex", Model: "gpt", Effort: "high"},
		{Provider: "anthropic", Model: "opus", Effort: "high"},
	}

	_, err := ReserveAvailableRoundRobin(path, selections, isAvailable)
	if err == nil || !strings.Contains(err.Error(), "newer build") {
		t.Fatalf("expected the newer state to be named as one, got %v", err)
	}
}

func TestARotationTakesTurnsWithAnEffortlessModel(t *testing.T) {
	writeModelCache(t, modelCache{
		Version: cacheVersion,
		Providers: map[string]cachedModels{
			opencodeGoProvider: {Models: []agent.Model{
				{ID: "minimax-m3", IsEffortless: true, MaxOutputTokens: 128_000, Wire: agent.MessagesWire},
				{ID: "deepseek-v4-pro", EffortLevels: []string{"high", "max"}, MaxOutputTokens: 384_000, Wire: agent.CompletionsWire},
			}},
		},
	})

	selections, err := ParseRoundRobin(ListChoices(modelCachePath()), seenModelsPath(), []string{"minimax", "deepseek@max"}, Defaults{})
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "round-robin.json")

	var reserved []string
	for range 4 {
		selection, err := ReserveAvailableRoundRobin(path, selections, isAvailable)
		if err != nil {
			t.Fatal(err)
		}
		reserved = append(reserved, selection.String())
	}

	want := []string{
		"opencode-go/minimax-m3",
		"opencode-go/deepseek-v4-pro@max",
		"opencode-go/minimax-m3",
		"opencode-go/deepseek-v4-pro@max",
	}
	if !slices.Equal(reserved, want) {
		t.Errorf("got %v, want %v", reserved, want)
	}
}

func isAvailable(Selection) bool { return true }
