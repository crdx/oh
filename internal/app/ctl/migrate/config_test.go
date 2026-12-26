package migrate_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/ctl/migrate"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/pkg/ui/style"
)

func currentVersionLine() string {
	return fmt.Sprintf("version = %d", config.Format)
}

func backupPath(path string) string {
	return fmt.Sprintf("%s.pre-v%d", path, config.Format)
}

func configFile(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestTheFirstConfigMigrationBuildsARoundRobinSelection(t *testing.T) {
	original := `# provider = "anthropic"
# model = "claude-opus-5"
# effort = "medium"

provider = "codex"
model = "gpt-5.6-sol"
effort = "medium"

[skills]
include = ["skills"]
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.InitialFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	for _, preserved := range []string{
		`# provider = "anthropic"`,
		`# model = "claude-opus-5"`,
		`# effort = "medium"`,
		`include = ["skills"]`,
	} {
		if !strings.Contains(written, preserved) {
			t.Errorf("migration dropped %q from:\n%s", preserved, written)
		}
	}

	var decoded struct {
		Version int `toml:"version"`
		Agent   struct {
			Model string `toml:"model"`
		} `toml:"agent"`
	}
	metadata, err := toml.Decode(written, &decoded)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Version != config.Format {
		t.Errorf("got version %d, want %d", decoded.Version, config.Format)
	}
	if decoded.Agent.Model != "codex/gpt-5.6-sol@medium" {
		t.Errorf("got agent model %q", decoded.Agent.Model)
	}
	for _, key := range []string{"provider", "effort"} {
		if metadata.IsDefined(key) {
			t.Errorf("legacy key %s survived", key)
		}
	}

	backup, err := os.ReadFile(backupPath(path))
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != original {
		t.Errorf("backup changed:\n%s", backup)
	}
}

func TestAnUnnumberedRoundRobinConfigMigratesThroughEveryFormat(t *testing.T) {
	path := configFile(t, "[model]\nround_robin = [\"anthropic/claude-opus-5@high\"]\n")

	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	if strings.Count(written, "[agent]") != 1 || !strings.Contains(written, currentVersionLine()) {
		t.Errorf("unexpected migrated config:\n%s", written)
	}
}

func TestTheFirstNumberedConfigMigratesThroughEveryFormat(t *testing.T) {
	path := configFile(t, "version = 1\nmodel = \"gpt\"\neffort = \"high\"\n")

	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(body), "version =") != 1 || !strings.Contains(string(body), currentVersionLine()) {
		t.Errorf("unexpected migrated config:\n%s", body)
	}
}

func TestConfigMigrationUsesTheLegacyDefaultSelectionParts(t *testing.T) {
	path := configFile(t, "model = \"gpt-5.6-sol\"\n")

	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `model = "codex/gpt-5.6-sol@high"`) {
		t.Errorf("legacy defaults were not carried forward:\n%s", body)
	}
}

func TestTheSecondConfigMigrationRenamesSegments(t *testing.T) {
	original := `version = 2 # the round-robin format
label = "current-session"

[bar.top]
left = [
    { segment = "current-session" },
    { segment='current-time', format = "15:04" },
]
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.RoundRobinFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	for _, expected := range []string{
		currentVersionLine() + " # the round-robin format",
		`label = "current-session"`,
		`segment = "session-name"`,
		`segment='local-time'`,
	} {
		if !strings.Contains(written, expected) {
			t.Errorf("migration omitted %q from:\n%s", expected, written)
		}
	}
	for _, legacy := range []string{`segment = "current-session"`, `segment='current-time'`} {
		if strings.Contains(written, legacy) {
			t.Errorf("migration kept %q in:\n%s", legacy, written)
		}
	}

	backup, err := os.ReadFile(backupPath(path))
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != original {
		t.Errorf("backup changed:\n%s", backup)
	}
}

func TestTheThirdConfigMigrationMovesTheEditorIntoItsTable(t *testing.T) {
	original := `version = 3
editor = ["subl", "--wait"] # the editor

[model]
round_robin = ["codex/gpt@high"]
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.SegmentNamesFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	for _, expected := range []string{
		currentVersionLine(),
		"[editor]",
		`command = ["subl", "--wait"] # the editor`,
		`model = "codex/gpt@high"`,
	} {
		if !strings.Contains(written, expected) {
			t.Errorf("migration omitted %q from:\n%s", expected, written)
		}
	}
	if strings.Contains(written, "editor =") {
		t.Errorf("migration kept the top-level editor key in:\n%s", written)
	}

	backup, err := os.ReadFile(backupPath(path))
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != original {
		t.Errorf("backup changed:\n%s", backup)
	}
}

func TestTheThirdConfigMigrationKeepsAStringEditor(t *testing.T) {
	path := configFile(t, "version = 3\neditor = \"subl\"\n")

	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	if !strings.Contains(written, "[editor]\ncommand = \"subl\"") {
		t.Errorf("the string editor was not carried into the table:\n%s", written)
	}
}

func TestTheFourthConfigMigrationKeepsStringSnippets(t *testing.T) {
	original := `version = 4
[snippets]
review = "Review {{ .Arg }}"
`
	path := configFile(t, original)

	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	if !strings.Contains(written, currentVersionLine()) ||
		!strings.Contains(written, `review = "Review {{ .Arg }}"`) {
		t.Errorf("got config:\n%s", written)
	}
}

func TestTheFourthConfigMigrationPreservesRichSnippets(t *testing.T) {
	original := `version = 4
[snippets]
ask = { prompt = "Ask {{ .Arg }}", description = "Ask a question", arguments = "required" }
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.EditorCommandFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}
	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	if !strings.Contains(written, currentVersionLine()) || !strings.Contains(written, `ask = { prompt =`) {
		t.Errorf("unexpected migrated config:\n%s", written)
	}
}

func TestTheFifthConfigFormatRemovesTpsSegments(t *testing.T) {
	original := `version = 5
[bar.top]
left = [
    { segment = "activity-spinner" },
    { segment = "last-tps" }, # obsolete
]
center = [{ segment = 'last-tps' }, { segment = "context-usage" }]
right = [{ segment = "working-directory" }, { segment = "last-tps" }]
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.SnippetDefinitionFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	for _, expected := range []string{currentVersionLine(), "activity-spinner", "context-usage", "workspace-dir"} {
		if !strings.Contains(written, expected) {
			t.Errorf("migration omitted %q from:\n%s", expected, written)
		}
	}
	if strings.Contains(written, "last-tps") || strings.Contains(written, "obsolete") {
		t.Errorf("migration kept the TPS segment:\n%s", written)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("migrated config cannot be loaded: %v", err)
	}
}

func TestTheSixthConfigFormatRenamesTheBarSegments(t *testing.T) {
	original := `version = 6
[bar.bottom]
left = [
    { segment = "turn-elapsed" },
    { segment='working-directory' },
]
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.RetiredTpsFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	for _, expected := range []string{currentVersionLine(), `segment = "turn-timer"`, `segment='workspace-dir'`} {
		if !strings.Contains(written, expected) {
			t.Errorf("migration omitted %q from:\n%s", expected, written)
		}
	}
	for _, legacy := range []string{"turn-elapsed", "working-directory"} {
		if strings.Contains(written, legacy) {
			t.Errorf("migration kept %q in:\n%s", legacy, written)
		}
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("migrated config cannot be loaded: %v", err)
	}
}

func TestTheSeventhConfigFormatMakesRoomForTheOllamaHost(t *testing.T) {
	original := `version = 7
[model]
round_robin = ["codex/gpt@high"]
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.TurnTimerFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	if !strings.Contains(written, currentVersionLine()) || !strings.Contains(written, `model = "codex/gpt@high"`) {
		t.Errorf("unexpected migrated config:\n%s", written)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("migrated config cannot be loaded: %v", err)
	}
}

func TestTheEighthConfigMigrationMovesTheNudgeIntoTheInputTable(t *testing.T) {
	original := `version = 8
get_on_with_it_message = "carry on" # what an empty line sends

[model]
round_robin = ["codex/gpt@high"]
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.OllamaHostFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	for _, expected := range []string{
		currentVersionLine(),
		"[input]",
		`nudge = "carry on" # what an empty line sends`,
		`model = "codex/gpt@high"`,
	} {
		if !strings.Contains(written, expected) {
			t.Errorf("migration omitted %q from:\n%s", expected, written)
		}
	}
	if strings.Contains(written, "get_on_with_it_message") {
		t.Errorf("migration kept the old key in:\n%s", written)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("migrated config cannot be loaded: %v", err)
	}

	backup, err := os.ReadFile(backupPath(path))
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != original {
		t.Errorf("backup changed:\n%s", backup)
	}
}

