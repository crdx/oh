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
	Title   string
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
	options      Options
	items        []Item
	chosenKey    string
	lastIndex    int
	isReading    bool
	pane         overlay.Content
	listOffset   int
	joints       overlay.Joints
	drawnColumns int
}

func New(options Options) *View {
	view := &View{options: options, items: options.Items(), chosenKey: options.InitialItem}
	view.settleItem()
	return view
}

func (self *View) GetTitle() string {
	index := self.findChosenIndex()
	if index < 0 || self.isListInView() {
		return self.options.Title
	}
	item := self.items[index]
	if item.Title != "" {
		return self.options.Title + titleSeparator + item.Title
	}
	return self.options.Title + titleSeparator + item.Label
}

func (self *View) GetChosenKey() string {
	return self.chosenKey
}

func (self *View) GetStatus() string {
	if self.pane == nil {
		return ""
	}
	return self.pane.GetStatus()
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
		self.choose(self.findChosenIndex() - 1)
	case keypress.Code == key.Down:
		self.choose(self.findChosenIndex() + 1)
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

func countPaneColumns(columns int) int {
	return columns - listColumns - dividerColumns
}

func isSideBySide(columns int) bool {
	return countPaneColumns(columns) > minimumPaneColumns
}

func (self *View) GetJoints() overlay.Joints {
	return self.joints
}

func (self *View) Draw(columns int, lines int) []string {
	self.joints = overlay.Joints{}
	self.drawnColumns = columns
	if self.pane == nil {
		return []string{width.Elide(style.Subtle(self.options.Empty), columns)}
	}
	if !isSideBySide(columns) {
		if self.isReading {
			rows := self.pane.Draw(columns, lines)
			self.joints = overlay.JointsOf(self.pane)
			return rows
		}
		return self.renderVisibleList(max(1, columns-1), lines)
	}
	list := self.renderVisibleList(listColumns, lines)
	pane := self.pane.Draw(countPaneColumns(columns), lines)
	paneJoints := overlay.JointsOf(self.pane)
	const paneStart = listColumns + dividerColumns
	const dividerColumn = listColumns + 1
	self.joints.Columns = []int{dividerColumn}
	joinedRows := map[int]bool{}
	for _, rule := range paneJoints.Rules {
		start := paneStart + rule.Start
		if rule.Start == 0 {
			start = dividerColumn
			joinedRows[rule.Row] = true
		}
		self.joints.Rules = append(self.joints.Rules, overlay.Rule{Row: rule.Row, Start: start, End: paneStart + rule.End})
	}
	divider := " " + style.Border("│") + " "
	joinedDivider := " " + style.Border("├─")
	rows := make([]string, lines)
	for index := range rows {
		row := ""
		if index < len(list) {
			row = list[index]
		}
		separator := divider
		if joinedRows[index] {
			separator = joinedDivider
		}
		rows[index] = row + strings.Repeat(" ", max(0, listColumns-width.Of(row))) + separator + pane[index]
	}
	return rows
}

func (self *View) isListInView() bool {
	return self.drawnColumns > 0 && (!self.isReading || isSideBySide(self.drawnColumns))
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
	if index := self.findChosenIndex(); index >= 0 {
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

func (self *View) findChosenIndex() int {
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

func (self *View) renderVisibleList(columns int, lines int) []string {
	rows, first, end := self.renderListRows(columns, self.chosenKey)
	hasBar := len(rows) > lines && columns > scrollbarColumns
	if hasBar {
		rows, first, end = self.renderListRows(columns-scrollbarColumns, self.chosenKey)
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
	start, size := scrollbar.MeasureThumb(lines, lines, self.listOffset, len(rows)-lines)
	for index, row := range visible {
		padding := strings.Repeat(" ", max(0, columns-1-width.Of(row)))
		visible[index] = row + padding + scrollbar.RenderCell(index >= start && index < start+size)
	}
	return visible
}

func (self *View) renderListRows(columns int, chosenKey string) ([]string, int, int) {
	var rows []string
	first, end := 0, 0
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
		rows = append(rows, self.renderItemRow(item, item.Key == chosenKey, columns))
		if item.Key == chosenKey {
			first, end = start, len(rows)
		}
	}
	return rows, first, end
}

func (self *View) renderItemRow(item Item, isChosen bool, columns int) string {
	marker := unchosenMarker
	if isChosen {
		marker = chosenMarker
	}
	label := marker + item.Label
	mark := ""
	if item.Mark != "" {
		mark = " " + item.Mark
	}
	if columns > 0 && item.Status != "" {
		room := columns - width.Of(item.Status) - statusGap - width.Of(mark)
		label = width.Elide(label, max(width.Of(marker)+1, room))
	}
	if isChosen && !self.isReading {
		label = style.ChosenRow.ForceOver(label) + mark
	} else {
		label = style.Normal.ForceOver(label) + mark
	}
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
