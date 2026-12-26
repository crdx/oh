package textsizing

import (
	"strconv"
	"strings"

	"crdx.org/oh/pkg/ui/ansi"
)

const (
	WindowVariable = "KITTY_WINDOW_ID"
	SupportedReply = "\x1b[1;1R\x1b[1;3R\x1b[1;5R"
	ReplyPattern   = `\x1b\[[0-9]+;[0-9]+R`

	probe    = "\x1b[?1049h\x1b[?25l\r\x1b[6n\x1b]66;w=2; \a\x1b[6n\x1b]66;s=2; \a\x1b[6n"
	endProbe = "\x1b[?25h\x1b[?1049l"
	Query    = ansi.BeginFrame + probe + endProbe + ansi.EndFrame
)

type position struct {
	row    int
	column int
}

func IsSupported(replies []string) bool {
	positions := getPositions(strings.Join(replies, ""))
	if len(positions) < 3 {
		return false
	}

	first, second, third := positions[0], positions[1], positions[2]
	return first.row == second.row && second.row == third.row && second.column == first.column+2 && third.column == second.column+2
}

func getPositions(reply string) []position {
	var positions []position

	for remainingReply := reply; ; {
		start := strings.Index(remainingReply, "\x1b[")
		if start < 0 {
			break
		}
		remainingReply = remainingReply[start+2:]

		end := strings.IndexByte(remainingReply, 'R')
		if end < 0 {
			break
		}
		parameters := remainingReply[:end]
		remainingReply = remainingReply[end+1:]

		rowText, columnText, found := strings.Cut(parameters, ";")
		if !found {
			continue
		}
		row, rowError := strconv.Atoi(rowText)
		column, columnError := strconv.Atoi(columnText)
		if rowError == nil && columnError == nil && row > 0 && column > 0 {
			positions = append(positions, position{row: row, column: column})
		}
	}

	return positions
}
