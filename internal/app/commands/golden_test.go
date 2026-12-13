package commands

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/app/feedback"
	"crdx.org/oh/internal/app/modal"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/snippets"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/vt"
	"crdx.org/oh/internal/app/width"
	"crdx.org/oh/internal/util/strutil"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tasks"
)

func TestGoldenCompletionMatchesGolden(t *testing.T) {
	commands := newCommandRegistryWithSnippets(t, fixtureEnvironment(t), fixtureSnippets())
	var output strings.Builder

	for _, prefix := range []string{
		"/",
		"/c",
		"/e",
		"/f",
		"/forward ",
		"/forward 8",
		"/expose ",
		"/g",
		"/grant ",
		"/grants ",
		"/task ",
		"/task st",
		"/task stop ",
		"/task cat d",
		"/task restart ",
		"/task prune ",
		"/task stop docs ",
		"/task discard ",
		"/task bogus ",
		"/tasks ",
		"/!",
		"/!ls",
		"/n",
		"/new ",
		"/new son",
		"/new --f",
		"/new --from ",
		"/new -m son",
		"/new -m gpt@h",
		"/new -m sol@high+f",
		"/new -m nothing-like-it",
		"/new -m sonnet ",
		"/new -m o",
		"/new -m opencode-",
		"/new -m codex@h",
		"/new -m minimax",
		"/new -m minimax@",
		"/new -m opus@m",
		"/new -m opus+f",
		"/new -",
		"/new --",
		"/new --m",
		"/new --model ",
		"/new -m ",
		"/new -c ",
		"/new -c rxw",
		"/new --yolo -c ",
		"/new -c rx -c ",
		"/new -t ",
		"/new -t read -t ",
		"/new -t read -",
		"/new -t read -t grep -t bash ",
		"/new -t read -t grep -t bash -",
		"/new -t read -t grep -t bash -t ",
		"/new -x ",
		"/fork ",
		"/fork opus",
		"/fork --from ",
		"/fork -m opus",
		"/fork -m sol@high+",
		"/fork -m sonnet -c rxw --yolo ",
		"/fork --yolo -",
		"/r",
		"/revoke ",
		"/revoke 8080 ",
		"/copy ",
		"/copy l",
		"/copy sn",
		"/copy sy",
		"/edit ",
		"/edit sn",
		"/open ",
		"/open d",
		"/open sn",
		"/sub",
		"/subs ",
		"/sub ",
		"/sub cat ",
		"/sub cat frugal-o",
		"//",
		"//a",
		"//h",
	} {
		fmt.Fprintf(&output, "%q\n", prefix)
		for _, completion := range commands.Completions(prefix) {
			fmt.Fprintf(&output, "  %s → %s", completion.Label, completion.Text)
			if completion.TakesArguments {
				output.WriteString(" …")
			}
			if completion.Description != "" {
				fmt.Fprintf(&output, "  (%s)", completion.Description)
			}
			output.WriteByte('\n')
		}
	}

	assertGolden(t, "completion.txt", output.String())
}

