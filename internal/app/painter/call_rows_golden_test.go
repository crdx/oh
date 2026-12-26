package painter

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/command"
	"crdx.org/oh/pkg/tool/middleware/async"
	"crdx.org/oh/pkg/toolbox/bash"
	"crdx.org/oh/pkg/toolbox/read"
	"crdx.org/oh/pkg/toolbox/task"
	"crdx.org/oh/pkg/ui/style"
)

var callRowColumns = []int{120, 80, 60, 44, 30, 16}

type callRowOutcome struct {
	status  agent.Status
	text    string
	reason  string
	took    time.Duration
	metrics *tool.ToolCallMetrics
}

type callRowCall struct {
	name      string
	arguments string
	outcome   *callRowOutcome
}

type callRowCase struct {
	title            string
	calls            []callRowCall
	isFrozen         bool
	isBackgroundable bool
}

func shellRowTool() tool.Tool {
	return bash.New(
		nil,
		func(context.Context) (sandbox.Policy, error) { return sandbox.Policy{}, nil },
		func(context.Context, string, string) (string, func(), error) { return "", func() {}, nil },
		sandbox.Direct(),
		true,
	)
}

func withOptionalIntent(subject tool.Tool) tool.Tool {
	schema := append(tool.Schema{}, subject.GetSchema()...)
	for index, parameter := range schema {
		if parameter.Name == "intent" {
			schema[index] = parameter.MakeOptional()
		}
	}

	return tool.WithSnapshot(subject, tool.Snapshot{
		Definition: tool.Definition{Name: subject.GetName(), Description: subject.GetDescription(), Schema: schema},
		Revision:   subject.GetRevision(),
	})
}

func callRowTools(t *testing.T, isFrozen bool, isBackgroundable bool) func(string) (tool.Tool, bool) {
	t.Helper()
	shellTool := shellRowTool()
	if isFrozen {
		shellTool = withOptionalIntent(shellTool)
	}
	manager := tasks.New(context.Background())
	t.Cleanup(manager.Close)
	if isBackgroundable {
		shellTool = async.WrapTool(shellTool, manager, async.Options{
			PublishPort: func(context.Context, uint16, string) (string, error) {
				return "forwarded", nil
			},
		})
	}
	customTool, err := command.New(command.Declaration{
		Name:        "offload",
		Description: "run a command",
		Command:     []string{"true"},
		Subject:     "intent",
		Parameters: []command.Parameter{
			{Name: "intent", Kind: command.KindString, Description: "the intent", IsOptional: true},
			{Name: "command", Kind: command.KindString, Description: "the command", IsOptional: true},
			{Name: "workspace", Kind: command.KindString, Description: "the workspace", IsOptional: true},
		},
	}, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	taskTool := task.New(manager)
	rootHandle, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rootHandle.Close() })
	readTool := read.New(file.New(rootHandle, func(string) error { return nil }), file.NewSnapshots())

	return func(name string) (tool.Tool, bool) {
		switch name {
		case "bash":
			return shellTool, true
		case "offload":
			return customTool, true
		case "task":
			return taskTool, true
		case "read":
			return readTool, true
		}

		return nil, false
	}
}

func shellSucceeded(text string, lines int64) *callRowOutcome {
	return &callRowOutcome{
		status: agent.SuccessStatus,
		text:   text,
		took:   300 * time.Millisecond,
		metrics: &tool.ToolCallMetrics{
			Kind:       tool.MetricResources,
			Lines:      lines,
			Bytes:      int64(len(text)),
			PeakMemory: 28 << 20,
			CPUTime:    200 * time.Millisecond,
		},
	}
}

func shellSilent() *callRowOutcome {
	return &callRowOutcome{
		status:  agent.SuccessStatus,
		metrics: &tool.ToolCallMetrics{Kind: tool.MetricResources, PeakMemory: 2 << 20},
	}
}

