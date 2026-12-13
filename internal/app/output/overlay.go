package output

import (
	"slices"
	"strings"

	"crdx.org/oh/internal/app/ansi"
	"crdx.org/oh/internal/app/width"
)

type overlay struct {
	frame  string
	margin int
	lines  int
}

type surface struct {
	history    []width.ScreenRow
	modal      overlay
	prefixRows int
}

func (self *Screen) ObserveCursorRow(row int) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	available := max(0, self.lines-len(self.surface.history)-len(self.canvas.rows))
	if row <= 0 {
		self.surface.prefixRows = available
		return
	}
	self.surface.prefixRows = min(available, max(0, row-1-len(self.surface.history)-self.canvas.cursorRow))
}

func (self *Screen) ModalSize() (int, int) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	return self.columns, self.lines - self.surface.prefixRows
}

func (self *Screen) ShowModal(frame string, margin int) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	var next overlay
	if frame != "" {
		next = overlay{frame: frame, margin: margin, lines: self.lines - self.surface.prefixRows}
	}
	if !self.canRepaint || self.modal == next {
		return
	}
	self.modal = next
	self.changed()
}

func (self *Screen) CloseModal() {
	self.ShowModal("", 0)
}

func (self *Screen) rememberAppend(rows []width.ScreenRow, hasTrailingNewline bool) {
	if self.canvas.isMidRow && len(rows) > 0 && len(self.surface.history) > 0 {
		last := &self.surface.history[len(self.surface.history)-1]
		last.Text += rows[0].Text
		last.HasSoftBreak = rows[0].HasSoftBreak
		rows = rows[1:]
	}
	liveRows := 0
	if hasTrailingNewline {
		liveRows = 1
	}
	self.rememberRows(rows, liveRows)
}

func (self *Screen) rememberRows(rows []width.ScreenRow, liveRows int) {
	if self.lines <= 0 {
		return
	}
	room := max(self.lines-liveRows, 0)
	rows = rows[max(0, len(rows)-room):]
	history := self.surface.history
	if drop := len(history) + len(rows) - room; drop > 0 {
		history = slices.Delete(history, 0, drop)
	}
	for _, row := range rows {
		row.Text = strings.Clone(row.Text)
		history = append(history, row)
	}
	self.surface.history = history
	self.surface.prefixRows = min(self.surface.prefixRows, room-len(history))
}

func (self *Screen) drawOverlay(out *strings.Builder) {
	self.surface.modal = self.modal
	if self.modal.frame == "" {
		return
	}
	self.beginOverlay(out)
	out.WriteString(self.modal.frame)
	out.WriteString(ansi.RestoreCursor)
}

func (self *Screen) beginOverlay(out *strings.Builder) {
	out.WriteString(ansi.SaveCursor + "\r")
	out.WriteString(moveUp(len(self.surface.history) + self.canvas.cursorRow))
}

func (self *Screen) prepareOverlay(out *strings.Builder, first int, rowCount int) bool {
	previous := self.surface.modal
	if previous.frame == "" {
		return self.modal.frame != ""
	}
	if self.modal.frame != "" && self.modal.lines == previous.lines &&
		self.surface.prefixRows+len(self.surface.history)+rowCount <= self.lines {
		return self.modal != previous || len(self.surface.history)+first < previous.lines-previous.margin
	}
	rows := slices.Concat(self.surface.history, self.canvas.rows)
	start := previous.margin
	end := previous.lines - start
	for start > 0 && start <= len(rows) && rows[start-1].HasSoftBreak {
		start--
	}
	for end > 0 && end < len(rows) && rows[end-1].HasSoftBreak {
		end++
	}
	self.beginOverlay(out)
	out.WriteString(moveBetween(0, start))
	for at := start; at < end; at++ {
		if at > start && (at > len(rows) || !rows[at-1].HasSoftBreak) {
			out.WriteString(ansi.NextRow)
		}
		if at >= len(rows) {
			out.WriteString(eraseRow)
			continue
		}
		row := rows[at]
		if row.HasSoftBreak {
			out.WriteString(autoWrap)
		}
		text := self.pictures.ForRedraw(row.Text)
		out.WriteString(text)
		if width.Of(text) < self.columns {
			out.WriteString(eraseRow)
		}
		if !row.HasSoftBreak && at > start && rows[at-1].HasSoftBreak {
			out.WriteString(noAutoWrap)
		}
	}
	out.WriteString(ansi.RestoreCursor)
	return true
}
