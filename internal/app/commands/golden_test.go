package commands

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/app/feedback"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/snippets"
	"crdx.org/oh/internal/app/vt"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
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
		"/g",
		"/grant ",
		"/grants ",
		"/tools ",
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
		"/su",
		"/subs ",
		"//",
		"//a",
		"//h",
	} {
		fmt.Fprintf(&output, "%q\n", prefix)
		for _, completion := range commands.ListCompletions(prefix) {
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

	golden.Assert(t, "completion.txt", output.String())
}

func fixtureConversation(progress []SubagentProgress) func(name string) (document.Content, error) {
	return func(name string) (document.Content, error) {
		if name == "frugal-wren" {
			return document.Content{}, errors.New("that subagent's conversation is gone")
		}
		var text strings.Builder
		fmt.Fprintf(&text, "Conversation of %s", name)
		for line := range 24 {
			fmt.Fprintf(&text, "\nline %d", line+1)
		}
		content := document.Content{Title: FormatSubagentLabel(name, ""), Head: document.BuildText(style.Dim("Claude Haiku@med")), Body: document.BuildText(text.String()), StartAtBottom: true}
		for _, child := range progress {
			if child.Name == name {
				content.Head = child.BuildSummary()
			}
		}
		return content, nil
	}
}

func TestGoldenSubagentsListsRunningAndAllFinishedChildren(t *testing.T) {
	const lines = 16
	running := []SubagentProgress{
		{
			Name:     "frugal-otter",
			Alias:    "parser",
			State:    "running",
			IsLive:   true,
			IsTimed:  true,
			Duration: 90 * time.Second,
			Model:    "Claude Haiku@med",
			Intent:   "Finding where the parser lives",
		},
		{Name: "frugal-lynx", State: "running", IsLive: true, IsTimed: true, Duration: 4 * time.Second, Model: "DeepSeek V4.1 Flash@max", Intent: "Checking the build"},
		{
			Name:     "frugal-moose",
			State:    "stopping",
			IsLive:   true,
			IsTimed:  true,
			Duration: 2 * time.Minute,
			Model:    "Claude Haiku@med",
			Intent:   "Watching the logs",
		},
	}
	finished := []SubagentProgress{
		{Name: "frugal-heron", Alias: "readme", State: "done", IsTimed: true, Duration: time.Minute, Model: "Claude Haiku@med", Intent: "Reading the readme"},
		{Name: "frugal-wren", State: "failed", IsTimed: true, Duration: 3 * time.Second, Model: "DeepSeek V4.1 Flash@max", Intent: "Counting the TODOs"},
		{Name: "frugal-ibis", State: "stopped", IsTimed: true, Duration: 2 * time.Minute, Model: "Claude Haiku@med", Intent: "Watching the build"},
	}
	restored := []SubagentProgress{
		{Name: "frugal-newt", State: "done", Model: "Claude Haiku", Intent: "Reading the parser"},
		{Name: "frugal-toad", State: "ended", Model: "DeepSeek V4.1 Flash", Intent: "Watching the logs"},
	}
	var many []SubagentProgress
	for index := range 13 {
		state := []string{"done", "done", "failed", "stopped"}[index%4]
		many = append(many, SubagentProgress{
			Name:     fmt.Sprintf("frugal-%02d", index),
			State:    state,
			IsTimed:  true,
			Duration: time.Duration(index+1) * time.Second,
			Model:    "Claude Haiku@med",
			Intent:   fmt.Sprintf("Doing task %d", index),
		})
	}
	registry := func(progress []SubagentProgress) slash.Registry {
		return newCommandRegistry(t, commandEnvironment{subagents: Subagents{
			Progress:     func() []SubagentProgress { return progress },
			Conversation: fixtureConversation(progress),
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
		if context.view == nil {
			fmt.Fprintf(&result, "%s%s\n", heading, renderCommandFeedback(context, run.columns))
			continue
		}
		fmt.Fprintf(&result, "%s%s\n", heading, styledDialogScreen(t, overlay.New(context.view), run.columns, lines))
	}
	golden.Assert(t, "subagents.txt", result.String())
}

func TestGoldenSubagentsDialogMovesBetweenTheListAndTheChat(t *testing.T) {
	const lines = 16
	progress := []SubagentProgress{
		{
			Name:     "frugal-otter",
			Alias:    "parser",
			State:    "running",
			IsLive:   true,
			IsTimed:  true,
			Duration: 90 * time.Second,
			Intent:   "Finding where the parser lives",
		},
		{Name: "frugal-lynx", State: "running", IsLive: true, IsTimed: true, Duration: 4 * time.Second},
		{Name: "frugal-heron", State: "done", IsTimed: true, Duration: time.Minute},
		{Name: "frugal-wren", State: "failed", IsTimed: true, Duration: 3 * time.Second},
	}
	registry := newCommandRegistry(t, commandEnvironment{subagents: Subagents{
		Progress:     func() []SubagentProgress { return progress },
		Conversation: fixtureConversation(progress),
	}})
	var result strings.Builder
	for _, columns := range []int{120, 60} {
		dialog := overlay.New(dialogForCommand(t, registry, "/subs"))
		for _, step := range []struct {
			label    string
			keypress key.Key
		}{
			{"open on the newest running child", key.Key{Code: key.Unknown}},
			{"up chooses the child above", key.Key{Code: key.Up}},
			{"enter reads its chat", key.Key{Code: key.Enter}},
			{"up scrolls the chat", key.Key{Code: key.Up}},
			{"escape returns to the list", key.Key{Code: key.Escape}},
			{"end chooses a child whose chat is gone", key.Key{Code: key.End}},
			{"up chooses the finished child above", key.Key{Code: key.Up}},
			{"up crosses into the running group", key.Key{Code: key.Up}},
		} {
			if dialog.Apply(step.keypress) {
				t.Fatalf("%s closed the dialog", step.label)
			}
			fmt.Fprintf(&result, "=== %s (%d columns) ===\n%s\n", step.label, columns, dialogScreen(t, dialog, columns, lines))
		}
		if !dialog.Apply(key.Key{Code: key.Rune, Value: 'q'}) {
			t.Fatalf("q left the dialog open at %d columns", columns)
		}
	}
	golden.Assert(t, "subagents-navigation.txt", result.String())
}

func TestGoldenASubagentChatHeadBreaksBetweenItsParts(t *testing.T) {
	const lines = 16
	progress := []SubagentProgress{{
		Name:     "frugal-otter",
		State:    "running",
		IsLive:   true,
		IsTimed:  true,
		Duration: 3 * time.Minute,
		Model:    "explorer (Claude Haiku@med)",
		Intent:   "Surveying the tool's interfaces and commands",
	}}
	registry := newCommandRegistry(t, commandEnvironment{subagents: Subagents{
		Progress:     func() []SubagentProgress { return progress },
		Conversation: fixtureConversation(progress),
	}})
	var result strings.Builder
	for _, run := range []struct {
		label   string
		columns int
	}{
		{"the intent stands above a gap and the status row", 160},
		{"the same beside a narrower list", 120},
		{"the same once the chat takes the whole dialog", 80},
		{"an intent wider than a row wraps above the gap", 56},
		{"the model takes a row of its own as well", 40},
	} {
		dialog := overlay.New(dialogForCommand(t, registry, "/subs"))
		if dialog.Apply(key.Key{Code: key.Enter}) {
			t.Fatalf("enter closed the dialog at %d columns", run.columns)
		}
		fmt.Fprintf(&result, "=== %s (%d columns) ===\n%s\n", run.label, run.columns, dialogScreen(t, dialog, run.columns, lines))
	}
	golden.Assert(t, "subagent-head.txt", result.String())
}

func TestGoldenTasksDialogMovesBetweenTheListAndTheOutput(t *testing.T) {
	const lines = 16
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().Add(-time.Minute)
		listing := []tasks.Snapshot{
			{ID: "build", ToolName: "bash", State: tasks.Running, StartedAt: start, Invocation: bashInvocation("just build")},
			{
				ID:         "docs",
				ToolName:   "bash",
				State:      tasks.Running,
				StartedAt:  start,
				Run:        2,
				Invocation: bashInvocation("just docs"),
				Previous: []tasks.RunOutcome{{
					Run:        1,
					State:      tasks.Done,
					Output:     "served the docs\n",
					Invocation: bashInvocation("just docs --draft"),
					StartedAt:  start,
					EndedAt:    start.Add(2 * time.Second),
				}},
			},
			{
				ID:         "check",
				ToolName:   "bash",
				State:      tasks.Failed,
				StartedAt:  start,
				EndedAt:    start.Add(3 * time.Second),
				Failure:    "exit status 1",
				Invocation: bashInvocation("just check"),
			},
		}
		managedTasks, _ := fixtureTasks()
		managedTasks = withListing(managedTasks, func() []tasks.Snapshot { return listing })
		managedTasks.Output = func(name string) (tasks.Snapshot, error) {
			for _, snapshot := range listing {
				if snapshot.ID != name {
					continue
				}
				var output strings.Builder
				for line := range 20 {
					fmt.Fprintf(&output, "%s line %d\n", name, line+1)
				}
				snapshot.Output = output.String()
				return snapshot, nil
			}
			return tasks.Snapshot{}, errors.New("no task named " + name)
		}
		registry := newCommandRegistry(t, commandEnvironment{tasks: managedTasks})
		var result strings.Builder
		for _, columns := range []int{120, 60} {
			dialog := overlay.New(dialogForCommand(t, registry, "/tools"))
			for _, step := range []struct {
				label    string
				keypress key.Key
			}{
				{"open on the newest running task", key.Key{Code: key.Unknown}},
				{"enter reads its output", key.Key{Code: key.Enter}},
				{"escape returns to the list", key.Key{Code: key.Escape}},
				{"up chooses the task above", key.Key{Code: key.Up}},
				{"end chooses the earlier run of docs", key.Key{Code: key.End}},
				{"up chooses the finished task", key.Key{Code: key.Up}},
			} {
				if dialog.Apply(step.keypress) {
					t.Fatalf("%s closed the dialog", step.label)
				}
				fmt.Fprintf(&result, "=== %s (%d columns) ===\n%s\n", step.label, columns, dialogScreen(t, dialog, columns, lines))
			}
			if !dialog.Apply(key.Key{Code: key.Rune, Value: 'q'}) {
				t.Fatalf("q left the dialog open at %d columns", columns)
			}
		}
		golden.Assert(t, "tasks-navigation.txt", result.String())
	})
}

var toolCallsStart = time.Date(2026, time.March, 18, 12, 0, 0, 0, time.UTC)

func fixtureToolCalls() []ToolCall {
	return []ToolCall{
		{
			Number:  1,
			Request: agent.Event{Kind: agent.ToolCallRequestEvent, ID: "call-1", Name: "read", Arguments: `{"path":"main.go"}`},
			Result: &agent.Event{
				Kind:       agent.ToolCallResultEvent,
				ID:         "call-1",
				Status:     agent.SuccessStatus,
				Took:       2 * time.Second,
				Text:       "package main\n\nfunc main() {}\n",
				RecordedAt: toolCallsStart.Add(2 * time.Second),
			},
		},
		{
			Number:  2,
			Request: agent.Event{Kind: agent.ToolCallRequestEvent, ID: "call-2", Name: "edit", Arguments: `{"path":"main.go","old":"func main() {}","new":"func main() {\n\tprintln(\"<hi>\")\n}"}`},
			Result: &agent.Event{
				Kind:       agent.ToolCallResultEvent,
				ID:         "call-2",
				Status:     agent.ErrorStatus,
				Reason:     "the old text is not in main.go",
				Text:       "the old text is not in main.go",
				RecordedAt: toolCallsStart.Add(6 * time.Second),
			},
		},
		{
			Number:  3,
			Request: agent.Event{Kind: agent.ToolCallRequestEvent, ID: "call-3", Name: "write", Arguments: `{"path":"notes.txt","content":"one\ntwo\n"}`},
		},
	}
}

func TestGoldenTasksAndToolCallsShareOneList(t *testing.T) {
	const lines = 16
	managedTasks, _ := fixtureTasks()
	managedTasks = withListing(managedTasks, func() []tasks.Snapshot {
		return []tasks.Snapshot{
			{
				ID:         "build",
				ToolName:   "bash",
				State:      tasks.Done,
				StartedAt:  toolCallsStart.Add(time.Second),
				EndedAt:    toolCallsStart.Add(4 * time.Second),
				Invocation: bashInvocation("just build"),
				Output:     "built\n",
			},
			{ID: "docs", ToolName: "bash", State: tasks.Running, Invocation: bashInvocation("just docs"), Output: "serving the docs\n"},
		}
	})
	managedTasks.Calls = fixtureToolCalls
	registry := newCommandRegistry(t, commandEnvironment{tasks: managedTasks})
	var result strings.Builder
	for _, columns := range []int{120, 60} {
		dialog := overlay.New(dialogForCommand(t, registry, "/tools"))
		for _, step := range []struct {
			label    string
			keypress key.Key
		}{
			{"open on the running call", key.Key{Code: key.Unknown}},
			{"up chooses the running task", key.Key{Code: key.Up}},
			{"end chooses the call that finished first", key.Key{Code: key.End}},
			{"up chooses the task that finished after it", key.Key{Code: key.Up}},
			{"up chooses the call that finished last", key.Key{Code: key.Up}},
			{"enter reads its arguments and reason", key.Key{Code: key.Enter}},
			{"escape returns to the list", key.Key{Code: key.Escape}},
		} {
			if dialog.Apply(step.keypress) {
				t.Fatalf("%s closed the dialog", step.label)
			}
			fmt.Fprintf(&result, "=== %s (%d columns) ===\n%s\n", step.label, columns, dialogScreen(t, dialog, columns, lines))
		}
		if !dialog.Apply(key.Key{Code: key.Rune, Value: 'q'}) {
			t.Fatalf("q left the dialog open at %d columns", columns)
		}
	}
	golden.Assert(t, "tools-navigation.txt", result.String())
}

func TestGoldenToolsDialogShowsEachOutcome(t *testing.T) {
	const columns, lines = 100, 14
	calls := map[string]ToolCall{
		"stopped before it ran": {
			Request: agent.Event{Name: "read", Arguments: `{"path":"main.go"}`},
			Result:  &agent.Event{Status: agent.CancelledStatus},
		},
		"arguments that are not JSON": {
			Request: agent.Event{Name: "write", Arguments: `{"path":"notes.txt","content":"one`},
			Result:  &agent.Event{Status: agent.ErrorStatus, Text: "could not parse the arguments"},
		},
		"escaped markup and backslashes": {
			Request: agent.Event{Name: "edit", Arguments: `{"path":"a.html","old":"\\u003cb\\u003e \u003cb\u003e","new":"\u0026amp; C:\\dir"}`},
			Result:  &agent.Event{Status: agent.SuccessStatus, Text: "edited a.html"},
		},
		"control characters in the output": {
			Request: agent.Event{Name: "read", Arguments: `{"path":"log.txt"}`},
			Result:  &agent.Event{Status: agent.SuccessStatus, Text: "one\r\n\ttwo \x1b[31mred\x1b[0m\x07\n\x1b]0;title\x07three\x00\n"},
		},
		"a tool that is gone": {
			Request: agent.Event{Name: "weather", Arguments: ""},
			Result:  &agent.Event{Status: agent.ErrorStatus, Text: "there is no tool called \"weather\""},
		},
	}
	names := slices.Sorted(maps.Keys(calls))
	var result strings.Builder
	for _, name := range names {
		managedTasks, _ := fixtureTasks()
		managedTasks = withListing(managedTasks, func() []tasks.Snapshot { return nil })
		managedTasks.Calls = func() []ToolCall { return []ToolCall{calls[name]} }
		registry := newCommandRegistry(t, commandEnvironment{tasks: managedTasks})
		dialog := overlay.New(dialogForCommand(t, registry, "/tools"))
		fmt.Fprintf(&result, "=== %s ===\n%s\n", name, dialogScreen(t, dialog, columns, lines))
	}
	golden.Assert(t, "tools-outcomes.txt", result.String())
}

func TestGoldenTheToolsDialogSaysWhenItIsEmpty(t *testing.T) {
	managedTasks, _ := fixtureTasks()
	managedTasks = withListing(managedTasks, func() []tasks.Snapshot { return nil })
	registry := newCommandRegistry(t, commandEnvironment{tasks: managedTasks})
	dialog := overlay.New(dialogForCommand(t, registry, "/tools"))
	golden.Assert(t, "tools-empty.txt", dialogScreen(t, dialog, 80, 8)+"\n")
}

func dialogScreen(t *testing.T, dialog *overlay.Dialog, columns int, lines int) string {
	t.Helper()
	screen := vt.New(columns, lines)
	if err := screen.Play(dialog.RenderFrame(columns, lines)); err != nil {
		t.Fatal(err)
	}
	return strings.Join(screen.OnScreen(), "\n")
}

func styledDialogScreen(t *testing.T, dialog *overlay.Dialog, columns int, lines int) string {
	t.Helper()
	screen := vt.New(columns, lines)
	if err := screen.Play(dialog.RenderFrame(columns, lines)); err != nil {
		t.Fatal(err)
	}
	return strings.Join(screen.RenderStyledOnScreen(), "\n")
}

func TestGoldenCommandDialogs(t *testing.T) {
	const columns, lines = 70, 12
	environment := fixtureEnvironment(t)
	environment.getContextSources = func() ContextSources {
		return ContextSources{
			SystemPrompt: "A sample prompt.",
			SystemSources: []contextsource.Source{
				{Kind: contextsource.EnvironmentInstructions, EstimatedTokens: 12_000},
				{Path: "/config/SYSTEM.md", EstimatedTokens: 500},
			},
		}
	}
	environment.tasks = withListing(environment.tasks, func() []tasks.Snapshot {
		return []tasks.Snapshot{{ID: "check", ToolName: "bash", State: tasks.Queued, Invocation: bashInvocation("just check")}}
	})
	registry := newCommandRegistryWithSnippets(t, environment, fixtureSnippets())
	var output strings.Builder
	for _, command := range []string{
		"/ctx",
		"/help",
		"/grants",
		"/info",
		"/tools",
		"/subs",
		"//help",
	} {
		content := dialogForCommand(t, registry, command)
		screen := vt.New(columns, lines)
		if err := screen.Play(overlay.New(content).RenderFrame(columns, lines)); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&output, "=== %s ===\n%s\n", command, strings.Join(screen.OnScreen(), "\n"))
	}
	golden.Assert(t, "dialogs.txt", strings.TrimRight(output.String(), "\n")+"\n")
}

func TestGoldenContextDialog(t *testing.T) {
	const lines = 16
	everyCategory := ContextSources{
		SystemSources: []contextsource.Source{
			{Kind: contextsource.EnvironmentInstructions, EstimatedTokens: 12_000},
			{Kind: contextsource.ModelGuidance, EstimatedTokens: 1_800},
			{Path: "/config/SYSTEM.md", EstimatedTokens: 2_000},
			{Kind: contextsource.ToolDefinitions, Count: 12, EstimatedTokens: 300},
		},
		ProjectSources: []contextsource.Source{{
			Path:            "/workspace/a/deeply/nested/project/AGENTS.local.md",
			EstimatedTokens: 4_000,
		}},
		SessionSources: []contextsource.Source{
			{Kind: contextsource.SkillDefinitions, Count: 29, EstimatedTokens: 300},
			{Path: "/config/skills/golang/SKILL.md", EstimatedTokens: 1_000},
		},
		Texts: map[string]string{
			string(contextsource.EnvironmentInstructions):        "# Environment\n\n- You run inside the \"oh\" agent environment",
			string(contextsource.ModelGuidance):                  "# Model Guidance\n\n- Every other instruction takes precedence",
			"/config/SYSTEM.md":                                  "# General\n\n- You are a British animal.",
			string(contextsource.ToolDefinitions):                "[\n  {\n    \"name\": \"read\"\n  }\n]",
			"/workspace/a/deeply/nested/project/AGENTS.local.md": "# Rules\n\n- Use terse commit messages.",
			string(contextsource.SkillDefinitions):               "# Skills\n\n<available_skills>\n</available_skills>",
			"/config/skills/golang/SKILL.md":                     "---\nname: golang\n---\n\n# Go",
		},
		SystemPrompt: "# Environment\n\nKeep **this** as text, even when the line is wider than the window.",
	}
	var output strings.Builder
	for _, test := range []struct {
		label   string
		sources ContextSources
		columns int
	}{
		{label: "every context category", sources: everyCategory, columns: 120},
		{label: "every context category", sources: everyCategory, columns: 60},
		{
			label: "a source with no known text",
			sources: ContextSources{SystemSources: []contextsource.Source{
				{Kind: contextsource.EnvironmentInstructions, EstimatedTokens: 4_000},
			}},
			columns: 120,
		},
		{label: "prompt only", sources: ContextSources{SystemPrompt: "# Instructions\n\nKeep **this** as text."}, columns: 120},
		{label: "no context sources", columns: 70},
	} {
		registry := newCommandRegistry(t, commandEnvironment{
			getContextSources: func() ContextSources { return test.sources },
		})
		dialog := overlay.New(dialogForCommand(t, registry, "/ctx"))
		fmt.Fprintf(&output, "=== %s (%d columns) ===\n%s\n", test.label, test.columns, styledDialogScreen(t, dialog, test.columns, lines))
	}

	registry := newCommandRegistry(t, commandEnvironment{
		getContextSources: func() ContextSources { return everyCategory },
	})
	for _, columns := range []int{120, 60} {
		dialog := overlay.New(dialogForCommand(t, registry, "/ctx"))
		for _, step := range []struct {
			label    string
			keypress key.Key
		}{
			{"down chooses the guidance", key.Key{Code: key.Down}},
			{"down chooses the global instructions", key.Key{Code: key.Down}},
			{"down chooses the tools", key.Key{Code: key.Down}},
			{"down crosses into the project group", key.Key{Code: key.Down}},
			{"down crosses into the session group", key.Key{Code: key.Down}},
			{"down chooses a loaded skill", key.Key{Code: key.Down}},
			{"end chooses the system prompt", key.Key{Code: key.End}},
			{"enter reads the system prompt", key.Key{Code: key.Enter}},
			{"escape returns to the list", key.Key{Code: key.Escape}},
		} {
			if dialog.Apply(step.keypress) {
				t.Fatalf("%s closed the dialog", step.label)
			}
			fmt.Fprintf(&output, "=== %s (%d columns) ===\n%s\n", step.label, columns, dialogScreen(t, dialog, columns, lines))
		}
	}

	golden.Assert(t, "context.txt", output.String())
}

func TestEveryCommandIsDescribedInOneLowercaseSentence(t *testing.T) {
	commands := newCommandRegistryWithSnippets(t, fixtureEnvironment(t), nil)

	descriptions := map[string]string{}
	for _, prefix := range []string{"/", "//"} {
		for _, completion := range commands.ListCompletions(prefix) {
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
		return strings.Join(context.dialog.RenderRows(columns), "\n")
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
			Progress:     func() []SubagentProgress { return nil },
			Conversation: fixtureConversation(nil),
		},
		getCustomCapFlags: func() string { return "a" },
		getInfo: func() (document.Section, error) {
			var fields document.Section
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
	const columns, lines = 120, 16

	var output, styled strings.Builder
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
			currentCaps: caps.GetAll(),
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
			permanent: shell.ListSkillGrants(
				[]string{"/workspace/.agents/skills/review", "/skills/one", "/skills/two"},
				[]string{"/skills/one", "/skills/two"},
				caps.Read|caps.Shell,
			),
			currentCaps: caps.Read | caps.Shell,
		},
		{
			label: "shared skills without the shell",
			permanent: shell.ListSkillGrants(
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
			label: "writable workspace and denied paths",
			permanent: []shell.ScopedPathGrant{{
				Path:   "/workspace",
				Access: shell.ReadAccess | shell.WriteAccess,
				Kind:   shell.WorkspaceGrant,
			}},
			currentCaps: caps.Read | caps.Write,
			denyPatterns: []string{
				"/home/example/.ssh", "/home/example/.gnupg", "/home/example/.claude/.credentials.json",
				"/home/example/.codex/auth.json", "/home/example/.config/chromium/Default/Cookies",
			},
		},
		{
			label: "yolo",
			permanent: []shell.ScopedPathGrant{
				{Path: "/", Access: shell.ReadAccess | shell.ExecAccess | shell.WriteAccess, Kind: shell.UnconfinedShellGrant},
				{
					Path:   "/workspace",
					Access: shell.ReadAccess | shell.ExecAccess | shell.WriteAccess,
					Kind:   shell.WorkspaceGrant,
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
		pathGrants.DeniedPaths = test.denyPatterns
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
		dialog := overlay.New(dialogForCommand(t, commands, "/grants"))
		fmt.Fprintf(&output, "=== %s ===\n%s\n", test.label, dialogScreen(t, dialog, columns, lines))
		fmt.Fprintf(&styled, "=== %s ===\n%s\n", test.label, styledDialogScreen(t, dialog, columns, lines))
		if test.label != "effective paths and ports" {
			continue
		}
		for _, step := range []string{"config", "config + temporary", "temporary", "first port", "second port"} {
			if dialog.Apply(key.Key{Code: key.Down}) {
				t.Fatalf("down to the %s closed the dialog", step)
			}
			fmt.Fprintf(&output, "=== down chooses the %s ===\n%s\n", step, dialogScreen(t, dialog, columns, lines))
		}
	}
	golden.Assert(t, "grants.txt", output.String())
	golden.Assert(t, "grants.ansi", strutil.ShowEscapes(styled.String()))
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

	golden.Assert(t, "snippet-help.txt", output.String())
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

	golden.Assert(t, "snippet-expansion.txt", output.String())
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
				Output:     "The output of " + name + ".\n",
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
				Output:       "The output of " + name + ".\n",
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
			{
				label: "running tasks",
				listing: []tasks.Snapshot{
					liveTask("build", "GOCACHE=/tmp/cache just build && echo done"),
					liveTask("docs", "python3 -m http.server 8080\n  --bind localhost"),
				},
			},
			{
				label: "finished tasks only",
				listing: []tasks.Snapshot{
					finishedTask("build", "just build"),
					failedTask("docs", "just docs"),
					timedOutTask("slow", "just soak"),
					stoppedTask("witness", "python3 /tmp/model-witness.py"),
				},
			},
			{
				label: "queued and timed out",
				listing: []tasks.Snapshot{
					queuedTask("third", "just check"),
					stoppingTask,
					timedOutTask("slow", "just soak"),
				},
			},
			{
				label: "respawning tasks",
				listing: []tasks.Snapshot{
					respawningTask("watch"),
					stoppedRespawningTask("serve"),
					spentRespawningTask("check"),
				},
			},
		} {
			managedTasks, _ := fixtureTasks()
			managedTasks = withListing(managedTasks, func() []tasks.Snapshot { return test.listing })

			context, err := openTools(t, managedTasks)
			if err != nil {
				t.Fatal(err)
			}

			if context.view == nil {
				t.Fatal("/tools did not open a dialog")
			}
			for _, columns := range []int{120, 60, 30} {
				screen := dialogScreen(t, overlay.New(context.view), columns, 12)
				for rowNumber, row := range strings.Split(screen, "\n") {
					if rowColumns := width.Of(row); rowColumns > columns {
						t.Errorf("%s row %d uses %d columns, want at most %d", test.label, rowNumber, rowColumns, columns)
					}
				}
				fmt.Fprintf(&output, "=== %s (%d columns) ===\n%s\n", test.label, columns, screen)
			}
		}

		golden.Assert(t, "task-listing.txt", output.String())
	})
}

func TestGoldenTaskOutputMatchesGolden(t *testing.T) {
	const taskOutputColumns, taskOutputLines = 60, 6
	var output strings.Builder
	for _, test := range []struct {
		label    string
		snapshot tasks.Snapshot
	}{
		{label: "with output", snapshot: tasks.Snapshot{ID: "build", State: tasks.Done, Output: "built successfully\n"}},
		{label: "without output", snapshot: tasks.Snapshot{ID: "build", State: tasks.Done, Output: " \n\t"}},
		{
			label: "failed without output",
			snapshot: tasks.Snapshot{
				ID:      "build",
				State:   tasks.Failed,
				Failure: "note: SIGKILL stopped the command.",
			},
		},
		{
			label: "from a respawned run",
			snapshot: tasks.Snapshot{
				ID:     "watch",
				State:  tasks.Stopped,
				Run:    4,
				Output: "built in 3s\n",
			},
		},
		{
			label: "after the respawn limit",
			snapshot: tasks.Snapshot{
				ID:                    "watch",
				State:                 tasks.Done,
				Run:                   tasks.QuickRunsTolerated,
				IsRespawnLimitReached: true,
			},
		},
		{
			label: "waiting for user approval",
			snapshot: tasks.Snapshot{
				ID:               "watch",
				State:            tasks.Running,
				Run:              1,
				IsWaitingForUser: true,
			},
		},
		{
			label: "with earlier runs",
			snapshot: tasks.Snapshot{
				ID:           "watch",
				State:        tasks.Running,
				Run:          3,
				IsRespawning: true,
				Previous: []tasks.RunOutcome{
					{Run: 1, State: tasks.Failed, Failure: "the command exited with status 1", Output: "crash: port in use\n"},
					{Run: 2, State: tasks.Done},
				},
			},
		},
	} {
		managedTasks, _ := fixtureTasks()
		managedTasks.Output = func(string) (tasks.Snapshot, error) { return test.snapshot, nil }
		content, err := managedTasks.buildOutputDialog("build")
		if err != nil {
			t.Fatal(err)
		}
		dialog := overlay.New(document.New(content))
		fmt.Fprintf(&output, "=== %s ===\n%s\n", test.label, dialogScreen(t, dialog, taskOutputColumns, taskOutputLines))
		for _, previous := range test.snapshot.Previous {
			content, err := managedTasks.buildOutputDialog(formatRunKey("build", previous.Run))
			if err != nil {
				t.Fatal(err)
			}
			dialog := overlay.New(document.New(content))
			fmt.Fprintf(&output, "=== %s (run %d) ===\n%s\n", test.label, previous.Run, dialogScreen(t, dialog, taskOutputColumns, taskOutputLines))
		}
	}

	golden.Assert(t, "task-output.txt", output.String())
}

func TestGoldenTaskOutputBeginsWithItsCommand(t *testing.T) {
	const lines = 12
	describeFind := func(agent.Event) call.Label {
		return call.BuildLabelForRendering(tool.CallRendering{Kind: "find", Subject: "**/*.go", Qualifier: "in pkg/toolbox"})
	}
	var output strings.Builder
	for _, test := range []struct {
		label    string
		snapshot tasks.Snapshot
		describe func(agent.Event) call.Label
	}{
		{
			label: "a chain",
			snapshot: tasks.Snapshot{
				ID:         "build",
				State:      tasks.Done,
				Output:     "built successfully\n",
				Invocation: bashInvocationWithIntent("cd docs && just build --release || just clean; echo done", "Building the release docs for the next tag"),
			},
		},
		{
			label: "a long command",
			snapshot: tasks.Snapshot{
				ID:         "watch",
				State:      tasks.Running,
				Output:     "Watches established.\n",
				Invocation: bashInvocation("inotifywait --recursive --exclude '(^|/)\\.git(/|$)' -e close_write,moved_to,create,delete /workspace; sleep 2"),
			},
		},
		{
			label: "a long pipeline in a chain",
			snapshot: tasks.Snapshot{
				ID:         "errors",
				State:      tasks.Done,
				Output:     "3 errors\n",
				Invocation: bashInvocation("cd /var/log && journalctl --since today | grep -E 'error|warning' | sort -u && echo done"),
			},
		},
		{
			label: "a script",
			snapshot: tasks.Snapshot{
				ID:         "note",
				State:      tasks.Done,
				Invocation: bashInvocation("cd /tmp\ncat <<EOF > note.txt\n\tbody\nEOF"),
			},
		},
		{
			label:    "another tool",
			describe: describeFind,
			snapshot: tasks.Snapshot{
				ID:         "find",
				ToolName:   "find",
				State:      tasks.Done,
				Output:     "pkg/toolbox/bash/bash.go\n",
				Invocation: &tasks.Invocation{Arguments: `{"pattern":"**/*.go","path":"pkg/toolbox"}`},
			},
		},
		{
			label: "earlier runs",
			snapshot: tasks.Snapshot{
				ID:         "serve",
				State:      tasks.Running,
				Run:        2,
				Output:     "listening\n",
				Invocation: bashInvocation("just serve"),
				Previous:   []tasks.RunOutcome{{Run: 1, State: tasks.Failed, Failure: "exit status 1", Output: "port in use\n"}},
			},
		},
		{
			label: "an earlier run of another command",
			snapshot: tasks.Snapshot{
				ID:         "serve",
				State:      tasks.Running,
				Run:        2,
				Output:     "listening\n",
				Invocation: bashInvocation("just serve --port 8001"),
				Previous: []tasks.RunOutcome{{
					Run:        1,
					State:      tasks.Failed,
					Failure:    "exit status 1",
					Output:     "port in use\n",
					Invocation: bashInvocation("just serve"),
				}},
			},
		},
	} {
		managedTasks, _ := fixtureTasks()
		managedTasks.Output = func(string) (tasks.Snapshot, error) { return test.snapshot, nil }
		if test.describe != nil {
			managedTasks.DescribeCall = test.describe
		}
		for _, columns := range []int{60, 32} {
			content, err := managedTasks.buildOutputDialog(test.snapshot.ID)
			if err != nil {
				t.Fatal(err)
			}
			dialog := overlay.New(document.New(content))
			fmt.Fprintf(&output, "=== %s (%d columns) ===\n%s\n", test.label, columns, dialogScreen(t, dialog, columns, lines))
			for _, previous := range test.snapshot.Previous {
				content, err := managedTasks.buildOutputDialog(formatRunKey(test.snapshot.ID, previous.Run))
				if err != nil {
					t.Fatal(err)
				}
				dialog := overlay.New(document.New(content))
				fmt.Fprintf(&output, "=== %s, run %d (%d columns) ===\n%s\n", test.label, previous.Run, columns, dialogScreen(t, dialog, columns, lines))
			}
		}
	}
	managedTasks, _ := fixtureTasks()
	managedTasks.Output = func(string) (tasks.Snapshot, error) {
		return tasks.Snapshot{ID: "build", State: tasks.Done, Output: "built\n", Invocation: bashInvocation("cd docs && just build")}, nil
	}
	content, err := managedTasks.buildOutputDialog("build")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&output, "=== styled ===\n%s\n", styledDialogScreen(t, overlay.New(document.New(content)), 40, 6))
	fmt.Fprintf(&output, "=== styled, pinned ===\n%s\n", styledDialogScreen(t, overlay.New(document.New(content)), 40, 10))

	golden.Assert(t, "task-output-command.txt", output.String())
}

type helpContext struct {
	notice string
}

func (self *helpContext) Emit(agent.Event) {}
func (self *helpContext) Send(string)      {}
func (self *helpContext) OpenDialog(content overlay.Content) {
	if dialog, isDocument := content.(*document.View); isDocument {
		self.notice = strings.Join(dialog.GetContent().RenderRows(0), "\n")
	}
}

func (self *helpContext) ShowNotice(text string) {
	self.notice = text
}

func (self *helpContext) ShowNoticeIndented(text string, _ int) {
	self.notice = text
}

func (self *helpContext) ShowNoticeListing(text string) {
	self.notice = text
}

func (self *helpContext) ShowPlainNotice(text string) {
	self.notice = text
}

func (self *helpContext) ShowPlainNoticeIndented(text string, _ int) {
	self.notice = text
}

func (self *helpContext) ShowPlainNoticeListing(text string) {
	self.notice = text
}

func (self *helpContext) ShowSuccess(string) {}

type promptContext struct {
	sent string
}

func (self *promptContext) Emit(agent.Event) {}
func (self *promptContext) Send(prompt string) {
	self.sent = prompt
}
func (self *promptContext) OpenDialog(overlay.Content)          {}
func (self *promptContext) ShowNotice(string)                   {}
func (self *promptContext) ShowNoticeIndented(string, int)      {}
func (self *promptContext) ShowNoticeListing(string)            {}
func (self *promptContext) ShowPlainNotice(string)              {}
func (self *promptContext) ShowPlainNoticeIndented(string, int) {}
func (self *promptContext) ShowPlainNoticeListing(string)       {}
func (self *promptContext) ShowSuccess(string)                  {}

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
	golden.Assert(t, "info.txt", renderCommandFeedback(context, 80)+"\n")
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
	golden.Assert(t, "help.txt", style.Strip(context.notice)+"\n")
	golden.Assert(t, "help.ansi", strutil.ShowEscapes(context.notice)+"\n")
}
