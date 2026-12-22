package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/command"
)

func writeRunnableFile(t *testing.T, path string) {
	t.Helper()

	//nolint:gosec // a tool the test supplies has to be runnable
	if err := os.WriteFile(path, []byte("#!/bin/bash\ntrue\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func configWithACustomTool(t *testing.T, body string) (Config, string) {
	t.Helper()

	directory := t.TempDir()
	writeRunnableFile(t, filepath.Join(directory, "forecast"))

	path := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(path, undent(body)); err != nil {
		t.Fatal(err)
	}

	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	return config, directory
}

func TestACustomToolAsksForAnIntentByKind(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather for a city"
		command = ["./forecast"]
		parameters = [
			{ name = "intent", kind = "intent", description = "what this forecast is for", example = "Checking tomorrow for the walk" },
			{ name = "city", kind = "string", description = "the city to report on" },
		]
	`)

	tools, err := config.BuildCustomTools(command.Options{})
	if err != nil {
		t.Fatal(err)
	}

	want := tool.Intent("what this forecast is for", "Checking tomorrow for the walk").Description
	if declared := tools[0].Schema().Find(tool.IntentName); declared == nil || declared.Description != want {
		t.Errorf("got the parameter %#v, want one described as %q", declared, want)
	}
}

func TestACustomToolBecomesAToolTheModelIsOffered(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.weather]
		version = 3
		concurrency = 4
		description = "report the weather for a city"
		command = ["./forecast"]
		parameters = [
			{ name = "city", kind = "string", description = "the city to report on" },
		]
	`)

	tools, err := config.BuildCustomTools(command.Options{})
	if err != nil {
		t.Fatal(err)
	}

	if len(tools) != 1 {
		t.Fatalf("got %d tools", len(tools))
	}
	if tools[0].Name() != "weather" {
		t.Errorf("got name %q", tools[0].Name())
	}
	if tools[0].Description() != "report the weather for a city" {
		t.Errorf("got description %q", tools[0].Description())
	}
	if tools[0].Revision() != "3" {
		t.Errorf("got version %q", tools[0].Revision())
	}
	if !tools[0].Concurrent() {
		t.Error("configured concurrency did not make the tool concurrent")
	}
}

func TestNotifyCanBeACustomTool(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.notify]
		description = "send a desktop notification"
		command = ["./forecast"]
	`)

	tools, err := config.BuildCustomTools(command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name() != "notify" {
		t.Fatalf("got tools %v, want notify", tools)
	}
}

func TestACustomToolConcurrencyMustBePositive(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather"
		command = ["./forecast"]
		concurrency = -1
	`)

	if _, err := config.BuildCustomTools(command.Options{}); err == nil || !strings.Contains(err.Error(), "concurrency is not a positive integer") {
		t.Errorf("got %v", err)
	}
}

func TestACustomCommandIsResolvedAgainstTheConfigThatSuppliedIt(t *testing.T) {
	config, directory := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather for a city"
		command = ["./forecast", "--quietly"]
	`)

	declaration, err := config.declare("weather")
	if err != nil {
		t.Fatal(err)
	}

	wanted := []string{filepath.Join(directory, "forecast"), "--quietly"}
	if strings.Join(declaration.Command, " ") != strings.Join(wanted, " ") {
		t.Errorf("got %q, wanted %q", declaration.Command, wanted)
	}
}

func TestACustomCommandResolvesEveryPathItWritesAgainstTheConfig(t *testing.T) {
	config, directory := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather for a city"
		command = ["deno", "run", "--allow-sys", "./forecast", "--store", "./state.json"]
	`)

	declaration, err := config.declare("weather")
	if err != nil {
		t.Fatal(err)
	}

	wanted := []string{
		"deno",
		"run",
		"--allow-sys",
		filepath.Join(directory, "forecast"),
		"--store",
		filepath.Join(directory, "state.json"),
	}

	if got := strings.Join(declaration.Command, " "); got != strings.Join(wanted, " ") {
		t.Errorf("got %q, wanted %q", got, wanted)
	}
}

