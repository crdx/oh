package spinner_test

import (
	"testing"

	"crdx.org/oh/internal/app/spinner"
	"crdx.org/oh/internal/app/style"
)

func TestActivityIsTwoCellsWide(t *testing.T) {
	for frame := range 4 {
		value := spinner.Activity.Frame(frame)
		if width := style.Width(value); width != 2 {
			t.Errorf("frame %d is %d cells wide: %q", frame, width, value)
		}
	}
}