func TestGoldenSubagentsListsRunningAndAllFinishedChildren(t *testing.T) {
	var shown []string
	listing := []SubagentListing{{Name: "frugal-otter"}, {Name: "frugal-heron", IsMissing: true}}
	running := []SubagentProgress{
		{
			Name: "frugal-otter", Alias: "parser", State: "running", IsLive: true, IsTimed: true, Duration: 90 * time.Second, Model: "Claude Haiku@med",
			Intent: "Finding where the parser lives", ToolCalls: 12, LastIntent: "Reading the parser",
		},
		{Name: "frugal-lynx", State: "running", IsLive: true, IsTimed: true, Duration: 4 * time.Second, Model: "DeepSeek V4.1 Flash@max", Intent: "Checking the build"},
		{
			Name: "frugal-moose", State: "stopping", IsLive: true, IsTimed: true, Duration: 2 * time.Minute, Model: "Claude Haiku@med",
			Intent: "Watching the logs", ToolCalls: 1, LastIntent: "Tailing the log",
		},
	}
	finished := []SubagentProgress{
		{Name: "frugal-heron", Alias: "readme", State: "done", IsTimed: true, Duration: time.Minute, Model: "Claude Haiku@med", Intent: "Reading the readme", ToolCalls: 4},
		{Name: "frugal-wren", State: "failed", IsTimed: true, Duration: 3 * time.Second, Model: "DeepSeek V4.1 Flash@max", Intent: "Counting the TODOs", ToolCalls: 1},
		{Name: "frugal-ibis", State: "stopped", IsTimed: true, Duration: 2 * time.Minute, Model: "Claude Haiku@med", Intent: "Watching the build", ToolCalls: 9},
	}
	restored := []SubagentProgress{
		{Name: "frugal-newt", State: "done", Model: "Claude Haiku", Intent: "Reading the parser"},
		{Name: "frugal-toad", State: "ended", Model: "DeepSeek V4.1 Flash", Intent: "Watching the logs"},
	}
	var many []SubagentProgress
	for index := range 13 {
		state := []string{"done", "done", "failed", "stopped"}[index%4]
		many = append(many, SubagentProgress{
			Name: fmt.Sprintf("frugal-%02d", index), State: state, IsTimed: true, Duration: time.Duration(index+1) * time.Second,
			Model: "Claude Haiku@med", Intent: fmt.Sprintf("Doing task %d", index), ToolCalls: index,
		})
	}
	registry := func(progress []SubagentProgress) slash.Registry {
		return newCommandRegistry(t, commandEnvironment{subagents: Subagents{
			List:     func() []SubagentListing { return listing },
			Progress: func() []SubagentProgress { return progress },
			Show: func(name string) error {
				shown = append(shown, name)
				return nil
			},
		}})
	}
	commands := registry(slices.Concat(running, finished))
	var result strings.Builder
	for _, run := range []struct {
		label    string
		registry slash.Registry
		input    string
		columns  int
	}{
		{"none at all", registry(nil), "/subs", 70},
		{"running and finished", commands, "/subs", 140},
		{"running and finished", commands, "/subs", 70},
		{"running only", registry(running), "/subs", 140},
		{"finished only", registry(finished), "/subs", 140},
		{"restored from an earlier run", registry(restored), "/subs", 140},
		{"all thirteen finished children", registry(slices.Concat(running[:1], many)), "/subs", 140},
		{"all thirteen on a narrow screen", registry(slices.Concat(running[:1], many)), "/subs", 38},
		{"removed argument", commands, "/subs all", 140},
		{"an argument it does not take", commands, "/subs everything", 70},
		{"arguments", commands, "/subs frugal-otter", 70},
		{"no action", commands, "/sub", 70},
		{"no cat", commands, "/sub frugal-otter", 70},
		{"cat", commands, "/sub cat frugal-otter", 70},
		{"cat nobody", commands, "/sub cat frugal-nobody", 70},
	} {
		invocation, found := run.registry.Find(run.input)
		if !found {
			t.Fatalf("command %s is missing", run.input)
		}
		context := newCommandTestContext(t)
		heading := fmt.Sprintf("=== %s: %s (%d columns) ===\n", run.label, run.input, run.columns)
		if err := invocation.Command.Run(context, invocation.Arguments); err != nil {
			fmt.Fprintf(&result, "%serror: %v\n", heading, err)
			continue
		}
		fmt.Fprintf(&result, "%s%s\n", heading, renderCommandFeedback(context, run.columns))
	}
	fmt.Fprintf(&result, "=== shown ===\n%s\n", strings.Join(shown, "\n"))
	assertGolden(t, "subagents.txt", result.String())
}

func TestGoldenCommandDialogs(t *testing.T) {
	const columns, lines = 70, 12
	environment := fixtureEnvironment(t)
	environment.getContextSources = func() ContextSources {
		return ContextSources{SystemPrompt: "A sample prompt.", SystemSources: []contextsource.Source{
			{Kind: contextsource.HarnessInstructions, EstimatedTokens: 12_000},
			{Path: "/config/SYSTEM.md", EstimatedTokens: 500},
		}}
	}
	environment.tasks.List = func() []tasks.Snapshot {
		return []tasks.Snapshot{{ID: "check", ToolName: "bash", State: tasks.Queued, Invocation: bashInvocation("just check")}}
	}
	registry := newCommandRegistryWithSnippets(t, environment, fixtureSnippets())
	var output strings.Builder
	for _, command := range []string{
		"/ctx",
		"/help",
		"/grants",
		"/info",
		"/tasks",
		"/subs",
		"//help",
	} {
		content := dialogForCommand(t, registry, command)
		screen := vt.New(columns, lines)
		if err := screen.Play(modal.New(content).Frame(columns, lines)); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&output, "=== %s ===\n%s\n", command, strings.Join(screen.OnScreen(), "\n"))
	}
	assertGolden(t, "dialogs.txt", strings.TrimRight(output.String(), "\n")+"\n")
}