func TestACustomCommandLeavesAlonePlainWordsAndAbsolutePaths(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather for a city"
		command = ["deno", "run", "--allow-read=/var/lib/weather", "/opt/forecast", "--fact", "uptime"]
	`)

	declaration, err := config.declare("weather")
	if err != nil {
		t.Fatal(err)
	}

	wanted := "deno run --allow-read=/var/lib/weather /opt/forecast --fact uptime"
	if got := strings.Join(declaration.Command, " "); got != wanted {
		t.Errorf("got %q, wanted %q", got, wanted)
	}
}

func TestACustomToolOnThePathIsLeftForThePathToFind(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather for a city"
		command = ["true"]
	`)

	declaration, err := config.declare("weather")
	if err != nil {
		t.Fatal(err)
	}

	if declaration.Command[0] != "true" {
		t.Errorf("got %q", declaration.Command)
	}
}

func TestCustomToolsCanShareAModeGroup(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[default]
		caps = "rxa"

		[tool.weather]
		version = 2
		description = "report the weather for a city"
		command = ["true"]
		group = "a"

		[tool.forecast]
		description = "forecast the weather"
		command = ["true"]
		group = "a"
	`)

	groups, err := config.ToolGroups()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(groups["a"], ","); got != "forecast,weather" {
		t.Errorf("got grouped tools %q", got)
	}
	declaration, err := config.declare("weather")
	if err != nil {
		t.Fatal(err)
	}
	if declaration.Version != 2 {
		t.Errorf("got version %d", declaration.Version)
	}
	if _, grantedGroups, err := config.ParseCaps(string(config.Defaults.Caps)); err != nil {
		t.Fatal(err)
	} else if grantedGroups != "a" {
		t.Errorf("got granted groups %q", grantedGroups)
	}
}

func TestGrantedToolsOnlyEnableCustomGroupsByDefault(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[default]
		caps = "rxs"

		[tool.weather]
		description = "report the weather"
		command = ["true"]
		group = "c"
		granted = true

		[tool.forecast]
		description = "forecast the weather"
		command = ["true"]
		group = "d"
		granted = true

		[tool.update_forecast]
		description = "update the forecast"
		command = ["true"]
		group = "w"
		granted = true
	`)

	defaultFlags := string(config.Defaults.Caps) + config.DefaultToolGroupFlags(nil)
	grantedCaps, grantedGroups, err := config.ParseCaps(defaultFlags)
	if err != nil {
		t.Fatal(err)
	}
	if grantedCaps.Flags() != "rxs" || grantedGroups != "cd" {
		t.Errorf("got default caps %q and groups %q, want rxs and cd", grantedCaps.Flags(), grantedGroups)
	}
	if got := config.DefaultToolGroupFlags([]string{"weather"}); got != "c" {
		t.Errorf("got selected default groups %q", got)
	}
	if got := config.DefaultToolGroupFlags([]string{"read"}); got != "" {
		t.Errorf("got unselected default groups %q", got)
	}
}

func TestAnUngroupedCustomToolCannotBeExplicitlyDisabled(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.toml")
	body := "[tool.rpc]\ndescription = \"run a host tool\"\ncommand = [\"true\"]\ngranted = false\n"
	if err := writeConfigFile(path, body); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "tool.rpc: "+fmt.Sprintf(tr.UngroupedDenial, "granted = false")) {
		t.Errorf("got %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "config.toml") {
		t.Errorf("the failure did not name the config: %v", err)
	}
}

func TestAnUngroupedCustomToolWithoutEnabledStillLoads(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather"
		command = ["true"]
	`)
	if got := config.CustomToolNames(); len(got) != 1 || got[0] != "weather" {
		t.Errorf("got tools %v", got)
	}
}

func TestAGroupedCustomToolExplicitlyDisabledByDefaultStillLoads(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather"
		command = ["true"]
		group = "z"
		granted = false
	`)
	if got := config.DefaultToolGroupFlags(nil); got != "" {
		t.Errorf("got default groups %q", got)
	}
}

