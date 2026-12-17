package modal

import (
	"slices"
	"strings"

	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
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
	if self.Body == nil {
		return nil
	}
	return self.Body(columns)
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
	rows := make([]string, active.height)
	for index := range rows {
		rows[index] = active.bodyRow(index, hasBar)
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
		return Content{Title: self.content.Title, Status: page.Status, Body: page.Body}
	}
	return self.content
}

func (self *Dialog) frameRows(content Content) []string {
	if self.columns < 2 {
		return content.Rows(max(1, self.columns))
	}
	if self.content.hasPreviousPages() {
		return content.Rows(self.columns - 1)
	}
	if len(self.rows) > self.height {
		rows := content.Rows(self.columns - 1)
		if len(rows) > self.height && slices.Equal(rows[:self.height+1], self.rows[:self.height+1]) {
			return rows
		}
	}
	rows := content.Rows(self.columns)
	if len(rows) <= self.height {
		return rows
	}
	return content.Rows(self.columns - 1)
}

func (self *Dialog) arrange(columns int, lines int) {
	content := self.pageContent()
	shouldFollow := content.StartAtBottom && self.offset == self.lastOffset()
	if self.rows == nil || self.columns != columns || self.height != lines {
		self.height = lines
		self.columns = columns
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
	size := max(1, span*self.height/(last+self.height))
	if last > 0 && span > size {
		start += self.offset * (span - size) / last
	}
	if row >= start && row < start+size {
		return style.Accent("█")
	}
	return style.Subtle("░")
}
