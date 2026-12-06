package harness

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/app/ansi"
	"crdx.org/oh/internal/app/output"
)

func TestGoldenAPickerHandsOverOnlyToTheCompleteOpeningFrame(t *testing.T) {
	drawHandoff := func(replacesConversation bool) string {
		var written strings.Builder
		screen := output.NewTerminalOfSize(&written, 42, 12)
		present := stageOpening(screen, ansi.LeaveAltScreen+ansi.HideCursor, replacesConversation)
		screen.Line("The conversation is ready.")
		screen.Footer([]string{"A draft"}, 0, 7)
		if written.Len() != 0 {
			t.Fatalf("wrote into the picker during preparation: %q", written.String())
		}
		present()
		if !strings.HasPrefix(written.String(), ansi.BeginFrame+ansi.HideCursor+ansi.LeaveAltScreen) {
			t.Fatalf("the first frame did not take over from the picker: %q", written.String())
		}
		return written.String()
	}

	compareWithGolden(t, "picker-handoff", ".ansi", map[string]func() string{
		"start a fresh session":  func() string { return drawHandoff(false) },
		"replace a conversation": func() string { return drawHandoff(true) },
	})
}