func TestASessionCanPreserveAnUngroupedCustomTool(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather"
		command = ["echo", '{"type":"goodbye"}']
		group = "a"
	`)

	tools, err := config.BuildCustomTools(command.Options{
		GroupForTool: func(string) string { return "" },
	})
	if err != nil {
		t.Fatal(err)
	}
	call, err := tools[0].Parse("{}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call.Exec(t.Context()); err != nil {
		t.Errorf("the session's ungrouped tool was refused: %v", err)
	}
}

func TestACommandWrittenAsAStringIsAScript(t *testing.T) {
	for name, test := range map[string]struct {
		settings string
		want     string
	}{
		"options": {`command = "./missing || true; echo $0 $1 $2"`, "script --city York"},
		"protocol": {`protocol = "jsonl"
command = '''
read -r hello
jq -c '{type: "goodbye", text: .arguments.city}' <<< "$hello"
'''`, "York"},
	} {
		t.Run(name, func(t *testing.T) {
			output, err := runScriptTool(t, test.settings)
			if err != nil || !strings.HasSuffix(output, test.want) {
				t.Errorf("got %q, %v, want %q", output, err, test.want)
			}
		})
	}
}

func TestAScriptStopsAtItsFirstFailure(t *testing.T) {
	if output, err := runScriptTool(t, `command = "false; echo carried on"`); err == nil || strings.Contains(output, "carried on") {
		t.Errorf("got %q, %v", output, err)
	}
}

func runScriptTool(t *testing.T, settings string) (string, error) {
	t.Helper()

	config, _ := configWithACustomTool(t, "[tool.weather]\ndescription = \"report the weather\"\n"+
		"parameters = [{ name = \"city\", kind = \"string\", description = \"the city\" }]\n"+settings+"\n")
	tools, err := config.BuildCustomTools(command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	call, err := tools[0].Parse(`{"city":"York"}`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := call.Exec(t.Context())
	return strings.TrimSpace(result.Output), err
}

func TestACommandIsAScriptOrAnArrayOfWords(t *testing.T) {
	for written, want := range map[string]string{
		`command = 3`:         "command is not a script or an array of words",
		`command = ["ls", 3]`: "command is not a script or an array of words",
		`command = " "`:       "command is empty",
	} {
		directory := t.TempDir()
		path := filepath.Join(directory, "config.toml")
		if err := writeConfigFile(path, "[tool.weather]\ndescription = \"report the weather\"\n"+written+"\n"); err != nil {
			t.Fatal(err)
		}
		config, err := Load(path)
		if err == nil {
			_, err = config.BuildCustomTools(command.Options{})
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", written, err, want)
		}
	}
}

func TestACustomToolGroupIsOneLowercaseLetter(t *testing.T) {
	for _, group := range []string{"ab", "A", "é"} {
		t.Run(group, func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "config.toml")
			body := "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\ngroup = \"" + group + "\"\n"
			if err := writeConfigFile(path, body); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil || !strings.Contains(err.Error(), fmt.Sprintf(tr.GroupLetter, group)) {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestACustomToolAsksOnlyWhenItsPermissionSaysSo(t *testing.T) {
	tests := map[string]struct {
		written         string
		mustAsk         bool
		approvalTimeout time.Duration
	}{
		"omitted":         {mustAsk: false},
		"ask":             {written: `"ask"`, mustAsk: true},
		"allow":           {written: `"allow"`, mustAsk: false},
		"ask table":       {written: `{ rule = "ask" }`, mustAsk: true},
		"timed ask table": {written: `{ rule = "ask", timeout = "5m" }`, mustAsk: true, approvalTimeout: 5 * time.Minute},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			body := `
				[tool.weather]
				description = "report the weather for a city"
				command = ["true"]
			`
			if test.written != "" {
				body += "permission = " + test.written + "\n"
			}

			config, _ := configWithACustomTool(t, body)
			declaration, err := config.declare("weather")
			if err != nil {
				t.Fatal(err)
			}
			if declaration.MustAsk != test.mustAsk || declaration.ApprovalTimeout != test.approvalTimeout {
				t.Errorf("got must ask %v with timeout %s", declaration.MustAsk, declaration.ApprovalTimeout)
			}
		})
	}
}

func TestACustomToolTakesItsArgumentsAsOptionsUnlessItSpeaksJSONLines(t *testing.T) {
	for written, isArgv := range map[string]bool{"": true, "protocol = \"argv\"\n": true, "protocol = \"jsonl\"\n": false} {
		config, _ := configWithACustomTool(t, "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\n"+written)
		declaration, err := config.declare("weather")
		if err != nil {
			t.Fatal(err)
		}
		if declaration.IsArgv != isArgv {
			t.Errorf("%q: got argv %v", written, declaration.IsArgv)
		}
	}
}

func TestAnUnknownCustomToolProtocolIsRefusedByName(t *testing.T) {
	config, _ := configWithACustomTool(t, "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\nprotocol = \"json\"\n")
	_, err := config.BuildCustomTools(command.Options{})
	if err == nil || !strings.Contains(err.Error(), "tool.weather: protocol must be argv or jsonl") {
		t.Errorf("got %v", err)
	}
}

func TestAnUnreadableCustomToolPermissionIsRefusedByName(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather for a city"
		command = ["true"]
		permission = "whenever"
	`)

	_, err := config.BuildCustomTools(command.Options{})
	if err == nil || !strings.Contains(err.Error(), "tool.weather: permission:") {
		t.Errorf("got %v", err)
	}
}

