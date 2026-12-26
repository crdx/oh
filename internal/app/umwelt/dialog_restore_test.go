package umwelt

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/graphics"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

type overlayPair struct {
	plain, layered  *output.Screen
	normal, covered strings.Builder
	columns, lines  int
}

func newOverlayPair(columns int, lines int) *overlayPair {
	pair := &overlayPair{columns: columns, lines: lines}
	pair.plain = output.NewTerminalOfSize(&pair.normal, columns, lines)
	pair.layered = output.NewTerminalOfSize(&pair.covered, columns, lines)
	return pair
}

func (self *overlayPair) draw(draw func(*output.Screen)) {
	for _, screen := range []*output.Screen{self.plain, self.layered} {
		screen.Sync(func() { draw(screen) })
	}
}

func (self *overlayPair) check(t *testing.T, step string, dialog *overlay.Dialog) {
	t.Helper()
	normal := self.normal.String()
	covered := self.covered.String()
	want := playScreenOfSize(t, normal, self.columns, self.lines)
	got := playScreenOfSize(t, covered, self.columns, self.lines)
	if dialog != nil {
		normal += dialog.RenderFrame(self.columns, self.lines)
	}
	requireSameVisibleScreenOfSize(t, step, self.columns, self.lines, normal, covered)
	if got.WasDrawnAboveTheScreen() || got.WasScreenErasedWhole() || got.GetTopRow() != want.GetTopRow() {
		t.Fatalf("%s: the dialog disturbed the viewport", step)
	}
	if want.GetCursorRow() != got.GetCursorRow() || want.GetCursorColumn() != got.GetCursorColumn() {
		t.Fatalf("%s: cursor at %d,%d, want %d,%d", step, got.GetCursorRow(), got.GetCursorColumn(), want.GetCursorRow(), want.GetCursorColumn())
	}
	if dialog == nil && !slices.Equal(trimScreenRows(got.copied()), trimScreenRows(want.copied())) {
		t.Fatalf("%s: the dialog changed the text copied from the terminal", step)
	}
	if t.Failed() {
		t.FailNow()
	}
}

func TestDialogSurvivesStreamingAndRepeatedScrollback(t *testing.T) {
	for _, columns := range []int{8, 9, 10, 11, 23, 40, 77} {
		for _, lines := range []int{3, 6, 9, 10, 11, 20, 31, 40} {
			t.Run(fmt.Sprintf("%dx%d", columns, lines), func(t *testing.T) {
				pair := newOverlayPair(columns, lines)
				pair.plain.DrawLine("early")
				pair.layered.DrawLine("early")
				pair.draw(func(screen *output.Screen) {
					screen.DrawMarkedPanelLine(style.User("hello"))
					screen.DrawFooter([]string{"draft"}, 0, 3)
					screen.DrawArrivingReasoning([]string{"first"}, 0)
				})
				dialog := overlay.New(document.New(document.Content{Title: "View", Body: document.BuildText(strings.Repeat("More\n", lines) + "Last")}))
				pair.layered.ShowOverlay(dialog.BuildOverlay(columns, lines))
				pair.check(t, "open", dialog)
				pair.draw(func(screen *output.Screen) {
					screen.DrawArrivingReasoning([]string{"first", "second"}, 2)
					screen.Seal()
					screen.DrawFooter([]string{"draft", "more"}, 1, 2)
				})
				pair.check(t, "thought sealed", dialog)
				for _, length := range []int{1, lines - 1, lines, lines + 1, 3 * lines} {
					text := style.Info(strings.Repeat(strings.Repeat("a", columns-1)+"界", length))
					rows := width.Fold(text, columns)
					pair.draw(func(screen *output.Screen) {
						if !screen.DrawArrivingAnswer(rows, len(rows)-1) {
							t.Fatal("the stream rewrote a committed row")
						}
					})
					pair.check(t, fmt.Sprintf("stream after %d fragments", length), dialog)
				}
				pair.layered.CloseOverlay()
				pair.check(t, "closed mid-answer", nil)
				dialog.Apply(key.Key{Code: key.End})
				pair.layered.ShowOverlay(dialog.BuildOverlay(columns, lines))
				pair.draw(func(screen *output.Screen) {
					screen.Seal()
					screen.DrawLine("finished")
					screen.DrawFooter([]string{"draft"}, 0, 1)
				})
				pair.check(t, "sealed", dialog)
				pair.layered.CloseOverlay()
				pair.check(t, "closed again", nil)
				if strings.Contains(pair.covered.String(), ansi.EraseScrollback) {
					t.Error("viewing a dialog cleared scrollback")
				}
			})
		}
	}
}

