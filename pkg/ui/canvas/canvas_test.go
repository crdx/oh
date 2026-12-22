package canvas_test

import (
	"slices"
	"testing"

	"crdx.org/oh/pkg/ui/canvas"
)

func TestTheCanvasDrawsItsRowsAsGiven(t *testing.T) {
	rows := []string{" /\\_/\\ ", "( o.o )", " > ^ <"}
	if drawn := canvas.New("draw", rows).Draw(40, 10); !slices.Equal(drawn, rows) {
		t.Errorf("got %q", drawn)
	}
}

func TestTheCanvasMarksTheRowsThatDoNotFit(t *testing.T) {
	picture := canvas.New("draw", []string{"a", "b", "c"})
	for lines, want := range map[int][]string{1: {"⋮"}, 2: {"a", "⋮"}, 3: {"a", "b", "c"}} {
		if drawn := picture.Draw(40, lines); !slices.Equal(drawn, want) {
			t.Errorf("%d lines: got %q, want %q", lines, drawn, want)
		}
	}
}

func TestTheCanvasKeepsItsOwnCopyOfTheRows(t *testing.T) {
	rows := []string{"a"}
	content := canvas.New("draw", rows)
	rows[0] = "b"
	if drawn := content.Draw(40, 10); drawn[0] != "a" {
		t.Errorf("got %q", drawn)
	}
}

func TestTheCanvasIsTitledByWhoeverDrewIt(t *testing.T) {
	if title := canvas.New("draw", nil).Title(); title != "draw" {
		t.Errorf("got %q", title)
	}
}

func TestTheCanvasReportsTheProgressItIsGiven(t *testing.T) {
	still := canvas.New("draw", nil)
	if progress := still.WithProgress("1/5").Progress(); progress != "1/5" {
		t.Errorf("got %q", progress)
	}
	if progress := still.Progress(); progress != "" {
		t.Errorf("a still picture reported %q", progress)
	}
}

func TestTheCanvasReportsTheMeterItIsGiven(t *testing.T) {
	still := canvas.New("draw", nil)
	if meter := still.WithMeter(0.5).Meter(); meter != 0.5 {
		t.Errorf("got %v", meter)
	}
	if meter := still.Meter(); meter != 0 {
		t.Errorf("a still picture reported %v", meter)
	}
}

func TestTheCanvasLeavesItsRightColumnBlank(t *testing.T) {
	picture := canvas.New("draw", []string{"abcd"})
	for columns, want := range map[int]string{5: "abcd", 4: "ab…", 2: "…", 1: "…"} {
		if drawn := picture.Draw(columns, 1); drawn[0] != want {
			t.Errorf("%d columns: got %q, want %q", columns, drawn[0], want)
		}
	}
}
