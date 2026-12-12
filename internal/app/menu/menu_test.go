package menu

import (
	"bytes"
	"testing"

	"crdx.org/oh/internal/app/ansi"
	"crdx.org/oh/internal/app/key"
	"crdx.org/oh/internal/app/style"
)

func TestMenuRenderingReturnsEveryLineToColumnZero(t *testing.T) {
	restoreStyle := style.Init(&bytes.Buffer{})
	t.Cleanup(restoreStyle)

	got := RenderMenu("Choose:", []string{"one", "two"}, 1)
	want := "Choose:\r\n\r\n  one\r\n› two\r\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMenuPresentationAlwaysRestoresTheCursorAndStyle(t *testing.T) {
	var output bytes.Buffer
	const frame = "the menu is ready"
	restore, err := beginMenuPresentation(&output, frame)
	if err != nil {
		t.Fatal(err)
	}
	opening := ansi.Frame(key.Enable + hideCursor + frame)
	if output.String() != opening {
		t.Errorf("menu began with %q", output.String())
	}

	restore()
	want := opening + ansi.Frame(ansi.Reset+showCursor+key.Disable)
	if output.String() != want {
		t.Errorf("menu lifecycle wrote %q, want %q", output.String(), want)
	}
}
