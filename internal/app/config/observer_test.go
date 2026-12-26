package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/tr"
)

const watchTestTimeout = 2 * time.Second

func observeConfig(t *testing.T, path string) (Config, *Observer) {
	t.Helper()

	settings, observer, err := observe(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(observer.Close)
	return settings, observer
}

func awaitObservedConfig(t *testing.T, observer *Observer) (Config, error) {
	t.Helper()

	timeout := time.NewTimer(watchTestTimeout)
	defer timeout.Stop()
	for {
		select {
		case failure, isOpen := <-observer.GetChanges():
			if !isOpen {
				t.Fatal("config watch closed before reporting the change")
			}
			settings, changes, err := observer.refresh(failure)
			if err != nil || len(changes) > 0 {
				return settings, err
			}
		case <-timeout.C:
			t.Fatal("timed out waiting for a config change")
		}
	}
}

func TestWritingAnObservedConfigLoadsTheNewRevision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}

	settings, observer := observeConfig(t, path)
	if settings.Ui.Currency != "GBP" {
		t.Errorf("got initial currency %q", settings.Ui.Currency)
	}
	if err := writeConfigFile(path, "[ui]\ncurrency = \"EUR\"\n"); err != nil {
		t.Fatal(err)
	}

	settings, err := awaitObservedConfig(t, observer)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "EUR" {
		t.Errorf("got changed currency %q", settings.Ui.Currency)
	}
}

