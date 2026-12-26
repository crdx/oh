package umwelt

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/app/graphics"
	"crdx.org/oh/internal/app/output"
)

func TestGoldenAPictureUnderAnApproval(t *testing.T) {
	passes := map[string]func() string{}
	screenPasses := map[string]func() string{}

	addPass := func(name string, stream string, lines int) {
		requireNothingDrawnAboveTheScreen(t, name, stream, lines)
		passes[name] = func() string { return anonymisePictures(stream) }
		screenPasses[name] = func() string { return showInLines(t, stream, lines) }
	}

	oneRow := pictureWithOnlyOneRowVisible(t, true)
	if count := strings.Count(oneRow, "f=100"); count != 1 {
		t.Errorf("single visible row transmitted %d times, want once", count)
	}
	addPass("last picture row alone", oneRow, 9)

	hidden := pictureWithOnlyOneRowVisible(t, false)
	if strings.Contains(hidden, "f=100") {
		t.Error("entirely hidden picture was transmitted")
	}
	addPass("picture entirely hidden", hidden, 9)

	compareWithGolden(t, "picture-approval", ".ansi", passes)
	compareWithGolden(t, "picture-approval", ".screen", screenPasses)
}

type pictureWindowBlock struct {
	rows []string
}

func (self pictureWindowBlock) RenderRows(int) []string { return self.rows }

func pictureWithOnlyOneRowVisible(t *testing.T, isPictureVisible bool) string {
	t.Helper()

	var drawn strings.Builder
	screen := output.NewTerminalOfSize(&drawn, replayColumns, 9)
	screen.DrawInertFooter(
		[]string{"─", "Fetch this page?", "", "https://example.com", "", "[Yes]  No", "─"},
		5, output.Pins{Head: 2, Tail: 2}, 0,
	)
	pictureRows, isPlaced := graphics.NewCache().PlacePNG(drawPNGFor(t, 400, 200), graphics.Size{Width: 400, Height: 200}, graphics.Box{Cells: 40, Rows: 10})
	if !isPlaced {
		t.Fatal("picture was not placed")
	}
	rows := append([]string{"read"}, pictureRows...)
	if !isPictureVisible {
		rows = append(rows, "fetch")
	}
	screen.OpenTool(pictureWindowBlock{rows: rows})

	return drawn.String()
}
