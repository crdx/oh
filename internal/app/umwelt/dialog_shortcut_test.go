package umwelt

import (
	"bytes"
	"testing"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/key"
)

func dialogShortcutFixture(t *testing.T) *App {
	t.Helper()
	self := testConversation(t, &bytes.Buffer{})
	self.inputLine = edit.NewInput(edit.NewHistory("", historyLimit))
	snapshot := func(name string) (tasks.Snapshot, error) { return tasks.Snapshot{ID: name}, nil }
	set, err := commands.New(commands.Options{
		Workspace: work.At(t.TempDir()),
		Subagents: commands.Subagents{
			Progress:     func() []commands.SubagentProgress { return nil },
			Conversation: func(name string) (document.Content, error) { return document.Content{Title: name}, nil },
		},
		Tasks: commands.Tasks{
			List:         func() []tasks.Snapshot { return nil },
			Status:       snapshot,
			Output:       snapshot,
			Stop:         func(string, string) error { return nil },
			Restart:      snapshot,
			Discard:      snapshot,
			Calls:        func() []commands.ToolCall { return nil },
			DescribeCall: func(agent.Event) call.Label { return call.Label{} },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	self.commands = fixtureRegistry(t, set)
	return self
}

func TestControlSAndControlTToggleTheirDialogsAndKeepTheDraft(t *testing.T) {
	self := dialogShortcutFixture(t)
	inputLine, history := self.inputLine, edit.NewHistory("", historyLimit)
	inputLine.SetText("keep this draft")
	before := len(self.recordedEvents)
	press := func(letter rune) {
		self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Rune, Value: letter, Mod: key.Ctrl})
	}

	press('s')
	if !self.layers.IsFrom("/subs") {
		t.Fatalf("^S opened %+v", self.layers)
	}
	press('t')
	if !self.layers.IsFrom("/tools") {
		t.Fatalf("^T over the subagents opened %+v", self.layers)
	}
	press('t')
	if self.layers.HandlesKeys() {
		t.Fatal("a second ^T left the tools open")
	}
	press('s')
	press('s')
	if self.layers.HandlesKeys() {
		t.Fatal("a second ^S left the subagents open")
	}

	self.handleCommand("/tools")
	press('t')
	if self.layers.HandlesKeys() {
		t.Fatal("^T left a typed /tools open")
	}
	press('/')
	if !self.layers.IsFrom(shortcutHelpOrigin) {
		t.Fatal("^/ did not open the shortcut reference")
	}
	press('s')
	if !self.layers.IsFrom("/subs") {
		t.Fatal("^S over the shortcut reference did not open the subagents")
	}
	press('/')
	press('/')
	if self.layers.HandlesKeys() {
		t.Fatal("a second ^/ left the shortcut reference open")
	}
	self.handleCommand("/subs")
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.PasteStart})
	for _, letter := range "qx" {
		self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Rune, Value: letter})
	}
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Escape})
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.PasteEnd})
	if !self.layers.HandlesKeys() {
		t.Fatal("a paste closed the open dialog")
	}
	if inputLine.Text() != "keep this draft" || len(self.recordedEvents) != before {
		t.Fatal("a dialog shortcut changed the draft or the conversation")
	}
}

func TestDialogShortcutsDoNotOpenInsideAPaste(t *testing.T) {
	self := dialogShortcutFixture(t)
	history := edit.NewHistory("", historyLimit)
	self.handleKeypressAndShowInput(self.inputLine, history, key.Key{Code: key.PasteStart})
	self.handleKeypressAndShowInput(self.inputLine, history, key.Key{Code: key.Rune, Value: 's', Mod: key.Ctrl})
	if self.layers.HandlesKeys() || !self.inputLine.IsPasting() {
		t.Fatal("^S took over a paste")
	}
}
