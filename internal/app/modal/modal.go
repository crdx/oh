package modal

import (
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/ansi"
	"crdx.org/oh/internal/app/key"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/width"
)

const (
	marginDivisor = 10
	frameColumns  = 4
	frameLines    = 2
	ruleEdge      = 2
	labelPadding  = ruleEdge + 2
	closeKey      = 'q'
)

type Page struct {
	Number int
	Status string
	Text   string
}

type Content struct {
	Title         string
	StartAtBottom bool
	Sections      []Section
	Status        string
	Previous      []Page
	PrintHeading  string
	Text          string
	RenderRows    func(columns int) []string
	CloseOn       func(key.Key) bool
	load          func() (Content, error)
}

func (self Content) PrintText() string {
	text := strings.Join(self.Rows(0), "\n")
	if self.PrintHeading == "" {
		return text
	}
	if text == "" {
		return self.PrintHeading
	}
	return self.PrintHeading + "\n\n" + text
}

func (self Content) Rows(columns int) []string {
	if self.RenderRows != nil {
		return self.RenderRows(columns)
	}
	rows := sectionRows(self.Sections, columns)
	if self.Text == "" {
		return rows
	}
	if len(rows) > 0 {
		rows = append(rows, "")
	}
	return append(rows, width.Wrap(self.Text, columns)...)
}

func (self Content) hasPreviousPages() bool {
	return len(self.Previous) > 0
}

type Dialog struct {
	refreshAt   time.Time
	loadFailure *Dialog
	content     Content
	page        int
	columns     int
	borderWidth int
	bodyHeight  int
	rows        []string
	height      int
	offset      int
	isPasting   bool
}

func New(content Content) *Dialog {
	return &Dialog{content: content, page: len(content.Previous)}
}

func (self *Dialog) IsPasting() bool {
	return self.isPasting
}

func (self *Dialog) Apply(keypress key.Key) bool {
	if self.isPasting || keypress.Code == key.PasteStart {
		self.isPasting = keypress.Code != key.PasteEnd
		return false
	}

	if self.content.CloseOn != nil && self.content.CloseOn(keypress) {
		return true
	}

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
	case key.Escape, key.Rune:
		return keypress.IsCancel() || isCloseKey(keypress)
	case key.Enter, key.Backspace, key.Delete, key.Left, key.Right, key.PasteStart, key.PasteEnd,
		key.Clipboard, key.FocusIn, key.FocusOut, key.Unknown:
		return false
	}
	self.clamp()
	return false
}

func isCloseKey(keypress key.Key) bool {
	return keypress.Code == key.Rune && keypress.Value == closeKey && keypress.Mod == 0
}

func (self *Dialog) Overlay(columns int, lines int) (string, int) {
	return self.frame(columns, lines, ansi.NextRow), lines / marginDivisor
}

func (self *Dialog) Frame(columns int, lines int) string {
	return ansi.Home + self.frame(columns, lines, "\r\n")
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
		return Content{Title: self.content.Title, Status: page.Status, Text: page.Text}
	}
	return self.content
}

func (self *Dialog) frameRows(content Content) []string {
	if self.borderWidth == 0 || self.columns < 2 {
		return self.rowsWithin(content, max(1, self.columns))
	}
	if self.content.hasPreviousPages() || strings.Count(content.Text, "\n") >= self.height {
		return self.rowsWithin(content, self.columns-1)
	}
	if content.RenderRows != nil && len(self.rows) > self.height {
		rows := self.rowsWithin(content, self.columns-1)
		if len(rows) > self.height && slices.Equal(rows[:self.height+1], self.rows[:self.height+1]) {
			return rows
		}
	}
	rows := self.rowsWithin(content, self.columns)
	if len(rows) <= self.height {
		return rows
	}
	return self.rowsWithin(content, self.columns-1)
}

func (self *Dialog) rowsWithin(content Content, columns int) []string {
	rows := content.Rows(columns)
	self.bodyHeight = len(rows)
	if !self.needsFooter(content.Status) {
		return rows
	}
	footer := width.Wrap(content.Status, columns)
	if self.borderWidth > 0 {
		return slices.Concat(rows, []string{""}, footer)
	}
	return slices.Concat(rows, footer)
}

