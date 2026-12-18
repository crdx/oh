package modal

import (
	"slices"
	"strings"

	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/scrollbar"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	maximumPinnedShare = 2
	pinnedRule         = "─"
)

type Body func(columns int) []string

type Page struct {
	Number int
	Status string
	Body   Body
}

type Content struct {
	Title         string
	Status        string
	Head          Body
	Body          Body
	StartAtBottom bool
	Previous      []Page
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
		rows = append(rows, "")
	}
	return append(rows, body...)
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

func (self Content) hasPreviousPages() bool {
	return len(self.Previous) > 0
}

type Dialog struct {
	loadFailure *Dialog
	failure     string
	content     Content
	page        int
	columns     int
	lines       int
	pinnedRows  []string
	rows        []string
	height      int
	offset      int
}

func New(content Content) *Dialog {
	return &Dialog{content: content, page: len(content.Previous)}
}

func (self *Dialog) Content() Content {
	return self.content
}

func (self *Dialog) Title() string {
	return self.activeDialog().pageContent().Title
}

func (self *Dialog) Status() string {
	return self.activeDialog().pageContent().Status
}

func (self *Dialog) Draw(columns int, lines int) []string {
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
		self.scroll(-1)
	case key.Down:
		self.scroll(1)
	case key.PageUp:
		self.scroll(-self.height)
	case key.PageDown:
		self.scroll(self.height)
	case key.Home:
		self.selectPage(0, false)
	case key.End:
		self.selectPage(len(self.content.Previous), true)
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

func (self *Dialog) scroll(distance int) {
	switch {
	case distance < 0 && self.offset == 0 && self.page > 0:
		self.selectPage(self.page-1, true)
	case distance > 0 && self.offset == self.lastOffset() && self.page < len(self.content.Previous):
		self.selectPage(self.page+1, false)
	default:
		self.offset += distance
	}
}

func (self *Dialog) selectPage(page int, isAtEnd bool) {
	if self.page != page {
		self.page = page
		self.rows = self.frameRows(self.pageContent())
	}
	self.offset = 0
	if isAtEnd {
		self.offset = self.lastOffset()
	}
}

func (self *Dialog) pageContent() Content {
	if self.page < len(self.content.Previous) {
		page := self.content.Previous[self.page]
		return Content{Title: self.content.Title, Status: page.Status, Head: self.content.Head, Body: page.Body}
	}
	return self.content
}

func (self *Dialog) frameRows(content Content) []string {
	isHeadPinned := len(self.pinnedRows) > 0
	if self.columns < 2 {
		return content.rows(max(1, self.columns), isHeadPinned)
	}
	if self.content.hasPreviousPages() {
		return content.rows(self.columns-1, isHeadPinned)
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
	content := self.pageContent()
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
	pages := len(self.content.Previous) + 1
	last := self.lastOffset()
	if self.columns < 2 || last == 0 && pages == 1 {
		return " "
	}
	start := self.page * self.height / pages
	span := (self.page+1)*self.height/pages - start
	thumbStart, size := scrollbar.Thumb(span, self.height, self.offset, last)
	start += thumbStart
	return scrollbar.Cell(row >= start && row < start+size)
}