func TestGoldenDialogRestoresPicturesWithoutSendingThemTwice(t *testing.T) {
	const columns, lines = 48, 12
	pair := newOverlayPair(columns, lines)
	picture, ok := pair.layered.GetPictureCache().PlacePNG(drawPNGFor(t, 180, 80), graphics.Size{Width: 180, Height: 80}, graphics.Box{Cells: 18, Rows: 4})
	if !ok {
		t.Fatal("could not place the picture")
	}
	pair.draw(func(screen *output.Screen) {
		screen.DrawFooter([]string{"draft"}, 0, 0)
		screen.DrawLinkedAnswer(width.BuildHardRows(append([]string{"here it is:"}, picture...)))
		screen.Seal()
	})
	dialog := overlay.New(document.New(document.Content{Title: "Picture", Body: document.BuildText("Details")}))
	before := pair.covered.Len()
	pair.layered.ShowOverlay(dialog.BuildOverlay(columns, lines))
	pair.check(t, "over picture", dialog)
	opened := pair.covered.Len()
	pair.layered.CloseOverlay()
	pair.check(t, "picture restored", nil)
	stream := pair.covered.String()
	compareWithGolden(t, "dialog-pictures", ".ansi", map[string]func() string{
		"1. picture": func() string { return stream[:before] },
		"2. open":    func() string { return stream[before:opened] },
		"3. restore": func() string { return stream[opened:] },
	})
	if count := strings.Count(pair.covered.String(), "f=100"); count != 1 {
		t.Errorf("the picture was transmitted %d times, want once", count)
	}
}

func TestGoldenDialogRestoration(t *testing.T) {
	const columns, lines = 42, 12
	pair := newOverlayPair(columns, lines)
	dialog := overlay.New(document.New(document.Content{Title: "Review", Body: document.BuildText("Reviewing a change\n\nKeep the current draft.")}))
	passes := map[string]func() string{}
	capture := func(name string, active *overlay.Dialog) {
		t.Helper()
		pair.check(t, name, active)
		frame := playScreenOfSize(t, pair.covered.String(), columns, lines)
		passes[name] = func() string { return strings.Join(trimScreenRows(frame.onScreen()), "\n") }
	}
	pair.draw(func(screen *output.Screen) {
		screen.PadTop()
		screen.DrawMarkedPanelLine(style.User("the original question"))
		screen.DrawFooter([]string{"a draft"}, 0, 3)
		screen.DrawArrivingAnswer(width.Fold("A partial answer", columns), 0)
	})
	pair.layered.ShowOverlay(dialog.BuildOverlay(columns, lines))
	capture("1. over a partial answer", dialog)
	pair.draw(func(screen *output.Screen) {
		screen.DrawLinkedAnswer(width.Fold(strings.Repeat("A partial answer continued. ", 16), columns))
		screen.DrawFooter([]string{"a draft", "on two lines"}, 1, 5)
	})
	capture("2. flowing across both borders", dialog)
	pair.layered.CloseOverlay()
	capture("3. soft wraps restored", nil)
	pair.layered.ShowOverlay(dialog.BuildOverlay(columns, lines))
	pair.draw(func(screen *output.Screen) {
		screen.Reset()
		screen.DrawMarkedPanelLine(style.User("the replayed question"))
		screen.DrawLine("The new answer after redraw.")
		screen.DrawFooter([]string{"a draft"}, 0, 2)
	})
	capture("4. still open after redraw", dialog)
	pair.layered.CloseOverlay()
	capture("5. only the new frame returns", nil)
	pair.layered.ShowOverlay(dialog.BuildOverlay(columns, lines))
	pair.draw(func(screen *output.Screen) {
		screen.DrawInertFooter([]string{"Continue?", "", "[Yes]  No"}, 2, output.Pins{}, 0)
	})
	capture("6. question behind the dialog", dialog)
	pair.layered.CloseOverlay()
	capture("7. question uncovered", nil)
	compareWithGolden(t, "dialog-restoration", ".screen", passes)
}

func TestEveryDialogCloseKeyReturnsToTheUnchangedDraft(t *testing.T) {
	for _, press := range []key.Key{
		{Code: key.Escape},
		undoKey('c'),
		shortcutHelpKey(),
		{Code: key.Rune, Value: 'q'},
	} {
		conversation, _, input, history, drawn := undoFixture(t)
		input.SetText("keep this draft")
		conversation.show(input)
		before := drawn.String()
		for range 2 {
			conversation.onKey(input, history, shortcutHelpKey())
			conversation.onKey(input, history, key.Key{Code: key.End})
			if !conversation.layers.HandlesKeys() {
				t.Fatal("shortcut help never opened")
			}
			for _, ignored := range []key.Key{{Code: key.Rune, Value: 'Q'}, {Code: key.Rune, Value: 'q', Mod: key.Alt}, undoKey('q'), undoKey('d')} {
				if !conversation.onKey(input, history, ignored) || !conversation.layers.HandlesKeys() || conversation.currentTurn.IsCancelled() {
					t.Fatalf("%+v closed the dialog or stopped work", ignored)
				}
			}
			if !conversation.onKey(input, history, press) || conversation.layers.HandlesKeys() || conversation.currentTurn.IsCancelled() {
				t.Fatalf("%+v did not close just the dialog", press)
			}
			if input.GetText() != "keep this draft" {
				t.Fatalf("%+v changed the draft to %q", press, input.GetText())
			}
			requireSameVisibleScreenOfSize(t, "shortcut dismissal", replayColumns, replayLines, before, drawn.String())
		}
		conversation.onTurnEnd()
	}
}

