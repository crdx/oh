package modal

import (
	"slices"
	"strings"

	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/scrollbar"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	maximumPinnedShare = 2
	pinnedRule         = "─"
)

type Body func(columns int) []string

type Content struct {
	Title         string
	Status        string
	Head          Body
	Body          Body
	StartAtBottom bool
	load          func() (Content, error)
}

func Text(text string) Body {
	return func(columns int) []string {
		if text == "" {
			return nil
		}
		return width.Wrap(text, columns)
	}
}

func (self Content) Rows(columns int) []string {
	return self.rows(columns, false)
}

func (self Content) rows(columns int, isHeadPinned bool) []string {
	var rows []string
	if self.Head != nil && !isHeadPinned {
		rows = self.Head(columns)
	}
	if self.Body == nil {
		return rows
	}
	body := self.Body(columns)
	if len(rows) > 0 && len(body) > 0 {
		rows = append(rows, style.Border(strings.Repeat(pinnedRule, ruleColumns(columns, rows, body))))
	}
	return append(rows, body...)
}

func ruleColumns(columns int, head []string, body []string) int {
	if columns > 0 {
		return columns
	}
	widest := 1
	for _, row := range slices.Concat(head, body) {
		widest = max(widest, width.Of(row))
	}
	return widest
}

func (self Content) pinnedHead(columns int, lines int) []string {
	if self.Head == nil {
		return nil
	}
	rows := self.Head(columns)
	if len(rows) == 0 || (len(rows)+1)*maximumPinnedShare > lines {
		return nil
	}
	return rows
}

type Dialog struct {
	loadFailure  *Dialog
	failure      string
	content      Content
	columns      int
	lines        int
	pinnedRows   []string
	drawnColumns int
	rows         []string
	height       int
	offset       int
}

func New(content Content) *Dialog {
	return &Dialog{content: content}
}

func (self *Dialog) Content() Content {
	return self.content
}

func (self *Dialog) Title() string {
	return self.activeDialog().content.Title
}

func (self *Dialog) Status() string {
	return self.activeDialog().content.Status
}

func (self *Dialog) Joints() overlay.Joints {
	active := self.activeDialog()
	if len(active.pinnedRows) == 0 {
		return overlay.Joints{}
	}
	return overlay.Joints{Rules: []overlay.Rule{{Row: len(active.pinnedRows), Start: 0, End: self.drawnColumns}}}
}

func (self *Dialog) Draw(columns int, lines int) []string {
	self.drawnColumns = columns
	active := self.activeDialog()
	hasBar := columns > 1
	if hasBar {
		columns--
	}
	active.arrange(max(1, columns), max(1, lines))
	rows := make([]string, 0, active.lines)
	rows = append(rows, active.drawPins(hasBar)...)
	for index := range active.height {
		rows = append(rows, active.bodyRow(index, hasBar))
	}
	return rows
}

func (self *Dialog) Apply(keypress key.Key) bool {
	if self.loadFailure != nil {
		return self.loadFailure.Apply(keypress)
	}

	switch keypress.Code {
	case key.Up:
		self.offset--
	case key.Down:
		self.offset++
	case key.PageUp:
		self.offset -= self.height
	case key.PageDown:
		self.offset += self.height
	case key.Home:
		self.offset = 0
	case key.End:
		self.offset = self.lastOffset()
	case key.Rune, key.Escape, key.Enter, key.Backspace, key.Delete, key.Left, key.Right, key.PasteStart, key.PasteEnd,
		key.Clipboard, key.FocusIn, key.FocusOut, key.Unknown:
		return false
	}
	self.clamp()
	return true
}

func (self *Dialog) drawPins(hasBar bool) []string {
	if len(self.pinnedRows) == 0 {
		return nil
	}
	ruleColumns := self.columns
	if hasBar {
		ruleColumns++
	}
	rows := make([]string, 0, len(self.pinnedRows)+1)
	for _, row := range self.pinnedRows {
		text := width.Elide(row, self.columns)
		rows = append(rows, text+strings.Repeat(" ", max(0, ruleColumns-width.Of(text))))
	}
	return append(rows, style.Border(strings.Repeat(pinnedRule, ruleColumns)))
}

func (self *Dialog) pin(content Content) {
	self.pinnedRows = content.pinnedHead(self.columns, self.lines)
	self.height = self.lines
	if len(self.pinnedRows) > 0 {
		self.height -= len(self.pinnedRows) + 1
	}
}

func (self *Dialog) activeDialog() *Dialog {
	if self.loadFailure != nil {
		return self.loadFailure
	}
	return self
}

func (self *Dialog) frameRows(content Content) []string {
	isHeadPinned := len(self.pinnedRows) > 0
	if self.columns < 2 {
		return content.rows(max(1, self.columns), isHeadPinned)
	}
	if len(self.rows) > self.height {
		rows := content.rows(self.columns-1, isHeadPinned)
		if len(rows) > self.height && slices.Equal(rows[:self.height+1], self.rows[:self.height+1]) {
			return rows
		}
	}
	rows := content.rows(self.columns, isHeadPinned)
	if len(rows) <= self.height {
		return rows
	}
	return content.rows(self.columns-1, isHeadPinned)
}

func (self *Dialog) arrange(columns int, lines int) {
	content := self.content
	shouldFollow := content.StartAtBottom && self.offset == self.lastOffset()
	if self.rows == nil || self.columns != columns || self.lines != lines {
		self.lines = lines
		self.columns = columns
		self.pin(content)
		self.rows = nil
		self.rows = self.frameRows(content)
	}
	if shouldFollow {
		self.offset = self.lastOffset()
	}
	self.clamp()
}

func (self *Dialog) bodyRow(index int, hasBar bool) string {
	bar := ""
	if hasBar {
		bar = self.scrollbar(index)
	}
	text := ""
	if row := self.offset + index; row < len(self.rows) {
		room := self.columns
		if bar != " " && bar != "" {
			room--
		}
		text = width.Elide(self.rows[row], room)
	}
	return text + strings.Repeat(" ", max(0, self.columns-width.Of(text))) + bar
}

func (self *Dialog) lastOffset() int {
	return max(0, len(self.rows)-self.height)
}

func (self *Dialog) clamp() {
	self.offset = min(max(self.offset, 0), self.lastOffset())
}

func (self *Dialog) scrollbar(row int) string {
	last := self.lastOffset()
	if self.columns < 2 || last == 0 {
		return " "
	}
	start, size := scrollbar.Thumb(self.height, self.height, self.offset, last)
	return scrollbar.Cell(row >= start && row < start+size)
}
