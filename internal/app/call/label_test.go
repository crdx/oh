package call_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/bash"
	"crdx.org/oh/pkg/toolbox/task"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

func label() call.Label {
	return call.Label{Name: "grep", Subject: "hello", Qualifier: "in internal"}
}

func check(t *testing.T, room int, name string, subject string, qualifier string) {
	t.Helper()

	elidedLabel, _ := label().Elide(room).(call.Label)

	if elidedLabel.Name != name || elidedLabel.Subject != subject || elidedLabel.Qualifier != qualifier {
		t.Errorf(
			"in %d columns expected %q %q %q, got %q %q %q",
			room, name, subject, qualifier, elidedLabel.Name, elidedLabel.Subject, elidedLabel.Qualifier,
		)
	}
}

func TestALabelThatFitsIsLeftAlone(t *testing.T) {
	check(t, 22, "grep", "hello", "in internal")
	check(t, 80, "grep", "hello", "in internal")
}

func TestAResultLinkWrapsOnlyTheCallName(t *testing.T) {
	resultURI := "oh://tool-result?call=one&session=tame-impala"
	rendered := call.Label{Name: "read", Subject: "main.go", ResultURI: resultURI}.Render()
	if !strings.Contains(rendered, "\x1b]8;;"+resultURI+"\x1b\\") {
		t.Errorf("result URI is missing from %q", rendered)
	}
	if strings.Index(rendered, "\x1b]8;;\x1b\\") > strings.Index(rendered, "main.go") {
		t.Errorf("subject is inside the result link in %q", rendered)
	}
}

func TestAnElidedPathKeepsItsCompleteLinkTarget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	parent := filepath.Join(home, "parent")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, "changes.patch")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	shownParent := "~/parent"
	label := call.Label{
		Name:      "commit",
		Subject:   "record progress",
		Qualifier: shownParent + "/changes.patch",
		PathRoots: link.Roots{},
	}
	qualifierRoom := style.Width(shownParent) + 1
	room := style.Width(label.Name) + 1 + style.Width(label.Subject) + 1 + qualifierRoom
	elidedLabel, _ := label.Elide(room).(call.Label)
	rendered := elidedLabel.Render()

	if got := style.Plain(rendered); got != "commit record progress "+shownParent+width.Ellipsis {
		t.Errorf("visible call is %q", got)
	}
	wantAddress := "\x1b]8;;" + link.PathURL(path) + "\x1b\\"
	if !strings.Contains(rendered, wantAddress) {
		t.Errorf("complete path URI is missing from %q", rendered)
	}
}

func TestAnElidedMissingPathDoesNotLinkItsExistingPrefix(t *testing.T) {
	workspace := t.TempDir()
	parent := filepath.Join(workspace, "parent")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, "missing.patch")

	label := call.Label{Name: "read", Subject: path, PathRoots: link.Roots{}}
	room := style.Width(label.Name) + 1 + style.Width(parent) + 1
	elidedLabel, _ := label.Elide(room).(call.Label)
	rendered := elidedLabel.Render()

	if got := style.Plain(rendered); got != "read "+parent+width.Ellipsis {
		t.Errorf("visible call is %q", got)
	}
	if strings.Contains(rendered, "\x1b]8;;file://") {
		t.Errorf("missing path gained a URI for its existing prefix in %q", rendered)
	}
}

func TestAnElidedReadPathKeepsItsCompleteTargetAndLine(t *testing.T) {
	workspace := t.TempDir()
	parent := filepath.Join(workspace, "parent")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, "main.go")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	label := call.LabelForRendering(tool.CallRendering{
		Kind:      "read",
		Subject:   path,
		Qualifier: "10-14",
		PathLine:  "10-14",
	})
	room := style.Width(label.Name) + 1 + style.Width(parent) + 1
	elidedLabel, _ := label.Elide(room).(call.Label)
	rendered := elidedLabel.Render()

	wantAddress := "\x1b]8;;" + link.PathURL(path) + "#10\x1b\\"
	if !strings.Contains(rendered, wantAddress) {
		t.Errorf("complete path URI with its line is missing from %q", rendered)
	}
}