func TestGoldenContextListingMatchesGolden(t *testing.T) {
	var output strings.Builder
	for _, test := range []struct {
		label   string
		sources ContextSources
	}{
		{
			label: "every context category",
			sources: ContextSources{
				SystemSources: []contextsource.Source{
					{Kind: contextsource.HarnessInstructions, EstimatedTokens: 12_000},
					{Kind: contextsource.ModelGuidance, EstimatedTokens: 1_800},
					{Path: "/config/SYSTEM.md", EstimatedTokens: 2_000},
					{Kind: contextsource.ToolDefinitions, Count: 12, EstimatedTokens: 300},
				},
				ProjectSources: []contextsource.Source{{
					Path: "/workspace/AGENTS.md", EstimatedTokens: 4_000,
				}},
				SessionSources: []contextsource.Source{
					{Kind: contextsource.SkillDefinitions, Count: 29, EstimatedTokens: 300},
					{Path: "/config/skills/golang/SKILL.md", EstimatedTokens: 1_000},
				},
			},
		},
		{
			label: "system sources only",
			sources: ContextSources{SystemSources: []contextsource.Source{
				{Kind: contextsource.HarnessInstructions, EstimatedTokens: 4_000},
				{Kind: contextsource.ToolDefinitions, Count: 4, EstimatedTokens: 300},
			}},
		},
		{
			label: "project sources only",
			sources: ContextSources{ProjectSources: []contextsource.Source{{
				Path: "/workspace/AGENTS.md", EstimatedTokens: 4_000,
			}}},
		},
		{
			label: "session sources only",
			sources: ContextSources{SessionSources: []contextsource.Source{{
				Path: "/config/skills/todo/SKILL.md", EstimatedTokens: 1_000,
			}}},
		},
		{label: "prompt only", sources: ContextSources{SystemPrompt: "# Instructions\n\nKeep **this** as text."}},
		{
			label: "prompt after the last source",
			sources: ContextSources{
				SessionSources: []contextsource.Source{{Path: "/config/skills/garden/SKILL.md", EstimatedTokens: 400}},
				SystemPrompt:   "# Instructions\n\nKeep the whole line even when it is wider than the window.",
			},
		},
		{label: "no context sources"},
	} {
		commands := newCommandRegistry(t, commandEnvironment{
			getContextSources: func() ContextSources { return test.sources },
		})
		invocation, found := commands.Find("/ctx")
		if !found {
			t.Fatal("expected /ctx to be registered")
		}
		context := newCommandTestContext(t)
		if err := invocation.Command.Run(context, invocation.Arguments); err != nil {
			t.Fatal(err)
		}
		hasSections := len(test.sources.SystemSources)+len(test.sources.ProjectSources)+len(test.sources.SessionSources) > 0 || test.sources.SystemPrompt != ""
		if context.dialog == nil || context.isListing != hasSections || !context.hasOwnStyle {
			t.Error("context sources were not drawn as a listing in their own style")
		}
		for _, columns := range []int{120, 60, 30} {
			fmt.Fprintf(
				&output,
				"=== %s (%d columns) ===\n%s\n",
				test.label,
				columns,
				renderCommandFeedback(context, columns),
			)
		}
	}

	assertGolden(t, "context.txt", output.String())
}

func TestEveryCommandIsDescribedInOneLowercaseSentence(t *testing.T) {
	commands := newCommandRegistryWithSnippets(t, fixtureEnvironment(t), nil)

	descriptions := map[string]string{}
	for _, prefix := range []string{"/", "//"} {
		for _, completion := range commands.Completions(prefix) {
			descriptions[completion.Label] = completion.Description
		}
	}
	invocation, found := commands.Find(systemCommandPrefix + shellCommandName + "ls")
	if !found {
		t.Fatal("expected /! to be registered")
	}
	descriptions[invocation.Name] = invocation.Command.Description

	for name, description := range descriptions {
		isLowercase := description != "" && description == strings.ToLower(description)
		if !isLowercase || strings.ContainsAny(description, ".;:!?") {
			t.Errorf("%s is described as %q", name, description)
		}
	}
}

func renderCommandFeedback(context *commandTestContext, columns int) string {
	if context.dialog != nil {
		return strings.Join(context.dialog.Rows(columns), "\n")
	}
	var shown feedback.State
	shown.Show(feedback.Command, feedback.Message{
		Text:               context.notice,
		Status:             agent.InfoStatus,
		HasOwnStyle:        context.hasOwnStyle,
		IsListing:          context.isListing,
		ContinuationIndent: context.continuationIndent,
	}, time.Time{})
	return strings.Join(shown.Render(columns, time.Time{}), "\n")
}

