package call

import (
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

func elide(t *testing.T, label Label, room int) Label {
	t.Helper()

	elidedLabel, isLabel := label.Elide(room).(Label)
	if !isLabel {
		t.Fatalf("expected a label, got %T", elidedLabel)
	}

	return elidedLabel
}

func measure(metrics *tool.ToolCallMetrics) string {
	text := FormatMeasurements(metrics)
	if text == "" {
		return "✓"
	}

	return "✓ " + text
}

func TestMetricsAreShownAfterCalls(t *testing.T) {
	for name, test := range map[string]struct {
		metrics tool.ToolCallMetrics
		want    []string
	}{
		"output": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricOutput, Lines: 4, Bytes: 1200, TotalBytes: 1200},
			want:    []string{"4L ~400t"},
		},
		"empty output": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricOutput},
			want:    []string{"no output"},
		},
		"capped output": {
			metrics: tool.ToolCallMetrics{
				Kind:        tool.MetricOutput,
				Lines:       4,
				Bytes:       1200,
				TotalBytes:  1200,
				IsTruncated: true,
			},
			want: []string{"4L+ ~400t"},
		},
		"resources": {
			metrics: tool.ToolCallMetrics{
				Kind:       tool.MetricResources,
				CPUTime:    800 * time.Millisecond,
				PeakMemory: 92 << 20,
				Lines:      7,
				Bytes:      1200,
			},
			want: []string{"0.8s 7L ~400t 92M"},
		},
		"resources spent on nothing": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricResources},
			want:    []string{"no output"},
		},
		"resources without a cost worth naming": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricResources, Lines: 3, Bytes: 40},
			want:    []string{"3L"},
		},
		"read": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricRead, Lines: 42, Bytes: 1200},
			want:    []string{"42L ~400t"},
		},
		"list": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricList, Lines: 42},
			want:    []string{"42L"},
		},
		"image": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricImage, Bytes: 80_943, EstimatedTokens: 1536},
			want:    []string{"~1.5Kt"},
		},
		"small estimate hidden": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricWrite, Lines: 3, Bytes: 280},
			want:    []string{"3L"},
		},
		"estimate above threshold shown": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricWrite, Lines: 3, Bytes: 281},
			want:    []string{"3L ~100t"},
		},
		"diff": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricDiff, AddedLines: 3, RemovedLines: 2},
			want:    []string{"+3 −2"},
		},
		"search": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricSearch, Lines: 17, Bytes: 1200},
			want:    []string{"17L ~400t"},
		},
		"search that matched nothing": {
			metrics: tool.ToolCallMetrics{Kind: tool.MetricSearch, Bytes: 12},
			want:    []string{"no matches"},
		},
		"small capped output with a large total": {
			metrics: tool.ToolCallMetrics{
				Kind:        tool.MetricSearch,
				Lines:       2,
				Bytes:       280,
				TotalBytes:  1200,
				IsTruncated: true,
			},
			want: []string{"2L+ ~100t of ~400t"},
		},
		"capped search": {
			metrics: tool.ToolCallMetrics{
				Kind:        tool.MetricSearch,
				Lines:       100,
				Bytes:       32_000,
				TotalBytes:  80_000,
				IsTruncated: true,
			},
			want: []string{"100L+ ~11Kt of ~29Kt"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := style.Strip(measure(&test.metrics))
			for _, want := range test.want {
				if !strings.Contains(got, want) {
					t.Errorf("got %q, want %q", got, want)
				}
			}
		})
	}
}