func TestACustomToolNamesItsConfigWhenItCannotBeBuilt(t *testing.T) {
	config, _ := configWithACustomTool(t, `
		[tool.weather]
		description = "report the weather for a city"
		command = ["/nowhere/at/all"]
	`)

	_, err := config.BuildCustomTools(command.Options{})
	if err == nil || !strings.Contains(err.Error(), "tool.weather: could not find /nowhere/at/all") {
		t.Errorf("got %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "config.toml") {
		t.Errorf("the failure did not name the config: %v", err)
	}
}

func TestAnUnreadablePermissionIsRefusedByName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[tool.lookup]\npermission = \"whenever\"\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "tool.lookup: permission:") {
		t.Errorf("got %v", err)
	}
}

func TestAnInvalidPermissionTableIsRefused(t *testing.T) {
	tests := map[string]struct {
		written string
		want    string
	}{
		"missing rule": {
			written: `{ timeout = "5m" }`,
			want:    fmt.Sprintf(tr.SettingMissing, "rule"),
		},
		"empty rule": {
			written: `{ rule = "" }`,
			want:    fmt.Sprintf(tr.SettingEmpty, "rule"),
		},
		"invalid rule": {
			written: `{ rule = "whenever" }`,
			want:    `must be "ask" or "allow"`,
		},
		"timeout with allow": {
			written: `{ rule = "allow", timeout = "5m" }`,
			want:    fmt.Sprintf(tr.TimeoutOnlyWhenRule, "timeout", "rule", "ask"),
		},
		"invalid timeout": {
			written: `{ rule = "ask", timeout = "later" }`,
			want:    "invalid duration",
		},
		"non-duration timeout": {
			written: `{ rule = "ask", timeout = 5 }`,
			want:    fmt.Sprintf(tr.SettingNotDuration, "timeout"),
		},
		"zero timeout": {
			written: `{ rule = "ask", timeout = "0s" }`,
			want:    fmt.Sprintf(tr.SettingNotPositive, "timeout", "0s"),
		},
		"unknown field": {
			written: `{ rule = "ask", waiting = "5m" }`,
			want:    fmt.Sprintf(tr.UnknownSettingNames, "waiting"),
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "config.toml")
			if err := writeConfigFile(path, "[tool.lookup]\npermission = "+test.written+"\n"); err != nil {
				t.Fatal(err)
			}

			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestAWorkspaceMayNotAddACustomTool(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.toml")
	if err := writeConfigFile(path, "[tool.weather]\ndescription = \"x\"\n"); err != nil {
		t.Fatal(err)
	}

	overridePath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(overridePath, []byte("[tool.weather]\ndescription = \"y\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := LoadSources(Source{Path: path}, Source{Path: overridePath, IsOverride: true})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf(strings.TrimPrefix(tr.WorkspaceOverride, "%s "), "oh.toml")) {
		t.Errorf("got %v", err)
	}
}

func TestAWorkspaceMayNotOpenAToolTableAtAll(t *testing.T) {
	directory := t.TempDir()
	overridePath := filepath.Join(directory, "oh.toml")
	if err := os.WriteFile(overridePath, []byte("[tool.weather]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := LoadSources(Source{Path: overridePath, IsOverride: true})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf(strings.TrimPrefix(tr.WorkspaceOverride, "%s "), "oh.toml")) {
		t.Errorf("got %v", err)
	}
}

func TestACustomToolReachesTheNextSession(t *testing.T) {
	if got := ReachOf("tool.weather"); got != ReachNextSession {
		t.Errorf("got reach %v", got)
	}
}

func TestABuiltinToolTakesNoOverrides(t *testing.T) {
	for _, field := range []string{
		"enabled = false", "granted = true", "background = false", "description = \"read a document\"",
		"timeout = \"5m\"", "concurrency = 2", "permission = \"ask\"", "group = \"z\"", "protocol = \"jsonl\"",
	} {
		t.Run(field, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := writeConfigFile(path, "[tool.read]\n"+field+"\n"); err != nil {
				t.Fatal(err)
			}
			name, _, _ := strings.Cut(field, " ")
			if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "tool.read: "+fmt.Sprintf(tr.BuiltinToolSetting, name)) {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestOnlyGatedBuiltinsTakeAPermission(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[tool.bash]\npermission = \"ask\"\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "tool.bash: "+fmt.Sprintf(tr.BuiltinToolSetting, "permission")) {
		t.Errorf("got %v", err)
	}
	for _, name := range []string{"lookup", "fetch"} {
		if err := writeConfigFile(path, "[tool."+name+"]\npermission = \"ask\"\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err != nil {
			t.Errorf("%s permission was refused: %v", name, err)
		}
	}
}

func TestDrawIsOffUntilTheConfigEnablesIt(t *testing.T) {
	for body, isEnabled := range map[string]bool{
		"":                             false,
		"[tool.draw]\n":                false,
		"[tool.draw]\nenabled = false": false,
		"[tool.draw]\nenabled = true":  true,
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := writeConfigFile(path, body+"\n"); err != nil {
			t.Fatal(err)
		}
		settings, err := Load(path)
		if err != nil {
			t.Fatalf("%q: %v", body, err)
		}
		if got := slices.Contains(settings.EnabledOptInNames(), "draw"); got != isEnabled {
			t.Errorf("%q: enabled %v, want %v", body, got, isEnabled)
		}
		if names := settings.CustomToolNames(); len(names) != 0 {
			t.Errorf("%q declared %q as custom tools", body, names)
		}
	}
}

func TestBuiltinsRefuseCustomImplementationAndUnknownNetworkSettings(t *testing.T) {
	for _, test := range []struct{ name, body, reason string }{
		{"command", "[tool.read]\ncommand = [\"true\"]\n", fmt.Sprintf(tr.BuiltinToolSetting, "command")},
		{"parameters", "[tool.read]\nparameters = []\n", fmt.Sprintf(tr.BuiltinToolSetting, "parameters")},
		{"version", "[tool.read]\nversion = 2\n", fmt.Sprintf(tr.BuiltinToolSetting, "version")},
		{"draw command", "[tool.draw]\nenabled = true\ncommand = [\"true\"]\n", fmt.Sprintf(tr.BuiltinToolSetting, "command")},
		{"network", "[tool.read]\nhost_network = \"ask\"\n", fmt.Sprintf(tr.OnlyForBash, "tool.read.host_network")},
		{"typo", "[tool.read]\nhost_netwrk = \"ask\"\n", fmt.Sprintf(tr.UnknownToolSetting, "tool.read.host_netwrk")},
		{"bash typo", "[tool.bash]\nhost_netwrk = \"ask\"\n", fmt.Sprintf(tr.UnknownToolSetting, "tool.bash.host_netwrk")},
		{"nested host permission", "[tool.bash.network.host]\npermission = \"ask\"\n", fmt.Sprintf(tr.UnknownToolSetting, "tool.bash.network")},
		{"unreadable host permission", "[tool.bash]\nhost_network = \"whenever\"\n", "tool.bash: host_network: must be"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := writeConfigFile(path, test.body); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), test.reason) {
				t.Errorf("got %v, want %q", err, test.reason)
			}
		})
	}
}

func TestPermissionsDefaultWhenNoToolSetsThem(t *testing.T) {
	settings, _ := configWithACustomTool(t, "")
	permissions, err := settings.BuildPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if permissions.Network.IsAllowed() || !permissions.Lookup.IsAllowed() || permissions.Fetch.IsAllowed() {
		t.Errorf("got default permissions %+v", permissions)
	}
}

func TestToolPermissionsReachTheLiveConfig(t *testing.T) {
	settings, _ := configWithACustomTool(t, `
		[tool.lookup]
		permission = "ask"
		[tool.fetch]
		permission = "allow"
		[tool.bash]
		host_network = "allow"
	`)
	live, err := settings.BuildLive(testSegments())
	if err != nil {
		t.Fatal(err)
	}
	if !live.Permissions.Network.IsAllowed() || live.Permissions.Lookup.IsAllowed() || !live.Permissions.Fetch.IsAllowed() {
		t.Errorf("got live permissions %+v", live.Permissions)
	}
	for _, setting := range []string{"tool.lookup.permission", "tool.fetch.permission.rule", "tool.bash.host_network"} {
		if reach := ReachOf(setting); reach != ReachLive {
			t.Errorf("%s reaches %d, want it live", setting, reach)
		}
	}
}

func TestDisablingAToolLeavesItsConfiguredGroupFlagParseable(t *testing.T) {
	settings, _ := configWithACustomTool(t, `
		[default]
		caps = "rxz"

		[tool.weather]
		description = "report the weather"
		command = ["true"]
		group = "z"
		enabled = false
	`)
	if _, _, err := settings.ParseCaps("rxz"); err != nil {
		t.Fatal(err)
	}
	if len(settings.CustomToolNames()) != 0 || len(settings.ToolGroupNames()) != 0 {
		t.Errorf("disabled tool was selected: %v", settings.ToolGroupNames())
	}
}

func TestBackgroundEligibilityIsExplicitForCustomToolsAndFixedForBuiltins(t *testing.T) {
	settings, _ := configWithACustomTool(t, `
		[tool.offload]
		description = "build elsewhere"
		command = ["true"]
		background = true

		[tool.commit]
		description = "commit a patch"
		command = ["true"]
	`)
	for name, want := range map[string]bool{
		"bash":    true,
		"find":    true,
		"grep":    true,
		"lookup":  true,
		"offload": true,
		"commit":  false,
		"read":    false,
		"write":   false,
		"edit":    false,
	} {
		if got := settings.IsToolBackgroundable(name); got != want {
			t.Errorf("tool %s backgroundable=%t, want %t", name, got, want)
		}
	}
}

func TestBackgroundableCustomToolsKeepTheirForegroundLimit(t *testing.T) {
	for _, test := range []struct {
		name    string
		setting string
		want    time.Duration
	}{
		{"background default", "background = true", 30 * time.Second},
		{"explicit shorter", "background = true\ntimeout = \"2m\"", 2 * time.Minute},
		{"foreground only", "", 30 * time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			settings, _ := configWithACustomTool(t, "[tool.weather]\ndescription = \"weather\"\ncommand = [\"./forecast\"]\n"+test.setting+"\n")
			tools, err := settings.BuildCustomTools(command.Options{})
			if err != nil {
				t.Fatal(err)
			}
			call, err := tools[0].Parse(`{}`)
			if err != nil {
				t.Fatal(err)
			}
			if got := call.TimeLimit(); got != test.want {
				t.Errorf("tool limit %s, want %s", got, test.want)
			}
		})
	}
}

func TestBackgroundToolsReserveTheirLaunchOptions(t *testing.T) {
	for _, name := range []string{"background", "respawn", "task_name", "forward_port"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			body := fmt.Sprintf(`[tool.weather]
description = "report the weather"
command = ["/usr/bin/true"]
background = true
parameters = [{ name = %q, kind = "string", description = "a conflicting parameter" }]
`, name)
			if err := writeConfigFile(path, body); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "parameter "+name+" is reserved") {
				t.Errorf("launch option collision returned %v", err)
			}
		})
	}
}

func TestAToolTimeoutMustBeADurationText(t *testing.T) {
	tests := map[string]struct {
		written string
		want    string
	}{
		"custom integer":  {written: "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\ntimeout = 60\n", want: "tool.weather: " + fmt.Sprintf(tr.SettingDurationShape, "timeout", "30s")},
		"custom negative": {written: "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\ntimeout = \"-5s\"\n", want: "tool.weather: " + fmt.Sprintf(tr.SettingNegative, "timeout")},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := writeConfigFile(path, test.written); err != nil {
				t.Fatal(err)
			}

			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got %v, want %q", err, test.want)
			}
		})
	}
}
