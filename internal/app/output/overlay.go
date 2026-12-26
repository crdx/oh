package output

import (
	"slices"
	"strings"

	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/width"
)

type surface struct {
	history    []width.ScreenRow
	overlay    overlay.Frame
	prefixRows int
}

func isSameShape(frame overlay.Frame, previous overlay.Frame) bool {
	return frame.Text != "" && frame.Lines == previous.Lines && frame.Margin == previous.Margin &&
		frame.KeepsCursor == previous.KeepsCursor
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

func (self *Screen) GetOverlaySize() (int, int) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	return self.columns, self.lines - self.surface.prefixRows
}

func (self *Screen) ShowOverlay(frame overlay.Frame) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if !self.canRepaint || self.overlay == frame {
		return
	}
	self.overlay = frame
	self.requestPaint()
}

func (self *Screen) CloseOverlay() {
	self.ShowOverlay(overlay.Frame{})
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
	self.surface.overlay = self.overlay
	if self.overlay.Text == "" {
		return
	}
	self.beginOverlay(out)
	out.WriteString(self.overlay.Text)
	out.WriteString(ansi.RestoreCursor)
}

func (self *Screen) beginOverlay(out *strings.Builder) {
	out.WriteString(ansi.SaveCursor + "\r")
	out.WriteString(moveUp(len(self.surface.history) + self.canvas.cursorRow))
}

func (self *Screen) prepareOverlay(out *strings.Builder, first int, rowCount int) bool {
	previous := self.surface.overlay
	if previous.Text == "" {
		return self.overlay.Text != ""
	}
	if isSameShape(self.overlay, previous) &&
		self.surface.prefixRows+len(self.surface.history)+rowCount <= self.lines {
		return self.overlay != previous || len(self.surface.history)+first < previous.Lines-previous.Margin
	}
	rows := slices.Concat(self.surface.history, self.canvas.rows)
	start := previous.Margin
	end := previous.Lines - start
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