func TestGoldenDialogPreservesTheShellAboveTheConversation(t *testing.T) {
	const columns, lines = 50, 15
	passes := map[string]func() string{}
	for _, test := range []struct {
		name      string
		prefix    int
		hasReport bool
	}{
		{"shell above", 3, true},
		{"launch near the bottom", 13, true},
		{"no cursor reply", 4, false},
	} {
		pair := newOverlayPair(columns, lines)
		for index := range test.prefix {
			line := style.Accent(fmt.Sprintf("shell line %02d", index+1)) + "\r\n"
			pair.normal.WriteString(line)
			pair.covered.WriteString(line)
		}
		pair.draw(func(screen *output.Screen) {
			screen.DrawLine("ready")
			screen.DrawFooter([]string{"ruler", "draft", "end"}, 1, 3)
		})
		initial := playScreenOfSize(t, pair.covered.String(), columns, lines)
		row := 0
		if test.hasReport {
			row = initial.GetCursorRow() - initial.GetTopRow() + 1
		}
		pair.layered.ObserveCursorRow(row)
		dialog := overlay.New(document.New(document.Content{Title: "View", Body: document.BuildText("first\nsecond\nthird\nfourth\nfifth\nlast")}))
		capture := func(stage string) {
			t.Helper()
			opened := playScreenOfSize(t, pair.covered.String(), columns, lines)
			passes[test.name+" / "+stage] = func() string { return strings.Join(trimScreenRows(opened.onScreen()), "\n") }
			plain := playScreenOfSize(t, pair.normal.String(), columns, lines)
			if opened.GetTopRow() != plain.GetTopRow() || opened.GetCursorRow() != plain.GetCursorRow() || opened.GetCursorColumn() != plain.GetCursorColumn() {
				t.Fatalf("%s / %s: the dialog moved the viewport or cursor", test.name, stage)
			}
			for index, line := range plain.onScreen() {
				if strings.HasPrefix(line, "shell line") && opened.onScreen()[index] != line {
					t.Fatalf("%s / %s: shell row %q was overwritten", test.name, stage, line)
				}
			}
		}
		capture("1. before")
		pair.layered.ShowOverlay(dialog.BuildOverlay(pair.layered.GetOverlaySize()))
		capture("2. open")
		pair.layered.CloseOverlay()
		pair.check(t, test.name+" closed", nil)
		capture("3. restored")
		pair.layered.ShowOverlay(dialog.BuildOverlay(pair.layered.GetOverlaySize()))
		for _, count := range []int{2, 5, 13} {
			pair.draw(func(screen *output.Screen) {
				screen.DrawLine(strings.Repeat("more text\n", count) + "next")
			})
			pair.layered.ShowOverlay(dialog.BuildOverlay(pair.layered.GetOverlaySize()))
			capture(fmt.Sprintf("4. grew by %02d", count))
		}
		pair.layered.CloseOverlay()
		pair.check(t, test.name+" after scrolling", nil)
	}
	compareWithGolden(t, "dialog-shell", ".screen", passes)
}

func TestChangingOnlyTheBottomBarDoesNotSendTheDialogAgain(t *testing.T) {
	const columns, lines = 100, 24
	pair := newOverlayPair(columns, lines)
	pair.draw(func(screen *output.Screen) {
		screen.DrawLine(strings.Repeat("earlier\n", lines))
		screen.DrawFooter([]string{"ruler", "draft", "tick one"}, 1, 3)
	})
	dialog := overlay.New(document.New(document.Content{Title: "Details", Body: document.BuildText("unchanged content")}))
	pair.layered.ShowOverlay(dialog.BuildOverlay(columns, lines))
	opened := pair.covered.Len()
	pair.draw(func(screen *output.Screen) {
		screen.DrawFooter([]string{"ruler", "draft", "tick two"}, 1, 3)
	})
	if strings.Contains(pair.covered.String()[opened:], "unchanged content") {
		t.Fatal("a change below the dialog repainted the entire dialog")
	}
	pair.check(t, "footer only", dialog)
	pair.layered.CloseOverlay()
	pair.check(t, "footer after close", nil)
}
