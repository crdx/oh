package overlay

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/ui/style"
)

type progressingContent struct {
	stubContent
}

func (*progressingContent) GetProgress() string { return style.Subtle("frame 3/12") }

func TestGoldenADialogAtEveryWidth(t *testing.T) {
	stub := stubContent{title: "A dialog with a title", status: style.Failure("✗ 4s") + " · exit(1)", lines: []string{"a body row that is long"}}
	draw := func(content Content) string {
		return golden.DrawAtEveryWidth(50, func(columns int) []string { return New(content).RenderBox(columns, 5) })
	}
	golden.Assert(t, "widths.ansi", strings.Join([]string{
		"=== title and status ===\n", draw(&stub),
		"=== with progress ===\n", draw(&progressingContent{stub}),
	}, ""))
}
