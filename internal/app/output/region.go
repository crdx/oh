package output

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	clearBelow            = ansi.EraseBelow
	beginFrame            = ansi.BeginFrame
	endFrame              = ansi.EndFrame
	hideCursor            = ansi.HideCursor
	showCursor            = ansi.ShowCursor
	barCursor             = ansi.BarCursor
	defaultCursor         = ansi.DefaultCursor
	clearScreen           = ansi.EraseScreen
	clearScrollback       = ansi.EraseScrollback
	progressIndeterminate = "\x1b]9;4;3\x1b\\"
	progressClear         = "\x1b]9;4;0\x1b\\"
)

func (self *Screen) BeginEditing() func() {
	if !self.canRepaint {
		return func() {}
	}

	self.WriteEscape(barCursor)
	return func() { self.WriteEscape(defaultCursor) }
}

func (self *Screen) Sync(draw func()) {
	if !self.canRepaint {
		draw()
		return
	}

	self.openUpdate()
	defer self.closeUpdate()

	draw()
}

func (self *Screen) Hold() func() {
	if !self.canRepaint {
		return func() {}
	}

	self.openUpdate()

	var once sync.Once
	return func() { once.Do(self.closeUpdate) }
}

func (self *Screen) openUpdate() {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.nestedUpdates++
}

func (self *Screen) closeUpdate() {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if self.nestedUpdates == 1 && self.isFrameOwed {
		self.paint()
	}

	self.nestedUpdates--
	if self.nestedUpdates == 0 {
		text := self.synchronisedBytes.String()
		self.synchronisedBytes.Reset()

		if text != "" {
			self.writeRaw(ansi.Frame(hideCursor + text + self.formatCursorVisibility()))
		}
	}
}

func (self *Screen) openFrame() string {
	if self.nestedUpdates > 0 {
		return ""
	}

	return beginFrame + hideCursor
}

func (self *Screen) closeFrame() string {
	if self.nestedUpdates > 0 {
		return ""
	}

	return self.formatCursorVisibility() + endFrame
}

func (self *Screen) formatCursorVisibility() string {
	if self.input.isCursorHidden || self.overlay.Text != "" && !self.overlay.KeepsCursor {
		return ""
	}
	return showCursor
}

type footer struct {
	rows           []string
	cursorRow      int
	cursorColumn   int
	pinnedRows     int
	tailRows       int
	yieldingStart  int
	yieldingRows   int
	scroll         int
	isCursorHidden bool
}

type Pins struct {
	Head          int
	Tail          int
	YieldingStart int
	YieldingRows  int
}

func (self *Screen) DrawFooter(rows []string, cursorRow int, cursorColumn int) {
	self.showFooter(footer{rows: rows, cursorRow: cursorRow, cursorColumn: cursorColumn})
}

func (self *Screen) DrawInertFooter(rows []string, focusRow int, pins Pins, scroll int) int {
	return self.showFooter(footer{
		rows:           rows,
		cursorRow:      focusRow,
		pinnedRows:     pins.Head,
		tailRows:       pins.Tail,
		yieldingStart:  pins.YieldingStart,
		yieldingRows:   pins.YieldingRows,
		scroll:         scroll,
		isCursorHidden: true,
	})
}