func TestTheEighthConfigMigrationLeavesAConfigWithoutTheMessageAlone(t *testing.T) {
	path := configFile(t, "version = 8\n[model]\nround_robin = [\"codex/gpt@high\"]\n")

	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	if strings.Contains(written, "[input]") {
		t.Errorf("migration invented an input table in:\n%s", written)
	}
	if !strings.Contains(written, currentVersionLine()) {
		t.Errorf("migration left the version behind in:\n%s", written)
	}
}

func TestCurrentConfigIsLeftAlone(t *testing.T) {
	original := currentVersionLine() + "\n[agent]\nmodel = \"codex/gpt@high\"\n"
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.Format {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != original {
		t.Errorf("current config changed:\n%s", body)
	}
	if _, err := os.Stat(backupPath(path)); !os.IsNotExist(err) {
		t.Errorf("current config kept an unexpected copy: %v", err)
	}
}

func TestConfigMigrationDryRunWritesNothing(t *testing.T) {
	original := "provider = \"codex\"\nmodel = \"gpt\"\neffort = \"high\"\n"
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.InitialFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != original {
		t.Errorf("dry run changed the config:\n%s", body)
	}
	if _, err := os.Stat(backupPath(path)); !os.IsNotExist(err) {
		t.Errorf("dry run kept a copy: %v", err)
	}
}

func TestConfigFromANewerBuildIsRefused(t *testing.T) {
	path := configFile(t, "version = 99\n")

	_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err == nil || !strings.Contains(err.Error(), "upgrade oh") {
		t.Fatalf("expected a newer-format error, got %v", err)
	}
}

func TestConfigMigrationDoesNotOverwriteItsCopy(t *testing.T) {
	path := configFile(t, "model = \"gpt\"\n")
	if err := os.WriteFile(backupPath(path), []byte("held"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err == nil || !strings.Contains(err.Error(), "move it aside") {
		t.Fatalf("expected the existing copy to stop migration, got %v", err)
	}
}

func TestAMissingConfigNeedsNoMigration(t *testing.T) {
	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{
		Path: filepath.Join(t.TempDir(), "missing.toml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if isPresent || from != config.Format {
		t.Errorf("got present %t from format %d", isPresent, from)
	}
}

func TestTheNinthConfigMigrationRenamesTheStreamKey(t *testing.T) {
	original := `version = 9

[ui]
stream = "paced" # how an answer is laid out

[bar.top]
left = [{ segment = "jobs" }]
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.ContinueMessageFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	for _, expected := range []string{
		currentVersionLine(),
		`streaming = "paced" # how an answer is laid out`,
		`left = [{ segment = "tasks" }]`,
	} {
		if !strings.Contains(written, expected) {
			t.Errorf("migration omitted %q from:\n%s", expected, written)
		}
	}
	if strings.Contains(written, "stream =") {
		t.Errorf("migration kept the old key in:\n%s", written)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("migrated config cannot be loaded: %v", err)
	}
	if loaded.Ui.StreamingMode != output.StreamingModePaced {
		t.Errorf("got streaming mode %d after migrating, want paced", loaded.Ui.StreamingMode)
	}

	backup, err := os.ReadFile(backupPath(path))
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != original {
		t.Errorf("backup changed:\n%s", backup)
	}
}

func TestTheTenthConfigMigrationRenamesTheContinueMessageToNudge(t *testing.T) {
	original := `version = 10

[input]
continue = "carry on" # what a double enter sends

[model]
round_robin = ["codex/gpt@high"]
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.StreamingNameFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	for _, expected := range []string{
		currentVersionLine(),
		`nudge = "carry on" # what a double enter sends`,
		`model = "codex/gpt@high"`,
	} {
		if !strings.Contains(written, expected) {
			t.Errorf("migration omitted %q from:\n%s", expected, written)
		}
	}
	if strings.Contains(written, "continue =") {
		t.Errorf("migration kept the old key in:\n%s", written)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("migrated config cannot be loaded: %v", err)
	}
	if loaded.Input.Nudge != "carry on" {
		t.Errorf("got nudge %q after migrating", loaded.Input.Nudge)
	}

	backup, err := os.ReadFile(backupPath(path))
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != original {
		t.Errorf("backup changed:\n%s", backup)
	}
}

func TestTheNinthConfigMigrationLeavesAStreamKeyInAnotherTableAlone(t *testing.T) {
	path := configFile(t, `version = 9

[snippets.stream]
prompt = "say it"

[ui]
stream = "asap"
`)

	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	if written := string(body); !strings.Contains(written, "[snippet.stream]") {
		t.Errorf("migration disturbed another table in:\n%s", written)
	}
}

func TestTheEleventhConfigMigrationNestsToolThemesAndRenamesExposeToForward(t *testing.T) {
	original := `version = 11

[bar.top]
left = [
    { segment = "jobs" },
    { segment = "exposed-ports" },
]

[bar.bottom]
left = [{ segment = "path-grants", type = "base" }]

[ui.theme.tool]
skill = { name = "consult-chart", paint = "#e6a8ff bold", focus = "#e6a8ff" }
job = { name = "tasks" }
job_start = { name = "launch", paint = "status_info" } # starting
job_wait_any.name = "hold"
bash_host_network = { paint = "status_danger" }
expose = { name = "share" }
expose_add = { name = "open-gangway", paint = "status_warning" } # opening
expose_remove.name = "close-gangway"
deploy = { name = "ship" }

[ui.theme.tool.expose_list]
name = "peek"

[ui.theme.tool.read]
name = "look"

[model]
round_robin = ["codex/gpt@high"]
`
	path := configFile(t, original)

	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.NudgeFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	for _, expected := range []string{
		currentVersionLine(),
		`{ segment = "forwards" }`,
		`{ segment = "grants", type = "base" }`,
		`skill.default = { name = "consult-chart", paint = "#e6a8ff bold", focus = "#e6a8ff" }`,
		`job.default = { name = "tasks" }`,
		`job.start = { name = "launch", paint = "info" } # starting`,
		`job.wait_any.name = "hold"`,
		`bash.proxy = { paint = "danger" }`,
		`forward.default = { name = "share" }`,
		`forward.add = { name = "open-gangway", paint = "warning" } # opening`,
		`forward.remove.name = "close-gangway"`,
		`deploy.default = { name = "ship" }`,
		`[ui.theme.tool.forward.list]`,
		`[ui.theme.tool.read.default]`,
		`model = "codex/gpt@high"`,
	} {
		if !strings.Contains(written, expected) {
			t.Errorf("migration omitted %q from:\n%s", expected, written)
		}
	}
	for _, legacy := range []string{`exposed-ports`, `path-grants`, `expose`, `job_start`, `job_wait_any`, `host_network`, "\nskill =", "\njob ="} {
		if strings.Contains(written, legacy) {
			t.Errorf("migration kept %q in:\n%s", legacy, written)
		}
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("migrated config cannot be loaded: %v", err)
	}
	resolved := loaded.Ui.Theme.Tool.Resolve()
	for kind, want := range map[string]struct{ name, paint string }{
		"skill":          {name: "consult-chart", paint: "#e6a8ff bold"},
		"job":            {name: "tasks", paint: ""},
		"job_start":      {name: "launch", paint: "info"},
		"job_wait_any":   {name: "hold", paint: ""},
		"bash_proxy":     {name: "$", paint: "danger"},
		"forward":        {name: "share", paint: ""},
		"forward_add":    {name: "open-gangway", paint: "warning"},
		"forward_remove": {name: "close-gangway", paint: ""},
		"forward_list":   {name: "peek", paint: ""},
		"read":           {name: "look", paint: ""},
		"deploy":         {name: "ship", paint: ""},
	} {
		if got := resolved[kind]; string(got.Name) != want.name || string(got.Paint) != want.paint {
			t.Errorf("%s resolves to %+v after migrating, want %+v", kind, got, want)
		}
	}

	backup, err := os.ReadFile(backupPath(path))
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != original {
		t.Errorf("backup changed:\n%s", backup)
	}
}

func TestTheEleventhConfigMigrationLeavesEverythingElseAlone(t *testing.T) {
	original := `version = 11

[bar.top]
left = [{ segment = 'exposed-ports' }, { segment = "jobs" }, { segment = 'path-grants' }]

[tools.expose]
command = "expose-thing"

[other]
expose_add = { name = "kept" }
job_start = { name = "kept" }
`
	path := configFile(t, original)

	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	written := string(body)
	for _, expected := range []string{
		currentVersionLine(),
		`{ segment = 'forwards' }`,
		`{ segment = 'grants' }`,
		"[tool.expose]\ncommand = \"expose-thing\"",
		"[other]\nexpose_add = { name = \"kept\" }\njob_start = { name = \"kept\" }",
	} {
		if !strings.Contains(written, expected) {
			t.Errorf("migration omitted %q from:\n%s", expected, written)
		}
	}
}

func TestTheEleventhConfigMigrationOnlyRaisesTheVersionWhereNothingNeedsRenaming(t *testing.T) {
	original := "version = 11 # current\n\n[ui]\ncurrency = \"gbp\"\n"
	path := configFile(t, original)

	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	if want := currentVersionLine() + " # current\n\n[ui]\ncurrency = \"gbp\"\n"; string(body) != want {
		t.Errorf("got:\n%s\nwant:\n%s", body, want)
	}
}

func TestAMigratedConfigDrawsTheForwardsAndGrantsSegments(t *testing.T) {
	original := "version = 11\n\n[bar.top]\nleft = [{ segment = \"exposed-ports\" }, { segment = \"path-grants\" }]\n"
	path := configFile(t, original)

	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if left := fmt.Sprint(loaded.Bar.Top.Left); !strings.Contains(left, "forwards") || !strings.Contains(left, "grants") {
		t.Errorf("got the top left of the bar %+v", loaded.Bar.Top.Left)
	}
}

func migrateConfig(t *testing.T, original string) string {
	t.Helper()

	path := configFile(t, original)
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}

	return string(body)
}

func TestTheTwelfthConfigMigrationRenamesATableOfColoursToTheDarkPalette(t *testing.T) {
	written := migrateConfig(t, `version = 12

# my colours
[ui.theme] # warm
dim = "#7d756c"
accent = "#d8a566 bold"

[ui.theme.tool.job]
default = { paint = "accent" }
`)

	want := currentVersionLine() + `

# my colours
[ui.theme.dark] # warm
dim = "#7d756c"
code_comment = "#7d756c"
accent = "#d8a566 bold"
inline_code = "#d8a566 bold"
code_number = "#d8a566 bold"

[ui.theme.tool.job]
default = { paint = "accent" }
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheTwelfthConfigMigrationMovesColoursOutOfATableTheToolsShare(t *testing.T) {
	written := migrateConfig(t, `version = 12

[ui.theme]
  accent = "#010203"
tool.job.default = { paint = "accent" }
user = "#040506"
`)

	want := currentVersionLine() + `

[ui.theme]
  dark.accent = "#010203"
  dark.inline_code = "#010203"
  dark.code_number = "#010203"
tool.job.default = { paint = "accent" }
dark.user_bg = "#040506"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheTwelfthConfigMigrationMovesDottedColours(t *testing.T) {
	written := migrateConfig(t, `version = 12
ui.theme.user = "#010203"

[ui]
theme.dim = "#040506"
currency = "gbp"
`)

	want := currentVersionLine() + `
ui.theme.dark.user_bg = "#010203"

[ui]
theme.dark.dim = "#040506"
theme.dark.code_comment = "#040506"
currency = "gbp"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheTwelfthConfigMigrationLeavesCommentsAndOtherTablesAlone(t *testing.T) {
	original := `version = 12

[ui]
currency = "gbp"

# [ui.theme]
# dim = "#7d756c"

[other]
accent = "kept"
`
	written := migrateConfig(t, original)

	if want := strings.Replace(original, "version = 12", currentVersionLine(), 1); written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheTwelfthConfigMigrationRefusesColoursItCannotMove(t *testing.T) {
	original := "version = 12\n\n[ui]\ntheme = { accent = \"#010203\" }\n"
	path := configFile(t, original)

	_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err == nil || !strings.Contains(err.Error(), "[ui.theme.dark] by hand") {
		t.Fatalf("got %v, want a refusal naming what to do", err)
	}
	if body, _ := os.ReadFile(path); string(body) != original { //nolint:gosec // the test's own path
		t.Errorf("a refused migration rewrote the config:\n%s", body)
	}
}

func TestAMigratedThemeIsDrawnInTheDarkPaletteAlone(t *testing.T) {
	path := configFile(t, "version = 12\n\n[ui.theme]\naccent = \"#010203\"\n")
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Ui.Theme.Dark.Accent; got != "#010203" {
		t.Errorf("got dark accent %q", got)
	}
	if got, want := loaded.Ui.Theme.Light.Accent, style.GetDefaultTheme().Light.Accent; got != want {
		t.Errorf("got light accent %q, want the default %q", got, want)
	}
	if unknown := loaded.ListUnknownSettings(); len(unknown) > 0 {
		t.Errorf("the migrated config has unknown settings: %v", unknown)
	}
}

func TestTheThirteenthConfigMigrationTurnsASingleSelectionIntoTheAgentModel(t *testing.T) {
	written := migrateConfig(t, `version = 13

# what to talk to
[model] # models
round_robin = [ "anthropic/claude-opus-5@high" ] # the usual

[ui]
currency = "gbp"
`)

	want := currentVersionLine() + `

# what to talk to
[agent] # models
model = "anthropic/claude-opus-5@high" # the usual

[ui]
currency = "gbp"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheThirteenthConfigMigrationMovesARotationOutOfTheDefaults(t *testing.T) {
	written := migrateConfig(t, `version = 13

[model]
effort = "medium"
round_robin = [
    "anthropic/claude-opus-5@high", # mostly
    "codex/gpt-5.6-sol",
]
fast = true

[ui]
currency = "gbp"
`)

	want := currentVersionLine() + `

[default]
effort = "medium"
fast = true

[agent]
round_robin = [
    "anthropic/claude-opus-5@high", # mostly
    "codex/gpt-5.6-sol",
]

[ui]
currency = "gbp"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheThirteenthConfigMigrationMovesARotationFile(t *testing.T) {
	written := migrateConfig(t, "version = 13\n\n[model]\nround_robin = \"config.models\"\neffort = \"low\"\n")

	want := currentVersionLine() + "\n\n[default]\neffort = \"low\"\n\n[agent]\nround_robin = \"config.models\"\n"
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheThirteenthConfigMigrationMovesADottedRotation(t *testing.T) {
	written := migrateConfig(t, "version = 13\nmodel.round_robin = [\"a/b\", \"c/d\"]\nmodel . round_robin2 = 1\n")

	want := currentVersionLine() + "\nagent.round_robin = [\"a/b\", \"c/d\"]\nmodel . round_robin2 = 1\n"
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheThirteenthConfigMigrationLeavesAConfigWithoutARotationAlone(t *testing.T) {
	original := "version = 13\n\n[ui]\ncurrency = \"gbp\"\n# model.round_robin = [\"a/b\"]\n"
	written := migrateConfig(t, original)

	if want := strings.Replace(original, "version = 13", currentVersionLine(), 1); written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheThirteenthConfigMigrationRefusesARotationItCannotMove(t *testing.T) {
	original := "version = 13\nmodel = { round_robin = [\"a/b\"] }\n"
	path := configFile(t, original)

	_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err == nil || !strings.Contains(err.Error(), "into [agent] by hand") {
		t.Fatalf("got %v, want a refusal naming what to do", err)
	}
	if body, _ := os.ReadFile(path); string(body) != original { //nolint:gosec // the test's own path
		t.Errorf("a refused migration rewrote the config:\n%s", body)
	}
}

func TestAMigratedRotationLoadsAsTheAgentsModels(t *testing.T) {
	path := configFile(t, "version = 13\n\n[model]\nround_robin = [\"a/b@high\", \"c/d\"]\neffort = \"low\"\n")
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Agent.GetRotation(); len(got) != 2 || got[0] != "a/b@high" || got[1] != "c/d" {
		t.Errorf("got rotation %q", got)
	}
	if got := loaded.Defaults.Effort; got != "low" {
		t.Errorf("got effort %q", got)
	}
	if unknown := loaded.ListUnknownSettings(); len(unknown) > 0 {
		t.Errorf("the migrated config has unknown settings: %v", unknown)
	}
}

func TestTheThirteenthConfigMigrationGathersTheDefaultsIntoOneTable(t *testing.T) {
	written := migrateConfig(t, `version = 13

# who may do what
[caps]
default = "rxw"

[model]
effort = "medium" # most of the time
fast = true

[ui]
currency = "gbp"

[tool]
output = "48K"

[editor]
command = []

[ports]
hostname = ""
`)

	want := currentVersionLine() + `

# who may do what
[default]
caps = "rxw"
effort = "medium" # most of the time
fast = true
tool_output = "48K"

[ui]
currency = "gbp"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheThirteenthConfigMigrationGathersDottedDefaultsWhereTheFirstStood(t *testing.T) {
	written := migrateConfig(t, `version = 13
ui.currency = "gbp"
caps.default = "rx"
model.effort = "low"
editor.command = ""
tool.output = """
16K"""

[snippets]
review = """
[model]
effort = "not a setting"
"""

[model]
fast = true
`)

	want := currentVersionLine() + `
ui.currency = "gbp"
default.caps = "rx"
default.effort = "low"
default.fast = true
default.tool_output = """
16K"""

[snippet]
review = """
[model]
effort = "not a setting"
"""
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheThirteenthConfigMigrationLeavesSettingsThatSaySomethingAlone(t *testing.T) {
	original := "version = 13\n\n[ui]\ncurrency = \"gbp\"\n\n[ports]\nhostname = \"{session}.agent\"\n\n[editor]\ncommand = [\"subl\", \"--wait\"]\n"
	written := migrateConfig(t, original)

	want := strings.Replace(original, "version = 13", currentVersionLine(), 1)
	want = strings.Replace(want, "[ports]\nhostname", "[agent]\nforward_hostname", 1)
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheThirteenthConfigMigrationRefusesDefaultsItCannotMove(t *testing.T) {
	original := "version = 13\ncaps = { default = \"rx\" }\n"
	path := configFile(t, original)

	_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err == nil || !strings.Contains(err.Error(), "into [defaults]") {
		t.Fatalf("got %v, want a refusal naming what to do", err)
	}
	if body, _ := os.ReadFile(path); string(body) != original { //nolint:gosec // the test's own path
		t.Errorf("a refused migration rewrote the config:\n%s", body)
	}
}

func TestAMigratedConfigLoadsItsDefaultsWithNothingUnknown(t *testing.T) {
	path := configFile(t, "version = 13\n\n[caps]\ndefault = \"rxw\"\n\n[model]\neffort = \"low\"\nfast = true\n\n[tool]\noutput = \"48K\"\n\n[ui]\ncurrency = \"\"\n")
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Defaults; got.Caps != "rxw" || got.Effort != "low" || !got.IsFast || got.ToolOutput.Bytes != 48*1024 {
		t.Errorf("got defaults %+v", got)
	}
	if unknown := loaded.ListUnknownSettings(); len(unknown) > 0 {
		t.Errorf("the migrated config has unknown settings: %v", unknown)
	}
}

func TestTheFifteenthConfigFormatRenamesCustomToolsWithoutTouchingComments(t *testing.T) {
	original := `version = 14
# [tools.comment]
[tools.offload]
description = "the tools table remains in this description"
command = ["true"]
enabled = true

[tools.commit]
description = "commit"
command = ["true"]
`
	path := configFile(t, original)
	from, isPresent, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if !isPresent || from != config.DefaultsFormat {
		t.Errorf("got present %t from format %d", isPresent, from)
	}

	migrated, err := os.ReadFile(path) //nolint:gosec // the test's own file
	if err != nil {
		t.Fatal(err)
	}
	written := string(migrated)
	for _, preserved := range []string{
		currentVersionLine(),
		"# [tools.comment]",
		"[tool.offload]",
		"[tool.commit]",
		`description = "the tools table remains in this description"`,
	} {
		if !strings.Contains(written, preserved) {
			t.Errorf("migration did not preserve %q in:\n%s", preserved, written)
		}
	}
	if _, err := config.Load(path); err != nil {
		t.Errorf("migrated config could not load: %v", err)
	}
}

func TestTheToolTableMigrationRenamesParameterArrays(t *testing.T) {
	original := `version = 14
[tools.weather]
description = "weather"
command = ["./forecast"]

[[tools.weather.parameters]]
name = "city"
kind = "string"
description = "the city"
`
	path := configFile(t, original)
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}
	migrated, err := os.ReadFile(path) //nolint:gosec // the test's own file
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(migrated), "[[tool.weather.parameters]]") {
		t.Errorf("the parameter array was not renamed:\n%s", migrated)
	}
	if _, err := config.Load(path); err != nil {
		t.Errorf("migrated config could not load: %v", err)
	}
}

func TestTheSingularTableMigrationRenamesTheJobsSegment(t *testing.T) {
	for name, original := range map[string]string{
		"from fifteen":  "version = 15\n[bar.top]\nleft = [{ segment = \"jobs\" }, { segment = 'jobs' }]\n",
		"from fourteen": "version = 14\n[tools.weather]\ndescription = \"weather\"\ncommand = [\"./forecast\"]\n\n[bar.top]\nleft = [{ segment = \"jobs\" }]\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := configFile(t, original)
			if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
				t.Fatal(err)
			}
			migrated, err := os.ReadFile(path) //nolint:gosec // the test's own file
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(migrated), "jobs") || !strings.Contains(string(migrated), `segment = "tasks"`) {
				t.Errorf("the jobs segment was not renamed:\n%s", migrated)
			}
			if _, err := config.Load(path); err != nil {
				t.Errorf("migrated config could not load: %v", err)
			}
		})
	}
}

func TestTheToolTableMigrationRefusesConflictingTables(t *testing.T) {
	path := configFile(t, "version = 14\n[tools.foo]\ndescription = \"foo\"\n[tool.bar]\ndescription = \"bar\"\n")
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err == nil || !strings.Contains(err.Error(), "both tool and tools") {
		t.Errorf("got migration failure %v", err)
	}
}

func TestMigratingACustomToolThatNowNamesABuiltinRefusesWithoutWriting(t *testing.T) {
	original := "version = 14\n[tools.lookup]\ndescription = \"my own lookup\"\ncommand = [\"true\"]\n"
	path := configFile(t, original)
	_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err == nil || !strings.Contains(err.Error(), `custom tool "lookup" now names a built-in`) {
		t.Errorf("got migration result %v", err)
	}
	body, err := os.ReadFile(path) //nolint:gosec // the test's own file
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != original {
		t.Errorf("migration changed the refusing config: %q", body)
	}
}

func TestToolTableMigrationPreservesQuotedInlineAndMultilineForms(t *testing.T) {
	for _, test := range []struct {
		name, original, retained string
	}{
		{
			name: "quoted root and key",
			original: `version = 14
["tools".weather]
description = "weather"
command = ["true"]
"enabled" = true
`,
			retained: `["tool".weather]`,
		},
		{
			name: "inline root table",
			original: `version = 14
tools = { weather = { description = "weather", command = ["true"], enabled = true } }
`,
			retained: `tool = { weather = { description = "weather", command = ["true"], granted = true } }`,
		},
		{
			name: "inline tool in root table",
			original: `version = 14
[tools]
weather = { description = "weather", command = ["true"], enabled = true }
`,
			retained: `weather = { description = "weather", command = ["true"], granted = true }`,
		},
		{
			name: "multiline body containing old headers and keys",
			original: `version = 14
[tools.weather]
description = """
weather
[tools.example]
enabled = true
"""
command = ["true"]
enabled = true
`,
			retained: "[tools.example]\nenabled = true\n\"\"\"",
		},
		{
			name: "dotted root key",
			original: `version = 14
tools.weather.description = "weather"
tools.weather.command = ["true"]
tools.weather.enabled = true
`,
			retained: "tool.weather.granted = true",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := configFile(t, test.original)
			if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path) //nolint:gosec // the test's own file
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), test.retained) {
				t.Errorf("migrated config did not preserve %q:\n%s", test.retained, data)
			}
			if _, err := config.Load(path); err != nil {
				t.Errorf("migrated config cannot load: %v", err)
			}
		})
	}
}

func TestTheSixteenthConfigFormatSingularisesTablesAndMovesSettings(t *testing.T) {
	path := configFile(t, `version = 15

[permissions]
# network = "allow"
lookup = "ask"

[defaults]
caps = "rxs"

[experimental]
enter_interrupts = true

[snippets]
gold = { prompt = "golden?", description = "check goldens" }
review = """
[sandbox]
read = []
"""

[debug]
wire = true

# the hostname forwards announce
[ports]
hostname = "{session}.agent" # per session

[provider.ollama]
host = "http://127.0.0.1:11434"

[skills]
include = ["~/agents"]

[sandbox]
read = [
    "~/reference",
]
home = ["~/.gitconfig"]
`)
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}

	want := currentVersionLine() + `

[tool.lookup]
# network = "allow"
permission = "ask"

[default]
caps = "rxs"

[experimental]
enter_interrupts = true

[snippet]
gold = { prompt = "golden?", description = "check goldens" }
review = """
[sandbox]
read = []
"""

[debug]
wire = true

# the hostname forwards announce
[agent]
forward_hostname = "{session}.agent" # per session

[provider.ollama]
host = "http://127.0.0.1:11434"

[skill]
include = ["~/agents"]

[grant]
read = [
    "~/reference",
]
home = ["~/.gitconfig"]
`
	if written := string(body); written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.GetHostname("tame-impala", "127.0.0.1"); got != "tame-impala.agent" {
		t.Errorf("got hostname %q", got)
	}
	if got := loaded.Defaults.Caps; got != "rxs" {
		t.Errorf("got caps %q", got)
	}
	if got := loaded.Snippets["gold"].Prompt; got != "golden?" {
		t.Errorf("got snippet %q", got)
	}
	if got := loaded.Skills.Include; len(got) != 1 {
		t.Errorf("got skills %q", got)
	}
	permissions, err := loaded.BuildPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if permissions.Lookup.IsAllowed() {
		t.Error("the lookup permission was lost")
	}
	if unknown := loaded.ListUnknownSettings(); len(unknown) > 0 {
		t.Errorf("the migrated config has unknown settings: %v", unknown)
	}
}

func TestTheSixteenthConfigFormatSpreadsPermissionsAcrossTheirTools(t *testing.T) {
	path := configFile(t, `version = 15

[permissions] # what a granted capability buys
network = { rule = "ask", timeout = "2m" }
# fetching asks first
fetch = "ask"
lookup = "allow"

[tool.weather]
description = "weather"
command = ["true"]
`)
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}

	want := currentVersionLine() + `

# what a granted capability buys

[tool.bash]
proxy = { rule = "ask", timeout = "2m" }

[tool.fetch]
# fetching asks first
permission = "ask"

[tool.lookup]
permission = "allow"

[tool.weather]
description = "weather"
command = ["true"]
`
	if written := string(body); written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	permissions, err := loaded.BuildPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if permissions.Network.Timeout != 2*time.Minute || permissions.Fetch.IsAllowed() || !permissions.Lookup.IsAllowed() {
		t.Errorf("got permissions %+v", permissions)
	}
	if unknown := loaded.ListUnknownSettings(); len(unknown) > 0 {
		t.Errorf("the migrated config has unknown settings: %v", unknown)
	}
}

func TestTheSixteenthConfigFormatSingularisesDottedAndQuotedTables(t *testing.T) {
	written := migrateConfig(t, `version = 15
defaults.caps = "rx"
"sandbox".read = ["/etc"]
'permissions' . lookup = "ask"
ports.hostname = "{session}.agent"

[ "snippets" . review ]
prompt = "review it"
`)

	want := currentVersionLine() + `
default.caps = "rx"
"grant".read = ["/etc"]
tool.lookup.permission = "ask"
agent.forward_hostname = "{session}.agent"

[ "snippet" . review ]
prompt = "review it"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheSixteenthConfigFormatKeepsTheFormOfEachLine(t *testing.T) {
	for _, test := range []struct {
		name, original, want string
	}{
		{
			name:     "final line without a newline",
			original: "version = 15\n\n[ports]\nhostname = \"{session}\"",
			want:     "\n\n[agent]\nforward_hostname = \"{session}\"",
		},
		{
			name:     "a comment beside the header",
			original: "version = 15\n[agent]\nmodel = \"ollama/llama\"\n[ports] # forwarding names\nhostname = \"{session}\"\n",
			want:     "\n[agent]\nmodel = \"ollama/llama\"\n# forwarding names\nforward_hostname = \"{session}\"\n",
		},
		{
			name:     "a header renamed in place",
			original: "version = 15\n[ports] # forwarding names\nhostname = \"{session}\"\n",
			want:     "\n[agent] # forwarding names\nforward_hostname = \"{session}\"\n",
		},
		{
			name:     "windows line endings",
			original: "version = 15\r\n[agent]\r\nmodel = \"ollama/llama\"\r\n[ports]\r\nhostname = \"{session}\"",
			want:     "\r\n[agent]\r\nmodel = \"ollama/llama\"\r\nforward_hostname = \"{session}\"\r\n",
		},
		{
			name:     "a stray key beside the hostname",
			original: "version = 15\n[agent]\nmodel = \"ollama/llama\"\n[ports]\nhostname = \"{session}\"\nshared_history = true\n",
			want:     "\n[agent]\nmodel = \"ollama/llama\"\nforward_hostname = \"{session}\"\n[ports]\nshared_history = true\n",
		},
		{
			name:     "a stray key alone",
			original: "version = 15\n[ports]\nshared_history = true\n",
			want:     "\n[ports]\nshared_history = true\n",
		},
		{
			name:     "a literal string ending in a backslash",
			original: "version = 15\n[snippets]\npath = '''C:\\'''\n[sandbox]\nread = []\n",
			want:     "\n[snippet]\npath = '''C:\\'''\n[grant]\nread = []\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if written, want := migrateConfig(t, test.original), currentVersionLine()+test.want; written != want {
				t.Errorf("got:\n%q\nwant:\n%q", written, want)
			}
		})
	}
}

func TestTheSixteenthConfigFormatRefusesWhatItCannotSingularise(t *testing.T) {
	for _, test := range []struct {
		name, original, refusal string
	}{
		{
			name:     "both names of a table",
			original: "version = 15\n[snippets]\na = \"a\"\n[snippet]\nb = \"b\"\n",
			refusal:  "both snippets and snippet are defined",
		},
		{
			name:     "both hostnames",
			original: "version = 15\n[ports]\nhostname = \"{session}\"\n[agent]\nforward_hostname = \"{session}.agent\"\n",
			refusal:  "both ports.hostname and agent.forward_hostname are defined",
		},
		{
			name:     "agent written as dotted keys",
			original: "version = 15\nagent.model = \"ollama/llama\"\n[ports]\nhostname = \"{session}\"\n",
			refusal:  "by hand, move ports.hostname to agent.forward_hostname",
		},
		{
			name:     "a dotted hostname beside an agent table",
			original: "version = 15\nports.hostname = \"{session}.agent\"\n\n[agent]\nmodel = \"ollama/llama\"\n",
			refusal:  "by hand, move ports.hostname to agent.forward_hostname",
		},
		{
			name:     "an inline tool table",
			original: "version = 15\ntool = { weather = { description = \"weather\", command = [\"true\"] } }\n[permissions]\nlookup = \"ask\"\n",
			refusal:  "by hand, move permissions.lookup to tool.lookup.permission",
		},
		{
			name:     "only what applies",
			original: "version = 15\nports = { hostname = \"{session}\" }\n[experimental]\nshared_history = true\n",
			refusal:  "the config could not be changed safely; by hand, move ports.hostname to agent.forward_hostname",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := configFile(t, test.original)
			_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
			if err == nil || !strings.Contains(err.Error(), test.refusal) {
				t.Fatalf("got %v, want a refusal containing %q", err, test.refusal)
			}
			if body, _ := os.ReadFile(path); string(body) != test.original { //nolint:gosec // the test's own path
				t.Errorf("a refused migration rewrote the config:\n%s", body)
			}
		})
	}
}

func TestTheSeventeenthConfigFormatRenamesAPalettesKeysAndCopiesItsSplitColours(t *testing.T) {
	written := migrateConfig(t, `version = 16

[ui.theme.dark] # mine
normal = "#010101"
status_info = "#020202" # blue
  user = "#030303"
accent = "#040404 bold"
dim = "#050505"
skill = "#060606"
`)

	want := currentVersionLine() + `

[ui.theme.dark] # mine
text = "#010101"
info = "#020202" # blue
link = "#020202"
code_function = "#020202"
  user_bg = "#030303"
accent = "#040404 bold"
inline_code = "#040404 bold"
code_number = "#040404 bold"
dim = "#050505"
code_comment = "#050505"
skill = "#060606"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheSeventeenthConfigFormatRenamesDottedPaletteKeys(t *testing.T) {
	written := migrateConfig(t, `version = 16
ui.theme.light.harness = "#010203"

[ui.theme]
grey-dark.syntax_keyword = "#040506"

[ui]
theme.dark.status_danger = "#070809"
`)

	want := currentVersionLine() + `
ui.theme.light.note_bg = "#010203"

[ui.theme]
grey-dark.code_keyword = "#040506"

[ui]
theme.dark.danger = "#070809"
theme.dark.diff_del = "#070809"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheSeventeenthConfigFormatRenamesTheRolesThatToolsPaintWith(t *testing.T) {
	written := migrateConfig(t, `version = 16

[ui.theme.tool]
bash.default = { name = "$", paint = "status_info", focus = "normal" }

[ui.theme.tool.task]
default = { paint = "status_warning" }

[ui.theme.tool.forward.list]
paint = "normal"
focus = "#010203"
`)

	want := currentVersionLine() + `

[ui.theme.tool]
bash.default = { name = "$", paint = "info", focus = "text" }

[ui.theme.tool.task]
default = { paint = "warning" }

[ui.theme.tool.forward.list]
paint = "text"
focus = "#010203"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheSeventeenthConfigFormatLeavesCommentsAndOtherTablesAlone(t *testing.T) {
	original := `version = 16

# [ui.theme.dark]
# normal = "#010101"

[other]
normal = "kept"
paint = "status_info"
`
	written := migrateConfig(t, original)

	if want := strings.Replace(original, "version = 16", currentVersionLine(), 1); written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheSeventeenthConfigFormatRefusesKeysItCannotRename(t *testing.T) {
	original := "version = 16\n\n[ui.theme]\ndark = { status_info = \"#010203\" }\n"
	path := configFile(t, original)

	_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err == nil || !strings.Contains(err.Error(), "rename them by hand") {
		t.Fatalf("got %v, want a refusal naming what to do", err)
	}
	if body, _ := os.ReadFile(path); string(body) != original { //nolint:gosec // the test's own path
		t.Errorf("a refused migration rewrote the config:\n%s", body)
	}
}

func TestAMigratedThemeKeepsEveryColourItHad(t *testing.T) {
	path := configFile(t, `version = 16

[ui.theme.dark]
status_info = "#010203"
user = "#040506"

[ui.theme.tool.bash]
default = { paint = "status_danger" }
`)
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	dark := loaded.Ui.Theme.Dark
	for name, got := range map[string]style.Paint{"info": dark.Info, "link": dark.Link, "code_function": dark.CodeFunction} {
		if got != "#010203" {
			t.Errorf("got dark %s %q, want the former status_info", name, got)
		}
	}
	if got := dark.UserBackground; got != "#040506" {
		t.Errorf("got dark user_bg %q", got)
	}
	if got, want := dark.Heading, style.GetDefaultTheme().Dark.Heading; got != want {
		t.Errorf("got dark heading %q, want the default %q", got, want)
	}
	if got := loaded.Ui.Theme.Tool["bash"].Default.Paint; got != "danger" {
		t.Errorf("got bash paint %q", got)
	}
	if unknown := loaded.ListUnknownSettings(); len(unknown) > 0 {
		t.Errorf("the migrated config has unknown settings: %v", unknown)
	}
}

func TestTheSeventeenthConfigFormatGivesAWarningColourToTheKeysThatUsedIt(t *testing.T) {
	written := migrateConfig(t, `version = 16

[ui.theme.light]
status_warning = "#010203"
`)

	want := currentVersionLine() + `

[ui.theme.light]
warning = "#010203"
heading = "#010203"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheEighteenthConfigFormatRemovesTheChangeColourFromEveryPalette(t *testing.T) {
	written := migrateConfig(t, `version = 17

[ui.theme.dark] # mine
text = "#010101"
change = "#020202" # gold
  heading = "#030303"

[ui.theme.grey-light]
  change = "#040404 bold"

[ui.theme.light]
warning = "#050505"
`)

	want := currentVersionLine() + `

[ui.theme.dark] # mine
text = "#010101"
  heading = "#030303"

[ui.theme.grey-light]

[ui.theme.light]
warning = "#050505"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheEighteenthConfigFormatRemovesADottedChangeColour(t *testing.T) {
	written := migrateConfig(t, `version = 17
ui.theme.light.change = "#010203"

[ui.theme]
grey-dark.change = "#040506"
grey-dark.heading = "#040506"

[ui]
theme.dark.change = "#070809"
`)

	want := currentVersionLine() + `

[ui.theme]
grey-dark.heading = "#040506"

[ui]
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheEighteenthConfigFormatPaintsAToolThatUsedTheChangeColourAsText(t *testing.T) {
	written := migrateConfig(t, `version = 17

[ui.theme.tool]
bash.default = { name = "$", paint = "change", focus = "Change" }

[ui.theme.tool.task]
default = { paint = 'change' } # gold
stop = { name = "change", paint = "danger" }

[ui.theme.tool.forward.list]
paint = " change "
focus = "#010203"
`)

	want := currentVersionLine() + `

[ui.theme.tool]
bash.default = { name = "$", paint = "text", focus = "text" }

[ui.theme.tool.task]
default = { paint = "text" } # gold
stop = { name = "change", paint = "danger" }

[ui.theme.tool.forward.list]
paint = "text"
focus = "#010203"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheEighteenthConfigFormatLeavesCommentsAndOtherTablesAlone(t *testing.T) {
	original := `version = 17

# [ui.theme.dark]
# change = "#010101"

[ui.theme.sepia]
change = "#020202"

[other]
change = "kept"
paint = "change"
`
	written := migrateConfig(t, original)

	if want := strings.Replace(original, "version = 17", currentVersionLine(), 1); written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheEighteenthConfigFormatRefusesAChangeColourItCannotRemove(t *testing.T) {
	for name, original := range map[string]string{
		"an inline palette": "version = 17\n\n[ui.theme]\ndark = { change = \"#010203\" }\n",
		"a quoted key":      "version = 17\n\n[ui.theme.dark]\n\"change\" = \"#010203\"\n",
	} {
		path := configFile(t, original)

		_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
		if err == nil || !strings.Contains(err.Error(), "remove it by hand") {
			t.Fatalf("%s: got %v, want a refusal naming what to do", name, err)
		}
		if body, _ := os.ReadFile(path); string(body) != original { //nolint:gosec // the test's own path
			t.Errorf("%s: a refused migration rewrote the config:\n%s", name, body)
		}
	}
}

func TestTheEighteenthConfigFormatRemovesEditableFromEveryFormOfParameter(t *testing.T) {
	written := migrateConfig(t, `version = 17

[tool.bash]
host_network = "allow"

[tool.commit]
description = "commit" # mine
parameters = [
    { name = "message", kind = "string", editable = true }, # the message
    { editable = false, name = "body", kind = "string" },
    { name = "count", kind = "integer" },
]

[tool.spread]
parameters = [
    {
        name = "first",
        editable = true, # gone
        kind = "string",
    },
    {
        name = "last",
        editable = true
    },
]

[tool]
inner.parameters = [{ name = "one", editable=true }, { name = "two", editable = true }]

[[tool.weather.parameters]]
name = "city"
editable = true # gone
kind = "string"
`)

	want := currentVersionLine() + `

[tool.bash]
proxy = "allow"

[tool.commit]
description = "commit" # mine
parameters = [
    { name = "message", kind = "string" }, # the message
    { name = "body", kind = "string" },
    { name = "count", kind = "integer" },
]

[tool.spread]
parameters = [
    {
        name = "first",
        kind = "string",
    },
    {
        name = "last",
    },
]

[tool]
inner.parameters = [{ name = "one" }, { name = "two" }]

[[tool.weather.parameters]]
name = "city"
kind = "string"
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheEighteenthConfigFormatRemovesEditableFromADottedParameter(t *testing.T) {
	written := migrateConfig(t, `version = 17
tool.commit.parameters = [{ name = "message", editable = true, kind = "string" }]
`)

	want := currentVersionLine() + `
tool.commit.parameters = [{ name = "message", kind = "string" }]
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheEighteenthConfigFormatLeavesTheWordEditableElsewhereAlone(t *testing.T) {
	original := `version = 17

[tool.bash]
proxy = "allow"

[tool.commit]
description = "commit a message, editable = true"
# editable = true
parameters = [
    # { name = "body", editable = true },
    { name = "editable", kind = "string", description = "yes, editable = true" },
]

[other]
editable = true
`
	written := migrateConfig(t, original)

	if want := strings.NewReplacer("version = 17", currentVersionLine(), "host_network", "proxy").Replace(original); written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheEighteenthConfigFormatRefusesAnEditableSettingItCannotRemove(t *testing.T) {
	for name, original := range map[string]string{
		"a quoted key": "version = 17\n\n[[tool.commit.parameters]]\nname = \"message\"\n\"editable\" = true\n",
		"a description that reads like the setting": "version = 17\n\n[[tool.commit.parameters]]\n" +
			"name = \"message\"\ndescription = \"text, editable = true\"\neditable = true\n",
	} {
		path := configFile(t, original)

		_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
		if err == nil || !strings.Contains(err.Error(), "delete editable") {
			t.Fatalf("%s: got %v, want a refusal naming what to do", name, err)
		}
		if body, _ := os.ReadFile(path); string(body) != original { //nolint:gosec // the test's own path
			t.Errorf("%s: a refused migration rewrote the config:\n%s", name, body)
		}
	}
}

func TestAConfigMigratedOffEditableParametersLoadsItsTools(t *testing.T) {
	path := configFile(t, `version = 17

[tool.bash]
host_network = "allow"

[tool.commit]
description = "commit a message"
command = ["commit"]
parameters = [
    { name = "message", kind = "string", description = "the message", editable = true },
]
`)
	if _, err := config.Load(path); err == nil {
		t.Fatal("the config loaded before it was migrated")
	}
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	parameters := loaded.Tools["commit"].Parameters
	if len(parameters) != 1 || parameters[0].Name != "message" || parameters[0].Description != "the message" {
		t.Errorf("got parameters %+v", parameters)
	}
	if unknown := loaded.ListUnknownSettings(); len(unknown) > 0 {
		t.Errorf("the migrated config has unknown settings: %v", unknown)
	}
}

func TestAConfigMigratedOffTheChangeColourLoadsWithNothingUnknown(t *testing.T) {
	path := configFile(t, `version = 17

[ui.theme.dark]
change = "#010203"
heading = "#040506"

[ui.theme.tool.task]
default = { paint = "change" }
stop = { paint = "danger" }
`)
	if _, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path}); err != nil {
		t.Fatal(err)
	}

	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Ui.Theme.Dark.Heading; got != "#040506" {
		t.Errorf("got dark heading %q", got)
	}
	resolved := loaded.Ui.Theme.Tool.Resolve()
	for kind, want := range map[string]style.ToolPaint{
		"task":         "text",
		"task_restart": "text",
		"task_stop":    "danger",
	} {
		if got := resolved[kind].Paint; got != want {
			t.Errorf("%s is painted %q, want %q", kind, got, want)
		}
	}
	if unknown := loaded.ListUnknownSettings(); len(unknown) > 0 {
		t.Errorf("the migrated config has unknown settings: %v", unknown)
	}
}

func TestTheNineteenthConfigFormatRenamesTheHostNetworkToTheProxy(t *testing.T) {
	written := migrateConfig(t, `version = 18

[tool.bash] # the shell
host_network = "allow" # always

[ui.theme.tool.bash]
host_network = { name = "$", paint = "danger" }
`)

	want := currentVersionLine() + `

[tool.bash] # the shell
proxy = "allow" # always

[ui.theme.tool.bash]
proxy = { name = "$", paint = "danger" }
`
	if written != want {
		t.Errorf("got:\n%s\nwant:\n%s", written, want)
	}
}

func TestTheNineteenthConfigFormatRenamesDottedAndTabledHostNetworks(t *testing.T) {
	for original, want := range map[string]string{
		"version = 18\nui.theme.tool.bash.host_network.paint = \"warning\"\n\n[tool]\nbash.host_network.rule = \"ask\"\n": currentVersionLine() +
			"\nui.theme.tool.bash.proxy.paint = \"warning\"\n\n[tool]\nbash.proxy.rule = \"ask\"\n",
		"version = 18\n\n[tool.bash.host_network]\nrule = \"ask\"\ntimeout = \"2m\"\n": currentVersionLine() +
			"\n\n[tool.bash.proxy]\nrule = \"ask\"\ntimeout = \"2m\"\n",
	} {
		if written := migrateConfig(t, original); written != want {
			t.Errorf("got:\n%s\nwant:\n%s", written, want)
		}
	}
}

func TestTheNineteenthConfigFormatRefusesAHostNetworkItCannotRename(t *testing.T) {
	for name, original := range map[string]string{
		"inline":  "version = 18\n\n[tool]\nbash = { host_network = \"allow\" }\n",
		"doubled": "version = 18\n\n[tool.bash]\nhost_network = \"allow\"\nproxy = \"ask\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := configFile(t, original)

			_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
			if err == nil || !strings.Contains(err.Error(), "by hand") {
				t.Fatalf("got %v, want a refusal naming what to do", err)
			}
			if body, _ := os.ReadFile(path); string(body) != original { //nolint:gosec // the test's own path
				t.Errorf("a refused migration rewrote the config:\n%s", body)
			}
		})
	}
}

func TestTheTwentiethConfigFormatRenamesGrants(t *testing.T) {
	for original, want := range map[string]string{
		"version = 19\n\n[grants] # mine\nread = [\"~/a\"]\n\n[bar.top]\nleft = [{ segment = \"grants\" }]\n": currentVersionLine() +
			"\n\n[grant] # mine\nread = [\"~/a\"]\n\n[bar.top]\nleft = [{ segment = \"grants\" }]\n",
		"version = 19\ngrants.read = [\"~/a\"]\n":          currentVersionLine() + "\ngrant.read = [\"~/a\"]\n",
		"version = 19\ngrants = { read = [\"~/a\"] }\n":    currentVersionLine() + "\ngrant = { read = [\"~/a\"] }\n",
		"version = 19\n[snippet]\ngrants = \"[grants]\"\n": currentVersionLine() + "\n[snippet]\ngrants = \"[grants]\"\n",
	} {
		if written := migrateConfig(t, original); written != want {
			t.Errorf("got:\n%s\nwant:\n%s", written, want)
		}
	}
}

func TestTheTwentiethConfigFormatRefusesBothNamesForGrants(t *testing.T) {
	original := "version = 19\n[grants]\nread = []\n[grant]\nwrite = []\n"
	path := configFile(t, original)

	_, _, err := migrate.MigrateConfig(migrate.ConfigOptions{Path: path})
	if err == nil || !strings.Contains(err.Error(), "by hand") {
		t.Fatalf("got %v, want a refusal naming what to do", err)
	}
	if body, _ := os.ReadFile(path); string(body) != original { //nolint:gosec // the test's own path
		t.Errorf("a refused migration rewrote the config:\n%s", body)
	}
}
