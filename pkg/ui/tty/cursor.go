package tty

import (
	"io"
	"os"
	"regexp"
	"strconv"
)

const CursorQuery = "\x1b[6n"

var cursorReport = regexp.MustCompile(`\x1b\[([0-9]+);[0-9]+R`)

func QueryCursorRow(input *os.File, output *os.File) int {
	if !Is(input) || !Is(output) {
		return 0
	}
	if _, err := io.WriteString(output, CursorQuery); err != nil {
		return 0
	}
	replies := ReadReplies(input, cursorReport, func(replies []string) bool { return len(replies) > 0 })
	if len(replies) == 0 {
		return 0
	}
	row, err := strconv.Atoi(cursorReport.FindStringSubmatch(replies[0])[1])
	if err != nil {
		return 0
	}
	return row
}