func assertGolden(t *testing.T, name string, got string) {
	t.Helper()

	goldenPath := filepath.Join("testdata", name)
	if *updateGoldens {
		if err := os.WriteFile(goldenPath, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	want, err := os.ReadFile(goldenPath) //nolint:gosec // fixed testdata path
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("output differs from %s\n--- got ---\n%s--- want ---\n%s", goldenPath, got, want)
	}
}

func fixtureEnvironment(t *testing.T) commandEnvironment {
	t.Helper()
	configDirectory := t.TempDir()
	if err := os.Mkdir(filepath.Join(configDirectory, "snippets"), 0o700); err != nil {
		t.Fatal(err)
	}
	grants, current := fixturePathGrants()
	*current = []pathgrant.Grant{{Path: "/reference", Access: pathgrant.ReadAccess}}
	ports, forwarded := fixturePortGrants()
	*forwarded = []uint16{8080}
	managedTasks, _ := fixtureTasks()
	return commandEnvironment{
		configDir:  configDirectory,
		pathGrants: grants,
		forwards:   ports,
		tasks:      managedTasks,
		getModelChoices: func() []model.Choice {
			return []model.Choice{
				{Provider: model.AnthropicProvider, ID: "claude-sonnet-5", Name: "Claude Sonnet 5", ContextWindowTokens: 200_000, EffortLevels: []string{"medium", "high"}},
				{Provider: model.AnthropicProvider, ID: "claude-opus-5", EffortLevels: []string{"high", "max"}},
				{Provider: model.CodexProvider, ID: "gpt-5.6-sol", ContextWindowTokens: 128_000, EffortLevels: []string{"high"}},
				{Provider: model.OpencodeGoProvider, ID: "minimax-m3"},
			}
		},
		getSessionChoices: func() []slash.ArgumentChoice {
			return []slash.ArgumentChoice{
				{Text: "able-dolphin", Detail: "Fix the parser"},
				{Text: "agile-turtle", Detail: "Check the docs"},
				{Text: "tame-impala"},
				{Text: "wise-otter", Detail: "Update the tests"},
			}
		},
		toolChoices: []slash.ArgumentChoice{
			{Text: "read", Detail: "read a text or image file"},
			{Text: "grep", Detail: "search file contents"},
			{Text: "bash", Detail: "run a shell command"},
		},
		replyInEditor: func(string) error { return nil },
		subagents: Subagents{
			List: func() []SubagentListing {
				return []SubagentListing{
					{Name: "frugal-otter", Intent: "Finding the parser"},
					{Name: "frugal-heron", Intent: "Reviewing the changes"},
					{Name: "frugal-adder", IsMissing: true},
				}
			},
			Progress: func() []SubagentProgress { return nil },
			Show:     func(string) error { return nil },
		},
		getCustomCapFlags: func() string { return "a" },
		getInfo: func() (modal.Section, error) {
			var fields modal.Section
			fields.Add(style.Info("cache-usage"), "5m ttl")
			fields.Add(style.Info("mode-toggle"), style.Subtle("rxw ngl"))
			return fields, nil
		},
	}
}

func fixtureSnippets() map[string]snippets.Definition {
	return map[string]snippets.Definition{
		"add": {
			Prompt:      "Add {{.Arg}}",
			Description: "Add a task, then continue.",
			Arguments:   snippets.ArgumentsRequired,
		},
		"ask": {
			Prompt:      "Ask {{.Question}}",
			Description: "Answer without making changes.",
			Arguments:   snippets.ArgumentsRequired,
		},
		"note": {
			Prompt: "Note this.",
		},
	}
}

func TestGoldenGrantListingMatchesGolden(t *testing.T) {
	const columns = 100

	var output strings.Builder
	for _, test := range []struct {
		label        string
		permanent    []shell.ScopedPathGrant
		temporary    []pathgrant.Grant
		currentCaps  caps.Set
		denyPatterns []string
		forwards     []uint16
	}{
		{
			label: "effective paths and ports",
			permanent: []shell.ScopedPathGrant{
				{Path: "/commands", Access: pathgrant.ReadAccess | pathgrant.ExecAccess, Kind: shell.ExecutableSearchGrant},
				{Path: "/configuration/first-long-reference-directory", Access: pathgrant.ReadAccess, Kind: shell.ConfiguredGrant},
				{Path: "/reference", Access: pathgrant.ReadAccess, Kind: shell.ConfiguredGrant},
				{Path: "/somewhere-else/second-long-reference-directory", Access: pathgrant.ReadAccess, Kind: shell.ConfiguredGrant},
			},
			temporary: []pathgrant.Grant{
				{Path: "/output", Access: pathgrant.ReadAccess | pathgrant.WriteAccess},
				{Path: "/reference", Access: pathgrant.ReadAccess | pathgrant.WriteAccess},
			},
			forwards: []uint16{3000, 3001},
		},
		{
			label: "every permanent path kind",
			permanent: []shell.ScopedPathGrant{
				{Path: "/cache", Access: shell.ReadAccess | shell.WriteAccess, Kind: shell.PrivateCacheGrant},
				{Path: "/cache", Access: shell.ReadAccess | shell.WriteAccess, Kind: shell.UnixSocketGrant},
				{Path: "/drops", Access: shell.ReadAccess, Kind: shell.SessionDropsGrant},
				{Path: "/go-mod", Access: shell.ReadAccess, Kind: shell.LanguageModuleGrant},
				{Path: "/home", Access: shell.ReadAccess | shell.WriteAccess, Kind: shell.PrivateHomeGrant},
				{Path: "/repo/**/.git", Access: shell.ReadAccess | shell.WriteAccess, Kind: shell.RepositoryMetadataGrant},
				{Path: "/runtime", Access: shell.ReadAccess, Kind: shell.RuntimeGrant},
				{Path: "/ptys", Access: shell.ReadAccess | shell.WriteAccess, Kind: shell.RuntimeGrant},
				{Path: "/skill/one", Access: shell.ReadAccess, Kind: shell.GlobalSkillGrant},
				{Path: "/skill/two", Access: shell.ReadAccess, Kind: shell.GlobalSkillGrant},
				{Path: "/etc/one", Access: shell.ReadAccess, Kind: shell.SystemGrant},
				{Path: "/dev/null", Access: shell.ReadAccess | shell.WriteAccess, Kind: shell.SystemGrant},
				{Path: "/usr", Access: shell.ReadAccess | shell.ExecAccess, Kind: shell.SystemGrant},
				{Path: "/tmp", Access: shell.ReadAccess | shell.ExecAccess | shell.WriteAccess, Kind: shell.TemporaryDirectoryGrant},
				{Path: "/tmp", Access: shell.ReadAccess | shell.WriteAccess, Kind: shell.UnixSocketGrant},
			},
			currentCaps: caps.All(),
		},
		{
			label: "built-in paths",
			permanent: []shell.ScopedPathGrant{
				{Path: "/path/one", Access: shell.ReadAccess | shell.ExecAccess, Kind: shell.ExecutableSearchGrant},
				{Path: "/path/two", Access: shell.ReadAccess | shell.ExecAccess, Kind: shell.ExecutableSearchGrant},
				{Path: "/modules/cache", Access: shell.ReadAccess, Kind: shell.LanguageModuleGrant},
				{Path: "/runtime/process", Access: shell.ReadAccess, Kind: shell.RuntimeGrant},
				{Path: "/runtime/ptys", Access: shell.ReadAccess | shell.WriteAccess, Kind: shell.RuntimeGrant},
				{Path: "/skills/one", Access: shell.ReadAccess, Kind: shell.GlobalSkillGrant},
				{Path: "/skills/two", Access: shell.ReadAccess, Kind: shell.GlobalSkillGrant},
				{Path: "/system/read", Access: shell.ReadAccess, Kind: shell.SystemGrant},
				{Path: "/system/devices", Access: shell.ReadAccess | shell.WriteAccess, Kind: shell.SystemGrant},
				{Path: "/system/bin", Access: shell.ReadAccess | shell.ExecAccess, Kind: shell.SystemGrant},
			},
		},
		{
			label: "shared and project skills with the shell",
			permanent: shell.SkillGrants(
				[]string{"/workspace/.agents/skills/review", "/skills/one", "/skills/two"},
				[]string{"/skills/one", "/skills/two"},
				caps.Read|caps.Shell,
			),
			currentCaps: caps.Read | caps.Shell,
		},
		{
			label: "shared skills without the shell",
			permanent: shell.SkillGrants(
				[]string{"/skills/one", "/skills/two"},
				[]string{"/skills/one", "/skills/two"},
				caps.Read,
			),
			currentCaps: caps.Read,
		},
		{
			label:       "read-only workspace",
			permanent:   []shell.ScopedPathGrant{{Path: "/workspace", Access: shell.ReadAccess, Kind: shell.WorkspaceGrant}},
			currentCaps: caps.Read,
		},
		{
			label: "writable workspace and denied names",
			permanent: []shell.ScopedPathGrant{{
				Path: "/workspace", Access: shell.ReadAccess | shell.WriteAccess, Kind: shell.WorkspaceGrant,
			}},
			currentCaps: caps.Read | caps.Write,
			denyPatterns: []string{
				"secrets.yml", "expenses.yml", "domains.yml", "auth.json", "creds.json", ".env", ".env.prod", "production",
			},
		},
		{
			label: "yolo",
			permanent: []shell.ScopedPathGrant{
				{Path: "/", Access: shell.ReadAccess | shell.ExecAccess | shell.WriteAccess, Kind: shell.UnconfinedShellGrant},
				{
					Path: "/workspace", Access: shell.ReadAccess | shell.ExecAccess | shell.WriteAccess, Kind: shell.WorkspaceGrant,
				},
			},
			currentCaps: caps.Read | caps.Shell | caps.Write,
		},
		{label: "ports alone", forwards: []uint16{8080}},
		{label: "ports of different widths", forwards: []uint16{5000, 12345}},
		{label: "nothing granted"},
	} {
		pathGrants, current := fixturePathGrants()
		pathGrants.Permanent = test.permanent
		pathGrants.DenyPatterns = test.denyPatterns
		if test.currentCaps != 0 {
			pathGrants.GetCurrentCaps = func() caps.Set { return test.currentCaps }
		}
		*current = test.temporary
		forwards, hostForwarded := fixturePortGrants()
		*hostForwarded = test.forwards
		commands := newCommandRegistry(t, commandEnvironment{
			pathGrants: pathGrants,
			forwards:   forwards,
		})
		invocation, found := commands.Find("/grants")
		if !found {
			t.Fatal("expected /grants to be registered")
		}
		context := newCommandTestContext(t)
		if err := invocation.Command.Run(context, invocation.Arguments); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&output, "=== %s ===\n%s\n", test.label, renderCommandFeedback(context, columns))
	}
	assertGolden(t, "grants.txt", style.Plain(output.String()))
	assertGolden(t, "grants.ansi", strutil.VisibleEscapes(output.String()))
}

