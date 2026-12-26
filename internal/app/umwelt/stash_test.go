package umwelt

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/bar"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/stash"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

var stashKey = key.Key{Code: key.Rune, Value: 's', Mod: key.Ctrl | key.Shift}

func TestStashingDuringATurnDoesNotQueueOrSendTheDraft(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	self.currentTurn.Stream = testRunningTurnStream()
	self.draftStash = stash.NewMemory()
	history := edit.NewHistory("", historyLimit)
	inputLine := edit.NewInput(history)
	inputLine.SetText("ask this later")

	if !self.apply(inputLine, history, stashKey) {
		t.Fatal("stashing ended the session")
	}

	if got := inputLine.GetText(); got != "" {
		t.Errorf("stashing left input %q", got)
	}
	if self.draftStash.Count() != 1 {
		t.Errorf("got %d stashed drafts, want 1", self.draftStash.Count())
	}
	if self.currentTurn.HasInterjections() {
		t.Error("the stashed draft entered the turn queue")
	}

	recalled := edit.NewInput(history)
	recalled.Apply(key.Key{Code: key.Up}, true)
	if got := recalled.GetText(); got != "" {
		t.Errorf("the stashed draft entered history as %q", got)
	}
}

func TestAStashWriteFailureKeepsTheDraft(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	failure := errors.New("disk full")
	var err error
	self.draftStash, err = stash.Open(t.TempDir(), func() error { return failure })
	if err != nil {
		t.Fatal(err)
	}
	inputLine := edit.NewInput(nil)
	inputLine.SetText("do not lose this")

	self.apply(inputLine, nil, stashKey)
	if got := inputLine.GetText(); got != "do not lose this" {
		t.Errorf("failed stash changed the draft to %q", got)
	}
	if self.draftStash.Count() != 0 {
		t.Errorf("failed stash left %d entries", self.draftStash.Count())
	}
	if got := self.feedback.GetMessage().Text; !strings.Contains(got, failure.Error()) {
		t.Errorf("failure feedback was %q", got)
	}
}

func TestStashedDraftsPopNewestFirst(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	self.draftStash = stash.NewMemory()
	inputLine := edit.NewInput(nil)

	for _, draft := range []string{"first", "second"} {
		inputLine.SetText(draft)
		self.apply(inputLine, nil, stashKey)
	}

	self.apply(inputLine, nil, stashKey)
	if got := inputLine.GetText(); got != "second" {
		t.Errorf("restored %q, want the newest draft", got)
	}
	if self.draftStash.Count() != 1 {
		t.Errorf("got %d drafts left, want 1", self.draftStash.Count())
	}

	inputLine.Reset()
	self.apply(inputLine, nil, stashKey)
	if got := inputLine.GetText(); got != "first" {
		t.Errorf("restored %q, want the oldest draft", got)
	}
	if self.draftStash.Count() != 0 {
		t.Errorf("got %d drafts left, want none", self.draftStash.Count())
	}
}

func TestControlShiftSOnEmptyInputPopsTheStash(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	self.draftStash = stash.NewMemory()
	if _, err := self.draftStash.Push("come back to this"); err != nil {
		t.Fatal(err)
	}
	inputLine := edit.NewInput(nil)

	self.apply(inputLine, nil, stashKey)
	if got := inputLine.GetText(); got != "come back to this" {
		t.Errorf("restored %q", got)
	}
	if self.draftStash.Count() != 0 {
		t.Errorf("got %d drafts left, want none", self.draftStash.Count())
	}
}

func TestControlShiftSOnEmptyInputAndEmptyStashSaysNothing(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	self.draftStash = stash.NewMemory()
	inputLine := edit.NewInput(nil)

	self.apply(inputLine, nil, stashKey)
	if got := self.feedback.GetMessage().Text; got != "" {
		t.Errorf("empty stash said %q", got)
	}
}

