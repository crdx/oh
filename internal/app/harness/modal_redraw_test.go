package harness

import (
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/ansi"
	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/experimental"
	"crdx.org/oh/internal/app/key"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/startup"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/agent"
)

func TestGoldenControlLRestoresAnOpenModal(t *testing.T) {
	const columns, lines = 74, 16
	passes := map[string]func() string{}
	for _, scenario := range []struct {
		name     string
		messages int
		isFresh  bool
	}{
		{"fresh session", 0, true},
		{"empty session", 0, false},
		{"short conversation", 1, false},
		{"full screen", 12, false},
	} {
		rig := newEditingRigOfWidth(t, nil, "", columns)
		rig.drawn.Reset()
		rig.app.screen = output.NewTerminalOfSize(rig.drawn, columns, lines)
		rig.app.screen.SetTextSizingSupported(true)
		rig.app.experimental = experimental.New(map[string]any{string(experimental.RedrawTimingFeedback): true})
		set, err := commands.New(commands.Options{Workspace: work.At(t.TempDir())})
		if err != nil {
			t.Fatal(err)
		}
		rig.app.commands = fixtureRegistry(t, set)
		banner := startup.NewEvent(time.Millisecond, startup.Info{Session: "tame-impala", ReadyAt: startupDate})
		rig.app.screen.Sync(func() {
			rig.app.notify(banner)
			rig.app.show(rig.input)
		})
		for range scenario.messages {
			rig.app.recordedEvents = append(rig.app.recordedEvents,
				agent.Event{Kind: agent.UserMessageEvent, Text: "A question"},
				agent.Event{Kind: agent.ModelMessageEvent, Text: "An answer"},
			)
		}
		if !scenario.isFresh {
			rig.app.redraw()
		}
		original := rig.drawn.String()
		rig.app.acceptInitialInput(rig.input, rig.history, "/help")
		dialog := rig.app.dialog
		if dialog == nil {
			t.Fatal("/help did not open")
		}
		for _, step := range []string{"first scroll", "second scroll"} {
			before := rig.drawn.String()
			frame := playScreenOfSize(t, before, columns, lines)
			cursor := frame.CursorRow() - frame.TopRow()
			shifted := strings.Join(frame.onScreen()[cursor:], "\r\n") + ansi.Home
			rig.press(controlL)
			redraw := rig.drawn.String()[len(before):]
			if !strings.Contains(redraw, ansi.EraseScreen) || !strings.Contains(redraw, ansi.EraseScrollback) {
				t.Fatalf("%s: ctrl+l did not redraw the terminal", scenario.name)
			}
			if rig.app.dialog != dialog || !rig.app.feedback.IsEmpty() {
				t.Fatal("ctrl+l closed the dialog or left feedback behind it")
			}
			requireSameVisibleScreenOfSize(t, scenario.name, columns, lines, before, shifted+redraw)
			rig.press(key.Key{Code: key.Down})
			actual := shifted + rig.drawn.String()[len(before):]
			want := original + dialog.Frame(columns, lines)
			requireSameVisibleScreenOfSize(t, scenario.name+" after down", columns, lines, want, actual)
			passes[scenario.name+" / "+step] = func() string {
				return strings.Join(trimmedScreenRows(playScreenOfSize(t, actual, columns, lines).onScreen()), "\n")
			}
		}
		rig.press(key.Key{Code: key.Escape})
		requireSameVisibleScreenOfSize(t, scenario.name+" dismissed", columns, lines, original, rig.drawn.String())
	}
	compareWithGolden(t, "modal-redraw", ".screen", passes)
}

func TestControlLRestoresKeyboardShortcutsOverAStreamingAnswer(t *testing.T) {
	pressed := streamHalfAnAnswer(t, func(conversation *App) {
		conversation.handleKeypressAndShowInput(conversation.inputLine, nil, shortcutHelpKey())
		pressControlL(conversation)
		if conversation.dialog == nil {
			t.Fatal("ctrl+l closed the keyboard shortcuts")
		}
		conversation.handleKeypressAndShowInput(conversation.inputLine, nil, shortcutHelpKey())
	})
	requireSameVisibleScreenOfSize(t, "ctrl+l under keyboard shortcuts", replayColumns, replayLines, streamHalfAnAnswer(t, pressControlL), pressed)
}