func (self *Screen) showFooter(input footer) int {
	if !self.canRepaint {
		return 0
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()

	if self.lines > 0 {
		if window, isScrolled := self.scrollFooter(input, self.measureFooterRoom()); isScrolled {
			input.scroll = window.scroll
		} else {
			input.scroll = 0
		}
	}

	if slices.Equal(self.input.rows, input.rows) &&
		self.input.cursorRow == input.cursorRow &&
		self.input.cursorColumn == input.cursorColumn &&
		self.input.pinnedRows == input.pinnedRows &&
		self.input.tailRows == input.tailRows &&
		self.input.yieldingStart == input.yieldingStart &&
		self.input.yieldingRows == input.yieldingRows &&
		self.input.scroll == input.scroll &&
		self.input.isCursorHidden == input.isCursorHidden {
		return input.scroll
	}

	self.input = input
	self.requestPaint()

	return input.scroll
}

const (
	leastWindowedRows     = 1
	windowWithNoticesRows = 3
)

func (self *Screen) MeasureFooterRoom() (int, bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if self.lines <= 0 {
		return 0, false
	}

	return self.measureFooterRoom(), true
}

func (self *Screen) measureFooterRoom() int {
	return max(1, self.lines-1)
}

type scrolledFooter struct {
	rows      []string
	cursorRow int
	scroll    int
}

func (self *Screen) fitInertFooter(input footer, room int) ([]string, int) {
	if window, isScrolled := self.scrollFooter(input, room); isScrolled {
		return window.rows, window.cursorRow
	}

	input = input.yield(room)

	return self.fitFooter(input.rows, input.cursorRow, input.pinnedRows, room)
}

func (self footer) yield(room int) footer {
	start := self.yieldingStart
	end := start + self.yieldingRows
	if self.yieldingRows <= 0 || start < 0 || end > self.pinnedRows || end > self.cursorRow ||
		len(self.rows) <= room || self.canScroll(room) {
		return self
	}

	self.rows = slices.Concat(self.rows[:start], self.rows[end:])
	self.pinnedRows -= self.yieldingRows
	self.cursorRow -= self.yieldingRows
	self.yieldingRows = 0

	return self
}

func (self footer) canScroll(room int) bool {
	tailStart := len(self.rows) - self.tailRows
	detailRoom := room - self.pinnedRows - self.tailRows

	return len(self.rows) > room && self.tailRows > 0 && self.pinnedRows < tailStart &&
		self.cursorRow >= tailStart && detailRoom >= windowWithNoticesRows
}

func (self *Screen) scrollFooter(input footer, room int) (scrolledFooter, bool) {
	input = input.yield(room)
	if !input.canScroll(room) {
		return scrolledFooter{}, false
	}

	rows := input.rows
	tailStart := len(rows) - input.tailRows
	detailRoom := room - input.pinnedRows - input.tailRows

	detail := rows[input.pinnedRows:tailStart]
	bottomStart := len(detail) - detailRoom + 1
	scroll := min(max(input.scroll, 0), bottomStart-1)
	start := bottomStart - scroll
	if start == 1 {
		start = 0
	}

	window := make([]string, 0, detailRoom)
	if start > 0 {
		window = append(window, self.formatHiddenRowsNotice(start))
	}
	if visibleRows := detailRoom - len(window); len(detail)-start <= visibleRows {
		window = append(window, detail[start:]...)
	} else {
		end := start + visibleRows - 1
		window = append(window, detail[start:end]...)
		window = append(window, self.formatHiddenRowsNotice(len(detail)-end))
	}

	footerRows := slices.Concat(rows[:input.pinnedRows], window, rows[tailStart:])

	return scrolledFooter{
		rows:      footerRows,
		cursorRow: input.pinnedRows + len(window) + input.cursorRow - tailStart,
		scroll:    scroll,
	}, true
}

func (self *Screen) fitFooter(rows []string, cursorRow int, pinnedRows int, room int) ([]string, int) {
	room = max(1, room)
	if len(rows) <= room {
		return rows, cursorRow
	}

	if pinnedRows > 0 && pinnedRows <= len(rows) && rows[pinnedRows-1] == "" && room-pinnedRows < windowWithNoticesRows {
		pinnedRows--
	}

	if pinnedRows > 0 && pinnedRows <= cursorRow && room-pinnedRows >= leastWindowedRows {
		windowRows, windowCursorRow := self.windowFooter(rows[pinnedRows:], cursorRow-pinnedRows, room-pinnedRows)

		return slices.Concat(rows[:pinnedRows], windowRows), pinnedRows + windowCursorRow
	}

	return self.windowFooter(rows, cursorRow, room)
}

func (self *Screen) windowFooter(rows []string, cursorRow int, room int) ([]string, int) {
	visibleRows := width.WindowRows(rows, room, cursorRow)
	notices := countNotices(visibleRows)

	for notices > 0 && notices < room {
		shrunkRows := width.WindowRows(rows, room-notices, cursorRow)
		if cutEnds := countNotices(shrunkRows); cutEnds > notices {
			notices = cutEnds
			continue
		}

		return self.withHiddenRowNotices(shrunkRows)
	}

	if room > 1 && visibleRows.HiddenLinesAbove > 0 {
		windowRows := width.WindowRows(rows, room-1, cursorRow)
		return slices.Concat([]string{self.formatHiddenRowsNotice(windowRows.HiddenLinesAbove)}, windowRows.Rows), windowRows.Focus + 1
	}

	return visibleRows.Rows, visibleRows.Focus
}

func (self *Screen) withHiddenRowNotices(visibleRows width.Window) ([]string, int) {
	footerRows := make([]string, 0, len(visibleRows.Rows)+2)
	focus := visibleRows.Focus

	if visibleRows.HiddenLinesAbove > 0 {
		footerRows = append(footerRows, self.formatHiddenRowsNotice(visibleRows.HiddenLinesAbove))
		focus++
	}

	footerRows = append(footerRows, visibleRows.Rows...)

	if visibleRows.HiddenLinesBelow > 0 {
		footerRows = append(footerRows, self.formatHiddenRowsNotice(visibleRows.HiddenLinesBelow))
	}

	return footerRows, focus
}

func countNotices(visibleRows width.Window) int {
	notices := 0
	if visibleRows.HiddenLinesAbove > 0 {
		notices++
	}
	if visibleRows.HiddenLinesBelow > 0 {
		notices++
	}

	return notices
}

func (self *Screen) formatHiddenRowsNotice(hiddenLines int) string {
	notice := fmt.Sprintf("%s %d more %s", width.VerticalEllipsis, hiddenLines, chooseLineNoun(hiddenLines))
	if self.columns > 0 {
		notice = width.Elide(notice, self.columns)
	}

	return style.Rule(notice)
}

func (self *Screen) formatHiddenBlocksNotice(blocks int, lines int) string {
	if blocks == lines {
		return self.formatHiddenRowsNotice(lines)
	}

	noun := "blocks"
	if blocks == 1 {
		noun = "block"
	}
	notice := fmt.Sprintf("%s %d more %s · %d %s", width.VerticalEllipsis, blocks, noun, lines, chooseLineNoun(lines))
	if self.columns > 0 {
		notice = width.Elide(notice, self.columns)
	}

	return style.Rule(notice)
}

func chooseLineNoun(count int) string {
	if count == 1 {
		return "line"
	}

	return "lines"
}

func (self *Screen) WriteEscape(escape string) bool {
	if !self.canRepaint {
		return false
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.emitRaw(escape)

	return true
}

func (self *Screen) ReportProgress(isRunning bool) {
	if !self.canRepaint {
		return
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.setProgress(isRunning)
}

func (self *Screen) RefreshProgress() {
	if !self.canRepaint {
		return
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()

	if self.isProgressReported {
		self.emitRaw(progressIndeterminate)
	}
}

func (self *Screen) setProgress(isRunning bool) {
	if self.isProgressReported == isRunning {
		return
	}

	sequence := progressClear
	if isRunning {
		sequence = progressIndeterminate
	}

	self.emitRaw(sequence)
	self.isProgressReported = isRunning
}

func (self *Screen) Release(shouldKeep bool) {
	if !self.canRepaint {
		return
	}

	self.CloseOverlay()
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.setProgress(false)

	if shouldKeep {
		self.seal()
	} else {
		self.blocks = nil
		self.live = liveRegion{}
	}

	self.input = footer{}
	self.paint()

	var out strings.Builder

	switch {
	case self.canvas.isMidRow:
		out.WriteString("\r\n")
	default:
		out.WriteString("\r")
	}

	if !shouldKeep && self.hasPrinted {
		rows := self.openedRows
		if self.isMidLine {
			rows++
		}
		if self.lines > 0 {
			rows = min(rows, self.lines-1)
		}
		out.WriteString(eraseRowsAbove(rows))
	}

	out.WriteString(autoWrap + showCursor)
	self.emitRaw(out.String())

	self.canvas = canvas{}
	self.surface = surface{}
	self.openedRows = 0
	self.isWrapping = false
	self.isMidLine = false
}

func (self *Screen) Reset() {
	if !self.canRepaint {
		return
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.input = footer{}
	self.blocks = nil
	self.live = liveRegion{}
	self.owedText.Reset()
	self.owedNewlines = 0
	self.owedSoftBreaks = nil
	self.canvas = canvas{}
	self.surface = surface{}
	self.isFrameOwed = false
	self.column = 0
	self.openedRows = 0
	self.isMidLine = false
	self.isBlankOwed = false
	self.trailingNewlines = 0
	self.lastGroup = NoticeGroup
	restoration := ""
	if self.isWrapping {
		restoration = autoWrap
	}
	self.isWrapping = false
	self.hasPrinted = false

	self.measureTerminal()

	self.emitRaw(clearScreen + clearScrollback + restoration)
}

func eraseRowsAbove(rows int) string {
	var out strings.Builder

	out.WriteString(moveUp(rows))
	for row := range rows + 1 {
		if row > 0 {
			out.WriteString("\r\n")
		}
		out.WriteString(eraseRow)
	}
	out.WriteString(moveUp(rows))

	return out.String()
}

func moveUp(rows int) string {
	if rows <= 0 {
		return ""
	}

	return ansi.MoveUp(rows)
}

func moveRight(columns int) string {
	if columns <= 0 {
		return ""
	}

	return ansi.MoveRight(columns)
}

func (self *Screen) GetSize() (int, int) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.measureTerminal()

	return self.columns, self.lines
}

func (self *Screen) GetColumns() int {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.measureTerminal()

	return self.columns
}