func shellFailed(text string) *callRowOutcome {
	return &callRowOutcome{
		status:  agent.ErrorStatus,
		text:    text,
		took:    900 * time.Millisecond,
		metrics: &tool.ToolCallMetrics{Kind: tool.MetricResources, Lines: 2, PeakMemory: 30 << 20},
	}
}

func callRefused(text string) *callRowOutcome {
	return &callRowOutcome{status: agent.ErrorStatus, text: text}
}

func callStopped(text string, reason string) *callRowOutcome {
	return &callRowOutcome{status: agent.CancelledStatus, text: text, reason: reason, took: 4 * time.Second}
}

func taskAnswered(text string) *callRowOutcome {
	return &callRowOutcome{
		status: agent.SuccessStatus,
		text:   text,
		metrics: &tool.ToolCallMetrics{
			Kind:  tool.MetricOutput,
			Lines: int64(strings.Count(text, "\n") + 1),
			Bytes: int64(len(text)),
		},
	}
}

func readAnswered(text string) *callRowOutcome {
	return &callRowOutcome{
		status: agent.SuccessStatus,
		text:   text,
		metrics: &tool.ToolCallMetrics{
			Kind:  tool.MetricRead,
			Lines: int64(strings.Count(text, "\n") + 1),
			Bytes: int64(len(text)),
		},
	}
}