func TestGoldenSnippetHelpMatchesGolden(t *testing.T) {
	var output strings.Builder
	for _, test := range []struct {
		label              string
		configuredSnippets map[string]snippets.Definition
	}{
		{label: "snippets configured", configuredSnippets: fixtureSnippets()},
		{label: "no snippets configured", configuredSnippets: nil},
	} {
		commands := newCommandRegistryWithSnippets(t, fixtureEnvironment(t), test.configuredSnippets)
		invocation, found := commands.Find("//help")
		if !found {
			t.Fatal("expected //help to be registered")
		}

		context := &helpContext{}
		if err := invocation.Command.Run(context, invocation.Arguments); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&output, "=== %s ===\n%s\n", test.label, context.notice)
	}

	assertGolden(t, "snippet-help.txt", output.String())
}

func expansionSnippets() map[string]snippets.Definition {
	return map[string]snippets.Definition{
		"add":  {Prompt: "Add the following:\n\n{{.Arg}}"},
		"note": {Prompt: "Note this."},
		"tag":  {Prompt: "{{range .Args}}[{{.}}]{{end}}"},
	}
}

func TestGoldenSnippetExpansionMatchesGolden(t *testing.T) {
	commands := newCommandRegistryWithSnippets(t, fixtureEnvironment(t), expansionSnippets())
	var output strings.Builder

	for _, input := range []string{
		"//note",
		"//add pay the bill",
		"//add   spaced   out   words  ",
		"//add first line\n\nsecond paragraph\n  - one\n  - two\n",
		"//add\nnothing on the command line\n",
		"//tag one two three",
	} {
		invocation, found := commands.Find(input)
		if !found {
			t.Fatalf("expected %q to be found", input)
		}

		context := &promptContext{}
		if err := invocation.Command.Run(context, invocation.Arguments); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&output, "=== %q ===\n%s\n", input, context.sent)
	}

	assertGolden(t, "snippet-expansion.txt", output.String())
}

