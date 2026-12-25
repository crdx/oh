package umwelt

import (
	"bytes"
	"strings"
	"testing"
	"testing/synctest"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/feedback"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/key"
)

var controlL = key.Key{Code: key.Rune, Value: 'l', Mod: key.Ctrl}

func pressControlL(self *App) {
	self.handleKeypressAndShowInput(self.inputLine, nil, controlL)
}

func streamHalfAnAnswer(t *testing.T, redraw func(*App)) string {
	t.Helper()

	var screenOutput bytes.Buffer
	self := frameEdgeConversation(t, &screenOutput, replayLines)
	middle := len(longProse) / 2
	streamProse(self, agent.ModelMessageEvent, longProse[:middle])
	before := screenOutput.Len()
	redraw(self)
	streamProse(self, agent.ModelMessageEvent, longProse[middle:])
	self.feedback.Dismiss()
	self.show(self.inputLine)

	if !strings.Contains(screenOutput.String()[before:], ansi.EraseScreen) {
		t.Fatal("expected the screen to be cleared and drawn again")
	}

	return screenOutput.String()
}

func TestControlLRedrawsAStreamingAnswer(t *testing.T) {
	pressed := streamHalfAnAnswer(t, pressControlL)
	redrawn := streamHalfAnAnswer(t, (*App).redraw)

	requireSameVisibleScreenInColumns(t, "ctrl+l changed the streamed answer", replayColumns, pressed, redrawn)
}

func askBeneathTwoCalls(t *testing.T, redraw func(*App)) string {
	t.Helper()

	var drawn string

	synctest.Test(t, func(t *testing.T) {
		var screenOutput bytes.Buffer
		self := frameEdgeConversation(t, &screenOutput, replayLines)
		requestTwoCalls(self)

		broker := approval.NewBroker()
		t.Cleanup(broker.Open())
		self.approvals.Broker = broker

		go func() {
			_ = broker.Ask(t.Context(), permission.Setting{Rule: permission.Ask}, approval.ForDestination(tallQuestionCommand(), "", "example.com", "443"))
		}()
		<-broker.Changes()
		self.onApprovalChange()
		self.show(self.inputLine)
		redraw(self)
		self.feedback.Dismiss()
		self.show(self.inputLine)

		if !self.approvals.IsStanding() {
			t.Fatal("expected the question to stand after the redraw")
		}

		drawn = screenOutput.String()

		broker.Current().Choose(approval.Deny)
		self.currentTurn.painter.Stop()
	})

	return drawn
}

func TestControlLRedrawsBeneathAQuestionWithoutAnsweringIt(t *testing.T) {
	pressed := askBeneathTwoCalls(t, pressControlL)
	redrawn := askBeneathTwoCalls(t, (*App).redraw)

	requireSameVisibleScreenOfSize(t, "ctrl+l changed the standing question", replayColumns, questionLines, pressed, redrawn)
}

func TestAPastedFormFeedDrawsNothingAgain(t *testing.T) {
	var screenOutput bytes.Buffer
	self := frameEdgeConversation(t, &screenOutput, replayLines)

	self.handleKeypressAndShowInput(self.inputLine, nil, key.Key{Code: key.PasteStart})
	before := screenOutput.Len()
	pressControlL(self)
	self.handleKeypressAndShowInput(self.inputLine, nil, key.Key{Code: key.PasteEnd})

	if strings.Contains(screenOutput.String()[before:], ansi.EraseScreen) {
		t.Error("a form feed inside a paste redrew the screen")
	}
}

func TestGoldenSubmittedMessagesSurviveFullRedraw(t *testing.T) {
	passes := map[string]func() string{}
	columnsByName := map[string]int{
		"wide":       replayColumns,
		"narrow":     narrowColumns,
		"one column": oneColumn,
	}
	for name, columns := range columnsByName {
		passes[name] = func() string { return submittedMessageRedraw(t, columns, false) }
	}
	passes["resized wide to narrow"] = func() string { return submittedMessageRedraw(t, narrowColumns, true) }

	compareWithGolden(t, "submitted-message-redraw", ".ansi", passes)

	screens := map[string]func() string{}
	for name, pass := range passes {
		columns := columnsByName[name]
		if name == "resized wide to narrow" {
			columns = narrowColumns
		}
		screens[name] = func() string { return shown(t, pass(), columns) }
	}
	compareWithGolden(t, "submitted-message-redraw", ".screen", screens)
}

func submittedMessageRedraw(t *testing.T, columns int, isResized bool) string {
	t.Helper()

	initialColumns := columns
	if isResized {
		initialColumns = replayColumns
	}
	rig := newReplayRig(t, initialColumns)
	rig.chat.recordedEvents = []agent.Event{
		{Kind: agent.UserMessageEvent, Text: "**A long message** with 日本語 and 🐸 beside [a link](https://example.test/path), then more words to wrap.\n\n- a list item\n- another item"},
		{Kind: agent.ModelMessageEvent, Text: "Noted."},
		{Kind: agent.UserMessageEvent, Text: "A second message that ends in an unbrokenlongword."},
	}
	rig.chat.replay()
	initial := rig.drawn()
	rig.written.Reset()
	if isResized {
		rig.chat.screen = output.NewTerminalOfSize(rig.written, columns, replayLines).
			LinkPathsUnder(link.Roots{Workspace: rig.workspace.GetDir()})
	}
	rig.chat.redraw()
	redrawn := rig.drawn()
	if !isResized {
		requireSameVisibleScreenInColumns(t, "redrawing submitted messages changed their screen", columns, initial, redrawn)
	}
	requireNothingDrawnAboveTheScreen(t, "redrawing submitted messages", redrawn, replayLines)

	return redrawn
}

func TestControlLLeavesStandingSystemWarningsVisible(t *testing.T) {
	var screenOutput bytes.Buffer
	self := frameEdgeConversation(t, &screenOutput, replayLines)
	self.showFeedback(feedback.System, feedback.Message{Text: "recording failed", Status: agent.ErrorStatus})
	pressControlL(self)

	if got := self.feedback.Message().Text; got != "recording failed" {
		t.Errorf("ctrl+l replaced a standing warning with %q", got)
	}
}
