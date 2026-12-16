package modal

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/app/key"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/vt"
	"crdx.org/oh/internal/app/width"
)

func TestDialogFitsAndScrollsAtEverySize(t *testing.T) {
	dialog := New(Content{Title: "A long title with an emoji 🦥", Status: style.Failure("Failed 界"), Text: strings.Repeat("Wide 界\n", 40) + "last"})
	for _, columns := range []int{1, 2, 4, 5, 8, 18, 48, 100} {
		for _, lines := range []int{1, 2, 3, 6, 20, 100} {
			for _, code := range []key.Code{key.Home, key.Up, key.Down, key.PageDown, key.End, key.Down, key.PageUp} {
				dialog.Apply(key.Key{Code: code})
				frame := vt.New(columns, lines)
				if err := frame.Play(dialog.Frame(columns, lines)); err != nil {
					t.Fatal(err)
				}
				if frame.TopRow() != 0 {
					t.Fatalf("the dialog scrolled a %dx%d screen", columns, lines)
				}
				for _, row := range frame.OnScreen() {
					if width.Of(row) > columns {
						t.Fatalf("row %q overflowed %d columns", row, columns)
					}
				}
			}
		}
	}
}

func TestDialogReflowsAndClampsAfterResize(t *testing.T) {
	dialog := New(Content{Title: "Example", Text: "first\n" + strings.Repeat("one two three four five six seven\n", 6) + "last"})
	dialog.Frame(25, 6)
	dialog.Apply(key.Key{Code: key.End})
	if got := style.Plain(dialog.Frame(25, 6)); !strings.Contains(got, "last") || !strings.Contains(got, "█") {
		t.Fatalf("end of short screen: %q", got)
	}
	if got := style.Plain(dialog.Frame(80, 20)); !strings.Contains(got, "first") || !strings.Contains(got, "last") || strings.Contains(got, "█") {
		t.Fatalf("resized screen: %q", got)
	}
}

func TestScrollThumbNeverMovesBackwardsAcrossPages(t *testing.T) {
	for _, height := range []int{1, 2, 5, 10, 20} {
		long := strings.Repeat("output\n", 99) + "last"
		dialog := New(Content{
			Title: "Build", Text: long,
			Previous: []Page{{Number: 1, Text: long}, {Number: 2, Text: long}, {Number: 3}, {Number: 4, Text: "short"}},
		})
		dialog.Frame(60, 12)
		dialog.height = height
		dialog.Apply(key.Key{Code: key.Home})
		last := 0
		for range 400 {
			thumb := -1
			for i := range height {
				if dialog.scrollbar(i) == style.Accent("█") {
					thumb = i
					break
				}
			}
			if thumb < last {
				t.Fatalf("height %d, page %d, offset %d: thumb went from %d to %d", height, dialog.page, dialog.offset, last, thumb)
			}
			last = thumb
			dialog.Apply(key.Key{Code: key.Down})
		}
		if dialog.page != len(dialog.content.Previous) || dialog.offset != dialog.lastOffset() {
			t.Fatal("never reached the last page")
		}
	}
}

func TestScrollbarLeavesOneClearCellOnlyWhenItIsPresent(t *testing.T) {
	const line = "1234567890123456"
	dialog := New(Content{Text: line + "\nsecond\nthird"})
	for _, height := range []int{5, 4, 5} {
		screen := vt.New(24, height)
		if err := screen.Play(dialog.Frame(24, height)); err != nil {
			t.Fatal(err)
		}
		rows := screen.OnScreen()
		if height == 5 {
			if !strings.Contains(rows[1], line+" │") || len(dialog.rows) != 3 {
				t.Fatalf("a hidden scrollbar wasted space: %q", rows)
			}
			continue
		}
		if !strings.Contains(rows[1], "123456789012345 █│") || !strings.Contains(rows[2], "│ 6 ") {
			t.Fatalf("the scrollbar covered or touched the last character: %q", rows)
		}
	}
}

func TestOnlyABareQClosesTheDialog(t *testing.T) {
	for _, press := range []key.Key{
		{Code: key.Rune, Value: 'Q'},
		{Code: key.Rune, Value: 'q', Mod: key.Alt},
		{Code: key.Rune, Value: 'q', Mod: key.Ctrl},
		{Code: key.Rune, Value: 'q', Mod: key.Shift},
		{Code: key.Rune, Value: 'w'},
	} {
		if New(Content{Text: "body"}).Apply(press) {
			t.Errorf("%+v closed the dialog", press)
		}
	}
	dialog := New(Content{Text: "body"})
	for _, press := range []key.Key{{Code: key.PasteStart}, {Code: key.Rune, Value: 'q'}, {Code: key.PasteEnd}} {
		if dialog.Apply(press) {
			t.Fatal("a pasted q closed the dialog")
		}
	}
	if !dialog.Apply(key.Key{Code: key.Rune, Value: 'q'}) {
		t.Fatal("q left the dialog open")
	}
	failed := New(Content{Text: "body"})
	failed.loadFailure = New(Content{Text: "failure"})
	if !failed.Apply(key.Key{Code: key.Rune, Value: 'q'}) {
		t.Fatal("q left a failed dialog open")
	}
}