func TestGoldenTaskListingMatchesGolden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		startedAt := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
		finishedTask := func(name string, command string) tasks.Snapshot {
			return tasks.Snapshot{
				ID:         name,
				ToolName:   "bash",
				Invocation: bashInvocation(command),
				State:      tasks.Done,
				Run:        1,
				StartedAt:  startedAt,
				EndedAt:    startedAt.Add(3 * time.Second),
			}
		}
		failedTask := func(name string, command string) tasks.Snapshot {
			snapshot := finishedTask(name, command)
			snapshot.State = tasks.Failed
			snapshot.Failure = "exit status 1"
			return snapshot
		}
		stoppedTask := func(name string, command string) tasks.Snapshot {
			snapshot := finishedTask(name, command)
			snapshot.State = tasks.Stopped
			snapshot.Failure = "the command stopped. The command ran for 22m 46s\nnote: SIGKILL stopped the command."
			return snapshot
		}
		timedOutTask := func(name string, command string) tasks.Snapshot {
			snapshot := finishedTask(name, command)
			snapshot.State = tasks.TimedOut
			snapshot.Failure = "task exceeded its 45m0s execution limit: context deadline exceeded"
			return snapshot
		}
		queuedTask := func(name string, command string) tasks.Snapshot {
			return tasks.Snapshot{ID: name, ToolName: "bash", Invocation: bashInvocation(command), State: tasks.Queued, Run: 1}
		}
		respawningTask := func(name string) tasks.Snapshot {
			return tasks.Snapshot{
				ID:           name,
				ToolName:     "bash",
				Invocation:   bashInvocation("just " + name),
				State:        tasks.Running,
				StartedAt:    time.Now(),
				Run:          3,
				IsRespawning: true,
			}
		}
		stoppedRespawningTask := func(name string) tasks.Snapshot {
			snapshot := finishedTask(name, "just "+name)
			snapshot.State = tasks.Stopped
			snapshot.Run = 2
			return snapshot
		}
		spentRespawningTask := func(name string) tasks.Snapshot {
			snapshot := finishedTask(name, "just "+name)
			snapshot.Run = tasks.QuickRunsTolerated
			snapshot.IsRespawnLimitReached = true
			return snapshot
		}

		liveTask := func(name string, command string) tasks.Snapshot {
			snapshot := finishedTask(name, command)
			snapshot.State = tasks.Running
			snapshot.StartedAt = time.Now()
			snapshot.EndedAt = time.Time{}
			return snapshot
		}
		stoppingTask := liveTask("stop", "just serve")
		stoppingTask.State = tasks.Stopping

		var output strings.Builder
		for _, test := range []struct {
			label   string
			listing []tasks.Snapshot
		}{
			{label: "no tasks"},
			{label: "ordinary and multiline commands", listing: []tasks.Snapshot{
				liveTask("build", "GOCACHE=/tmp/cache just build && echo done"),
				liveTask("docs", "python3 -m http.server 8080\n  --bind localhost"),
			}},
			{label: "heredoc command", listing: []tasks.Snapshot{
				liveTask("write", "cat <<'EOF' > notes.txt\nhello\nEOF"),
			}},
			{label: "malformed stored command", listing: []tasks.Snapshot{
				liveTask("broken", "echo 'unterminated\necho later"),
			}},
			{label: "finished tasks only", listing: []tasks.Snapshot{
				finishedTask("build", "just build"),
				failedTask("docs", "just docs"),
				timedOutTask("slow", "just soak"),
				stoppedTask("witness", "python3 /tmp/model-witness.py"),
			}},
			{label: "queued and timed out", listing: []tasks.Snapshot{
				queuedTask("third", "just check"),
				stoppingTask,
				timedOutTask("slow", "just soak"),
			}},
			{label: "respawning tasks", listing: []tasks.Snapshot{
				respawningTask("watch"),
				stoppedRespawningTask("serve"),
				spentRespawningTask("check"),
			}},
		} {
			managedTasks, _ := fixtureTasks()
			managedTasks.List = func() []tasks.Snapshot { return test.listing }

			context, err := invokeTaskCommand(t, managedTasks, "/tasks")
			if err != nil {
				t.Fatal(err)
			}

			if context.dialog == nil {
				t.Fatal("/tasks did not open a dialog")
			}
			for _, columns := range []int{120, 60, 30} {
				rows := context.dialog.Rows(columns)
				compact := func(text string) string { return strings.Join(strings.Fields(style.Plain(text)), "") }
				if got, want := compact(strings.Join(rows, "")), compact(context.notice); got != want {
					t.Errorf("%s at %d columns lost content: %q, want %q", test.label, columns, got, want)
				}
				for rowNumber, row := range rows {
					rowColumns := width.Of(row)
					if rowColumns > columns {
						t.Errorf("%s row %d uses %d columns, want at most %d", test.label, rowNumber, rowColumns, columns)
					}
				}
				fmt.Fprintf(
					&output,
					"=== %s (%d columns) ===\n%s\n",
					test.label,
					columns,
					strings.Join(rows, "\n"),
				)
			}
		}

		assertGolden(t, "task-listing.txt", output.String())
	})
}