func TestAReadLinkIncludesItsRangeAndOpensAtTheFirstLine(t *testing.T) {
	workspace := t.TempDir()
	path := filepath.Join(workspace, "main.go")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		lineRange string
		firstLine string
	}{
		{lineRange: "10-14", firstLine: "10"},
		{lineRange: "10+", firstLine: "10"},
		{lineRange: "1-5", firstLine: "1"},
	} {
		label := call.LabelFor(agent.Event{
			Name:     "read",
			Subject:  "main.go",
			Note:     test.lineRange,
			PathLine: test.lineRange,
		}, nil, nil)
		label.PathRoots = link.Roots{Workspace: workspace}
		rendered := label.Render()

		wantAddress := "file://" + filepath.ToSlash(path) + "#" + test.firstLine
		if !strings.Contains(rendered, "\x1b]8;;"+wantAddress+"\x1b\\") {
			t.Errorf("%s: read URI does not start at its first line in %q", test.lineRange, rendered)
		}
		if closeAt := strings.Index(rendered, "\x1b]8;;\x1b\\"); closeAt < strings.Index(rendered, test.lineRange) {
			t.Errorf("%s: line range is outside the hyperlink in %q", test.lineRange, rendered)
		}
	}
}

func TestAReadOfModelScratchShowsAndLinksTheHostScratchAlias(t *testing.T) {
	scratch := t.TempDir()
	path := filepath.Join(scratch, "io", "cmd", "oh", "output", "region.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	roots := link.Roots{Scratch: scratch}
	label := call.LabelFor(agent.Event{
		Name:     "read",
		Subject:  "/tmp/io/cmd/oh/output/region.go",
		Note:     "100-214",
		PathLine: "100-214",
	}, nil, nil).WithHostPathAliases(roots)
	label.PathRoots = roots
	rendered := label.Render()

	if got := style.Plain(rendered); got != label.StockIntent+" read <s>/io/cmd/oh/output/region.go 100-214" {
		t.Errorf("visible call is %q", got)
	}
	wantAddress := "file://" + filepath.ToSlash(path) + "#100"
	if !strings.Contains(rendered, "\x1b]8;;"+wantAddress+"\x1b\\") {
		t.Errorf("read URI does not target the host scratch path in %q", rendered)
	}
}

func TestWhatQualifiesTheArgumentsIsCutFirst(t *testing.T) {
	check(t, 21, "grep", "hello", "in intern…")
	check(t, 12, "grep", "hello", "…")
}

func TestWhatQualifiesTheArgumentsGoesBeforeTheArgumentsAreCut(t *testing.T) {
	check(t, 10, "grep", "hello", "")
	check(t, 9, "grep", "hel…", "")
}

func TestTheNameIsTheLastToGo(t *testing.T) {
	check(t, 5, "grep", "", "")
	check(t, 3, "gr…", "", "")
	check(t, 1, "…", "", "")
	check(t, 0, "", "", "")
}

func TestALabelWithNothingQualifyingItIsUnaffected(t *testing.T) {
	elidedLabel, _ := call.Label{Name: "ls", Subject: "internal"}.Elide(80).(call.Label)

	if elidedLabel.Name != "ls" || elidedLabel.Subject != "internal" || elidedLabel.Qualifier != "" {
		t.Errorf("expected the label to stand, got %q %q %q", elidedLabel.Name, elidedLabel.Subject, elidedLabel.Qualifier)
	}
}

func TestALabelIsCutToTheCellsItHasRatherThanTheCharacters(t *testing.T) {
	elidedLabel, _ := call.Label{Name: "read", Subject: "日本語です"}.Elide(11).(call.Label)

	if elidedLabel.Name != "read" {
		t.Errorf("expected the name to survive, got %q", elidedLabel.Name)
	}

	if elidedLabel.Subject != "日本…" {
		t.Errorf("expected two characters and an ellipsis, got %q", elidedLabel.Subject)
	}

	if got := style.Width(elidedLabel.Name + " " + elidedLabel.Subject); got != 10 {
		t.Errorf("expected the label to measure 10 cells, got %d", got)
	}
}

func TestCallNamesAndRolesComeFromStoredRendering(t *testing.T) {
	for name, test := range map[string]struct {
		event agent.Event
		want  call.Label
	}{
		"shell": {
			event: agent.Event{
				Name: "bash",
				FallbackRendering: agent.FallbackRendering{
					RenderingKind: "bash",
				},
			},
			want: call.Label{Name: "$", NameStyle: style.Shell, FocusStyle: style.Subject},
		},
		"host network shell": {
			event: agent.Event{
				Name: "bash",
				FallbackRendering: agent.FallbackRendering{
					RenderingKind: "bash_host_network",
				},
			},
			want: call.Label{Name: "$", NameStyle: style.Hazard, FocusStyle: style.Subject},
		},
		"lookup": {
			event: agent.Event{
				Name: "lookup",
				FallbackRendering: agent.FallbackRendering{
					RenderingKind: "lookup",
				},
			},
			want: call.Label{Name: "lookup", NameStyle: style.Lookup, FocusStyle: style.Subject},
		},
		"fetch": {
			event: agent.Event{
				Name: "fetch",
				FallbackRendering: agent.FallbackRendering{
					RenderingKind: "fetch",
				},
			},
			want: call.Label{Name: "fetch", NameStyle: style.Network, FocusStyle: style.Subject},
		},
		"ordinary": {event: agent.Event{Name: "grep"}, want: call.Label{Name: "grep"}},
	} {
		t.Run(name, func(t *testing.T) {
			label := call.LabelFor(test.event, nil, nil)
			label.StockIntent = ""

			if got, want := label.Render(), test.want.Render(); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestAContinuedShellCallUsesTheShellLabel(t *testing.T) {
	event := agent.Event{
		Name:    "task",
		Subject: "check",
		Continuation: []tool.CallRendering{{
			Kind:     "bash",
			Subject:  "just check",
			Emphasis: tool.Emphasis{Kind: tool.EmphasisSyntax, Value: "bash"},
		}},
	}

	label := call.LabelFor(event, nil, nil)
	if len(label.Continuation) != 1 || label.Continuation[0].Name != "$" || label.Continuation[0].NameStyle == nil {
		t.Fatalf("got %#v, want the ordinary shell label as the continuation", label.Continuation)
	}
}

func TestRenderingCarriesItsPathLineIntoTheLabel(t *testing.T) {
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "main.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	label := call.LabelForRendering(tool.CallRendering{
		Kind:      "read",
		Subject:   "main.go",
		Qualifier: "10-14",
		PathLine:  "10-14",
	})
	label.PathRoots = link.Roots{Workspace: workspace}

	if rendered := label.Render(); !strings.Contains(rendered, "#10") {
		t.Errorf("got %q, want the link to start at line 10", rendered)
	}
}

func TestALabelCarriesTheTimeTheCallGaveItself(t *testing.T) {
	type pauseArgs struct {
		Seconds int `json:"seconds"`
	}
	pause := tool.Implement(
		tool.Definition{Name: "pause", Description: "pause", Schema: tool.Schema{tool.Integer("seconds", "how long")}},
		func(pauseArgs) tool.CallRendering { return tool.CallRendering{} },
	).
		TakesAtMost(func(args pauseArgs) time.Duration { return time.Duration(args.Seconds) * time.Second }).
		Plain(func(context.Context, pauseArgs) (string, error) { return "", nil })
	pauseEvent := agent.Event{Name: "pause", Arguments: `{"seconds":20}`}
	getTool := func(name string) (tool.Tool, bool) {
		if name == "pause" {
			return pause, true
		}
		return task.New(tasks.New(t.Context())), true
	}

	if got := call.LabelFor(pauseEvent, getTool, nil).TimeLimit; got != 20*time.Second {
		t.Errorf("got %s, want the call to declare the time it gave itself", got)
	}

	statusEvent := agent.Event{Name: "task", Arguments: `{"action":"status","name":"check"}`}
	if got := call.LabelFor(statusEvent, getTool, nil).TimeLimit; got != 0 {
		t.Errorf("got %s, want a call that waits for nothing to declare no bound", got)
	}
}

func TestOnlyAShellCommandOrAFailureSaysWhatItReturned(t *testing.T) {
	for name, test := range map[string]struct {
		event      agent.Event
		showOutput bool
		want       string
	}{
		"shell": {
			event:      agent.Event{Name: "bash", Status: agent.SuccessStatus, Text: "hello"},
			showOutput: true,
			want:       "hello",
		},
		"failure": {
			event: agent.Event{Name: "read", Status: agent.ErrorStatus, Text: "no such file"},
			want:  "no such file",
		},
		"ordinary": {
			event: agent.Event{Name: "read", Status: agent.SuccessStatus, Text: "package one"},
			want:  "",
		},
		"failure with a reason": {
			event: agent.Event{
				Name:   "bash",
				Status: agent.ErrorStatus,
				Text:   "The tool call did not run (user denied it host network access).",
				Reason: "user denied it host network access",
			},
			showOutput: true,
			want:       "user denied it host network access",
		},
		"stop with a reason": {
			event: agent.Event{
				Name:   "read",
				Status: agent.CancelledStatus,
				Text:   "The tool call did not run (user pressed escape)",
				Reason: "user pressed escape",
			},
			want: "user pressed escape",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := call.Summary(test.event, test.showOutput); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestASkillReadUsesItsStoredSemanticRendering(t *testing.T) {
	label := call.LabelFor(agent.Event{
		Name:          "read",
		RenderingKind: "skill",
		Subject:       "/skills/guard-basics/SKILL.md",
		Emphasis:      tool.Emphasis{Kind: tool.EmphasisFocus, Value: "guard-basics"},
	}, nil, nil)
	label.StockIntent = ""

	want := call.Label{
		Name:       "load",
		NameStyle:  style.Skill,
		FocusStyle: style.Skill,
		Subject:    "/skills/guard-basics/SKILL.md",
		Emphasis:   tool.Emphasis{Kind: tool.EmphasisFocus, Value: "guard-basics"},
	}

	if got := label.Render(); got != want.Render() {
		t.Errorf("got %q, want %q", got, want.Render())
	}
}

func TestALabelMarksSuccessOnlyWhenItsToolSaysTo(t *testing.T) {
	marking := tool.Implement(
		tool.Definition{Name: "run", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering { return tool.CallRendering{} },
	).MarksSuccess().Plain(func(context.Context, struct{}) (string, error) { return "", nil })
	getTool := func(string) (tool.Tool, bool) { return marking, true }

	if !call.LabelFor(agent.Event{Name: "run", Arguments: `{}`}, getTool, nil).MarksSuccess {
		t.Error("expected a tool that marks success to mark it on its label")
	}

	stored := agent.Event{Name: "run", MarksSuccess: true}
	if !call.LabelFor(stored, nil, nil).MarksSuccess {
		t.Error("expected a tool nobody can look up to fall back on what was stored")
	}

	quiet := tool.Implement(
		tool.Definition{Name: "edit", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering { return tool.CallRendering{} },
	).Plain(func(context.Context, struct{}) (string, error) { return "", nil })
	getQuietTool := func(string) (tool.Tool, bool) { return quiet, true }

	if call.LabelFor(stored, getQuietTool, nil).MarksSuccess {
		t.Error("expected the tool of the moment to outrank what was stored")
	}
}

func BenchmarkElideAndRenderACallRowNamingPaths(b *testing.B) {
	workspace := b.TempDir()
	for _, name := range []string{"first.go", "second.go"} {
		if err := os.WriteFile(filepath.Join(workspace, name), nil, 0o600); err != nil {
			b.Fatal(err)
		}
	}

	label := call.Label{
		Name:      "bash",
		Subject:   "go vet first.go second.go && " + strings.Repeat("echo padding ", 20),
		PathRoots: link.Roots{Workspace: workspace},
	}

	b.ReportAllocs()
	for b.Loop() {
		label.Elide(60).Render()
	}
}

func TestTheRowsOfACommandHoldNoControlSequences(t *testing.T) {
	rendering := bash.DescribeCommand("cat <<EOF\n\tbody\x1b[2J\x07\nEOF")
	rows := call.LabelForRendering(rendering).Rows(40)
	got := style.Plain(strings.Join(rows, "\n"))
	want := "$ cat << EOF\n      body \n  EOF"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAnEmptyLabelHasNoRows(t *testing.T) {
	if rows := (call.Label{}).Rows(40); rows != nil {
		t.Errorf("got %q, want no rows", rows)
	}
	if rows := call.LabelForRendering(bash.DescribeCommand(" ")).Rows(40); rows != nil {
		t.Errorf("got %q, want no rows for an empty command", rows)
	}
}

func TestTheIntentStandsAboveTheCommandInItsOwnStyle(t *testing.T) {
	rendering := bash.Describe(bash.Args{Command: "just build", Intent: "building the docs"})
	label := call.LabelForRendering(rendering)
	label.ModelIntent = rendering.Intent
	rows := label.Rows(40)
	if len(rows) != 3 || rows[0] != style.Reasoning("Building the docs") || rows[1] != "" {
		t.Fatalf("got %q, want the intent, a blank row, then the command", rows)
	}
	if got := style.Plain(rows[2]); got != "$ just build" {
		t.Errorf("got %q, want the command", got)
	}
}
