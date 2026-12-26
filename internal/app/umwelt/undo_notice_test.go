package umwelt

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/interrupt"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/style"
)

func TestUndoStopsAreRecordedWithoutDrawingTheRoutineNotice(t *testing.T) {
	self, _, inputLine, history, drawn := undoFixture(t)
	inputLine.SetText("keep this draft")
	self.undo.restoreJournal = func() error { return errors.New("disk unavailable") }
	self.onKey(inputLine, history, undoKey('z'))
	self.onTurnEnd()
	isRecorded := false
	for _, event := range self.recordedEvents {
		if event.Kind == agent.InterruptionEvent && event.Name == string(interrupt.ControlZ) {
			isRecorded = true
		}
	}
	if !isRecorded {
		t.Fatal("undo discarded its interruption reason after a failed restore")
	}
	if strings.Contains(style.Strip(drawn.String()), interrupt.FormatNotice(interrupt.BuildEvent(interrupt.ControlZ))) {
		t.Fatal("undo drew its internal interruption notice")
	}
	if self.feedback.GetMessage().Text != fmt.Sprintf(tr.UndoFailureStopped, "disk unavailable") {
		t.Fatalf("unexpected failure: %q", self.feedback.GetMessage().Text)
	}
	if inputLine.GetText() != "keep this draft" || self.currentTurn.IsRunning() {
		t.Fatal("failed undo changed the draft or restarted the turn")
	}
}

func TestFailedUndoOfACompletedTurnDoesNotClaimToHaveStoppedIt(t *testing.T) {
	self, _, inputLine, history, _ := undoFixture(t)
	self.onTurnEnd()
	self.undo.restoreJournal = func() error { return errors.New("disk unavailable") }
	self.onKey(inputLine, history, undoKey('z'))
	if self.feedback.GetMessage().Text != fmt.Sprintf(tr.UndoFailure, "disk unavailable") {
		t.Fatalf("completed-turn failure claimed an interruption: %q", self.feedback.GetMessage().Text)
	}
}

func TestCancellingAPendingUndoLeavesQueuedInputPending(t *testing.T) {
	self, _, inputLine, history, _ := undoFixture(t)
	self.onKey(inputLine, history, undoKey('z'))
	self.currentTurn.Interject("keep this queued")
	self.onKey(inputLine, history, undoKey('c'))
	self.onTurnEnd()
	if self.currentTurn.IsRunning() || !self.currentTurn.HasInterjections() {
		t.Fatal("cancelling undo sent or lost queued input")
	}
	self.onKey(inputLine, history, undoKey('z'))
	if inputLine.GetText() != "keep this queued" {
		t.Fatalf("the queued input could not be recalled: %q", inputLine.GetText())
	}
}

func TestGoldenFailedUndoExplainsTheFailureWithoutAnExtraStopNotice(t *testing.T) {
	passes := map[string]func() string{}
	for _, stage := range []string{"1 stopped failure", "2 completed failure", "3 queued input"} {
		passes[stage] = func() string {
			self, _, inputLine, history, drawn := undoFixture(t)
			inputLine.SetText("keep this draft")
			if stage == "2 completed failure" {
				self.onTurnEnd()
			}
			self.undo.restoreJournal = func() error { return errors.New("disk unavailable") }
			self.onKey(inputLine, history, undoKey('z'))
			if stage == "3 queued input" {
				self.currentTurn.Interject("new queued message")
			}
			if self.currentTurn.IsRunning() {
				self.onTurnEnd()
			}
			self.show(inputLine)
			return drawn.String()
		}
	}
	compareWithGolden(t, "undo-failure", ".ansi", passes)
	compareWithGolden(t, "undo-failure", ".screen", showPasses(t, passes))
}

func TestSuccessfulUndoRetryClearsItsPreviousFailure(t *testing.T) {
	self, _, inputLine, history, _ := undoFixture(t)
	restoreJournal := self.undo.restoreJournal
	self.undo.restoreJournal = func() error { return errors.New("disk unavailable") }
	self.onKey(inputLine, history, undoKey('z'))
	self.onTurnEnd()
	self.undo.restoreJournal = restoreJournal
	self.onKey(inputLine, history, undoKey('z'))
	if !self.feedback.IsEmpty() || inputLine.GetText() != "a mistaken message" {
		t.Fatal("successful retry left its failure message or did not restore the draft")
	}
}
