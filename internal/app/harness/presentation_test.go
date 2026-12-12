package harness

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/app/ansi"
	"crdx.org/oh/internal/app/key"
	"crdx.org/oh/internal/app/output"
)

func TestGoldenAPickerHandsOverOnlyToTheCompleteOpeningFrame(t *testing.T) {
	drawHandoff := func(replacesConversation bool) string {
		var written strings.Builder
		screen := output.NewTerminalOfSize(&written, 42, 12)
		present := stageOpening(screen, key.Disable+ansi.LeaveAltScreen+ansi.HideCursor, replacesConversation)
		screen.Line("The conversation is ready.")
		screen.WriteEscape(key.Enable)
		screen.Footer([]string{"A draft"}, 0, 7)
		if written.Len() != 0 {
			t.Fatalf("wrote into the picker during preparation: %q", written.String())
		}
		present()
		if !strings.HasPrefix(written.String(), ansi.BeginFrame+ansi.HideCursor+key.Disable+ansi.LeaveAltScreen) {
			t.Fatalf("the first frame did not take over from the picker: %q", written.String())
		}
		return written.String()
	}

	compareWithGolden(t, "picker-handoff", ".ansi", map[string]func() string{
		"start a fresh session":  func() string { return drawHandoff(false) },
		"replace a conversation": func() string { return drawHandoff(true) },
	})
}

func TestPreparationNoticesKeepTheirClosingBlankLine(t *testing.T) {
	for _, test := range []struct {
		name    string
		notices string
		want    string
	}{
		{name: "no notices", notices: "", want: "banner"},
		{name: "a notice", notices: "Refreshing\n", want: "Refreshing\nbanner"},
		{name: "a table set apart", notices: "Refreshing\n\ntable\n\n", want: "Refreshing\n\ntable\n\nbanner"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var written strings.Builder
			screen := output.New(&written)
			presentPreparationNotices(screen, test.notices)
			screen.Line("banner")
			if got := written.String(); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}
