package umwelt

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

func TestDialogCapturesInputWhileTheConversationContinues(t *testing.T) {
	rig := newEditingRig(t, nil, "held draft")
	before := len(rig.app.recordedEvents)
	rig.app.layers.Open(document.New(document.Content{Title: "Example", Body: document.Text("Only in the dialog")}), "")
	rig.app.show(rig.input)
	rig.requireScreenContains("Only in the dialog")
	rig.requireScreenContains("held draft")
	opened := rig.app.layers
	rig.app.screen.Line("Arrived during the dialog")
	rig.requireScreenContains("Arrived during the dialog")
	rig.requireScreenContains("Only in the dialog")
	openLength := rig.drawn.Len()
	for _, press := range []key.Key{
		{Code: key.Enter},
		{Code: key.Enter},
		{Code: key.Backspace},
		{Code: key.Left},
		undoKey('z'),
		undoKey('x'),
		{Code: key.Clipboard},
		{Code: key.PasteStart},
		controlL,
		{Code: key.Escape},
		{Code: key.Rune, Value: 'q'},
		{Code: key.PasteEnd},
	} {
		rig.press(press)
	}
	rig.typeText("/new")
	rig.press(key.Key{Code: key.Enter})
	if rig.drawn.Len() != openLength || rig.app.layers != opened || rig.input.IsPrefixPending() {
		t.Error("input or background output disturbed the open dialog")
	}
	rig.press(key.Key{Code: key.Escape})
	rig.requireInput("held draft")
	rig.requireScreenOmits("Only in the dialog")
	rig.requireScreenContains("Arrived during the dialog")
	if rig.app.layers.HandlesKeys() || len(rig.app.recordedEvents) != before || rig.app.isTransitionRequested() {
		t.Error("the dialog changed the conversation")
	}
	for _, sequence := range []string{ansi.EnterAltScreen, ansi.LeaveAltScreen, ansi.EraseScreen, ansi.EraseScrollback} {
		if strings.Contains(rig.drawn.String(), sequence) {
			t.Errorf("the dialog emitted %q", sequence)
		}
	}
}

func TestAnApprovalArrivingBehindADialogCannotBeAnsweredUntilItCloses(t *testing.T) {
	rig := newEditingRig(t, nil, "")
	rig.app.layers.Open(document.New(document.Content{Title: "Example", Body: document.Text("Read first")}), "")
	rig.app.show(rig.input)
	broker := question.NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()
	rig.app.question.broker = broker
	result := make(chan error, 1)
	go func() { result <- question.Confirm(t.Context(), broker, question.Confirmation{Label: "Continue?"}) }()
	<-broker.Changes()
	rig.app.onQuestionChange()
	rig.press(key.Key{Code: key.Enter})
	rig.requireScreenContains("Read first")
	if rig.app.question.request == nil || !rig.app.layers.HandlesKeys() {
		t.Fatal("the dialog did not retain focus over the pending question")
	}
	rig.press(key.Key{Code: key.Escape})
	rig.requireScreenContains("Continue?")
	rig.press(key.Key{Code: key.Escape})
	if err := <-result; !errors.Is(err, question.ErrDenied) {
		t.Fatalf("the dialog passed a key to the approval: %v", err)
	}
}

func TestGoldenDialogFrameAndScrollbar(t *testing.T) {
	const columns, lines = 80, 15
	var body []string
	for i := range 24 {
		body = append(body, fmt.Sprintf("Item %02d", i+1))
	}
	rig := newEditingRigOfWidth(t, nil, "/example", columns)
	rig.drawn.Reset()
	rig.app.screen = output.NewTerminalOfSize(rig.drawn, columns, lines)
	rig.app.commands = fixtureCommandRegistry(t, slash.Command{
		Name: "example",
		Run: func(context slash.Context, _ slash.Arguments) error {
			context.Dialog(document.New(document.Content{Title: "Example", Body: document.Text(strings.Join(body, "\n"))}))
			return nil
		},
	})
	passes := map[string]func() string{}
	for _, step := range []struct {
		name string
		code key.Code
	}{
		{"1. open", key.Enter},
		{"2. down one row", key.Down},
		{"3. page down", key.PageDown},
		{"4. end", key.End},
		{"5. up one row", key.Up},
		{"6. page up", key.PageUp},
		{"7. home", key.Home},
		{"8. close", key.Escape},
	} {
		rig.press(key.Key{Code: step.code})
		frame := playScreenOfSize(t, rig.drawn.String(), columns, lines)
		passes[step.name] = func() string { return strings.Join(trimmedScreenRows(frame.onScreen()), "\n") }
	}
	compareWithGolden(t, "dialog", ".screen", passes)
}