func TestMetricsUseTheirExpectedStyles(t *testing.T) {
	output := measure(&tool.ToolCallMetrics{Kind: tool.MetricOutput, Lines: 4, Bytes: 951})
	if want := style.Subtle("4L ~300t"); !strings.Contains(output, want) {
		t.Errorf("output metrics got %q, want styled %q", output, want)
	}

	emptyOutput := measure(&tool.ToolCallMetrics{Kind: tool.MetricOutput})
	if want := style.Subtle("no output"); !strings.Contains(emptyOutput, want) {
		t.Errorf("empty output metrics got %q, want styled %q", emptyOutput, want)
	}

	read := measure(&tool.ToolCallMetrics{Kind: tool.MetricRead, Lines: 45, Bytes: 951})
	if want := style.Subtle("45L ~300t"); !strings.Contains(read, want) {
		t.Errorf("read metrics got %q, want styled %q", read, want)
	}

	write := measure(&tool.ToolCallMetrics{Kind: tool.MetricWrite, Lines: 12, Bytes: 1200})
	if want := style.Subtle("12L ~400t"); !strings.Contains(write, want) {
		t.Errorf("write metrics got %q, want styled %q", write, want)
	}

	search := measure(&tool.ToolCallMetrics{
		Kind:        tool.MetricSearch,
		Lines:       23,
		Bytes:       1200,
		TotalBytes:  2400,
		IsTruncated: true,
	})
	if want := style.Subtle("23L+ ~400t of ~900t"); !strings.Contains(search, want) {
		t.Errorf("search metrics got %q, want styled %q", search, want)
	}

	exec := measure(&tool.ToolCallMetrics{
		Kind:       tool.MetricResources,
		PeakMemory: 26 << 20,
	})
	wantExec := style.Subtle("no output 26M")
	if !strings.Contains(exec, wantExec) {
		t.Errorf("exec metrics got %q, want styled %q", exec, wantExec)
	}

	edit := measure(&tool.ToolCallMetrics{Kind: tool.MetricDiff, AddedLines: 2, RemovedLines: 1})
	wantEdit := style.Success("+2") + style.Subtle(" ") + style.Failure("−1")
	if !strings.Contains(edit, wantEdit) {
		t.Errorf("edit metrics got %q, want styled %q", edit, wantEdit)
	}
}