func callRowCases() []callRowCase {
	return append(customCallRowCases(), []callRowCase{
		{title: "shell succeeded with output", calls: []callRowCall{{"bash", `{"command":"git status --short","intent":"Checking the working tree state"}`, shellSucceeded("M internal/app/call/call.go\nM pkg/toolbox/job/job.go", 2)}}},
		{title: "shell succeeded with no output", calls: []callRowCall{{"bash", `{"command":"touch build.lock","intent":"Creating the build lock file"}`, shellSilent()}}},
		{title: "shell failed with an exit code", calls: []callRowCall{{"bash", `{"command":"go build ./...","intent":"Building every package once more"}`, shellFailed("exit(1): ./cmd/oh/main.go:12:2: undefined: spinner")}}},
		{title: "shell stopped by the user", calls: []callRowCall{{"bash", `{"command":"sleep 10","intent":"Waiting for the server to settle"}`, callStopped("the command stopped (user pressed escape)", "user pressed escape")}}},
		{title: "shell stopped with partial output", calls: []callRowCall{{"bash", `{"command":"just test","intent":"Running the whole test suite"}`, callStopped("test started\nnote: the command stopped (user pressed escape). The command ran for 4s.", "user pressed escape")}}},
		{title: "shell stopped by its time limit", calls: []callRowCall{{"bash", `{"command":"just test","intent":"Running the whole test suite"}`, callStopped("the command reached its 2m time limit", "time limit reached")}}},
		{title: "shell with a multi-line command", calls: []callRowCall{{"bash", `{"command":"for NAME in one two three; do\n  echo \"$NAME\"\ndone","intent":"Printing each name in turn"}`, shellSucceeded("one\ntwo\nthree", 3)}}},
		{title: "shell with a heredoc", calls: []callRowCall{{"bash", `{"command":"cat > notes.md <<'EOF'\n# Notes\n\nKeep the intent first.\nEOF","intent":"Writing the design notes file"}`, shellSilent()}}},
		{title: "shell with a long command", calls: []callRowCall{{"bash", `{"command":"git diff --word-diff=plain -- internal/app/umwelt/testdata/output/host-commands.ansi internal/app/umwelt/testdata/output/frame-edges.screen","intent":"Inspecting the host command golden changes"}`, shellSucceeded("diff --git a/internal/app/umwelt/testdata/output/host-commands.ansi", 103)}}},
		{title: "shell with a long intent", calls: []callRowCall{{"bash", `{"command":"ls","intent":"Listing everything in the workspace root before deciding which of the many directories to search next"}`, shellSucceeded("README.md", 1)}}},
		{title: "shell with a lowercase intent", calls: []callRowCall{{"bash", `{"command":"just check","intent":"running every lint and test"}`, shellSucceeded("ok all eight steps", 1)}}},
		{title: "shell with whitespace and control characters in its intent", calls: []callRowCall{{"bash", `{"command":"true","intent":"  Checking\tthe\nshell \u001b[31mworks  "}`, shellSilent()}}},
		{title: "shell with wide characters", calls: []callRowCall{{"bash", `{"command":"echo 日本語のテキスト","intent":"Printing 日本語 to the terminal"}`, shellSucceeded("日本語のテキスト", 1)}}},
		{title: "shell through the proxy", calls: []callRowCall{{"bash", `{"command":"curl https://example.com/status","intent":"Checking what the status endpoint reports","network":"proxy"}`, shellSucceeded(`{"status":"ok"}`, 1)}}},
		{title: "shell through the proxy, withheld", calls: []callRowCall{{"bash", `{"command":"curl example.com","intent":"Checking what example.com serves","network":"proxy"}`, callRefused("network not granted")}}},
		{title: "shell withheld", calls: []callRowCall{{"bash", `{"command":"echo forbidden","intent":"Printing a word to test access"}`, callRefused("shell access unavailable; ctrl+x x grants it")}}},
		{title: "shell with invalid Bash", calls: []callRowCall{{"bash", `{"command":"for do done esac fi \"unclosed","intent":"Trying out some broken syntax"}`, callRefused("syntax error")}}},
		{title: "shell without an intent in a new session", calls: []callRowCall{{"bash", `{"command":"ls -la"}`, callRefused("intent is required")}}},
		{title: "shell without an intent in an old session", isFrozen: true, calls: []callRowCall{{"bash", `{"command":"ls -la"}`, shellSucceeded("total 8", 1)}}},
		{title: "shell with an unknown parameter", calls: []callRowCall{{"bash", `{"command":"ls","intent":"Listing the files","colour":"blue"}`, callRefused("unknown parameter: colour")}}},
		{
			title:            "shell with an invalid background task name",
			isBackgroundable: true,
			calls: []callRowCall{{
				"bash",
				`{"command":"python3 -m http.server 8000 --bind 127.0.0.1","intent":"Serving the workspace over HTTP","background":true,"task_name":"http-server","forward_port":8000}`,
				callRefused("task name must match [a-z0-9-]{1,10}"),
			}},
		},
		{title: "shell with arguments that are not JSON", calls: []callRowCall{{"bash", `{"command":`, callRefused("could not parse the arguments")}}},
		{
			title: "several shell calls in one round",
			calls: []callRowCall{
				{"bash", `{"command":"git status --short","intent":"Checking the working tree state"}`, shellSucceeded("M a.go", 1)},
				{"bash", `{"command":"go vet ./...","intent":"Vetting every package"}`, shellFailed("exit(1): vet: a.go:3: unreachable code")},
				{"bash", `{"command":"sleep 5","intent":"Pausing for the build cache"}`, callStopped("the command stopped (user pressed escape)", "user pressed escape")},
			},
		},
		{
			title: "task calls",
			calls: []callRowCall{
				{"task", `{"action":"status","name":"docs"}`, taskAnswered("docs: running")},
				{"task", `{"action":"output","name":"docs"}`, taskAnswered("docs: running\nServing HTTP on 0.0.0.0 port 8080")},
				{"task", `{"action":"restart","name":"docs"}`, taskAnswered("docs: queued, run 2")},
				{"task", `{"action":"stop","name":"docs"}`, taskAnswered("docs: stopped, run 2")},
				{"task", `{"action":"discard","name":"docs"}`, taskAnswered("discarded docs: stopped, run 2")},
			},
		},
		{
			title: "task call naming no task",
			calls: []callRowCall{
				{"task", `{"action":"list"}`, taskAnswered("docs: running\nbuild: done")},
			},
		},
		{title: "task call with an unknown action", calls: []callRowCall{{"task", `{"action":"explode","name":"docs"}`, callRefused("action must be one of: status, output, stop, list, restart, discard")}}},
		{
			title: "shell and task calls mixed in one round",
			calls: []callRowCall{
				{"bash", `{"command":"curl -s localhost:8080 | head -1","intent":"Checking the docs answer requests"}`, shellSucceeded("<!DOCTYPE html>", 1)},
				{"task", `{"action":"stop","name":"docs"}`, taskAnswered("docs: stopped")},
			},
		},
		{title: "read with an overflowing range", calls: []callRowCall{{"read", `{"path":"notes.txt","offset":2,"limit":9223372036854775807}`, readAnswered("two\nthree")}}},
	}...)
}

