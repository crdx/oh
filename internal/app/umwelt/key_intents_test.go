package umwelt

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/layer"
)

func TestControlCOnlyClearsTheDraftWithoutStoppingOrRecalling(t *testing.T) {
	for _, draft := range []string{"", "unfinished draft"} {
		self, _, inputLine, history, _ := undoFixture(t)
		self.currentTurn.Interject("queued message")
		inputLine.SetText(draft)
		for range 5 {
			self.onKey(inputLine, history, undoKey('c'))
		}
		if self.currentTurn.IsCancelled() || !self.currentTurn.IsRunning() || inputLine.GetText() != "" || self.undo.isPending {
			t.Fatal("ctrl+c did more than clear the draft")
		}
		queued, _ := self.currentTurn.TakeInterjections()
		if queued != "queued message" {
			t.Fatalf("ctrl+c changed the queued message: %q", queued)
		}
		self.onTurnEnd()
	}
}

func TestControlCDoesNotStopAHostCommand(t *testing.T) {
	var drawn bytes.Buffer
	self := testConversation(t, &drawn)
	self.settleAccess()
	held := holdHostCommands(self)
	history := edit.NewHistory("", historyLimit)
	inputLine := edit.NewInput(history)
	if err := self.startHostCommand(t.TempDir(), "held command"); err != nil {
		t.Fatal(err)
	}
	<-held.started
	for range 5 {
		self.apply(inputLine, history, undoKey('c'))
	}
	if self.hostCommand.isStopping || !self.isHostCommandUnderway() {
		t.Fatal("ctrl+c stopped the host command")
	}
	self.apply(inputLine, history, key.Key{Code: key.Escape})
	endHeldHostCommand(t, self)
}

func TestEscapeClosesHelpBeforeStoppingTheTurn(t *testing.T) {
	self, _, inputLine, history, _ := undoFixture(t)
	self.currentTurn.Interject("queued message")
	inputLine.SetText("unfinished draft")
	self.onKey(inputLine, history, shortcutHelpKey())
	self.onKey(inputLine, history, key.Key{Code: key.Escape})
	if self.layers.HandlesKeys() || self.currentTurn.IsCancelled() || inputLine.GetText() != "unfinished draft" {
		t.Fatal("the first escape did more than close help")
	}
	self.onKey(inputLine, history, key.Key{Code: key.Escape})
	if !self.currentTurn.IsCancelled() || inputLine.GetText() != "unfinished draft" {
		t.Fatalf("the second escape did not stop the turn alone: %q", inputLine.GetText())
	}
	self.onTurnEnd()
}

func TestAltEscapeStopsThePanelAndNeverTheTurn(t *testing.T) {
	self, _, inputLine, history, _ := undoFixture(t)
	panel := layer.NewPanel()
	self.layers = layer.NewStack(panel)
	panel.Loop("Film", [][]string{{"one"}, {"two"}}, time.Second)
	self.show(inputLine)
	if self.layers.GetNextRefresh().IsZero() {
		t.Fatal("the loop never started")
	}
	for range 2 {
		self.onKey(inputLine, history, key.Key{Code: key.Escape, Mod: key.Alt})
		if !self.layers.GetNextRefresh().IsZero() || self.currentTurn.IsCancelled() {
			t.Fatalf("next frame at %v, turn stopped: %v", self.layers.GetNextRefresh(), self.currentTurn.IsCancelled())
		}
	}
	self.onKey(inputLine, history, key.Key{Code: key.Escape})
	if !self.currentTurn.IsCancelled() {
		t.Fatal("a plain escape did not stop the turn")
	}
	self.onTurnEnd()
}

func TestAStopKeyStopsTheTurnAndHoldsTheQueue(t *testing.T) {
	for name, stopKey := range map[string]key.Key{
		"escape": {Code: key.Escape},
		"ctrl+d": undoKey('d'),
	} {
		t.Run(name, func(t *testing.T) {
			self, provider, inputLine, history, _ := undoFixture(t)
			self.currentTurn.Interject("queued message")
			inputLine.SetText("unfinished draft")
			self.onKey(inputLine, history, stopKey)
			if !self.currentTurn.IsCancelled() || inputLine.GetText() != "unfinished draft" {
				t.Fatalf("the key took the queue back rather than stop the turn: %q", inputLine.GetText())
			}
			self.onTurnEnd()
			if self.currentTurn.IsRunning() {
				t.Fatal("the stop started another turn")
			}
			for _, item := range provider.items {
				if strings.Contains(string(item), "queued message") {
					t.Fatalf("the stop sent the queued message: %s", item)
				}
			}
			if queued := self.currentTurn.GetInterjections(); len(queued) != 1 || queued[0] != "queued message" {
				t.Fatalf("the stop lost the queued message: %q", queued)
			}
		})
	}
}

func TestEscapeStopsTheForegroundCommandBeforeTheTurn(t *testing.T) {
	self, _, inputLine, history, _ := undoFixture(t)
	held := holdHostCommands(self)
	if err := self.startHostCommand(t.TempDir(), "held command"); err != nil {
		t.Fatal(err)
	}
	<-held.started
	self.onKey(inputLine, history, key.Key{Code: key.Escape})
	if self.currentTurn.IsCancelled() || !self.hostCommand.isStopping {
		t.Fatal("the first escape did not stop only the host command")
	}
	endHeldHostCommand(t, self)
	self.onKey(inputLine, history, key.Key{Code: key.Escape})
	if !self.currentTurn.IsCancelled() {
		t.Fatal("the second escape did not stop the turn")
	}
	self.onTurnEnd()
}
