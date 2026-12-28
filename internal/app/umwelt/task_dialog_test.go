package umwelt

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/interrupt"
	"crdx.org/oh/internal/app/turn"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/middleware/async"
	"crdx.org/oh/pkg/toolbox/bash"
	"crdx.org/oh/pkg/toolbox/read"
	"crdx.org/oh/pkg/toolbox/write"
	"crdx.org/oh/pkg/ui/key"
)

func TestTheTasksDialogListsForegroundCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		snapshot, err := manager.Start(t.Context(), "", "bash", false, false, func(context.Context) (tool.ToolCallResult, error) {
			return tool.ToolCallResult{Output: "done"}, nil
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := manager.WaitOrDetach(t.Context(), snapshot.ID); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		managed := buildManagedTasks(t.Context(), manager, func(agent.Event) call.Label { return call.Label{} }, func() []commands.ToolCall { return nil })
		if listed := managed.List(); len(listed) != 1 || listed[0].ID != snapshot.ID {
			t.Errorf("the tasks dialog listed %+v, want the foreground call", listed)
		}
	})
}

func startFinishedTask(t *testing.T, manager *tasks.Manager) string {
	t.Helper()
	snapshot, err := manager.Start(t.Context(), "", "bash", false, false, func(context.Context) (tool.ToolCallResult, error) {
		return tool.ToolCallResult{Output: "ok"}, nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.WaitOrDetach(t.Context(), snapshot.ID); err != nil {
		t.Fatal(err)
	}
	return snapshot.ID
}

func listedCallIDs(calls []commands.ToolCall) []string {
	var ids []string
	for _, toolCall := range calls {
		ids = append(ids, toolCall.Request.ID)
	}
	return ids
}

func isBash(name string) bool { return name == "bash" }

func TestTheToolsDialogListsEveryCallThatIsNotATask(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	self.tasks = tasks.New(t.Context())
	defer self.tasks.Close()
	taskName := startFinishedTask(t, self.tasks)
	self.recordedEvents = []agent.Event{
		{Kind: agent.ToolCallRequestEvent, ID: "call-1", Name: "read", Arguments: `{"path":"main.go"}`},
		{Kind: agent.ToolCallRequestEvent, ID: "call-2", Name: "bash", Arguments: `{"command":"just check"}`},
		{Kind: agent.ToolCallRequestEvent, ID: "call-3", Name: "edit", Subagent: "tame-adder"},
		{Kind: agent.ToolCallRequestEvent, ID: "call-4", Name: "bash", Arguments: `{}`},
		{Kind: agent.ToolCallResultEvent, ID: "call-1", Status: agent.SuccessStatus, Text: "package main"},
		{Kind: agent.ToolCallResultEvent, ID: "call-2", Status: agent.SuccessStatus, Text: "ok", Task: taskName},
		{Kind: agent.ToolCallResultEvent, ID: "call-4", Status: agent.ErrorStatus, Text: "command is required"},
		{Kind: agent.ToolCallRequestEvent, ID: "call-5", Name: "write", Arguments: `{"path":"notes.txt"}`},
	}
	calls := self.listToolCalls(isBash)
	if ids := listedCallIDs(calls); !slices.Equal(ids, []string{"call-1", "call-4", "call-5"}) {
		t.Fatalf("listed %v, want the read, the bash call that never became a task, and the write", ids)
	}
	if calls[0].Result == nil || calls[0].Result.Text != "package main" {
		t.Errorf("the read has result %+v", calls[0].Result)
	}
	if calls[2].Result == nil || calls[2].Result.Status != agent.CancelledStatus {
		t.Errorf("a call left without a result outside a turn has result %+v, want it stopped", calls[2].Result)
	}
}

func TestTheToolsDialogListsForegroundTasksThatDidNotOutliveTheirSession(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	self.tasks = tasks.New(t.Context())
	defer self.tasks.Close()
	self.tasks.Restore([]tasks.Snapshot{{ID: "docs", ToolName: "bash", State: tasks.Done}})
	taskName := startFinishedTask(t, self.tasks)
	self.recordedEvents = []agent.Event{
		{Kind: agent.ToolCallRequestEvent, ID: "call-1", Name: "bash"},
		{Kind: agent.ToolCallResultEvent, ID: "call-1", Status: agent.SuccessStatus, Text: "earlier", Task: taskName},
		{Kind: agent.ToolCallRequestEvent, ID: "call-2", Name: "bash"},
		{Kind: agent.ToolCallResultEvent, ID: "call-2", Status: agent.InfoStatus, Text: "backgrounded", Task: "docs"},
	}
	self.restoredEventCount = len(self.recordedEvents)
	self.recordedEvents = append(
		self.recordedEvents,
		agent.Event{Kind: agent.ToolCallRequestEvent, ID: "call-3", Name: "bash"},
		agent.Event{Kind: agent.ToolCallResultEvent, ID: "call-3", Status: agent.SuccessStatus, Text: "ok", Task: taskName},
	)
	if ids := listedCallIDs(self.listToolCalls(isBash)); !slices.Equal(ids, []string{"call-1"}) {
		t.Errorf("listed %v, want only the foreground call of the earlier run, which no task holds any more", ids)
	}
}

func TestTheToolsDialogShowsOnlyThisTurnsUnansweredCallsAsRunning(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	self.recordedEvents = []agent.Event{
		{Kind: agent.ToolCallRequestEvent, ID: "call-1", Name: "read"},
		interrupt.BuildEvent(interrupt.ProcessExit),
		{Kind: agent.UserMessageEvent, Text: "carry on"},
		{Kind: agent.ToolCallRequestEvent, ID: "call-2", Name: "read"},
		{Kind: agent.ToolCallRequestEvent, ID: "call-3", Name: "bash"},
	}
	self.currentTurn = Turn{Stream: turn.Adopt(nil, nil, turn.State{Running: true})}
	calls := self.listToolCalls(isBash)
	if ids := listedCallIDs(calls); !slices.Equal(ids, []string{"call-1", "call-2"}) {
		t.Fatalf("listed %v, want the two reads and not the running task", ids)
	}
	if calls[0].Result == nil || calls[0].Result.Status != agent.CancelledStatus {
		t.Errorf("the call the session closed on has result %+v, want it stopped", calls[0].Result)
	}
	if calls[1].Result != nil {
		t.Errorf("the running call has result %+v", calls[1].Result)
	}
}

func TestACallThatNeverAnsweredEndsWhenItWasAsked(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	askedAt := time.Date(2026, time.March, 18, 12, 0, 0, 0, time.UTC)
	self.recordedEvents = []agent.Event{{Kind: agent.ToolCallRequestEvent, ID: "call-1", Name: "read", RecordedAt: askedAt}}
	calls := self.listToolCalls(isBash)
	if len(calls) != 1 || calls[0].Result == nil || !calls[0].Result.RecordedAt.Equal(askedAt) {
		t.Errorf("listed %+v, want one stopped call that ended at %s", calls, askedAt)
	}
}

func TestTheToolsDialogParsesACallOnlyOnce(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	parsed := 0
	self.agent = agent.New("", quietProvider{}, []tool.Tool{
		tool.Implement(tool.Definition{Name: "read"}, func(struct{}) tool.CallRendering { return tool.CallRendering{Subject: "main.go"} }).
			Validate(func(struct{}) error {
				parsed++
				return nil
			}).
			RunPlain(func(context.Context, struct{}) (string, error) { return "", nil }),
	})
	request := agent.Event{Kind: agent.ToolCallRequestEvent, ID: "call-1", Name: "read", Arguments: `{}`}
	for range 3 {
		if label := self.describeCall(request); label.Subject != "main.go" {
			t.Errorf("described the call as %+v", label)
		}
	}
	if parsed != 1 {
		t.Errorf("parsed the call %d times", parsed)
	}
}

func TestOnlyACallThatCanRunInTheBackgroundIsATask(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	named := func(name string) tool.Tool {
		return tool.BuildUnavailable(tool.Snapshot{Definition: tool.Definition{Name: name}}, "")
	}
	isTask := matchTaskToolNames([]tool.Tool{
		async.WrapTool(named("bash"), manager, async.Options{}),
		async.WrapTool(named("grep"), manager, async.Options{BackgroundUnavailable: "disabled"}),
		named("read"),
	})
	for name, want := range map[string]bool{"bash": true, "grep": false, "read": false} {
		if isTask(name) != want {
			t.Errorf("%s is a task: %t, want %t", name, isTask(name), want)
		}
	}
}

func TestGoldenControlTOpensToolsDialog(t *testing.T) {
	const columns, lines = 100, 14
	self := dialogShortcutFixture(t)
	rootHandle, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rootHandle.Close() })
	root := file.New(rootHandle, func(string) error { return nil })
	snapshots := file.NewSnapshots()
	self.agent = agent.New("", quietProvider{}, []tool.Tool{
		read.New(root, snapshots),
		write.New(root, snapshots),
		bash.New(
			root,
			func(context.Context) (sandbox.Policy, error) { return sandbox.Policy{}, nil },
			func(context.Context, string, string) (string, func(), error) { return "", func() {}, nil },
			sandbox.Direct(),
			true,
		),
	})
	start := time.Date(2026, time.March, 18, 12, 0, 0, 0, time.UTC)
	manager := tasks.New(t.Context())
	defer manager.Close()
	manager.Restore([]tasks.Snapshot{{
		ID:         "check",
		ToolName:   "bash",
		State:      tasks.Done,
		StartedAt:  start.Add(time.Second),
		EndedAt:    start.Add(4 * time.Second),
		Invocation: &tasks.Invocation{Arguments: `{"command":"just check"}`},
		Output:     "all checks passed\n",
	}})
	set, err := commands.New(commands.Options{
		Workspace: work.At(t.TempDir()),
		Tasks: buildManagedTasks(t.Context(), manager, self.describeCall, func() []commands.ToolCall {
			return self.listToolCalls(func(string) bool { return false })
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	self.commands = fixtureRegistry(t, set)
	self.recordedEvents = []agent.Event{
		{Kind: agent.UserMessageEvent, Text: "tidy main.go"},
		{Kind: agent.ToolCallRequestEvent, ID: "call-1", Name: "read", Arguments: `{"path":"main.go","intent":"Reading the entry point"}`},
		{Kind: agent.ToolCallResultEvent, ID: "call-1", Name: "read", Status: agent.SuccessStatus, Took: 40 * time.Millisecond, Text: "1\tpackage main\n2\t\n3\tfunc main() {}\n", RecordedAt: start.Add(time.Second)},
		{Kind: agent.ToolCallRequestEvent, ID: "call-2", Name: "write", Arguments: `{"path":"notes.md","content":"# Notes\n\nmain prints nothing yet.\n","intent":"Writing down what main does"}`},
		{Kind: agent.ToolCallResultEvent, ID: "call-2", Name: "write", Status: agent.SuccessStatus, Took: 1500 * time.Millisecond, Text: "Wrote notes.md.", RecordedAt: start.Add(6 * time.Second)},
	}
	inputLine, history := self.inputLine, edit.NewHistory("", historyLimit)
	capture := func() string {
		frame := playScreenOfSize(t, frameOf(self, columns, lines), columns, lines)
		return strings.Join(frame.onScreen(), "\n")
	}
	var steps []string
	self.onKey(inputLine, history, key.Key{Code: key.Rune, Value: 't', Mod: key.Ctrl})
	steps = append(steps, capture())
	self.onKey(inputLine, history, key.Key{Code: key.Down})
	steps = append(steps, capture())
	self.onKey(inputLine, history, key.Key{Code: key.Down})
	steps = append(steps, capture())
	compareWithGolden(t, "tools-dialog", ".screen", map[string]func() string{
		"1 ctrl+t opens on the newest call":            func() string { return steps[0] },
		"2 down chooses the task that ended before it": func() string { return steps[1] },
		"3 down chooses the read that came first":      func() string { return steps[2] },
	})
}
