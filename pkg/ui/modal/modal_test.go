package modal

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/app/vt"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

func TestDialogFitsAndScrollsAtEverySize(t *testing.T) {
	dialog := New(Content{Title: "A long title with an emoji 🦥", Status: style.Failure("Failed 界"), Body: Text(strings.Repeat("Wide 界\n", 40) + "last")})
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
	dialog := New(Content{Title: "Example", Body: Text("first\n" + strings.Repeat("one two three four five six seven\n", 6) + "last")})
	dialog.Frame(25, 6)
	dialog.Apply(key.Key{Code: key.End})
	if got := style.Plain(dialog.Frame(25, 6)); !strings.Contains(got, "last") || !strings.Contains(got, "█") {
		t.Fatalf("end of short screen: %q", got)
	}
	if got := style.Plain(dialog.Frame(80, 20)); !strings.Contains(got, "first") || !strings.Contains(got, "last") || strings.Contains(got, "█") {
		t.Fatalf("resized screen: %q", got)
	}
}

func TestScrollThumbNeverMovesBackwards(t *testing.T) {
	for _, height := range []int{1, 2, 5, 10, 20} {
		long := strings.Repeat("output\n", 99) + "last"
		dialog := New(Content{Title: "Build", Body: Text(long)})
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
				t.Fatalf("height %d, offset %d: thumb went from %d to %d", height, dialog.offset, last, thumb)
			}
			last = thumb
			dialog.Apply(key.Key{Code: key.Down})
		}
		if dialog.offset != dialog.lastOffset() {
			t.Fatal("never reached the end")
		}
	}
}

func TestScrollbarLeavesOneClearCellOnlyWhenItIsPresent(t *testing.T) {
	const line = "1234567890123456"
	dialog := New(Content{Body: Text(line + "\nsecond\nthird")})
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

func TestHeadStaysPinnedWhileTheBodyScrolls(t *testing.T) {
	dialog := New(Content{
		Head:          Text("$ just build"),
		Body:          Text(strings.Repeat("output\n", 30) + "last"),
		StartAtBottom: true,
	})
	for _, code := range []key.Code{key.Unknown, key.Home, key.PageDown} {
		dialog.Apply(key.Key{Code: code})
		screen := vt.New(30, 10)
		if err := screen.Play(dialog.Frame(30, 10)); err != nil {
			t.Fatal(err)
		}
		rows := screen.OnScreen()
		if !strings.Contains(rows[2], "$ just build") || !strings.Contains(rows[3], "──────") {
			t.Fatalf("the head scrolled away: %q", rows)
		}
		if strings.Count(strings.Join(rows, "\n"), "$ just build") != 1 {
			t.Fatalf("the body repeated the pinned head: %q", rows)
		}
	}
}

func TestATallHeadScrollsWithTheBody(t *testing.T) {
	dialog := New(Content{
		Head: Text("one\ntwo\nthree\nfour"),
		Body: Text(strings.Repeat("output\n", 30) + "last"),
	})
	dialog.Draw(30, 8)
	if len(dialog.pinnedRows) != 0 || dialog.height != 8 || dialog.rows[0] != "one" || !isRule(dialog.rows[4]) {
		t.Fatalf("a head taller than half the dialog stayed pinned: pinned %q, rows %q", dialog.pinnedRows, dialog.rows[:6])
	}
	dialog.Draw(30, 10)
	if len(dialog.pinnedRows) != 4 || dialog.height != 5 || dialog.rows[0] != "output" {
		t.Fatalf("a head within half the dialog was not pinned: pinned %q, rows %q", dialog.pinnedRows, dialog.rows[:2])
	}
}

func isRule(row string) bool {
	plain := style.Plain(row)
	return plain != "" && strings.Trim(plain, pinnedRule) == ""
}

func TestAPinnedHeadReportsItsRuleAsAJoint(t *testing.T) {
	dialog := New(Content{Head: Text("$ just build"), Body: Text(strings.Repeat("output\n", 30))})
	dialog.Draw(30, 10)
	joints := dialog.Joints()
	if len(joints.Rules) != 1 || joints.Rules[0] != (overlay.Rule{Row: 1, Start: 0, End: 30}) {
		t.Errorf("got %+v, want the rule under the pinned head across the whole width", joints)
	}
	tall := New(Content{Head: Text("one\ntwo\nthree\nfour"), Body: Text("output")})
	tall.Draw(30, 6)
	if joints := tall.Joints(); len(joints.Rules) != 0 {
		t.Errorf("a head that scrolls with the body reported %+v", joints)
	}
}
