package tty

import (
	"io"
	"regexp"
	"slices"
	"testing"
	"time"

	"golang.org/x/term"

	"crdx.org/oh/internal/app/ptytest"
)

var testReply = regexp.MustCompile(`\x1b\[[0-9]+;[0-9]+R`)

func hasOneReply(replies []string) bool {
	return len(replies) >= 1
}

func TestKeysTypedAroundAReplyAreKeptForTheNextReader(t *testing.T) {
	t.Cleanup(func() { takeHeld(make([]byte, maximumRead)) })

	controller, terminal := ptytest.Open(t)
	state, err := term.MakeRaw(int(terminal.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Restore(int(terminal.Fd()), state) })

	if _, err := controller.WriteString("early\x1b[4;1Rlate"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)

	replies := ReadReplies(terminal, testReply, hasOneReply)
	if !slices.Equal(replies, []string{"\x1b[4;1R"}) {
		t.Errorf("got replies %q, want the one position", replies)
	}

	reader := NewReader(terminal)
	t.Cleanup(reader.Close)
	kept := make([]byte, len("earlylate"))
	if _, err := io.ReadFull(reader, kept); err != nil {
		t.Fatal(err)
	}
	if string(kept) != "earlylate" {
		t.Errorf("the next reader got %q, want what was typed around the reply", kept)
	}
}

func TestAReplyThatNeverComesKeepsEverythingTyped(t *testing.T) {
	t.Cleanup(func() { takeHeld(make([]byte, maximumRead)) })

	controller, terminal := ptytest.Open(t)
	state, err := term.MakeRaw(int(terminal.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Restore(int(terminal.Fd()), state) })

	if _, err := controller.WriteString("typed"); err != nil {
		t.Fatal(err)
	}

	if replies := ReadReplies(terminal, testReply, hasOneReply); len(replies) != 0 {
		t.Errorf("got replies %q from a terminal that sent none", replies)
	}

	kept := make([]byte, maximumRead)
	if count := takeHeld(kept); string(kept[:count]) != "typed" {
		t.Errorf("kept %q, want everything typed", kept[:count])
	}
}

func TestCursorRowPreservesKeysTypedDuringTheQuery(t *testing.T) {
	t.Cleanup(func() { takeHeld(make([]byte, maximumRead)) })
	controller, terminal := ptytest.Open(t)
	restore, err := EnterRaw(terminal, terminal)
	if err != nil {
		t.Fatal(err)
	}
	defer restore()
	go func() {
		request := make([]byte, len(CursorQuery))
		if _, err := io.ReadFull(controller, request); err != nil || string(request) != CursorQuery {
			return
		}
		_, _ = controller.WriteString("typed\x1b[12;4R")
	}()
	if got := QueryCursorRow(terminal, terminal); got != 12 {
		t.Fatalf("cursor row = %d, want 12", got)
	}
	keys := make([]byte, maximumRead)
	if got := string(keys[:takeHeld(keys)]); got != "typed" {
		t.Fatalf("kept %q, want the keys typed around the reply", got)
	}
}