func customCallRowCases() []callRowCase {
	return []callRowCase{
		{title: "custom tool with intent and command", calls: []callRowCall{{"offload", `{"intent":"reading the requested file","command":"cat foo"}`, shellSucceeded("file contents", 1)}}},
		{title: "custom tool with intent only", calls: []callRowCall{{"offload", `{"intent":"Checking the host machine"}`, shellSilent()}}},
		{title: "custom tool with command only", calls: []callRowCall{{"offload", `{"command":"echo \"hello world\" | cat"}`, shellSucceeded("hello world", 1)}}},
		{title: "custom tool with other arguments", calls: []callRowCall{{"offload", `{"intent":"Reading the requested file","command":"cat foo","workspace":"project"}`, shellSucceeded("file contents", 1)}}},
		{title: "custom tool with multiline shell", calls: []callRowCall{{"offload", `{"intent":"Printing each name in turn","command":"for NAME in one two; do\n  echo \"$NAME\"\ndone"}`, shellSucceeded("one\ntwo", 2)}}},
		{title: "custom tool with a heredoc", calls: []callRowCall{{"offload", `{"intent":"Printing the heredoc body unchanged","command":"cat <<'EOF'\nhello\nEOF"}`, shellSucceeded("hello", 1)}}},
		{title: "custom tool with a long command", calls: []callRowCall{{"offload", `{"intent":"Inspecting the custom tool golden files","command":"git diff --word-diff=plain -- internal/app/painter/testdata/call-rows.ansi internal/app/painter/testdata/call-rows.txt"}`, shellSilent()}}},
		{title: "custom tool with an unsafe intent", calls: []callRowCall{{"offload", `{"intent":"  Checking\tthe\nhost \u001b[31mworks  ","command":"true"}`, shellSilent()}}},
		{title: "custom tool with a failed command", calls: []callRowCall{{"offload", `{"intent":"Checking the failure row rendering","command":"false"}`, shellFailed("exit(1)")}}},
		{title: "custom tool with no promoted arguments", calls: []callRowCall{{"offload", `{"workspace":"project"}`, shellSilent()}}},
	}
}

func callRowEvents(item callRowCase, getTool func(string) (tool.Tool, bool), isStored bool) []agent.Event {
	var events []agent.Event
	for index, toolCall := range item.calls {
		id := fmt.Sprintf("call-%d", index+1)
		request := agent.Event{Kind: agent.ToolCallRequestEvent, ID: id, Name: toolCall.name, Arguments: toolCall.arguments}
		if isStored {
			request.FallbackRendering = call.Describe(request, getTool, nil)
		}
		events = append(events, request)
	}
	for index, toolCall := range item.calls {
		if toolCall.outcome == nil {
			continue
		}
		events = append(events, agent.Event{
			Kind:    agent.ToolCallResultEvent,
			ID:      fmt.Sprintf("call-%d", index+1),
			Name:    toolCall.name,
			Status:  toolCall.outcome.status,
			Text:    toolCall.outcome.text,
			Reason:  toolCall.outcome.reason,
			Took:    toolCall.outcome.took,
			Metrics: toolCall.outcome.metrics,
		})
	}

	return events
}

