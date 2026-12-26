package spinner_test

import (
	"testing"

	"crdx.org/oh/internal/app/spinner"
	"crdx.org/oh/pkg/ui/style"
)

func TestActivityIsTwoCellsWide(t *testing.T) {
	for frame := range 4 {
		value := spinner.Activity.GetFrame(frame)
		if width := style.MeasureWidth(value); width != 2 {
			t.Errorf("frame %d is %d cells wide: %q", frame, width, value)
		}
	}
}