func TestGoldenTaskOutputMatchesGolden(t *testing.T) {
	var output strings.Builder
	for _, test := range []struct {
		label    string
		snapshot tasks.Snapshot
	}{
		{label: "with output", snapshot: tasks.Snapshot{ID: "build", State: tasks.Done, Output: "built successfully\n"}},
		{label: "without output", snapshot: tasks.Snapshot{ID: "build", State: tasks.Done, Output: " \n\t"}},
		{label: "failed without output", snapshot: tasks.Snapshot{
			ID:      "build",
			State:   tasks.Failed,
			Failure: "note: SIGKILL stopped the command.",
		}},
		{label: "from a respawned run", snapshot: tasks.Snapshot{
			ID:     "watch",
			State:  tasks.Stopped,
			Run:    4,
			Output: "built in 3s\n",
		}},
		{label: "after the respawn limit", snapshot: tasks.Snapshot{
			ID: "watch", State: tasks.Done, Run: tasks.QuickRunsTolerated, IsRespawnLimitReached: true,
		}},
		{label: "waiting for user approval", snapshot: tasks.Snapshot{
			ID: "watch", State: tasks.Running, Run: 1, IsWaitingForUser: true,
		}},
		{label: "with earlier runs", snapshot: tasks.Snapshot{
			ID: "watch", State: tasks.Running, Run: 3, IsRespawning: true,
			Previous: []tasks.RunOutcome{
				{Run: 1, State: tasks.Failed, Failure: "the command exited with status 1", Output: "crash: port in use\n"},
				{Run: 2, State: tasks.Done},
			},
		}},
	} {
		managedTasks, _ := fixtureTasks()
		managedTasks.Output = func(string) (tasks.Snapshot, error) { return test.snapshot, nil }
		context, err := invokeTaskCommand(t, managedTasks, "/task cat build")
		if err != nil {
			t.Fatal(err)
		}
		if context.dialog == nil {
			t.Fatal("/task cat did not open a dialog")
		}
		fmt.Fprintf(&output, "=== %s ===\n%s\n", test.label, context.dialog.PrintText())
	}

	assertGolden(t, "task-output.txt", output.String())
}

