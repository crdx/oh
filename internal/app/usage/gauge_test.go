package usage

import (
	"testing"

	"golang.org/x/sys/unix"

	"crdx.org/oh/internal/app/ptytest"
)

func TestATerminalWithoutGraphicsGetsBlockGauges(t *testing.T) {
	_, terminal := ptytest.OpenSized(t, 80, 24)
	expected := 40

	drawn := BuildGauges(terminal, false).Draw(62, &expected, PaceAhead, 12)
	if want := renderBlockGauge(62, &expected, PaceAhead, 12); drawn != want {
		t.Errorf("got %q, want the block gauge %q", drawn, want)
	}
}

func TestATerminalWithGraphicsGetsPictureGaugesSizedFromItsCells(t *testing.T) {
	_, terminal := ptytest.OpenSized(t, 80, 24)
	expected := 40

	gauges := BuildGauges(terminal, true)

	if drawing := gauges.measure(); drawing != (Graphics{CellWidth: 10, CellHeight: 20}) {
		t.Errorf("got %+v from a terminal naming no pixels, want the 10x20 defaults", drawing)
	}
	drawn := gauges.Draw(62, &expected, PaceAhead, 12)
	if drawn == renderBlockGauge(62, &expected, PaceAhead, 12) {
		t.Error("a terminal with graphics was drawn a block gauge")
	}

	size := &unix.Winsize{Row: 24, Col: 80, Xpixel: 720, Ypixel: 432}
	if err := unix.IoctlSetWinsize(int(terminal.Fd()), unix.TIOCSWINSZ, size); err != nil {
		t.Fatal(err)
	}
	if drawing := gauges.measure(); drawing != (Graphics{CellWidth: 9, CellHeight: 18}) {
		t.Errorf("got %+v after the terminal named its pixels, want 9x18", drawing)
	}
}