func TestAForkKeepsAnIndependentCopyOfStashedDrafts(t *testing.T) {
	const (
		pressStash   = "\x1b[115;6u"
		firstDraft   = "check the docs"
		lastDraft    = "try another approach"
		sourceAnswer = "Ready for drafts."
		forkAnswer   = "The fork is ready."
	)
	rig := newInteractiveRig(t, sourceAnswer, forkAnswer)
	conversation := rig.start("--yolo", "-m", "opencode-go/fake", "Begin the source session.")
	conversation.waitFor(sourceAnswer)
	conversation.typeAndSettle(firstDraft + pressStash + lastDraft + pressStash)
	conversation.waitForShown("🗃️ 2")

	stored := rig.storedSessions()
	if len(stored) != 1 {
		t.Fatalf("got %d sessions before /fork, want 1", len(stored))
	}
	sourceName := stored[0].Name
	forkPrompt := "This session was forked from " + sourceName
	conversation.typeText("/fork -m opencode-go/fake" + pressEnter)
	conversation.waitFor(forkPrompt)
	conversation.waitFor(forkAnswer)
	conversation.waitForShown("🗃️ 2")
	conversation.requireHidden(firstDraft)
	conversation.requireHidden(lastDraft)
	conversation.quit()

	stored = rig.storedSessions()
	if len(stored) != 2 {
		t.Fatalf("got %d sessions after /fork, want 2", len(stored))
	}
	forkName := stored[0].Name
	if forkName == sourceName {
		forkName = stored[1].Name
	}
	resumed := rig.start("-r", forkName)
	resumed.waitFor(forkPrompt)
	resumed.typeAndSettle(pressStash)
	resumed.waitForShown(lastDraft)
	resumed.waitForShown("🗃️ 1")
	resumed.typeAndSettle(clearInput + pressStash)
	resumed.waitForShown(firstDraft)
	resumed.requireHidden("🗃️")
	resumed.typeAndSettle(clearInput)
	resumed.quit()

	sourceStash, err := stash.Open(filepath.Join(rig.stateDirectory, "org.crdx", "oh", "sessions", sourceName), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := sourceStash.Count(); got != 2 {
		t.Errorf("source still has %d stashed drafts, want 2", got)
	}
}

func stashGoldenStream(t *testing.T, drafts int, doesPop bool) string {
	t.Helper()

	var screenOutput bytes.Buffer
	self := testConversation(t, &screenOutput)
	self.screen = output.NewTerminalOfSize(&screenOutput, replayColumns, replayLines)
	self.draftStash = stash.NewMemory()

	layout, err := configFrom(t, "").BuildLayout(availableSegments(work.At(workspaceMarker), self))
	if err != nil {
		t.Fatal(err)
	}
	self.display.bar = bar.NewConfiguration(nil, layout)

	inputLine := edit.NewInput(nil)
	self.show(inputLine)
	for index := range drafts {
		inputLine.SetText(strings.Repeat("later ", index) + "future task")
		self.onKey(inputLine, nil, stashKey)
	}
	if doesPop {
		self.onKey(inputLine, nil, stashKey)
	}

	return screenOutput.String()
}

func TestGoldenTheDefaultBarShowsTheStashCount(t *testing.T) {
	passes := map[string]func() string{
		"empty stash has no mark": func() string { return stashGoldenStream(t, 0, false) },
		"one stashed draft":       func() string { return stashGoldenStream(t, 1, false) },
		"two stashed drafts":      func() string { return stashGoldenStream(t, 2, false) },
		"one draft restored":      func() string { return stashGoldenStream(t, 2, true) },
	}

	compareWithGolden(t, "stash", ".ansi", passes)
	compareWithGolden(t, "stash", ".screen", showPasses(t, passes))
}

func TestTheDefaultStashSegmentDrawsNothingWhenEmpty(t *testing.T) {
	self := testConversation(t, &bytes.Buffer{})
	self.draftStash = stash.NewMemory()
	layout, err := configFrom(t, "").BuildLayout(availableSegments(work.At(workspaceMarker), self))
	if err != nil {
		t.Fatal(err)
	}

	drawn := style.Strip(renderBar(layout, segment.BottomCenter))
	if strings.Contains(drawn, "🗃️") {
		t.Errorf("empty stash drew %q", drawn)
	}
}
