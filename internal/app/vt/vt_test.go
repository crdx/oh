package vt_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/graphics"
	"crdx.org/oh/internal/app/vt"
)

const testColumns = 10

func play(t *testing.T, stream string, lines int) *vt.Screen {
	t.Helper()

	screen := vt.New(testColumns, lines)
	if err := screen.Play(stream); err != nil {
		t.Fatal(err)
	}

	return screen
}

func TestACursorPositionMovesToTheRowAndColumnGiven(t *testing.T) {
	drawn := play(t, "abc\r\ndef\x1b[1;2Hz\x1b[2;3Hy", 0)

	if got, want := drawn.RenderText(), []string{"azc", "dey"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestACursorPositionWithoutArgumentsGoesHome(t *testing.T) {
	drawn := play(t, "abc\x1b[Hz", 0)

	if got, want := drawn.RenderText(), []string{"zbc"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestQueriesAndModesThatDrawNothingAreAccepted(t *testing.T) {
	for _, sequence := range []string{
		"\x1b[c",
		"\x1b[>c",
		"\x1b[6n",
		"\x1b[>1u",
		"\x1b[<u",
		"\x1b[?u",
		"\x1b[5 q",
		"\x1b[22;0t",
		"\x1b[?1004h",
		"\x1b[?2004l",
		"\x1b[?5522h",
		"\x1b[?2031h",
	} {
		drawn := play(t, "x"+sequence+"y", 0)

		if got, want := drawn.RenderText(), []string{"xy"}; !slices.Equal(got, want) {
			t.Errorf("%q drew %q, want %q", sequence, got, want)
		}
	}
}

func TestAnUnknownSequenceStopsThePlayWithAnError(t *testing.T) {
	screen := vt.New(10, 0)

	err := screen.Play("a\x1b[5zb")
	if err == nil || !strings.Contains(err.Error(), "ESC [ 5z") {
		t.Fatalf("got %v, want an error naming the sequence", err)
	}
	if got, want := screen.RenderText(), []string{"a"}; !slices.Equal(got, want) {
		t.Errorf("drew %q past the error, want %q", got, want)
	}
}

func TestStyledOnScreenKeepsOnlyTheRowsAScreenShows(t *testing.T) {
	drawn := play(t, "one\r\ntwo\r\nthree\r\nfour", 2)

	if got, want := drawn.RenderStyledOnScreen(), []string{"three", "four"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestEachRegionIsMarkedWhereItBeginsAndEnds(t *testing.T) {
	names := map[int]string{1: "user", 2: "answer"}

	got := vt.WithRegions(
		[]string{"question", "", "more", "reply"},
		[]int{1, 0, 1, 2},
		func(owner int) string { return names[owner] },
	)

	want := vt.FormatRegionStart("user") + "question\n\nmore" + vt.RegionEnd + "\n" +
		vt.FormatRegionStart("answer") + "reply" + vt.RegionEnd + "\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRegionMarksDrawNothing(t *testing.T) {
	drawing := vt.WithRegions([]string{"a", "b"}, []int{1, 1}, func(int) string { return "user" })

	if got, want := play(t, strings.ReplaceAll(drawing, "\n", "\r\n"), 0).RenderText(), []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestASizedCharacterIsStyledAsTheSequenceThatDrewIt(t *testing.T) {
	stream := "\x1b]66;s=2:w=2;🦌\x1b\\ab\r\n\x1b[4Ccd"
	drawn := play(t, stream, 0)

	want := []string{"\x1b]66;s=2:w=2;🦌\x1b\\ab", "cd"}
	if got := drawn.RenderStyled(); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	replayed := play(t, strings.Join(want, "\r\n"), 0)
	if got, want := replayed.RenderText(), drawn.RenderText(); !slices.Equal(got, want) {
		t.Errorf("the styled rows played as %q, want %q", got, want)
	}
	if got := replayed.RenderStyled(); !slices.Equal(got, want) {
		t.Errorf("the styled rows styled again as %q, want %q", got, want)
	}
}

func TestASizedCharacterAboveTheScreenLeavesItsLowerHalfBlank(t *testing.T) {
	drawn := play(t, "\x1b]66;s=2:w=2;🦌\x1b\\ab\r\n\x1b[4Ccd", 1)

	if got, want := drawn.RenderStyledOnScreen(), []string{"    cd"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAKeptPictureIsStyledAsAPNGOverItsCells(t *testing.T) {
	picture := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for at := range picture.Pix {
		picture.Pix[at] = 0xff
	}
	placement, isPlaced := graphics.Place(picture, 4)
	if !isPlaced {
		t.Fatal("the picture was not placed")
	}

	screen := vt.New(testColumns, 0)
	screen.KeepPictures()
	if err := screen.Play("a" + placement + "b"); err != nil {
		t.Fatal(err)
	}

	styled := screen.RenderStyled()
	if len(styled) != 1 {
		t.Fatalf("got %q, want one row", styled)
	}
	const opening = "a\x1b_Ga=T,f=100,q=2,c=4,r=1;"
	if !strings.HasPrefix(styled[0], opening) || !strings.HasSuffix(styled[0], "\x1b\\b") {
		t.Fatalf("got %q, want the picture as a PNG between a and b", styled[0])
	}

	encoded := strings.TrimSuffix(strings.TrimPrefix(styled[0], opening), "\x1b\\b")
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	drawn, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := drawn.Bounds().Size(); got != image.Pt(40, 20) {
		t.Errorf("the PNG is %v, want the picture's 40x20", got)
	}
}

func TestAPictureIsOnlyKeptWhenAsked(t *testing.T) {
	placement, _ := graphics.Place(image.NewRGBA(image.Rect(0, 0, 10, 10)), 1)

	if got := play(t, placement, 0).RenderStyled(); len(got) != 1 || !strings.Contains(got[0], graphics.Placeholder) {
		t.Errorf("got %q, want the placeholder", got)
	}
}

func TestAPlaceholderBeforeItsPictureStopsThePlay(t *testing.T) {
	screen := vt.New(testColumns, 0)
	screen.KeepPictures()

	err := screen.Play("\x1b[38;2;0;0;9m" + graphics.Placeholder + "\x1b[39m")
	if err == nil || !strings.Contains(err.Error(), "before the picture") {
		t.Errorf("got %v, want an error about the missing picture", err)
	}
}

func TestSaveAndRestoreCursorKeepPositionAndStyle(t *testing.T) {
	drawn := play(t, "one\r\ntwo\r\n\x1b[1mred\x1b7\x1b[22m\r\x1b[Anew\x1b8!", 3)
	if got := drawn.RenderText(); !slices.Equal(got, []string{"one", "new", "red!"}) {
		t.Fatalf("unexpected cursor position: %q", got)
	}
	if drawn.GetRows()[2][0].Styles == "" || drawn.GetRows()[2][0].Styles != drawn.GetRows()[2][3].Styles {
		t.Error("restoring the cursor lost the active style")
	}
}
