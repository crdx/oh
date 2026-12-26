package edit

import (
	"slices"
	"strings"
	"unicode"

	"crdx.org/oh/pkg/strutil"
)

const tabStop = 4

var tabExpander = strings.NewReplacer("\t", strings.Repeat(" ", tabStop))

func MakeDrawable(text string) string {
	if !strings.ContainsFunc(text, isUndrawable) {
		return text
	}

	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	return tabExpander.Replace(strutil.StripControl(text))
}

func isUndrawable(character rune) bool {
	return character != '\n' && unicode.IsControl(character)
}

type Buffer struct {
	runes  []rune
	cursor int
}

func (self *Buffer) String() string {
	return string(self.runes)
}

func (self *Buffer) GetRunes() []rune {
	return self.runes
}

func (self *Buffer) GetCursor() int {
	return self.cursor
}

func (self *Buffer) Len() int {
	return len(self.runes)
}

func (self *Buffer) Set(text string) {
	self.runes = []rune(MakeDrawable(text))
	self.cursor = len(self.runes)
}

func (self *Buffer) Insert(text []rune) {
	if slices.ContainsFunc(text, isUndrawable) {
		text = []rune(MakeDrawable(string(text)))
	}
	rest := append(append([]rune(nil), text...), self.runes[self.cursor:]...)
	self.runes = append(self.runes[:self.cursor], rest...)
	self.cursor += len(text)
}

func (self *Buffer) MoveLeft() {
	if self.cursor > 0 {
		self.cursor--
	}
}

func (self *Buffer) MoveRight() {
	if self.cursor < len(self.runes) {
		self.cursor++
	}
}

func (self *Buffer) MoveHome() {
	self.cursor = self.findLineStart()
}

func (self *Buffer) MoveEnd() {
	self.cursor = self.findLineEnd()
}

func (self *Buffer) MoveWordLeft() {
	self.cursor = self.findWordStart()
}

func (self *Buffer) MoveWordRight() {
	self.cursor = self.findWordEnd()
}

func (self *Buffer) DeleteBackward() {
	if self.cursor > 0 {
		self.remove(self.cursor-1, self.cursor)
	}
}

func (self *Buffer) DeleteForward() {
	if self.cursor < len(self.runes) {
		self.remove(self.cursor, self.cursor+1)
	}
}

func (self *Buffer) DeleteWordBackward() {
	self.remove(self.findWordStart(), self.cursor)
}

func (self *Buffer) DeleteWordForward() {
	end := self.findWordEnd()
	if self.cursor < len(self.runes) && isWord(self.runes[self.cursor]) {
		for end < len(self.runes) && unicode.IsSpace(self.runes[end]) {
			end++
		}
	}
	self.remove(self.cursor, end)
}

func (self *Buffer) DeleteWhitespaceWordBackward() {
	start := self.cursor
	for start > 0 && unicode.IsSpace(self.runes[start-1]) {
		start--
	}
	for start > 0 && !unicode.IsSpace(self.runes[start-1]) {
		start--
	}
	self.remove(start, self.cursor)
}

func (self *Buffer) DeleteToEnd() {
	self.remove(self.cursor, self.findLineEnd())
}

func (self *Buffer) remove(start int, end int) {
	if start >= end {
		return
	}

	self.runes = append(self.runes[:start], self.runes[end:]...)
	self.cursor = start
}

func (self *Buffer) findLineStart() int {
	return self.findLineStartAt(self.cursor)
}

func (self *Buffer) findLineStartAt(position int) int {
	for i := position - 1; i >= 0; i-- {
		if self.runes[i] == '\n' {
			return i + 1
		}
	}

	return 0
}

func (self *Buffer) findLineEnd() int {
	return self.findLineEndAt(self.cursor)
}

func (self *Buffer) findLineEndAt(position int) int {
	for i := position; i < len(self.runes); i++ {
		if self.runes[i] == '\n' {
			return i
		}
	}

	return len(self.runes)
}

func (self *Buffer) findWordStart() int {
	position := self.cursor

	for position > 0 && !isWord(self.runes[position-1]) {
		position--
	}

	for position > 0 && isWord(self.runes[position-1]) {
		position--
	}

	return position
}

func (self *Buffer) findWordEnd() int {
	position := self.cursor

	for position < len(self.runes) && !isWord(self.runes[position]) {
		position++
	}

	for position < len(self.runes) && isWord(self.runes[position]) {
		position++
	}

	return position
}

func isWord(value rune) bool {
	return unicode.IsLetter(value) || unicode.IsDigit(value)
}
