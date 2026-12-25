package umwelt

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/ui/key"
)

func pastedKeys(text string) []key.Key {
	keys := []key.Key{{Code: key.PasteStart}}
	for _, character := range text {
		if character == '\r' {
			keys = append(keys, key.Key{Code: key.Enter})
			continue
		}
		keys = append(keys, key.Key{Code: key.Rune, Value: character})
	}
	return append(keys, key.Key{Code: key.PasteEnd})
}

type pasteQuestionRig struct {
	chat    *App
	history *edit.History
	prompt  approval.Prompt
	answer  chan error
}

func newPasteQuestionRig(t *testing.T) *pasteQuestionRig {
	t.Helper()

	var screenOutput strings.Builder
	chat := slashCommandFixture(t, caps.Read)
	chat.inputLine = edit.NewInput(nil)
	chat.screen = output.NewTerminalOfSize(&screenOutput, 60, replayLines)
	broker := approval.NewBroker()
	t.Cleanup(broker.Open())
	chat.approvals.Broker = broker

	return &pasteQuestionRig{
		chat:    chat,
		history: edit.NewHistory("", historyLimit),
		prompt:  approval.ForDestination("curl example.com", "", "example.com", "443"),
		answer:  make(chan error, 1),
	}
}

func (self *pasteQuestionRig) ask(ctx context.Context) {
	go func() {
		self.answer <- self.chat.approvals.Broker.Ask(
			ctx, permission.Setting{Rule: permission.Ask}, self.prompt,
		)
	}()
	synctest.Wait()
	self.chat.onApprovalChange()
}

func (self *pasteQuestionRig) press(keys ...key.Key) {
	for _, keypress := range keys {
		self.chat.handleKeypressAndShowInput(self.chat.inputLine, self.history, keypress)
	}
	synctest.Wait()
	self.chat.onApprovalChange()
}

func (self *pasteQuestionRig) requireUnanswered(t *testing.T) {
	t.Helper()

	select {
	case err := <-self.answer:
		t.Fatalf("a paste answered the question with %v", err)
	default:
	}
	if !self.chat.approvals.IsStanding() {
		t.Fatal("the question no longer stands")
	}
}

func TestAPasteNeverAnswersAStandingQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPasteQuestionRig(t)
		rig.ask(t.Context())

		rig.press(pastedKeys("y1\rtwo\rthree")...)

		rig.requireUnanswered(t)
		if text := rig.chat.inputLine.Text(); text != "" {
			t.Errorf("the paste reached the input as %q", text)
		}

		rig.press(key.Key{Code: key.Enter})
		if err := <-rig.answer; err != nil {
			t.Errorf("enter after the paste got %v, want the default allowed", err)
		}
	})
}

func TestAPasteBegunBeforeAQuestionStillReachesTheInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPasteQuestionRig(t)
		keys := pastedKeys("one\rtwo")

		rig.press(keys[:3]...)
		rig.ask(t.Context())
		rig.press(keys[3:]...)

		rig.requireUnanswered(t)
		if text := rig.chat.inputLine.Text(); text != "one\ntwo" {
			t.Errorf("got input %q, want the whole paste", text)
		}

		rig.press(key.Key{Code: key.Escape})
		if err := <-rig.answer; err == nil {
			t.Error("escape after the paste allowed the question")
		}
	})
}

func TestAPasteOutlivingItsQuestionIsStillDiscarded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPasteQuestionRig(t)
		ctx, cancel := context.WithCancel(t.Context())
		rig.ask(ctx)
		keys := pastedKeys("one\rtwo\r")

		rig.press(keys[:3]...)
		cancel()
		if err := <-rig.answer; err == nil {
			t.Fatal("the withdrawn question was allowed")
		}
		rig.press(keys[3:]...)

		if rig.chat.approvals.IsStanding() {
			t.Error("the withdrawn question still stands")
		}
		if text := rig.chat.inputLine.Text(); text != "" {
			t.Errorf("the rest of the paste reached the input as %q", text)
		}
	})
}

func newFieldPasteRig(t *testing.T) *pasteQuestionRig {
	t.Helper()

	rig := newPasteQuestionRig(t)
	rig.prompt = approval.ForTool("post", protocol.Approval{
		Question: "Post this?",
		Fields:   []protocol.Field{{Name: "message", Value: "hello", IsEditable: true}},
	})
	return rig
}

func TestAPasteGoesIntoTheFieldBeingEdited(t *testing.T) {
	for name, keys := range map[string][]key.Key{
		"bracketed": pastedKeys(" one\rtwo"),
		"from the clipboard": {
			{Code: key.Clipboard, Clipboard: &key.ClipboardReport{Status: key.ClipboardOpened}},
			{Code: key.Clipboard, Clipboard: &key.ClipboardReport{Status: key.ClipboardChunk, MediaType: key.MediaTypeList, Payload: []byte("text/plain")}},
			{Code: key.Clipboard, Clipboard: &key.ClipboardReport{Status: key.ClipboardChunk, MediaType: "text/plain", Payload: []byte(" one\ntwo")}},
			{Code: key.Clipboard, Clipboard: &key.ClipboardReport{Status: key.ClipboardClosed}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newFieldPasteRig(t)
				rig.ask(t.Context())
				rig.press(key.Key{Code: key.Rune, Value: '\t'})
				rig.press(keys...)
				rig.requireUnanswered(t)
				rig.press(key.Key{Code: key.Escape})

				if message := rig.chat.approvals.Broker.Current().Prompt.Fields[0].Value; message != "hello one\ntwo" {
					t.Errorf("got field %q, want the paste", message)
				}
				if text := rig.chat.inputLine.Text(); text != "" {
					t.Errorf("the paste reached the input as %q", text)
				}
			})
		})
	}
}

func TestAPasteOutlivingTheFieldItWentIntoIsDiscarded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newFieldPasteRig(t)
		ctx, cancel := context.WithCancel(t.Context())
		rig.ask(ctx)
		keys := pastedKeys("one\rtwo\r")

		rig.press(key.Key{Code: key.Rune, Value: '\t'})
		rig.press(keys[:3]...)
		cancel()
		if err := <-rig.answer; err == nil {
			t.Fatal("the withdrawn approval was allowed")
		}
		synctest.Wait()
		rig.chat.onApprovalChange()
		rig.press(keys[3:]...)
		if text := rig.chat.inputLine.Text(); text != "" {
			t.Errorf("the rest of the paste reached the input as %q", text)
		}

		rig.press(key.Key{Code: key.Rune, Value: 'x'})
		if text := rig.chat.inputLine.Text(); text != "x" {
			t.Errorf("got input %q, want typing to reach it again", text)
		}
	})
}
