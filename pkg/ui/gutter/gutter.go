package gutter

import (
	"strings"

	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const wrappedStepIndent = 4

func Rows(mark string, lines []string, columns int) []string {
	gutter := mark + " "
	indent := strings.Repeat(" ", width.Of(gutter))
	room := columns - len(indent)
	if columns > 0 {
		room = max(room, 1)
	}
	var rows []string
	for _, line := range lines {
		lineIndent := width.Of(line) - width.Of(strings.TrimLeft(style.Plain(line), " "))
		for _, row := range width.WrapIndented(line, room, min(lineIndent+wrappedStepIndent, room-1)) {
			rows = append(rows, gutter+row)
			gutter = indent
		}
	}

	return rows
}
