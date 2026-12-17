package harness

import (
	"bytes"
	"testing"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/modal"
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
			Conversation: func(name string) (modal.Content, error) { return modal.Content{Title: name}, nil },
		},
		Tasks: commands.Tasks{
			List:          func() []tasks.Snapshot { return nil },
			Status:        snapshot,
			Output:        snapshot,
			Stop:          func(string, string) error { return nil },
			Restart:       snapshot,
			Discard:       snapshot,
			PruneFinished: func() []string { return nil },
			DescribeCall:  func(tasks.Snapshot) call.Label { return call.Label{} },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	self.commands = fixtureRegistry(t, set)
	return self
}

func TestControlOAndControlTToggleTheirDialogsAndKeepTheDraft(t *testing.T) {
	self := dialogShortcutFixture(t)
	inputLine, history := self.inputLine, edit.NewHistory("", historyLimit)
	inputLine.SetText("keep this draft")
	before := len(self.recordedEvents)
	press := func(letter rune) {
		self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Rune, Value: letter, Mod: key.Ctrl})
	}

	press('o')
	subagents := self.dialog
	if !self.dialog.isFrom("/subs") {
		t.Fatalf("^O opened %+v", self.dialog)
	}
	press('t')
	if self.dialog == subagents || !self.dialog.isFrom("/tasks") {
		t.Fatalf("^T over the subagents opened %+v", self.dialog)
	}
	press('t')
	if self.dialog != nil {
		t.Fatal("a second ^T left the tasks open")
	}
	press('o')
	press('o')
	if self.dialog != nil {
		t.Fatal("a second ^O left the subagents open")
	}

	self.handleCommand("/tasks")
	press('t')
	if self.dialog != nil {
		t.Fatal("^T left a typed /tasks open")
	}
	press('/')
	if !self.dialog.isFrom(shortcutHelpOrigin) {
		t.Fatal("^/ did not open the shortcut reference")
	}
	press('o')
	if !self.dialog.isFrom("/subs") {
		t.Fatal("^O over the shortcut reference did not open the subagents")
	}
	press('/')
	press('/')
	if self.dialog != nil {
		t.Fatal("a second ^/ left the shortcut reference open")
	}
	self.handleCommand("/subs")
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.PasteStart})
	for _, letter := range "qx" {
		self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Rune, Value: letter})
	}
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Escape})
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.PasteEnd})
	if self.dialog == nil {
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
	self.handleKeypressAndShowInput(self.inputLine, history, key.Key{Code: key.Rune, Value: 'o', Mod: key.Ctrl})
	if self.dialog != nil || !self.inputLine.IsPasting() {
		t.Fatal("^O took over a paste")
	}
}