var updateGoldens = flag.Bool("update", false, "write command output back to the golden files")

type helpContext struct {
	notice string
}

func (self *helpContext) Emit(agent.Event) {}
func (self *helpContext) Send(string)      {}
func (self *helpContext) Dialog(content modal.Content) {
	self.notice = content.PrintText()
}

func (self *helpContext) Notice(text string) {
	self.notice = text
}

func (self *helpContext) NoticeIndented(text string, _ int) {
	self.notice = text
}

func (self *helpContext) NoticeListing(text string) {
	self.notice = text
}

func (self *helpContext) PlainNotice(text string) {
	self.notice = text
}

func (self *helpContext) PlainNoticeIndented(text string, _ int) {
	self.notice = text
}

func (self *helpContext) PlainNoticeListing(text string) {
	self.notice = text
}

func (self *helpContext) Success(string) {}

type promptContext struct {
	sent string
}

func (self *promptContext) Emit(agent.Event) {}
func (self *promptContext) Send(prompt string) {
	self.sent = prompt
}
func (self *promptContext) Dialog(modal.Content)            {}
func (self *promptContext) Notice(string)                   {}
func (self *promptContext) NoticeIndented(string, int)      {}
func (self *promptContext) NoticeListing(string)            {}
func (self *promptContext) PlainNotice(string)              {}
func (self *promptContext) PlainNoticeIndented(string, int) {}
func (self *promptContext) PlainNoticeListing(string)       {}
func (self *promptContext) Success(string)                  {}

func TestGoldenInfoMatchesGolden(t *testing.T) {
	commands := newCommandRegistry(t, fixtureEnvironment(t))
	invocation, found := commands.Find("/info")
	if !found {
		t.Fatal("expected /info to be registered")
	}

	context := newCommandTestContext(t)
	if err := invocation.Command.Run(context, invocation.Arguments); err != nil {
		t.Fatal(err)
	}
	if !context.isListing {
		t.Error("session info was not marked as a listing")
	}
	if !context.hasOwnStyle {
		t.Error("session info was painted over its own styling")
	}
	assertGolden(t, "info.txt", renderCommandFeedback(context, 80)+"\n")
}

func TestGoldenHelpMatchesGolden(t *testing.T) {
	commands := newCommandRegistryWithSnippets(t, fixtureEnvironment(t), fixtureSnippets())
	invocation, found := commands.Find("/help")
	if !found {
		t.Fatal("expected /help to be registered")
	}

	context := &helpContext{}
	if err := invocation.Command.Run(context, invocation.Arguments); err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "help.txt", style.Plain(context.notice)+"\n")
	assertGolden(t, "help.ansi", strutil.VisibleEscapes(context.notice)+"\n")
}
