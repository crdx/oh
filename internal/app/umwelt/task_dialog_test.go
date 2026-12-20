package umwelt

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/file"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/middleware/async"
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

		managed := managedTasks(t.Context(), manager, func(agent.Event) call.Label { return call.Label{} }, func() []commands.ToolCall { return nil })
		if listed := managed.List(); len(listed) != 1 || listed[0].ID != snapshot.ID {
			t.Errorf("the tasks dialog listed %+v, want the foreground call", listed)
		}
	})
}

func TestTheToolsDialogListsEveryCallThatIsNotATask(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	self.recordedEvents = []agent.Event{
		{Kind: agent.ToolCallRequestEvent, ID: "call-1", Name: "read", Arguments: `{"path":"main.go"}`},
		{Kind: agent.ToolCallRequestEvent, ID: "call-2", Name: "bash", Arguments: `{"command":"just check"}`},
		{Kind: agent.ToolCallRequestEvent, ID: "call-3", Name: "edit", Subagent: "tame-adder"},
		{Kind: agent.ToolCallResultEvent, ID: "call-1", Status: agent.SuccessStatus, Text: "package main"},
		{Kind: agent.ToolCallResultEvent, ID: "call-2", Status: agent.SuccessStatus, Text: "ok"},
		{Kind: agent.ToolCallRequestEvent, ID: "call-4", Name: "write", Arguments: `{"path":"notes.txt"}`},
	}
	calls := self.toolCalls(func(name string) bool { return name == "bash" })
	if len(calls) != 2 || calls[0].Request.Name != "read" || calls[1].Request.Name != "write" {
		t.Fatalf("listed %+v, want the read and the write", calls)
	}
	if calls[0].Result == nil || calls[0].Result.Text != "package main" {
		t.Errorf("the read has result %+v", calls[0].Result)
	}
	if calls[1].Result == nil || calls[1].Result.Status != agent.CancelledStatus {
		t.Errorf("a call left without a result outside a turn has result %+v, want it stopped", calls[1].Result)
	}
}

func TestOnlyACallThatCanRunInTheBackgroundIsATask(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	named := func(name string) tool.Tool {
		return tool.Unavailable(tool.Snapshot{Definition: tool.Definition{Name: name}}, "")
	}
	isTask := taskToolNames([]tool.Tool{
		async.Tool(named("bash"), manager, async.Options{}),
		async.Tool(named("grep"), manager, async.Options{BackgroundUnavailable: "disabled"}),
		named("read"),
	})
	for name, want := range map[string]bool{"bash": true, "grep": false, "read": false} {
		if isTask(name) != want {
			t.Errorf("%s is a task: %t, want %t", name, isTask(name), want)
		}
	}
}

func TestGoldenControlTOpensTheToolsAndTSwitchesToTheTasks(t *testing.T) {
	const columns, lines = 100, 14
	self := dialogShortcutFixture(t)
	rootHandle, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rootHandle.Close() })
	root := file.New(rootHandle, func(string) error { return nil })
	snapshots := file.NewSnapshots()
	self.agent = agent.New("", quietProvider{}, []tool.Tool{read.New(root, snapshots), write.New(root, snapshots)})
	set, err := commands.New(commands.Options{
		Workspace: work.At(t.TempDir()),
		Tasks: managedTasks(t.Context(), tasks.New(t.Context()), self.describeCall, func() []commands.ToolCall {
			return self.toolCalls(func(string) bool { return false })
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	self.commands = fixtureRegistry(t, set)
	self.recordedEvents = []agent.Event{
		{Kind: agent.UserMessageEvent, Text: "tidy main.go"},
		{Kind: agent.ToolCallRequestEvent, ID: "call-1", Name: "read", Arguments: `{"path":"main.go","intent":"Reading the entry point"}`},
		{Kind: agent.ToolCallResultEvent, ID: "call-1", Name: "read", Status: agent.SuccessStatus, Took: 40 * time.Millisecond, Text: "1\tpackage main\n2\t\n3\tfunc main() {}\n"},
		{Kind: agent.ToolCallRequestEvent, ID: "call-2", Name: "write", Arguments: `{"path":"notes.md","content":"# Notes\n\nmain prints nothing yet.\n","intent":"Writing down what main does"}`},
		{Kind: agent.ToolCallResultEvent, ID: "call-2", Name: "write", Status: agent.SuccessStatus, Took: 1500 * time.Millisecond, Text: "Wrote notes.md."},
	}
	inputLine, history := self.inputLine, edit.NewHistory("", historyLimit)
	capture := func() string {
		frame := playScreenOfSize(t, frameOf(self, columns, lines), columns, lines)
		return strings.Join(frame.onScreen(), "\n")
	}
	var steps []string
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Rune, Value: 't', Mod: key.Ctrl})
	steps = append(steps, capture())
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Down})
	steps = append(steps, capture())
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Rune, Value: 't'})
	steps = append(steps, capture())
	compareWithGolden(t, "tools-dialog", ".screen", map[string]func() string{
		"1 ctrl+t opens on the newest call": func() string { return steps[0] },
		"2 down chooses the read":           func() string { return steps[1] },
		"3 t switches to the tasks":         func() string { return steps[2] },
	})
}
