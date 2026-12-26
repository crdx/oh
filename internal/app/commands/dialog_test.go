package commands

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/snippets"
	"crdx.org/oh/internal/app/vt"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

const taskOutputLabel = "task output "

func taskOutputContent(t *testing.T, managedTasks Tasks, name string) overlay.Content {
	t.Helper()
	return document.LoadLive(func() (document.Content, error) { return managedTasks.buildOutputDialog(name) })
}

func openDialog(t *testing.T, environment commandEnvironment, registry slash.Registry, command string) overlay.Content {
	t.Helper()
	if name, isTaskOutput := strings.CutPrefix(command, taskOutputLabel); isTaskOutput {
		return taskOutputContent(t, environment.tasks, name)
	}
	return dialogForCommand(t, registry, command)
}

func dialogForCommand(t *testing.T, registry slash.Registry, command string) overlay.Content {
	t.Helper()
	invocation, found := registry.Find(command)
	if !found {
		t.Fatalf("missing %s", command)
	}
	context := newCommandTestContext(t)
	if err := invocation.Command.Run(context, invocation.Arguments); err != nil {
		t.Fatal(err)
	}
	if context.view == nil {
		t.Fatalf("%s did not open a dialog", command)
	}
	if len(context.events) != 0 || context.success != "" {
		t.Fatalf("%s emitted a conversation event or a confirmation", command)
	}
	return context.view
}

func TestGoldenDialogPages(t *testing.T) {
	environment := fixtureEnvironment(t)
	definitions := fixtureSnippets()
	var output strings.Builder
	record := func(command string) {
		t.Helper()
		registry := newCommandRegistryWithSnippets(t, environment, definitions)
		content := openDialog(t, environment, registry, command)
		fmt.Fprintf(&output, "=== %s ===\n", command)
		recordDialogPages(t, &output, content)
	}

	const systemPrompt = "# Environment\n\n- A wide character: 木.\n- A tab:\tindented.\n\n# Model Guidance\n\n" +
		"Preserve **all** of the `literal` marks.\n\n# Project Context\n\n" +
		"A long instruction that wraps across the narrower window.\n\n<available_skills>\n</available_skills>"

	environment.getContextSources = func() ContextSources {
		return ContextSources{
			SystemPrompt: systemPrompt,
			SystemSources: []contextsource.Source{
				{Kind: contextsource.EnvironmentInstructions, EstimatedTokens: 12_000},
				{Kind: contextsource.ModelGuidance, EstimatedTokens: 1_800},
				{Kind: contextsource.ToolDefinitions, Count: 12, EstimatedTokens: 500},
			},
			ProjectSources: []contextsource.Source{{Path: "/workspace/AGENTS.md", EstimatedTokens: 300}},
			SessionSources: []contextsource.Source{
				{Kind: contextsource.SkillDefinitions, Count: 4, EstimatedTokens: 200},
				{Path: "/config/skills/garden/SKILL.md", EstimatedTokens: 400},
			},
			Texts: map[string]string{string(contextsource.EnvironmentInstructions): systemPrompt},
		}
	}
	record("/ctx")

	record("/help")

	environment.pathGrants.GetCurrent = func() []pathgrant.Grant {
		return []pathgrant.Grant{
			{Path: "/reference/one", Access: pathgrant.ReadAccess},
			{Path: "/reference/two with a long path that needs another line", Access: pathgrant.ReadAccess},
			{Path: "/work/notes", Access: pathgrant.ReadAccess | pathgrant.WriteAccess},
		}
	}
	environment.pathGrants.DeniedPaths = []string{"/home/example/.ssh", "/home/example/.gnupg"}
	record("/grants")

	environment.getInfo = func() (document.Section, error) {
		return document.Section{Rows: [][]string{
			{"active-model", "Example"},
			{"cache-usage", "90%"},
			{"context-usage", "12%"},
			{"fast-mode", "·"},
			{"git-branch", "main"},
			{"mode-toggle", "rxw"},
			{"session-name", "tame-impala"},
			{"turn-count", "#3"},
			{"workspace-dir", "garden"},
			{"(empty)", "approvals, forwards, grants, scroll-overflow, subscription-usage, tasks"},
		}}, nil
	}
	record("/info")

	environment.tasks = withListing(environment.tasks, func() []tasks.Snapshot {
		var listing []tasks.Snapshot
		for i := range 12 {
			listing = append(listing, tasks.Snapshot{
				ID:         fmt.Sprintf("build-%d", i+1),
				ToolName:   "bash",
				State:      tasks.Queued,
				Invocation: bashInvocation("just check"),
			})
		}
		return listing
	})
	record("/tasks")

	environment.subagents.Progress = func() []SubagentProgress {
		children := []SubagentProgress{{Name: "calm-wren", State: "running", IsLive: true}}
		for i := range 12 {
			children = append(children, SubagentProgress{
				Name:  fmt.Sprintf("swift-%02d", i+1),
				State: "done",
			})
		}
		return children
	}
	record("/subs")

	for i := range 8 {
		definitions[fmt.Sprintf("check-%d", i+1)] = snippets.Definition{Prompt: "Run checks", Description: "Check the package and report the result."}
	}
	record("//help")

	environment.tasks.Output = func(name string) (tasks.Snapshot, error) {
		return tasks.Snapshot{
			ID:           name,
			Run:          3,
			State:        tasks.Running,
			IsRespawning: true,
			StartedAt:    time.Now().Add(-5 * time.Second),
			Previous: []tasks.RunOutcome{
				{Run: 1, State: tasks.Failed, Failure: "exit status 1", Output: "exit(1):\nfailed to open input\n"},
				{Run: 2, State: tasks.Done, Output: "processed two files\n"},
			},
			Output: "\x1b[2JReading files\n\tfirst\n\tsecond\n\nA longer line of output that wraps across the narrow window.\nStill watching.\n",
		}, nil
	}
	synctest.Test(t, func(*testing.T) { record(taskOutputLabel + "watch") })

	golden.Assert(t, "dialog-pages.txt", output.String())
}