func TestGoldenDialogBordersAndLayout(t *testing.T) {
	const overflowing = "one\ntwo\nthree\nfour\nfive"
	screens := map[string]func() string{}
	borders := map[string]func() string{}
	for _, view := range []struct {
		name    string
		columns int
		lines   int
		title   string
		body    string
	}{
		{"odd number of columns", 73, 6, "Example", overflowing},
		{"wide title", 72, 6, "Commands and shortcuts", overflowing},
		{"scrollable document", 52, 6, "Example", overflowing},
		{"full width without a scrollbar", 24, 6, "Fit", "1234567890123456\n三四五六七八九十"},
		{"one cell before the scrollbar", 24, 5, "Fit", "1234567890123456\n三四五六七八九十\nlast\nmore"},
		{"title fits exactly", 51, 6, "A title filling every column here", overflowing},
		{"title nearly fills the rule", 36, 6, "A small window title", overflowing},
		{"no title", 35, 6, "", overflowing},
		{"short title with wide characters", 22, 6, "🌿 Garden", "木\n苗"},
		{"elided title", 21, 6, "A long title with an emoji 🌿", "one"},
		{"single visible row", 26, 3, "Example", overflowing},
		{"no room for borders", 24, 2, "Example", overflowing},
		{"one cell", 1, 1, "Example", "abcd"},
		{"empty document", 46, 6, "Example", ""},
		{"exactly fills the window", 80, 7, "Example", overflowing},
		{"one row over", 80, 6, "Example", overflowing},
		{"long word and indentation", 34, 8, "Code", "    012345678901234567890123456789\n\n    next"},
	} {
		name := fmt.Sprintf("%s / %dx%d", view.name, view.columns, view.lines)
		dialog := overlay.New(document.New(document.Content{Title: view.title, Body: document.Text(view.body)}))
		frame := dialog.Frame(view.columns, view.lines)
		screens[name] = func() string {
			return strings.Join(playScreenOfSize(t, frame, view.columns, view.lines).onScreen(), "\n")
		}
		rows := strings.Split(frame, "\r\n")
		if strings.Contains(rows[0], "╭") {
			borders[name] = func() string { return rows[0] + "\r\n" + rows[len(rows)-1] }
		}
	}
	compareWithGolden(t, "dialog-layout", ".screen", screens)
	compareWithGolden(t, "dialog-borders", ".ansi", borders)
}

func TestGoldenDialogOverConversation(t *testing.T) {
	const columns, lines = 70, 15
	var normal, covered strings.Builder
	plain := output.NewTerminalOfSize(&normal, columns, lines)
	layered := output.NewTerminalOfSize(&covered, columns, lines)
	passes := map[string]func() string{}
	capture := func(name string) {
		t.Helper()
		frame := playScreenOfSize(t, covered.String(), columns, lines)
		passes[name] = func() string { return strings.Join(frame.onScreen(), "\n") }
	}
	for _, screen := range []*output.Screen{plain, layered} {
		screen.Footer([]string{"a draft"}, 0, 4)
		for i := range 20 {
			screen.MarkedPanelLine(style.Info(fmt.Sprintf("%02d %s %02d", i, strings.Repeat(".", columns-6), i)))
		}
	}
	capture("1. conversation")
	dialog := overlay.New(document.New(document.Content{Title: "Details", Body: document.Text(strings.Repeat("A line of text\n", 15) + "End of document")}))
	layered.ShowOverlay(dialog.Overlay(columns, lines))
	capture("2. over the conversation")
	dialog.Apply(key.Key{Code: key.End})
	layered.ShowOverlay(dialog.Overlay(columns, lines))
	capture("3. scrolled to the end")
	for _, screen := range []*output.Screen{plain, layered} {
		screen.Line("New message during the dialog")
		screen.DrawLinkedAnswer(width.Fold(strings.Repeat("Long answer. ", 24), columns))
	}
	capture("4. new output behind the dialog")
	layered.CloseOverlay()
	capture("5. restored")
	requireSameVisibleScreenOfSize(t, "closing a dialog", columns, lines, normal.String(), covered.String())
	want := playScreenOfSize(t, normal.String(), columns, lines)
	got := playScreenOfSize(t, covered.String(), columns, lines)
	if want.CursorRow() != got.CursorRow() || want.CursorColumn() != got.CursorColumn() {
		t.Error("closing the dialog moved the cursor")
	}
	compareWithGolden(t, "dialog-overlay", ".screen", passes)
}
