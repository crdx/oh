package scrollbar

import (
	"testing"

	"crdx.org/oh/pkg/ui/style"
)

func TestTheThumbSpansTheShownShareAndTravelsTheWholeTrack(t *testing.T) {
	cases := []struct {
		span, visible, offset, last int
		start, size                 int
	}{
		{span: 10, visible: 10, offset: 0, last: 10, start: 0, size: 5},
		{span: 10, visible: 10, offset: 10, last: 10, start: 5, size: 5},
		{span: 10, visible: 10, offset: 5, last: 10, start: 2, size: 5},
		{span: 4, visible: 4, offset: 0, last: 100, start: 0, size: 1},
		{span: 4, visible: 4, offset: 100, last: 100, start: 3, size: 1},
		{span: 4, visible: 4, offset: 0, last: 0, start: 0, size: 4},
	}
	for _, test := range cases {
		start, size := MeasureThumb(test.span, test.visible, test.offset, test.last)
		if start != test.start || size != test.size {
			t.Errorf("%+v: got start %d size %d", test, start, size)
		}
	}
}

func TestTheCellsDifferOnlyInStyleAndGlyph(t *testing.T) {
	if RenderCell(true) != style.Accent(thumbCell) || RenderCell(false) != style.Subtle(trackCell) {
		t.Fatalf("got %q and %q", RenderCell(true), RenderCell(false))
	}
}