func recordDialogPages(t *testing.T, output *strings.Builder, content overlay.Content) {
	t.Helper()

	const columns, lines, narrow = 96, 8, 52
	dialog := overlay.New(content)
	capture := func(label string, room int) {
		t.Helper()
		screen := vt.New(room, lines)
		if err := screen.Play(dialog.RenderFrame(room, lines)); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(output, "--- %s / %d columns ---\n%s\n", label, room, strings.Join(screen.OnScreen(), "\n"))
	}
	capture("open", columns)
	if page, isDocument := content.(*document.View); isDocument && page.GetContent().StartAtBottom {
		dialog.Apply(key.Key{Code: key.Home})
		capture("home before paging", columns)
	}
	dialog.Apply(key.Key{Code: key.PageDown})
	capture("page down", columns)
	capture("narrower", narrow)
	dialog.Apply(key.Key{Code: key.End})
	capture("end", narrow)
	dialog.Apply(key.Key{Code: key.Home})
	capture("home", narrow)
}

func TestGoldenEmptyAndPrintedDialogs(t *testing.T) {
	const columns, lines = 58, 7
	var output strings.Builder
	environment := fixtureEnvironment(t)
	environment.pathGrants, _ = fixturePathGrants()
	environment.forwards, _ = fixturePortGrants()
	environment.tasks.List = func() []tasks.Snapshot { return nil }
	environment.tasks.Output = func(name string) (tasks.Snapshot, error) {
		return tasks.Snapshot{ID: name, State: tasks.Failed, Failure: "exit status 1", Output: " \n\t"}, nil
	}
	record := func(registry slash.Registry, command string) {
		t.Helper()
		content := openDialog(t, environment, registry, command)
		screen := vt.New(columns, lines)
		if err := screen.Play(overlay.New(content).RenderFrame(columns, lines)); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&output, "=== %s ===\n%s\n", command, strings.Join(screen.OnScreen(), "\n"))
	}
	empty := newCommandRegistryWithSnippets(t, environment, nil)
	for _, command := range []string{"/ctx", "/grants", "/tasks", taskOutputLabel + "silent", "/subs", "//help"} {
		record(empty, command)
	}
	environment.getContextSources = func() ContextSources {
		return ContextSources{
			SessionSources: []contextsource.Source{{Path: "/config/skills/notes/SKILL.md", EstimatedTokens: 20}},
			SystemPrompt:   "First line.\nLast line.",
		}
	}
	environment.tasks = withListing(environment.tasks, func() []tasks.Snapshot {
		return []tasks.Snapshot{{ID: "docs", ToolName: "bash", State: tasks.Queued, Invocation: bashInvocation("just docs")}}
	})
	populated := newCommandRegistryWithSnippets(t, environment, fixtureSnippets())
	for _, command := range []string{"/ctx", "/tasks", "//help"} {
		record(populated, command)
	}
	golden.Assert(t, "dialog-output.txt", output.String())
}

