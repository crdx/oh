package umwelt

import (
	"testing"

	"crdx.org/oh/pkg/ui/key"
)

func keysHandledBeforeTheInput() map[string][]key.Key {
	return map[string][]key.Key{
		"ctrl+,":       {controlComma},
		"ctrl+l":       {controlL},
		"ctrl+s twice": {undoKey('s'), undoKey('s')},
		"ctrl+t twice": {undoKey('t'), undoKey('t')},
		"ctrl+/ twice": {shortcutHelpKey(), shortcutHelpKey()},
	}
}

func idleAfter(t *testing.T, draft string, keypresses ...key.Key) *App {
	t.Helper()

	self, _, inputLine, history, _ := undoFixture(t)
	self.onTurnEnd()
	self.views.Replace(defaultViews(t))
	inputLine.SetText(draft)
	for _, keypress := range keypresses {
		self.onKey(inputLine, history, keypress)
	}

	return self
}

func continuesAfter(t *testing.T, keypresses ...key.Key) bool {
	t.Helper()

	self := idleAfter(t, "", keypresses...)
	isContinuing := self.currentTurn.IsRunning()
	if isContinuing {
		for report := range self.currentTurn.GetEvents() {
			self.onTurn(report)
		}
		self.onTurnEnd()
	}

	return isContinuing
}

func TestAKeyHandledBeforeTheInputBreaksTheDraftClearingSequence(t *testing.T) {
	if self := idleAfter(t, "draft", undoKey('c'), undoKey('c')); self.inputLine.GetText() != "" {
		t.Fatalf("two ctrl+cs left the draft: %q", self.inputLine.GetText())
	}
	for name, between := range keysHandledBeforeTheInput() {
		keypresses := append(append([]key.Key{undoKey('c')}, between...), undoKey('c'))
		if self := idleAfter(t, "draft", keypresses...); self.inputLine.GetText() != "draft" {
			t.Errorf("a ctrl+c before %s cleared the draft after it: %q", name, self.inputLine.GetText())
		}
	}
}

func TestAKeyHandledBeforeTheInputBreaksTheDoubleEnter(t *testing.T) {
	enter := key.Key{Code: key.Enter}
	if !continuesAfter(t, enter, enter) {
		t.Fatal("a double enter did not continue")
	}
	for name, between := range keysHandledBeforeTheInput() {
		keypresses := append(append([]key.Key{enter}, between...), enter)
		if continuesAfter(t, keypresses...) {
			t.Errorf("an enter on each side of %s continued", name)
		}
	}
}

func TestAKeyHandledBeforeTheInputKeepsAPendingTakeBack(t *testing.T) {
	keys := keysHandledBeforeTheInput()
	keys["ctrl+t left open"] = []key.Key{undoKey('t')}
	for name, between := range keys {
		self, provider, inputLine, history, _ := undoFixture(t)
		self.onKey(inputLine, history, undoKey('z'))
		for _, keypress := range between {
			self.onKey(inputLine, history, keypress)
		}
		if !self.undo.isPending {
			t.Errorf("%s cancelled the pending take-back", name)
			self.onTurnEnd()
			continue
		}
		self.onTurnEnd()
		if len(provider.items) != 0 || inputLine.GetText() != "a mistaken message" {
			t.Errorf("the take-back after %s left %d items and the draft %q", name, len(provider.items), inputLine.GetText())
		}
	}
}
