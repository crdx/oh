package painter

import (
	"strings"
	"unicode/utf8"

	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

type paragraphReflow struct {
	columns     int
	settledText string
	settledRows []string
	stableRows  int
	stableTail  wrappedStableTail
}

type wrappedStableTail struct {
	settledBytes int
	stableLength int
	rows         int
}

func (self *paragraphReflow) Reset() {
	self.settledText = ""
	self.settledRows = nil
	self.stableRows = 0
	self.stableTail = wrappedStableTail{}
}

func (self *paragraphReflow) GetStableRows() int {
	return self.stableRows
}

func (self *paragraphReflow) Wrap(text string, settledLength int, stableLength int, columns int) []string {
	if columns != self.columns || !strings.HasPrefix(text, self.settledText) {
		self.Reset()
		self.columns = columns
	}

	tail := text[len(self.settledText):]
	wrappedRows := width.WrapRows(style.Reasoning(tail), columns)
	rows := listRowTexts(wrappedRows)

	if len(rows) > 1 {
		advanceRunes := wrappedRows[len(wrappedRows)-2].Next - countReasoningPrefixRunes()
		advance := findRuneOffset(tail, advanceRunes)
		if advance > 0 && len(self.settledText)+advance <= settledLength {
			self.settledRows = append(self.settledRows, rows[:len(rows)-1]...)
			self.settledText = text[:len(self.settledText)+advance]
			tail = text[len(self.settledText):]
			rows = width.Wrap(style.Reasoning(tail), columns)
		}
	}

	output := make([]string, 0, len(self.settledRows)+len(rows))
	output = append(output, self.settledRows...)
	output = append(output, rows...)

	stableRows := len(rows)
	if stableLength < len(text) {
		stableRows = self.countStableTailRows(text, stableLength, columns)
	}
	self.stableRows = len(self.settledRows) + max(0, stableRows-unsettledRowsBeforeABoundary)

	return output
}

const unsettledRowsBeforeABoundary = 2

func (self *paragraphReflow) countStableTailRows(text string, stableLength int, columns int) int {
	previous := self.stableTail
	if previous.settledBytes == len(self.settledText) && previous.stableLength == stableLength && previous.rows > 0 {
		return previous.rows
	}

	stableTail := text[len(self.settledText):max(stableLength, len(self.settledText))]
	rows := len(width.WrapRows(style.Reasoning(stableTail), columns))
	self.stableTail = wrappedStableTail{settledBytes: len(self.settledText), stableLength: stableLength, rows: rows}

	return rows
}

func listRowTexts(wrappedRows []width.Row) []string {
	rows := make([]string, len(wrappedRows))
	for index, row := range wrappedRows {
		rows[index] = row.Text
	}

	return rows
}

func countReasoningPrefixRunes() int {
	const marker = '\x00'

	markedText := style.Reasoning(string(marker))
	return utf8.RuneCountInString(markedText[:strings.IndexByte(markedText, marker)])
}

func findRuneOffset(text string, runes int) int {
	count := 0
	for at := range text {
		if count == runes {
			return at
		}
		count++
	}

	if count == runes {
		return len(text)
	}

	return -1
}
