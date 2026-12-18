package explorer

import (
	"strings"
	"time"

	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/scrollbar"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	listColumns        = 30
	minimumPaneColumns = 40
	dividerColumns     = 3
	statusGap          = 2
	scrollbarColumns   = 2
)

type Item struct {
	Key     string
	Heading string
	Label   string
	Mark    string
	Status  string
}

type Action struct {
	Letter rune
	Run    func(key string)
}

type Options struct {
	Title       string
	Empty       string
	InitialItem string
	Items       func() []Item
	Open        func(key string) overlay.Content
	Actions     []Action
}

type View struct {
	options    Options
	items      []Item
	chosenKey  string
	lastIndex  int
	isReading  bool
	pane       overlay.Content
	listOffset int
}

func New(options Options) *View {
	view := &View{options: options, items: options.Items(), chosenKey: options.InitialItem}
	view.settleItem()
	return view
}

func (self *View) Title() string {
	index := self.chosenIndex()
	if index < 0 {
		return self.options.Title
	}
	return self.options.Title + titleSeparator + self.items[index].Label
}

func (self *View) Status() string {
	if self.pane == nil {
		return ""
	}
	return self.pane.Status()
}

func (self *View) Refresh(now time.Time) {
	self.items = self.options.Items()
	if self.settleItem() {
		self.pane.Refresh(now)
	}
}

func (self *View) IsLive() bool {
	return true
}

func (self *View) Apply(keypress key.Key) bool {
	isTab := keypress.Code == key.Rune && keypress.Value == '\t' && keypress.Mod == 0
	if self.isReading {
		if keypress.Code == key.Left || keypress.Code == key.Escape || isTab {
			self.isReading = false
			return true
		}
		return self.pane.Apply(keypress)
	}
	if self.applyAction(keypress) {
		return self.pane != nil
	}
	if self.pane == nil {
		return false
	}
	switch {
	case keypress.Code == key.Up:
		self.choose(self.chosenIndex() - 1)
	case keypress.Code == key.Down:
		self.choose(self.chosenIndex() + 1)
	case keypress.Code == key.Home:
		self.choose(0)
	case keypress.Code == key.End:
		self.choose(len(self.items) - 1)
	case keypress.Code == key.PageUp || keypress.Code == key.PageDown:
		return self.pane.Apply(keypress)
	case keypress.Code == key.Right || keypress.Code == key.Enter || isTab:
		self.isReading = true
	default:
		return false
	}
	return true
}

func (self *View) Draw(columns int, lines int) []string {
	if self.pane == nil {
		return []string{width.Elide(style.Subtle(self.options.Empty), columns)}
	}
	paneColumns := columns - listColumns - dividerColumns
	if paneColumns <= minimumPaneColumns {
		if self.isReading {
			return self.pane.Draw(columns, lines)
		}
		return self.visibleList(max(1, columns-1), lines)
	}
	list := self.visibleList(listColumns, lines)
	pane := self.pane.Draw(paneColumns, lines)
	divider := " " + style.Border("│") + " "
	rows := make([]string, lines)
	for index := range rows {
		row := ""
		if index < len(list) {
			row = list[index]
		}
		rows[index] = row + strings.Repeat(" ", max(0, listColumns-width.Of(row))) + divider + pane[index]
	}
	return rows
}

func (self *View) applyAction(keypress key.Key) bool {
	if keypress.Code != key.Rune || keypress.Mod != 0 {
		return false
	}
	for _, action := range self.options.Actions {
		if action.Letter == keypress.Value {
			action.Run(self.chosenKey)
			self.items = self.options.Items()
			self.settleItem()
			return true
		}
	}
	return false
}