func TestDialogErrorsAndTaskStatusStayInline(t *testing.T) {
	environment := fixtureEnvironment(t)
	environment.getInfo = func() (document.Section, error) { return document.Section{}, errors.New("cannot load segments") }
	registry := newCommandRegistryWithSnippets(t, environment, fixtureSnippets())
	for _, command := range []string{
		"/ctx extra", "/help extra", "//help extra", "/info", "/grants other", "/tasks extra",
		"/subs all", "/subs other",
	} {
		invocation, found := registry.Find(command)
		if !found {
			t.Fatalf("missing %s", command)
		}
		context := newCommandTestContext(t)
		err := invocation.Command.Run(context, invocation.Arguments)
		if context.dialog != nil {
			t.Errorf("%s opened a dialog", command)
		}
		if err == nil {
			t.Errorf("%s should report a failure", command)
		}
	}
}

func TestSubagentsIncludeEveryFinishedChildOnce(t *testing.T) {
	environment := fixtureEnvironment(t)
	var children []SubagentProgress
	for index := range 32 {
		children = append(children, SubagentProgress{Name: fmt.Sprintf("calm-child%02d", index), State: "done"})
	}
	environment.subagents.Progress = func() []SubagentProgress { return children }
	registry := newCommandRegistry(t, environment)
	listing := dialogForCommand(t, registry, "/subs")
	for _, child := range children {
		if strings.Count(drawListing(listing), FormatSubagentLabel(child.Name, "")) != 1 {
			t.Errorf("expected one row for %s", child.Name)
		}
	}
	if completions := registry.ListCompletions("/subs "); len(completions) != 0 {
		t.Errorf("unexpected arguments for /subs: %v", completions)
	}
}

func TestASubagentSummaryPutsItsIntentAboveAGapAndItsStatus(t *testing.T) {
	progress := SubagentProgress{
		State:    "running",
		IsLive:   true,
		IsTimed:  true,
		Duration: 3 * time.Minute,
		Model:    "explorer (Claude Haiku@med)",
		Intent:   "Surveying the tool's interfaces and commands",
	}
	want := []string{"Surveying the tool's interfaces and commands", "", "3m ─ explorer (Claude Haiku@med)"}
	if got := progress.BuildSummary()(60); !slices.Equal(stripAll(got), want) {
		t.Errorf("got %q, want %q", stripAll(got), want)
	}
}

func stripAll(rows []string) []string {
	plain := make([]string, len(rows))
	for i, row := range rows {
		plain[i] = style.Strip(row)
	}
	return plain
}

func TestASubagentSummaryNamesItsModelAndIntent(t *testing.T) {
	cases := []struct {
		name     string
		progress SubagentProgress
		want     string
	}{
		{
			name: "a running child names its model and intent",
			progress: SubagentProgress{
				State:    "running",
				IsLive:   true,
				IsTimed:  true,
				Duration: 90 * time.Second,
				Model:    "Claude Haiku@med",
				Intent:   "Finding the parser",
			},
			want: "Finding the parser\n\n1m 30s ─ Claude Haiku@med",
		},
		{
			name: "a finished child keeps its intent",
			progress: SubagentProgress{
				State:    "done",
				IsTimed:  true,
				Duration: time.Minute,
				Intent:   "Reading the readme",
			},
			want: "Reading the readme\n\n1m",
		},
		{
			name:     "an untimed child shows its intent alone",
			progress: SubagentProgress{State: "ended", Intent: "Watching the logs"},
			want:     "Watching the logs",
		},
		{
			name:     "an untimed child with nothing else to say says nothing",
			progress: SubagentProgress{State: "done"},
			want:     "",
		},
		{
			name:     "a blank intent is left out",
			progress: SubagentProgress{State: "failed", IsTimed: true, Duration: 3 * time.Second, Intent: " ", Failure: "it crashed"},
			want:     "✗ 3s ─ it crashed",
		},
	}
	for _, test := range cases {
		if got := style.Strip(strings.Join(test.progress.BuildSummary()(0), "\n")); got != test.want {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}
