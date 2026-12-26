package document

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

func BuildText(text string) Body {
	return func(columns int) []string {
		if text == "" {
			return nil
		}
		return width.Wrap(text, columns)
	}
}

func (self Content) RenderRows(columns int) []string {
	return self.renderRows(columns, false)
}

func (self Content) renderRows(columns int, isHeadPinned bool) []string {
	var rows []string
	if self.Head != nil && !isHeadPinned {
		rows = self.Head(columns)
	}
	if self.Body == nil {
		return rows
	}
	body := self.Body(columns)
	if len(rows) > 0 && len(body) > 0 {
		rows = append(rows, style.Border(strings.Repeat(pinnedRule, countRuleColumns(columns, rows, body))))
	}
	return append(rows, body...)
}

func countRuleColumns(columns int, head []string, body []string) int {
	if columns > 0 {
		return columns
	}
	widest := 1
	for _, row := range slices.Concat(head, body) {
		widest = max(widest, width.Of(row))
	}
	return widest
}

func (self Content) renderPinnedHead(columns int, lines int) []string {
	if self.Head == nil {
		return nil
	}
	rows := self.Head(columns)
	if len(rows) == 0 || (len(rows)+1)*maximumPinnedShare > lines {
		return nil
	}
	return rows
}

type View struct {
	loadFailure  *View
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

func New(content Content) *View {
	return &View{content: content}
}

func (self *View) GetContent() Content {
	return self.content
}

func (self *View) GetTitle() string {
	return self.chooseActiveView().content.Title
}

func (self *View) GetStatus() string {
	return self.chooseActiveView().content.Status
}

func (self *View) GetJoints() overlay.Joints {
	active := self.chooseActiveView()
	if len(active.pinnedRows) == 0 {
		return overlay.Joints{}
	}
	return overlay.Joints{Rules: []overlay.Rule{{Row: len(active.pinnedRows), Start: 0, End: self.drawnColumns}}}
}

func (self *View) Draw(columns int, lines int) []string {
	self.drawnColumns = columns
	active := self.chooseActiveView()
	hasBar := columns > 1
	if hasBar {
		columns--
	}
	active.arrange(max(1, columns), max(1, lines))
	rows := make([]string, 0, active.lines)
	rows = append(rows, active.drawPins(hasBar)...)
	for index := range active.height {
		rows = append(rows, active.renderBodyRow(index, hasBar))
	}
	return rows
}

func (self *View) Apply(keypress key.Key) bool {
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
		self.offset = self.getLastOffset()
	case key.Rune, key.Escape, key.Enter, key.Backspace, key.Delete, key.Left, key.Right, key.PasteStart, key.PasteEnd,
		key.Clipboard, key.FocusIn, key.FocusOut, key.Unknown:
		return false
	}
	self.clamp()
	return true
}

func (self *View) drawPins(hasBar bool) []string {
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

func (self *View) pin(content Content) {
	self.pinnedRows = content.renderPinnedHead(self.columns, self.lines)
	self.height = self.lines
	if len(self.pinnedRows) > 0 {
		self.height -= len(self.pinnedRows) + 1
	}
}

func (self *View) chooseActiveView() *View {
	if self.loadFailure != nil {
		return self.loadFailure
	}
	return self
}

func (self *View) frameRows(content Content) []string {
	isHeadPinned := len(self.pinnedRows) > 0
	if self.columns < 2 {
		return content.renderRows(max(1, self.columns), isHeadPinned)
	}
	if len(self.rows) > self.height {
		rows := content.renderRows(self.columns-1, isHeadPinned)
		if len(rows) > self.height && slices.Equal(rows[:self.height+1], self.rows[:self.height+1]) {
			return rows
		}
	}
	rows := content.renderRows(self.columns, isHeadPinned)
	if len(rows) <= self.height {
		return rows
	}
	return content.renderRows(self.columns-1, isHeadPinned)
}

func (self *View) arrange(columns int, lines int) {
	content := self.content
	shouldFollow := content.StartAtBottom && self.offset == self.getLastOffset()
	if self.rows == nil || self.columns != columns || self.lines != lines {
		self.lines = lines
		self.columns = columns
		self.pin(content)
		self.rows = nil
		self.rows = self.frameRows(content)
	}
	if shouldFollow {
		self.offset = self.getLastOffset()
	}
	self.clamp()
}

func (self *View) renderBodyRow(index int, hasBar bool) string {
	bar := ""
	if hasBar {
		bar = self.renderScrollbar(index)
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

func (self *View) getLastOffset() int {
	return max(0, len(self.rows)-self.height)
}

func (self *View) clamp() {
	self.offset = min(max(self.offset, 0), self.getLastOffset())
}

func (self *View) renderScrollbar(row int) string {
	last := self.getLastOffset()
	if self.columns < 2 || last == 0 {
		return " "
	}
	start, size := scrollbar.MeasureThumb(self.height, self.height, self.offset, last)
	return scrollbar.RenderCell(row >= start && row < start+size)
}