func drawCallRows(t *testing.T, item callRowCase, columns int, isStored bool) string {
	t.Helper()
	getTool := callRowTools(t, item.isFrozen, item.isBackgroundable)
	events := callRowEvents(item, getTool, isStored)

	var screenOutput bytes.Buffer
	screen := output.NewTerminalOfSize(&screenOutput, columns, 0).AppendOnly().WithoutMessageMarks()
	drawingTool := getTool
	if isStored {
		drawingTool = nil
	}
	picasso := New(screen, false, drawingTool, nil, output.StreamingModeLine)
	for _, event := range events {
		picasso.DrawEvent(event)
	}
	picasso.Close(dynamic.Cancelled)
	screen.End()

	return strings.Trim(strings.ReplaceAll(screenOutput.String(), "\r\n", "\n"), "\n")
}

func drawRunningCallRow(t *testing.T, toolCall callRowCall, columns int) string {
	t.Helper()
	label := call.BuildLabel(
		agent.Event{Kind: agent.ToolCallRequestEvent, ID: "call-1", Name: toolCall.name, Arguments: toolCall.arguments},
		callRowTools(t, false, false),
		nil,
	)
	block := dynamic.NewBlock(func() {})
	block.Add(label, label.TimeLimit)

	return strings.Join(block.RenderRows(columns), "\n")
}

func runningCallRows() []callRowCase {
	return []callRowCase{
		{title: "custom tool running", calls: []callRowCall{{"offload", `{"command":"just test","intent":"Running the whole test suite"}`, nil}}},
		{title: "shell running", calls: []callRowCall{{"bash", `{"command":"just test","intent":"Running the whole test suite"}`, nil}}},
		{title: "shell running through the proxy", calls: []callRowCall{{"bash", `{"command":"curl https://example.com/status","intent":"Checking what the status endpoint reports","network":"proxy"}`, nil}}},
		{title: "shell running a long command", calls: []callRowCall{{"bash", `{"command":"go test -run 'TestGolden' -count=1 ./internal/app/umwelt/ ./internal/app/painter/ ./internal/app/call/","intent":"Regenerating the umwelt golden files"}`, nil}}},
	}
}

func callRowDocument(draw func(item callRowCase, columns int) string, cases []callRowCase) string {
	var sections []string
	for _, item := range cases {
		for _, columns := range callRowColumns {
			sections = append(sections, fmt.Sprintf("── %s · %d columns\n%s\n", item.title, columns, draw(item, columns)))
		}
	}

	return strings.Join(sections, "\n")
}

func TestGoldenEveryShellAndJobRowIsDrawnAsBefore(t *testing.T) {
	settled := callRowDocument(func(item callRowCase, columns int) string {
		return drawCallRows(t, item, columns, false)
	}, callRowCases())
	running := callRowDocument(func(item callRowCase, columns int) string {
		return drawRunningCallRow(t, item.calls[0], columns)
	}, runningCallRows())

	golden.Assert(t, "call-rows.ansi", settled)
	golden.Assert(t, "call-rows.txt", style.Strip(settled))
	golden.Assert(t, "running-call-rows.ansi", running)
	golden.Assert(t, "running-call-rows.txt", style.Strip(running))
}

func TestGoldenAStoredCallIsDrawnAsItWasLive(t *testing.T) {
	for _, item := range callRowCases() {
		for _, columns := range callRowColumns {
			live := drawCallRows(t, item, columns, false)
			stored := drawCallRows(t, item, columns, true)
			if live != stored {
				t.Errorf("%s at %d columns:\n--- live ---\n%s\n--- stored ---\n%s", item.title, columns, style.Strip(live), style.Strip(stored))
			}
		}
	}
}