func TestWritingAnObservedSnippetFileLoadsTheNewPrompt(t *testing.T) {
	directory := t.TempDir()
	snippetsDirectory := filepath.Join(directory, "snippets")
	if err := os.Mkdir(snippetsDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	snippetPath := filepath.Join(snippetsDirectory, "review.md")
	if err := os.WriteFile(snippetPath, []byte("Review the first revision."), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(configPath, "[snippet]\nreview = { file = \"snippets/review.md\" }\n"); err != nil {
		t.Fatal(err)
	}

	settings, observer := observeConfig(t, configPath)
	if settings.Snippets["review"].Prompt != "Review the first revision." {
		t.Errorf("got initial snippet %q", settings.Snippets["review"].Prompt)
	}
	if err := os.WriteFile(snippetPath, []byte("Review the reloaded revision."), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := awaitObservedConfig(t, observer)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Snippets["review"].Prompt != "Review the reloaded revision." {
		t.Errorf("got changed snippet %q", settings.Snippets["review"].Prompt)
	}
}

func TestWritingAnObservedRoundRobinFileLoadsTheNewRotation(t *testing.T) {
	directory := t.TempDir()
	modelsPath := filepath.Join(directory, "models.txt")
	if err := os.WriteFile(modelsPath, []byte("anthropic/one@high\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(configPath, "[agent]\nround_robin = \"models.txt\"\n"); err != nil {
		t.Fatal(err)
	}

	settings, observer := observeConfig(t, configPath)
	if !slices.Equal(settings.Agent.RoundRobin, []string{"anthropic/one@high"}) {
		t.Errorf("got initial rotation %q", settings.Agent.RoundRobin)
	}
	if err := os.WriteFile(modelsPath, []byte("codex/two@medium\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if len(applied.Changes) != 1 || applied.Changes[0].Path != "models.txt" {
		t.Fatalf("got %v, want the model file alone", applied.Changes)
	}
	if want := []string{"agent.round_robin"}; !slices.Equal(applied.Changes[0].Settings, want) {
		t.Errorf("got %v, want the setting it supplies: %v", applied.Changes[0].Settings, want)
	}
}

func TestCreatingAMissingObservedSnippetFileRecoversTheConfig(t *testing.T) {
	directory := t.TempDir()
	configPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(configPath, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, configPath)

	if err := writeConfigFile(configPath, "[snippet]\nreview = { file = \"new/review.md\" }\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := awaitObservedConfig(t, observer); err == nil {
		t.Fatal("expected the missing snippet file to fail")
	}

	snippetPath := filepath.Join(directory, "new", "review.md")
	if err := os.Mkdir(filepath.Dir(snippetPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(snippetPath, []byte("Review after recovery."), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := awaitObservedConfig(t, observer)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Snippets["review"].Prompt != "Review after recovery." {
		t.Errorf("got recovered snippet %q", settings.Snippets["review"].Prompt)
	}
}

func TestAtomicallyReplacingAnObservedConfigLoadsTheNewRevision(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(path, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, path)

	replacement := filepath.Join(directory, "replacement.toml")
	if err := writeConfigFile(replacement, "[ui]\ncurrency = \"CHF\"\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}

	settings, err := awaitObservedConfig(t, observer)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "CHF" {
		t.Errorf("got replacement currency %q", settings.Ui.Currency)
	}
}

func TestCreatingAConfigBelowMissingDirectoriesReplacesTheDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "one", "two", "config.toml")
	settings, observer := observeConfig(t, path)
	if settings.Ui.Currency != "" {
		t.Errorf("initial default currency=%q", settings.Ui.Currency)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeConfigFile(path, "[ui]\ncurrency = \"SEK\"\n"); err != nil {
		t.Fatal(err)
	}

	settings, err := awaitObservedConfig(t, observer)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "SEK" {
		t.Errorf("got created currency %q", settings.Ui.Currency)
	}
}

func TestDeletingAnObservedConfigRestoresTheDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\ncurrency = \"NOK\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	settings, err := awaitObservedConfig(t, observer)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "" {
		t.Errorf("got default currency %q", settings.Ui.Currency)
	}
}

func TestCreatingAnObservedOverrideReplacesTheGlobalConfig(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"AUD\"\n"); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "oh.toml")
	settings, observer, err := observeSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(observer.Close)
	if settings.Ui.Currency != "AUD" {
		t.Errorf("got initial currency %q", settings.Ui.Currency)
	}
	if err := os.WriteFile(overridePath, []byte("[ui]\ncurrency = \"SEK\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err = awaitObservedConfig(t, observer)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "SEK" {
		t.Errorf("got overridden currency %q", settings.Ui.Currency)
	}
}

func TestEditingAnObservedOverrideReplacesItsLiveSettings(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"AUD\"\n"); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(overridePath, []byte("[ui]\ncurrency = \"GBP\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, observer, err := observeSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(observer.Close)
	if err := os.WriteFile(overridePath, []byte("[ui]\ncurrency = \"EUR\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := awaitObservedConfig(t, observer)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "EUR" {
		t.Errorf("got changed currency %q", settings.Ui.Currency)
	}
}

func TestAtomicallyReplacingAnObservedOverrideLoadsItsNewSettings(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"AUD\"\n"); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(overridePath, []byte("[ui]\ncurrency = \"GBP\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, observer, err := observeSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(observer.Close)
	replacementPath := filepath.Join(directory, "replacement.toml")
	if err := os.WriteFile(replacementPath, []byte("[ui]\ncurrency = \"CHF\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacementPath, overridePath); err != nil {
		t.Fatal(err)
	}

	settings, err := awaitObservedConfig(t, observer)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "CHF" {
		t.Errorf("got replacement currency %q", settings.Ui.Currency)
	}
}

func TestDeletingAnObservedOverrideRestoresTheGlobalConfig(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"AUD\"\n"); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(overridePath, []byte("[ui]\ncurrency = \"CAD\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, observer, err := observeSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(observer.Close)
	if settings.Ui.Currency != "CAD" {
		t.Errorf("got initial currency %q", settings.Ui.Currency)
	}
	if err := os.Remove(overridePath); err != nil {
		t.Fatal(err)
	}

	settings, err = awaitObservedConfig(t, observer)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "AUD" {
		t.Errorf("got restored currency %q", settings.Ui.Currency)
	}
}

func TestAnInvalidObservedRevisionIsReportedOnlyOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, path)
	if err := os.WriteFile(path, []byte("not toml = ["), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := awaitObservedConfig(t, observer); err == nil {
		t.Fatal("expected the invalid revision to fail")
	}
	if _, changes, err := observer.refresh(nil); err != nil || len(changes) > 0 {
		t.Errorf("repeated revision changes=%v err=%v", changes, err)
	}
}

func TestAnUnrelatedDirectoryEventDoesNotChangeTheObservedConfig(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(path, "[ui]\ncurrency = \"PLN\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, path)
	if err := os.WriteFile(filepath.Join(directory, "other"), []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}

	select {
	case failure := <-observer.GetChanges():
		if _, changes, err := observer.refresh(failure); err != nil || len(changes) > 0 {
			t.Errorf("unrelated event changes=%v err=%v", changes, err)
		}
	case <-time.After(watchTestTimeout):
		t.Fatal("timed out waiting for the directory event")
	}
}

func TestAValidReloadAfterAFailureIsApplied(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\nreasoning = \"plain\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, path)

	failed := observer.Reload(errors.New("watch stopped"), testSegments())
	if failed.Status != ReloadFailed || failed.Failure == nil {
		t.Fatalf("failed reload status=%v failure=%v", failed.Status, failed.Failure)
	}
	if err := writeConfigFile(path, "[ui]\nreasoning = \"markdown\"\n"); err != nil {
		t.Fatal(err)
	}

	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied || applied.Failure != nil {
		t.Fatalf("applied reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if applied.LiveConfig.ReasoningRendering != output.ReasoningMarkdown {
		t.Errorf("applied reasoning=%v", applied.LiveConfig.ReasoningRendering)
	}
}

func TestAnAppliedReloadNamesTheFileThatChangedAndWhatItSupplies(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	overridePath := filepath.Join(directory, "oh.toml")
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}

	_, observer, err := observeSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(observer.Close)

	if err := os.WriteFile(overridePath, []byte("[ui]\ncurrency = \"EUR\"\nstreaming = \"asap\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if len(applied.Changes) != 1 {
		t.Fatalf("got %d changes, want the override alone: %v", len(applied.Changes), applied.Changes)
	}
	change := applied.Changes[0]
	if !strings.HasSuffix(change.Path, "oh.toml") || change.IsRemoved {
		t.Errorf("got path %q removed=%t", change.Path, change.IsRemoved)
	}
	if want := []string{"ui.currency", "ui.streaming"}; !slices.Equal(change.Settings, want) {
		t.Errorf("got settings %v, want %v", change.Settings, want)
	}

	if err := os.WriteFile(overridePath, []byte("[ui]\ncurrency = \"EUR\"\nstreaming = \"line\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	again := observer.Reload(nil, testSegments())
	if again.Status != ReloadApplied {
		t.Fatalf("second reload status=%v failure=%v", again.Status, again.Failure)
	}
	if want := []string{"ui.streaming"}; !slices.Equal(again.Changes[0].Settings, want) {
		t.Errorf("got settings %v, want only the one that changed: %v", again.Changes[0].Settings, want)
	}
}

func TestARetintedPaletteIsNamedAsOneSettingRatherThanEveryColour(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui.theme.dark]\naccent = \"#c08050\"\ndim = \"#969896\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, path)

	if err := writeConfigFile(path, "[ui.theme.dark]\naccent = \"#a0d0f0\"\ndim = \"#404040\"\n"); err != nil {
		t.Fatal(err)
	}

	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if want := []string{"ui.theme"}; !slices.Equal(applied.Changes[0].Settings, want) {
		t.Errorf("got settings %v, want %v", applied.Changes[0].Settings, want)
	}
}

func TestAReloadOfAnUnchangedSettingBesideACommentNamesNoSetting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, path)

	if err := writeConfigFile(path, "# a note to self\n[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}

	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if len(applied.Changes) != 1 || len(applied.Changes[0].Settings) != 0 {
		t.Errorf("got %v, want the file named with no setting", applied.Changes)
	}
}

func TestAConfigRemovedAndWrittenAgainReloadsOnceNamingOnlyWhatChanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\ncurrency = \"GBP\"\nstreaming = \"asap\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, path)
	reloads := make(chan ReloadResult, 1)
	go func() {
		for failure := range observer.GetChanges() {
			if result := observer.Reload(failure, testSegments()); result.Status != ReloadUnchanged {
				reloads <- result
				return
			}
		}
	}()

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	time.Sleep(settleDuration / 10)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(settleDuration / 10)
	if err := writeConfigFile(path, "[ui]\ncurrency = \"EUR\"\nstreaming = \"asap\"\n"); err != nil {
		t.Fatal(err)
	}

	var applied ReloadResult
	select {
	case applied = <-reloads:
	case <-time.After(watchTestTimeout):
		t.Fatal("timed out waiting for a config change")
	}
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if len(applied.Changes) != 1 || applied.Changes[0].IsRemoved {
		t.Fatalf("got %v, want the config named once as present", applied.Changes)
	}
	if want := []string{"ui.currency"}; !slices.Equal(applied.Changes[0].Settings, want) {
		t.Errorf("got settings %v, want %v", applied.Changes[0].Settings, want)
	}
}

func TestAConfigChangeIsReportedWhileItsDirectoryKeepsChanging(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(path, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, path)
	if err := writeConfigFile(path, "[ui]\ncurrency = \"EUR\"\n"); err != nil {
		t.Fatal(err)
	}

	ticker := time.NewTicker(settleDuration / 5)
	defer ticker.Stop()
	timeout := time.NewTimer(watchTestTimeout)
	defer timeout.Stop()
	for {
		select {
		case failure := <-observer.GetChanges():
			settings, _, err := observer.refresh(failure)
			if err != nil {
				t.Fatal(err)
			}
			if settings.Ui.Currency != "EUR" {
				t.Errorf("got currency %q", settings.Ui.Currency)
			}
			return
		case <-ticker.C:
			if err := os.WriteFile(filepath.Join(directory, "other"), []byte("other"), 0o600); err != nil {
				t.Fatal(err)
			}
		case <-timeout.C:
			t.Fatal("timed out waiting for the config change")
		}
	}
}

func TestAReloadReportsAnOverrideThatWentAway(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	overridePath := filepath.Join(directory, "oh.toml")
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(overridePath, []byte("[ui]\nstreaming = \"asap\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, observer, err := observeSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(observer.Close)

	if err := os.Remove(overridePath); err != nil {
		t.Fatal(err)
	}

	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if len(applied.Changes) != 1 || !applied.Changes[0].IsRemoved {
		t.Fatalf("got %v, want the override reported as gone", applied.Changes)
	}
	if want := []string{"ui.streaming"}; !slices.Equal(applied.Changes[0].Settings, want) {
		t.Errorf("got %v, want the settings it stopped supplying: %v", applied.Changes[0].Settings, want)
	}
}

func observedConfigWithDiscoveredSnippets(t *testing.T) (string, string, *Observer) {
	t.Helper()

	directory := t.TempDir()
	snippetsDirectory := filepath.Join(directory, "snippets")
	if err := os.Mkdir(snippetsDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"done.md", "fix.md"} {
		if err := os.WriteFile(filepath.Join(snippetsDirectory, name), []byte("Do the thing.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(configPath, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, configPath)
	return configPath, snippetsDirectory, observer
}

func TestSavingAConfigDoesNotReportUnchangedDiscoveredSnippets(t *testing.T) {
	configPath, _, observer := observedConfigWithDiscoveredSnippets(t)
	if err := writeConfigFile(configPath, "[ui]\ncurrency = \"EUR\"\n"); err != nil {
		t.Fatal(err)
	}

	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if len(applied.Changes) != 1 || applied.Changes[0].Path != "config.toml" {
		t.Fatalf("got changes %v, want the config alone", applied.Changes)
	}
	if want := []string{"ui.currency"}; !slices.Equal(applied.Changes[0].Settings, want) {
		t.Errorf("got settings %v, want %v", applied.Changes[0].Settings, want)
	}
}

func TestAValidConfigAfterATransientFailureDoesNotReportUnchangedDiscoveredSnippets(t *testing.T) {
	configPath, _, observer := observedConfigWithDiscoveredSnippets(t)
	if err := os.WriteFile(configPath, []byte("not toml = ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if failed := observer.Reload(nil, testSegments()); failed.Status != ReloadFailed {
		t.Fatalf("failed reload status=%v failure=%v", failed.Status, failed.Failure)
	}

	if err := writeConfigFile(configPath, "[ui]\ncurrency = \"EUR\"\n"); err != nil {
		t.Fatal(err)
	}
	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if len(applied.Changes) != 1 || applied.Changes[0].Path != "config.toml" {
		t.Fatalf("got changes %v, want the config alone", applied.Changes)
	}
	if want := []string{"ui.currency"}; !slices.Equal(applied.Changes[0].Settings, want) {
		t.Errorf("got settings %v, want %v", applied.Changes[0].Settings, want)
	}
}

func TestAValidConfigAfterATransientFailureStillReportsRealDiscoveredSnippetChanges(t *testing.T) {
	for name, test := range map[string]struct {
		change    func(string) error
		path      string
		setting   string
		isRemoved bool
	}{
		"changed": {
			change: func(directory string) error {
				return os.WriteFile(filepath.Join(directory, "done.md"), []byte("Do something else.\n"), 0o600)
			},
			path:    "done.md",
			setting: "snippet.done",
		},
		"created": {
			change: func(directory string) error {
				return os.WriteFile(filepath.Join(directory, "new.md"), []byte("Do something new.\n"), 0o600)
			},
			path:    "new.md",
			setting: "snippet.new",
		},
		"removed": {
			change: func(directory string) error {
				return os.Remove(filepath.Join(directory, "done.md"))
			},
			path:      "done.md",
			setting:   "snippet.done",
			isRemoved: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			configPath, snippetsDirectory, observer := observedConfigWithDiscoveredSnippets(t)
			if err := os.WriteFile(configPath, []byte("not toml = ["), 0o600); err != nil {
				t.Fatal(err)
			}
			if failed := observer.Reload(nil, testSegments()); failed.Status != ReloadFailed {
				t.Fatalf("failed reload status=%v failure=%v", failed.Status, failed.Failure)
			}
			if err := test.change(snippetsDirectory); err != nil {
				t.Fatal(err)
			}
			if err := writeConfigFile(configPath, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
				t.Fatal(err)
			}

			applied := observer.Reload(nil, testSegments())
			if applied.Status != ReloadApplied {
				t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
			}
			if len(applied.Changes) != 1 {
				t.Fatalf("got changes %v, want the snippet alone", applied.Changes)
			}
			change := applied.Changes[0]
			if change.Path != test.path || change.IsRemoved != test.isRemoved {
				t.Errorf("got path %q removed=%t, want %q removed=%t", change.Path, change.IsRemoved, test.path, test.isRemoved)
			}
			if want := []string{test.setting}; !slices.Equal(change.Settings, want) {
				t.Errorf("got settings %v, want %v", change.Settings, want)
			}
		})
	}
}

func TestAChangedSnippetFileIsNamedBesideTheConfigThatReferencesIt(t *testing.T) {
	directory := t.TempDir()
	snippetsDirectory := filepath.Join(directory, "snippets")
	if err := os.Mkdir(snippetsDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	snippetPath := filepath.Join(snippetsDirectory, "review.md")
	if err := os.WriteFile(snippetPath, []byte("Review the first revision."), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(configPath, "[snippet]\nreview = { file = \"snippets/review.md\" }\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, configPath)

	if err := os.WriteFile(snippetPath, []byte("Review the reloaded revision."), 0o600); err != nil {
		t.Fatal(err)
	}

	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if len(applied.Changes) != 1 || !strings.HasSuffix(applied.Changes[0].Path, "review.md") {
		t.Fatalf("got %v, want the snippet file alone", applied.Changes)
	}
	if want := []string{"snippet.review"}; !slices.Equal(applied.Changes[0].Settings, want) {
		t.Errorf("got %v, want the snippet it supplies: %v", applied.Changes[0].Settings, want)
	}
}

func TestASnippetFileTheChangedConfigAlreadyNamesIsNotRepeated(t *testing.T) {
	directory := t.TempDir()
	snippetPath := filepath.Join(directory, "review.md")
	if err := os.WriteFile(snippetPath, []byte("Review the first revision."), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(configPath, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer := observeConfig(t, configPath)

	if err := writeConfigFile(configPath, "[snippet]\nreview = { file = \"review.md\" }\n"); err != nil {
		t.Fatal(err)
	}

	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if len(applied.Changes) != 1 || !strings.HasSuffix(applied.Changes[0].Path, "config.toml") {
		t.Fatalf("got %v, want the config alone", applied.Changes)
	}
}

func TestObserveReportsAnInvalidInitialConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("not toml = ["), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, err := observe(path)
	if err == nil || !strings.Contains(err.Error(), "config.toml") {
		t.Errorf("got %v", err)
	}
}

func TestClosingAnObserverClosesItsChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	_, observer, err := observe(path)
	if err != nil {
		t.Fatal(err)
	}
	observer.Close()

	if _, isOpen := <-observer.GetChanges(); isOpen {
		t.Error("changes remained open")
	}
}

func TestAFileThatIsNotOrdinaryIsNamedForWhatItIs(t *testing.T) {
	for mode, want := range map[fs.FileMode]string{
		fs.ModeDir:                        tr.DirectoryKind,
		fs.ModeNamedPipe:                  tr.NamedPipeKind,
		fs.ModeSocket:                     tr.SocketKind,
		fs.ModeDevice | fs.ModeCharDevice: tr.DeviceKind,
		fs.ModeSymlink:                    tr.OtherFileKind,
	} {
		if got := describeFileKind(mode); got != want {
			t.Errorf("%s was named %q, want %q", mode, got, want)
		}
	}
}

func readFixture(t *testing.T) (string, Observable) {
	t.Helper()

	directory := t.TempDir()
	snippetsDirectory := filepath.Join(directory, "snippets")
	if err := os.Mkdir(snippetsDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, prompt := range map[string]string{"review.md": "Review it.", "inline.md": "Shadowed."} {
		if err := os.WriteFile(filepath.Join(snippetsDirectory, name), []byte(prompt), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(directory, "models.txt"), []byte("anthropic/one@high\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := "[agent]\nround_robin = \"models.txt\"\n[snippet]\ninline = { prompt = \"Inline.\" }\n"
	if err := writeConfigFile(filepath.Join(directory, "config.toml"), body); err != nil {
		t.Fatal(err)
	}

	observable, err := Read(Source{Path: filepath.Join(directory, "config.toml")})
	if err != nil {
		t.Fatal(err)
	}

	return directory, observable
}

func TestAReadConfigStillOnDiskIsNotReadAgain(t *testing.T) {
	_, observable := readFixture(t)

	if !observable.current.isStillOnDisk(observable.Config) {
		t.Fatal("expected an untouched config to be taken as still on disk")
	}

	settings, observer, err := observable.Observe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(observer.Close)
	if settings.Snippets["review"].Prompt != "Review it." || settings.Snippets["inline"].Prompt != "Inline." {
		t.Errorf("got snippets %v", settings.Snippets)
	}
}

func TestAnythingChangedSinceAConfigWasReadIsReadAgainWhenObserved(t *testing.T) {
	for name, change := range map[string]func(directory string) error{
		"config": func(directory string) error {
			return writeConfigFile(filepath.Join(directory, "config.toml"), "[agent]\nround_robin = \"models.txt\"\n")
		},
		"rotation file": func(directory string) error {
			return os.WriteFile(filepath.Join(directory, "models.txt"), []byte("codex/two@medium\n"), 0o600)
		},
		"snippet file": func(directory string) error {
			return os.WriteFile(filepath.Join(directory, "snippets", "review.md"), []byte("Changed."), 0o600)
		},
		"new snippet file": func(directory string) error {
			return os.WriteFile(filepath.Join(directory, "snippets", "fresh.md"), []byte("Fresh."), 0o600)
		},
		"removed snippet file": func(directory string) error {
			return os.Remove(filepath.Join(directory, "snippets", "review.md"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			directory, observable := readFixture(t)
			if err := change(directory); err != nil {
				t.Fatal(err)
			}

			if observable.current.isStillOnDisk(observable.Config) {
				t.Fatal("expected the change to be noticed")
			}

			settings, observer, err := observable.Observe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(observer.Close)
			want, _, err := readRevision(observable.sources)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(settings.Agent.RoundRobin, want.Agent.RoundRobin) ||
				len(settings.Snippets) != len(want.Snippets) ||
				settings.Snippets["review"].Prompt != want.Snippets["review"].Prompt {
				t.Errorf("observed %v and %v, want what is on disk: %v and %v",
					settings.Agent.RoundRobin, settings.Snippets, want.Agent.RoundRobin, want.Snippets)
			}
		})
	}
}

func TestAShadowedSnippetFileArrivingLeavesAReadConfigStanding(t *testing.T) {
	directory, observable := readFixture(t)
	if err := os.Remove(filepath.Join(directory, "snippets", "inline.md")); err != nil {
		t.Fatal(err)
	}
	observable, err := Read(observable.sources...)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "snippets", "inline.md"), []byte("Shadowed."), 0o600); err != nil {
		t.Fatal(err)
	}

	if !observable.current.isStillOnDisk(observable.Config) {
		t.Error("expected a file shadowed by a defined snippet to change nothing")
	}
}

func TestARotationFileNamesOnlyTheAgentSettingWhenItChanges(t *testing.T) {
	directory := t.TempDir()
	modelsPath := filepath.Join(directory, "models.txt")
	if err := os.WriteFile(modelsPath, []byte("anthropic/one@high\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(configPath, "[agent]\nround_robin = \"models.txt\"\n[subagent]\nround_robin = \"models.txt\"\n"); err != nil {
		t.Fatal(err)
	}

	_, observer := observeConfig(t, configPath)
	if err := os.WriteFile(modelsPath, []byte("codex/two@medium\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	applied := observer.Reload(nil, testSegments())
	if applied.Status != ReloadApplied {
		t.Fatalf("reload status=%v failure=%v", applied.Status, applied.Failure)
	}
	if len(applied.Changes) != 1 || applied.Changes[0].Path != "models.txt" {
		t.Fatalf("got %v, want the model file alone", applied.Changes)
	}
	if want := []string{"agent.round_robin"}; !slices.Equal(applied.Changes[0].Settings, want) {
		t.Errorf("got %v, want the agent setting alone: %v", applied.Changes[0].Settings, want)
	}
}

func TestReloadRecoveryDistinguishesRestorationFromAnUnchangedFailure(t *testing.T) {
	for name, invalid := range map[string]string{
		"parse failure":         "<<<<<<< HEAD\n",
		"live settings failure": "[bar.top]\nleft = [{ segment = \"does-not-exist\" }]\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			const original = "[ui]\nreasoning = \"plain\"\n"
			if err := writeConfigFile(path, original); err != nil {
				t.Fatal(err)
			}
			_, observer := observeConfig(t, path)
			for range 2 {
				if err := writeConfigFile(path, invalid); err != nil {
					t.Fatal(err)
				}
				if result := observer.Reload(nil, testSegments()); result.Status != ReloadFailed || result.Failure == nil {
					t.Fatalf("invalid config status=%v failure=%v", result.Status, result.Failure)
				}
				if result := observer.Reload(nil, testSegments()); result.Status != ReloadUnchanged {
					t.Fatalf("unchanged invalid config status=%v", result.Status)
				}
				if err := writeConfigFile(path, original); err != nil {
					t.Fatal(err)
				}
				if result := observer.Reload(nil, testSegments()); result.Status != ReloadRecovered || result.Failure != nil || len(result.Changes) != 0 {
					t.Fatalf("restored config status=%v failure=%v changes=%v", result.Status, result.Failure, result.Changes)
				}
				if result := observer.Reload(nil, testSegments()); result.Status != ReloadUnchanged {
					t.Fatalf("unchanged valid config status=%v", result.Status)
				}
			}
		})
	}
}

func observe(path string) (Config, *Observer, error) {
	return observeSources(Source{Path: path})
}

func observeSources(sources ...Source) (Config, *Observer, error) {
	observable, err := Read(sources...)
	if err != nil {
		return Config{}, nil, err
	}

	return observable.Observe()
}