func (self *View) settleItem() bool {
	if len(self.items) == 0 {
		self.chosenKey = ""
		self.isReading = false
		self.pane = nil
		return false
	}
	if index := self.chosenIndex(); index >= 0 {
		self.lastIndex = index
		if self.pane != nil {
			return true
		}
	} else {
		self.lastIndex = min(self.lastIndex, len(self.items)-1)
		self.chosenKey = self.items[self.lastIndex].Key
		self.isReading = false
	}
	self.openPane()
	return false
}

func (self *View) chosenIndex() int {
	for index, item := range self.items {
		if item.Key == self.chosenKey {
			return index
		}
	}
	return -1
}

func (self *View) openPane() {
	self.pane = self.options.Open(self.chosenKey)
}

func (self *View) choose(index int) {
	index = min(max(index, 0), len(self.items)-1)
	if self.items[index].Key == self.chosenKey {
		return
	}
	self.chosenKey = self.items[index].Key
	self.lastIndex = index
	self.openPane()
}

func (self *View) visibleList(columns int, lines int) []string {
	rows, first, end := self.listRows(columns, self.chosenKey)
	hasBar := len(rows) > lines && columns > scrollbarColumns
	if hasBar {
		rows, first, end = self.listRows(columns-scrollbarColumns, self.chosenKey)
	}
	if first < self.listOffset {
		self.listOffset = first
	}
	if end > self.listOffset+lines {
		self.listOffset = end - lines
	}
	self.listOffset = min(max(0, self.listOffset), max(0, len(rows)-lines))
	visible := rows[self.listOffset:min(len(rows), self.listOffset+lines)]
	if !hasBar {
		return visible
	}
	start, size := scrollbar.Thumb(lines, lines, self.listOffset, len(rows)-lines)
	for index, row := range visible {
		padding := strings.Repeat(" ", max(0, columns-1-width.Of(row)))
		visible[index] = row + padding + scrollbar.Cell(index >= start && index < start+size)
	}
	return visible
}

func (self *View) listRows(columns int, chosenKey string) ([]string, int, int) {
	var rows []string
	first, end := 0, 0
	markColumns := 0
	for _, item := range self.items {
		markColumns = max(markColumns, width.Of(item.Mark))
	}
	groupStart := 0
	for index, item := range self.items {
		isFirstOfGroup := index == 0 || item.Heading != self.items[index-1].Heading
		if isFirstOfGroup {
			if index > 0 {
				rows = append(rows, "")
			}
			groupStart = len(rows)
			if item.Heading != "" {
				rows = append(rows, elide(style.Info(item.Heading), columns))
			}
		}
		start := len(rows)
		if isFirstOfGroup {
			start = groupStart
		}
		rows = append(rows, self.itemRow(item, item.Key == chosenKey, columns, markColumns))
		if item.Key == chosenKey {
			first, end = start, len(rows)
		}
	}
	return rows, first, end
}

func (self *View) itemRow(item Item, isChosen bool, columns int, markColumns int) string {
	marker := unchosenMarker
	if isChosen {
		marker = chosenMarker
	}
	mark := ""
	if markColumns > 0 {
		mark = item.Mark + strings.Repeat(" ", markColumns-width.Of(item.Mark)+1)
	}
	label := item.Label
	if columns > 0 && item.Status != "" {
		room := columns - width.Of(item.Status) - statusGap - width.Of(marker) - width.Of(mark)
		label = width.Elide(label, max(1, room))
	}
	rowStyle := style.Normal
	if isChosen && !self.isReading {
		rowStyle = style.ChosenRow
	}
	label = rowStyle.ForceOver(marker) + mark + rowStyle.ForceOver(label)
	if item.Status == "" {
		return elide(label, columns)
	}
	gap := strings.Repeat(" ", statusGap)
	if columns > 0 {
		gap = strings.Repeat(" ", max(statusGap, columns-width.Of(label)-width.Of(item.Status)))
	}
	return elide(label+gap+item.Status, columns)
}

func elide(text string, columns int) string {
	if columns <= 0 {
		return text
	}
	return width.Elide(text, columns)
}