func (self *Dialog) needsFooter(status string) bool {
	return status != "" && width.Of(status) > self.borderWidth-labelPadding-ruleEdge
}

func (self *Dialog) frame(columns int, lines int, nextRow string) string {
	if self.loadFailure != nil {
		return self.loadFailure.frame(columns, lines, nextRow)
	}
	left, top := columns/marginDivisor, lines/marginDivisor
	boxWidth, boxHeight := columns-2*left, lines-2*top
	isFramed := boxWidth > frameColumns && boxHeight > frameLines
	borderWidth := 0
	if isFramed {
		borderWidth = boxWidth - 2
		boxWidth -= frameColumns
		boxHeight -= frameLines
	}
	content := self.pageContent()
	shouldFollow := content.StartAtBottom && self.offset == self.lastOffset()
	if self.rows == nil || self.columns != boxWidth || self.height != boxHeight || self.borderWidth != borderWidth {
		self.height = max(1, boxHeight)
		self.columns = boxWidth
		self.borderWidth = borderWidth
		self.rows = nil
		self.rows = self.frameRows(content)
	} else if content.RenderRows != nil && content.load == nil {
		self.replaceRows(self.frameRows(content))
	}
	if shouldFollow {
		self.offset = self.lastOffset()
	}
	self.clamp()

	var frame strings.Builder
	if top > 0 {
		frame.WriteString(ansi.Down(top))
	}
	inset := ""
	if left > 0 {
		inset = ansi.Right(left)
	}
	var header, footer string
	if isFramed {
		status := content.Status
		if self.bodyHeight < len(self.rows) {
			status = ""
		}
		header, footer = borders(content.Title, status, borderWidth)
		frame.WriteString(inset)
		frame.WriteString(header)
		frame.WriteString(nextRow)
	}
	for i := range self.height {
		if i > 0 {
			frame.WriteString(nextRow)
		}
		row := self.offset + i
		if isFramed && self.bodyHeight < len(self.rows) && row >= self.bodyHeight {
			row -= max(0, self.height-len(self.rows))
			if row < self.bodyHeight {
				row = len(self.rows)
			}
		}
		if isFramed && row == self.bodyHeight && row < len(self.rows) {
			frame.WriteString(inset)
			bar := self.scrollbar(i)
			if bar == " " {
				bar = style.Border("─")
			}
			frame.WriteString(style.Border("├" + strings.Repeat("─", borderWidth-1)))
			frame.WriteString(bar)
			frame.WriteString(style.Border("┤"))
			continue
		}
		text := ""
		bar := self.scrollbar(i)
		if row < len(self.rows) {
			room := boxWidth
			if isFramed && bar != " " {
				room--
			}
			text = width.Elide(self.rows[row], room)
		}
		text += strings.Repeat(" ", max(0, boxWidth-width.Of(text)))
		frame.WriteString(inset)
		if isFramed {
			frame.WriteString(style.Border("│"))
			frame.WriteByte(' ')
			frame.WriteString(text)
			frame.WriteString(bar)
			frame.WriteString(style.Border("│"))
		} else {
			frame.WriteString(text)
		}
	}
	if isFramed {
		frame.WriteString(nextRow)
		frame.WriteString(inset)
		frame.WriteString(footer)
	}
	return frame.String()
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

func borders(title string, status string, columns int) (string, string) {
	room := columns - labelPadding - ruleEdge
	line := strings.Repeat("─", columns)
	bottom := style.Border("╰" + line + "╯")
	if room < 1 {
		return style.Border("╭" + line + "╮"), bottom
	}
	edge := strings.Repeat("─", ruleEdge)
	title = width.Elide(style.Accent(title), room)
	left := style.Border("╭"+edge) + " " + title + " "
	tail := columns - labelPadding - width.Of(title)
	if status != "" {
		lead := columns - labelPadding - width.Of(status)
		bottom = style.Border("╰"+strings.Repeat("─", lead)) + " " + status + " " + style.Border(edge+"╯")
	}
	return left + style.Border(strings.Repeat("─", tail)+"╮"), bottom
}
