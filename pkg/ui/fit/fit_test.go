package fit

import (
	"testing"

	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

func TestTheRulesDecideWhatGivesUpItsColumns(t *testing.T) {
	name := Part{Text: "name", Least: 1, Yields: 1, IsEssential: true}

	for title, test := range map[string]struct {
		parts []Part
		want  map[int]string
	}{
		"with no known width everything is drawn whole": {
			parts: []Part{name, {Text: "detail", Yields: 2}},
			want:  map[int]string{0: "name detail"},
		},
		"the part that yields most goes first, wherever it stands": {
			parts: []Part{{Text: "aside", Least: 1, Yields: 3}, name, {Text: "detail", Least: 1, Yields: 2}},
			want: map[int]string{
				17: "aside name detail",
				16: "asi… name detail",
				13: "… name detail",
				12: "name detail",
				10: "name deta…",
				6:  "name …",
				5:  "name",
				3:  "na…",
			},
		},
		"a part with no least is drawn whole or left out": {
			parts: []Part{name, {Text: "whole", Yields: 2}},
			want:  map[int]string{10: "name whole", 9: "name"},
		},
		"a part is left out rather than cut below its least": {
			parts: []Part{name, {Text: "detail", Least: 4, Yields: 2}},
			want:  map[int]string{11: "name detail", 9: "name det…", 8: "name"},
		},
		"the widest form that fits is drawn": {
			parts: []Part{name, {Text: "long form", Shorter: []string{"short", "s"}, Yields: 2}},
			want:  map[int]string{14: "name long form", 13: "name short", 9: "name s", 5: "name"},
		},
		"what is kept outlasts what matters more": {
			parts: []Part{{Text: "first", Least: 2}, {Text: "✓ 2s", Shorter: []string{"✓"}, Yields: 1, IsEssential: true}},
			want:  map[int]string{10: "first ✓ 2s", 9: "first ✓", 6: "fir… ✓", 4: "f… ✓", 1: "✓"},
		},
		"equals share the room and pass on what they do not need": {
			parts: []Part{
				{Text: "aaaaaaaaaa", Least: 1, IsEssential: true},
				{Text: "bbbbbbbbbb", Least: 1, IsEssential: true},
			},
			want: map[int]string{21: "aaaaaaaaaa bbbbbbbbbb", 15: "aaaaaa… bbbbbb…", 3: "… …"},
		},
		"equals drawn whole go together": {
			parts: []Part{name, {Text: "in", Yields: 2}, {Text: "out", Yields: 2}, {Text: "kept", Yields: 1}},
			want:  map[int]string{16: "name in out kept", 15: "name kept"},
		},
		"a part that fills takes the room left over": {
			parts: []Part{{Text: "left", Least: 1, Fills: true}, {Text: "right", Yields: 1}},
			want:  map[int]string{14: "left     right", 10: "left right", 9: "left"},
		},
		"a painted part that draws nothing takes no gap": {
			parts: []Part{{Text: "\x1b[1m\x1b[0m"}, name},
			want:  map[int]string{20: "name", 0: "name"},
		},
	} {
		t.Run(title, func(t *testing.T) {
			for columns, want := range test.want {
				if got := Line(columns, " ", test.parts...); got != want {
					t.Errorf("in %d columns got %q, want %q", columns, got, want)
				}
			}
		})
	}
}

func TestACutKeepsThePaintOfWhatItCuts(t *testing.T) {
	if got, want := Cut(4, style.Accent("painted")), style.Accent("pai…"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := CutStart(4, "painted"), "…ted"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func FuzzALineIsNeverWiderThanItsRoom(f *testing.F) {
	f.Add(20, "intent", "call", "outcome", 1, 2, 3, 0, 1, 4, byte(0b010110))
	f.Add(9, "日本語です", "red", "", 1, 1, 1, 1, 1, 1, byte(0b111111))

	f.Fuzz(func(
		t *testing.T, columns int, first string, second string, third string,
		firstYields int, secondYields int, thirdYields int, firstLeast int, secondLeast int, thirdLeast int,
		flags byte,
	) {
		columns = 1 + max(columns, -columns-1)%100
		parts := []Part{
			{Text: first, Yields: firstYields, Least: firstLeast, IsEssential: flags&1 != 0},
			{Text: second, Yields: secondYields, Least: secondLeast, IsEssential: flags&2 != 0, Fills: flags&4 != 0},
			{Text: third, Shorter: []string{"…"}, Yields: thirdYields, Least: thirdLeast, IsEssential: flags&8 != 0},
		}
		for index := range parts {
			parts[index].Text = style.Accent(strutil.Flatten(parts[index].Text))
			parts[index].Least %= 100
			parts[index].Least = max(parts[index].Least, -parts[index].Least)
		}

		if got := width.Of(Line(columns, " ", parts...)); got > columns {
			t.Errorf("used %d of %d columns", got, columns)
		}
	})
}

func FuzzMoreRoomNeverShowsLessOfWhatMattersMost(f *testing.F) {
	f.Add("intent", "call", "outcome", 1, 4, true)
	f.Add("one two three", "a", "日本語", 3, 0, false)

	f.Fuzz(func(t *testing.T, first string, second string, third string, secondLeast int, thirdLeast int, isEssential bool) {
		most := Part{Text: strutil.Flatten(first), Least: 1}
		others := []Part{
			{Text: strutil.Flatten(second), Yields: 1, Least: max(secondLeast%20, 0), IsEssential: isEssential},
			{Text: strutil.Flatten(third), Yields: 2, Least: max(thirdLeast%20, 0)},
		}

		shown := 0
		for columns := 1; columns < 60; columns++ {
			texts := Share(columns, 1, append([]Part{most}, others...)...)
			if got := width.Of(texts[0]); got < shown {
				t.Fatalf("%d columns showed %d cells of it after %d", columns, got, shown)
			} else {
				shown = got
			}
		}
	})
}