func TestOnlyTheFocusedPartOfArgumentsIsPainted(t *testing.T) {
	label := Label{
		Name:     "read",
		Subject:  "cmd/oh/draw.go",
		Emphasis: tool.Emphasis{Kind: tool.EmphasisFocus, Value: "draw.go"},
	}
	want := style.Call("read") + " " + style.Subtle("cmd/oh/") + style.Subject("draw.go")

	if got := label.Render(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestALeadingFocusIsPaintedFromTheStartAlone(t *testing.T) {
	for _, name := range []string{"docs", "0", "8080"} {
		label := Label{
			Name:     "start",
			Subject:  name + ":8080",
			Emphasis: tool.Emphasis{Kind: tool.EmphasisLead, Value: name},
		}
		want := style.Call("start") + " " + style.Subject(name) + style.Subtle(":8080")

		if got := label.Render(); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestASkillNameAndItsFullPathArePainted(t *testing.T) {
	label := Label{
		Name:       "load",
		NameStyle:  style.Skill,
		FocusStyle: style.Skill,
		Subject:    "/skills/guard-basics/SKILL.md",
		Emphasis:   tool.Emphasis{Kind: tool.EmphasisFocus, Value: "guard-basics"},
	}
	want := style.Skill("load") + " " +
		style.Subtle("/skills/") + style.Skill("guard-basics") + style.Subtle("/SKILL.md")

	if got := label.Render(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestArgumentsWithSyntaxAreHighlighted(t *testing.T) {
	label := Label{
		Name:     "bash",
		Subject:  "echo one && true",
		Emphasis: tool.Emphasis{Kind: tool.EmphasisSyntax, Value: "bash"},
	}
	want := style.Call("bash") + " " + markdown.Highlight(label.Subject, label.Subject, "bash", false)

	if got := label.Render(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAContinuedBashCommandUsesTheOrdinaryBashLabel(t *testing.T) {
	bashLabel := Label{
		Name:      "$",
		NameStyle: style.Shell,
		Subject:   "cd /work && just check",
		Emphasis:  tool.Emphasis{Kind: tool.EmphasisSyntax, Value: "bash"},
	}
	label := Label{Name: "task", Subject: "check", Continuation: []Label{bashLabel}}

	want := style.Call("task") + " " + style.Subject("check") + " " + bashLabel.Render()
	if got := label.Render(); got != want {
		t.Errorf("got %q, want the exact bash label after the task name", got)
	}
}

func TestSyntaxCanBeHighlightedFromSourceBeyondTheDisplayedSubject(t *testing.T) {
	label := Label{
		Name:    "bash",
		Subject: "cat <<'EOF'",
		Emphasis: tool.Emphasis{
			Kind:   tool.EmphasisSyntax,
			Value:  "bash",
			Source: "cat <<'EOF'\nhello\nEOF",
		},
	}
	want := style.Call("bash") + " " + style.Function("cat") + style.Block(" ") +
		style.Operator("<<") + style.Block("'EOF'")

	if got := label.Render(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestElidedBashKeepsItsEmphasisFromTheCompleteCommand(t *testing.T) {
	source := "go list ordinary"
	for name, test := range map[string]struct {
		argumentRoom int
		plain        string
		want         string
	}{
		"inside executable": {
			2,
			"g…",
			style.Function("g") + style.Function(width.Ellipsis),
		},
		"at parameter start": {
			4,
			"go …",
			style.Function("go") + style.Block(" ") + style.Function(width.Ellipsis),
		},
		"inside parameter": {
			6,
			"go li…",
			style.Function("go") + style.Block(" ") + style.Function("li") + style.Function(width.Ellipsis),
		},
		"at parameter end": {
			8,
			"go list…",
			style.Function("go") + style.Block(" ") + style.Function("list") + style.Block(width.Ellipsis),
		},
		"inside later argument": {
			12,
			"go list ord…",
			style.Function("go") + style.Block(" ") + style.Function("list") + style.Block(" ord") + style.Block(width.Ellipsis),
		},
	} {
		label := Label{
			Name:     "bash",
			Subject:  source,
			Emphasis: tool.Emphasis{Kind: tool.EmphasisSyntax, Value: "bash"},
		}
		got := elide(t, label, len("bash ")+test.argumentRoom).renderSubject()

		if got != test.want {
			t.Errorf("%s: got %q, want %q", name, got, test.want)
		}
		if plain := style.Strip(got); plain != test.plain {
			t.Errorf("%s: got plain text %q, want %q", name, plain, test.plain)
		}
		if cells := style.MeasureWidth(got); cells > test.argumentRoom {
			t.Errorf("%s: used %d cells, want at most %d", name, cells, test.argumentRoom)
		}
	}
}

func TestElidedBashCountsWideUnicodeInTerminalCells(t *testing.T) {
	argumentRoom := 8
	label := Label{
		Name:     "bash",
		Subject:  "echo 日本語 later",
		Emphasis: tool.Emphasis{Kind: tool.EmphasisSyntax, Value: "bash"},
	}
	got := elide(t, label, len("bash ")+argumentRoom).renderSubject()
	want := style.Function("echo") + style.Block(" ") + style.Function("日") + style.Function(width.Ellipsis)

	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if plain := style.Strip(got); plain != "echo 日…" {
		t.Errorf("got plain text %q, want %q", plain, "echo 日…")
	}
	if cells := style.MeasureWidth(got); cells > argumentRoom {
		t.Errorf("used %d cells, want at most %d", cells, argumentRoom)
	}
}

func TestAShellIntentLeadsTheRowLikeReasoning(t *testing.T) {
	label := Label{Name: "$", Subject: "go test ./...", Qualifier: "2L", ModelIntent: "Running every test"}

	if got := style.Strip(label.Render()); got != "Running every test $ go test ./... 2L" {
		t.Errorf("got %q", got)
	}
	if got := label.Render(); !strings.HasPrefix(got, style.Reasoning("Running every test")+" ") {
		t.Errorf("got %q, want the intent drawn as reasoning first", got)
	}
	if got, want := label.MeasureWidth(), width.Of("Running every test $ go test ./... 2L"); got != want {
		t.Errorf("got width %d, want %d", got, want)
	}
}

func TestAnIntentIsCutLast(t *testing.T) {
	label := Label{
		Name:         "start",
		Subject:      "golden",
		ModelIntent:  "Regenerating every golden",
		Continuation: []Label{{Name: "$", Subject: "cd /tmp/oh && just golden"}},
	}
	for room, want := range map[int]string{
		80: "Regenerating every golden start golden $ cd /tmp/oh && just golden",
		50: "Regenerating every golden start golden $ cd /tmp/…",
		36: "Regenerating every golden start gol…",
		33: "Regenerating every golden start …",
		31: "Regenerating every golden start",
		10: "Regenerat…",
	} {
		got := elide(t, label, room)
		if plain := style.Strip(got.Render()); plain != want {
			t.Errorf("in %d columns got %q, want %q", room, plain, want)
		}
		if got.MeasureWidth() > room {
			t.Errorf("in %d columns used %d", room, got.MeasureWidth())
		}
	}
}

func TestANarrowRowIsFilledByTheIntentFirst(t *testing.T) {
	label := Label{Name: "start", ModelIntent: "Regenerating every golden"}

	if got := style.Strip(elide(t, label, 20).Render()); got != "Regenerating every …" {
		t.Errorf("got %q", got)
	}
}

func TestAPathInTheDetailCanBeFocused(t *testing.T) {
	label := Label{
		Name:      "grep",
		Subject:   "text",
		Qualifier: "in cmd/oh/draw.go",
		Emphasis:  tool.Emphasis{Kind: tool.EmphasisFocus, Value: "draw.go"},
	}
	want := style.Call("grep") + " " + style.Subject("text") + " " +
		style.Qualifier("in cmd/oh/") + style.Subject("draw.go")

	if got := label.Render(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFormatDuration(t *testing.T) {
	for want, took := range map[string]time.Duration{
		"0.0s":    0,
		"0.9s":    999 * time.Millisecond,
		"1s":      1200 * time.Millisecond,
		"43s":     43*time.Second + 800*time.Millisecond,
		"59s":     59*time.Second + 999*time.Millisecond,
		"1m 0s":   time.Minute,
		"12m 34s": 12*time.Minute + 34*time.Second,
		"1h 40m":  100 * time.Minute,
		"4d 4h":   100 * time.Hour,
	} {
		if got := util.FormatDuration(took); got != want {
			t.Errorf("expected %q, got %q", want, got)
		}

		if len(want) > durationWidth {
			t.Errorf("expected %q to fit the column of %d", want, durationWidth)
		}
	}
}

func TestAStatusOrFailedResultDrawsNoLineCount(t *testing.T) {
	output := tool.GetMetrics("started docs")
	resources := tool.ToolCallMetrics{Kind: tool.MetricResources, Lines: 3, Bytes: 12}
	for _, test := range []struct {
		name             string
		status           agent.Status
		metrics          tool.ToolCallMetrics
		doesReportStatus bool
		want             string
	}{
		{"a status", agent.SuccessStatus, output, true, ""},
		{"a failure", agent.ErrorStatus, output, false, ""},
		{"a stopped call", agent.CancelledStatus, output, false, ""},
		{"an answer", agent.SuccessStatus, output, false, "1L"},
		{"a failed command", agent.ErrorStatus, resources, false, "3L"},
	} {
		event := agent.Event{Status: test.status, Metrics: &test.metrics}
		if got := style.Strip(FormatResultMeasurements(event, test.doesReportStatus)); got != test.want {
			t.Errorf("%s measured %q, want %q", test.name, got, test.want)
		}
	}
	if got := FormatResultMeasurements(agent.Event{Status: agent.SuccessStatus}, false); got != "" {
		t.Errorf("a result without metrics measured %q, want nothing", got)
	}
}

func TestACallWithNoIntentLeadsWithTheStockIntentOfItsTool(t *testing.T) {
	for name, test := range map[string]struct {
		event agent.Event
		want  string
	}{
		"read": {
			event: agent.Event{Name: "read", RenderingKind: "read", Subject: "notes.txt"},
			want:  stockIntentRead + " read notes.txt",
		},
		"tool with no rendering kind": {
			event: agent.Event{Name: "grep", Subject: "TODO"},
			want:  stockIntentGrep + " grep TODO",
		},
		"action": {
			event: agent.Event{Name: "task", RenderingKind: "task_list", Subject: "tasks"},
			want:  stockIntentTaskList + " list tasks",
		},
		"action the tool does not have": {
			event: agent.Event{Name: "task", RenderingKind: "task_explode", Subject: "docs"},
			want:  stockIntentTask + " task docs",
		},
		"shell that gave no intent": {
			event: agent.Event{Name: "bash", RenderingKind: "bash", Subject: "ls"},
			want:  stockIntentBash + " $ ls",
		},
		"tool nobody knows": {
			event: agent.Event{Name: "deploy", Subject: "production"},
			want:  stockIntentOther + " deploy production",
		},
	} {
		t.Run(name, func(t *testing.T) {
			label := BuildLabel(test.event, nil, nil)

			if got := style.Strip(label.Render()); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
			if got := label.Render(); !strings.HasPrefix(got, style.Reasoning(label.StockIntent)+" ") {
				t.Errorf("got %q, want the stock intent drawn as reasoning first", got)
			}
			if got, want := label.MeasureWidth(), width.Of(test.want); got != want {
				t.Errorf("got width %d, want %d", got, want)
			}
			if got, want := label.MeasureLeadWidth(), width.Of(label.StockIntent)+1; got != want {
				t.Errorf("got lead width %d, want %d", got, want)
			}
		})
	}
}

func TestTheStockIntentOfAReadFollowsTheExtensionOfItsPath(t *testing.T) {
	for subject, want := range map[string]string{
		"notes.txt":             stockIntentRead,
		"Makefile":              stockIntentRead,
		"shots/render.png":      stockIntentReadImage,
		"shots/RENDER.JPG":      stockIntentReadImage,
		"<s>/rig/capture.webm":  stockIntentReadVideo,
		"clips/demo.final.mp4":  stockIntentReadVideo,
		"voice/memo.flac":       stockIntentReadAudio,
		"png":                   stockIntentRead,
		"archive.png/notes.txt": stockIntentRead,
	} {
		label := BuildLabel(agent.Event{Name: "read", RenderingKind: "read", Subject: subject}, nil, nil)
		if got := label.StockIntent; got != want {
			t.Errorf("a read of %s leads with %q, want %q", subject, got, want)
		}
	}

	skill := BuildLabel(agent.Event{Name: "read", RenderingKind: "skill", Subject: "/skills/render/shot.png"}, nil, nil)
	if got := skill.StockIntent; got != stockIntentSkill {
		t.Errorf("a skill read leads with %q, want %q", got, stockIntentSkill)
	}
	search := BuildLabel(agent.Event{Name: "grep", Subject: "shot.png"}, nil, nil)
	if got := search.StockIntent; got != stockIntentGrep {
		t.Errorf("a search leads with %q, want %q", got, stockIntentGrep)
	}
}

func TestEveryBuiltInCallKindHasAStockIntentOfItsOwn(t *testing.T) {
	theme := style.GetDefaultTheme()
	for kind := range theme.Tool.Resolve() {
		if got := findStockIntent(kind, "", ""); got == stockIntentOther {
			t.Errorf("the %s kind has no stock intent of its own", kind)
		}
	}
}

func TestTheIntentOfTheModelLeadsInPlaceOfTheStockIntent(t *testing.T) {
	label := BuildLabel(agent.Event{
		Name:          "bash",
		RenderingKind: "bash",
		Subject:       "go test ./...",
		Intent:        "Running every test",
	}, nil, nil)

	if got := style.Strip(label.Render()); got != "Running every test $ go test ./..." {
		t.Errorf("got %q", got)
	}
	if got := style.Strip(elide(t, label, 12).Render()); got != "Running eve…" {
		t.Errorf("got %q, want the intent cut with no stock intent in its place", got)
	}
}

func TestASubagentStartLeadsWithItsIntent(t *testing.T) {
	label := BuildLabel(agent.Event{
		Name:          "subagent",
		RenderingKind: "subagent_start",
		Subject:       "2 subagents",
		Intent:        "Reviewing the release for regressions",
	}, nil, nil)

	if got := style.Strip(label.Render()); got != "Reviewing the release for regressions spawn 2 subagents" {
		t.Errorf("got %q", got)
	}

	silent := BuildLabel(agent.Event{Name: "subagent", RenderingKind: "subagent_start", Subject: "0 subagents"}, nil, nil)
	if got, want := style.Strip(silent.Render()), stockIntentSubagentStart+" spawn 0 subagents"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheIntentOfAnyKindOfCallLeads(t *testing.T) {
	for _, event := range []agent.Event{
		{Name: "subagent", RenderingKind: "subagent_output", Subject: "tame-adder", Intent: "Reviewing the parser"},
		{Name: "read", RenderingKind: "read", Subject: "notes.txt", Intent: "Reviewing the parser"},
		{Name: "retired", RenderingKind: "retired_action", Subject: "docs", Intent: "Reviewing the parser"},
	} {
		label := BuildLabel(event, nil, nil)
		if got := style.Strip(label.Render()); !strings.HasPrefix(got, "Reviewing the parser ") {
			t.Errorf("a %s call drew %q, want its intent ahead of the call", event.RenderingKind, got)
		}
		if got, want := label.MeasureLeadWidth(), width.Of("Reviewing the parser")+1; got != want {
			t.Errorf("a %s call reserved %d columns for its lead, want %d", event.RenderingKind, got, want)
		}
	}
}

func TestAStockIntentIsCutLast(t *testing.T) {
	label := Label{Name: "read", Subject: "notes.txt", Qualifier: "2+", StockIntent: stockIntentRead}
	for _, want := range []string{
		stockIntentRead + " read notes.txt 2+",
		stockIntentRead + " read notes.txt",
		stockIntentRead + " read notes…",
		stockIntentRead + " read",
		width.Elide(stockIntentRead, width.Of(stockIntentRead)-2),
	} {
		room := width.Of(want)
		got := elide(t, label, room)
		if plain := style.Strip(got.Render()); plain != want {
			t.Errorf("in %d columns got %q, want %q", room, plain, want)
		}
		if got.MeasureWidth() > room {
			t.Errorf("in %d columns used %d", room, got.MeasureWidth())
		}
	}
}

func TestALeanLabelHoldsNoStockIntent(t *testing.T) {
	label := Label{Name: "read", Subject: "notes.txt", StockIntent: stockIntentRead}
	if got := style.Strip(label.MakeLean().Render()); got != "read notes.txt" {
		t.Errorf("got %q, want the call alone", got)
	}

	spoken := Label{Name: "$", Subject: "ls", ModelIntent: "Listing the files", StockIntent: stockIntentBash}
	if got := style.Strip(spoken.MakeLean().Render()); got != "Listing the files $ ls" {
		t.Errorf("got %q, want a lean label to keep the intent of the model", got)
	}
}

func TestTheRowsOfACallHoldNoStockIntent(t *testing.T) {
	label := Label{Name: "find", Subject: "**/*.go", StockIntent: stockIntentFind}

	rows := label.RenderRows(80)
	if len(rows) != 1 || style.Strip(rows[0]) != "find **/*.go" {
		t.Errorf("got %q, want the call alone", rows)
	}
}
