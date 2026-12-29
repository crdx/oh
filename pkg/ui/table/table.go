package table

import (
	"strings"

	"crdx.org/oh/pkg/ui/fit"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const Gap = 2

type Alignment int

const (
	Left Alignment = iota
	Right
)

type Column struct {
	Title  string
	Width  int
	Align  Alignment
	Style  style.Style
	Rank   int
	IsFlex bool
}

type Table struct {
	columns []Column
}

func New(columns ...Column) *Table {
	return &Table{columns: columns}
}

func (self *Table) Fit(rows [][]string) *Table {
	for index := range self.columns {
		if self.columns[index].Width > 0 || self.columns[index].IsFlex {
			continue
		}

		widest := width.Of(self.columns[index].Title)
		for _, cells := range rows {
			if index < len(cells) {
				widest = max(widest, width.Of(cells[index]))
			}
		}
		self.columns[index].Width = widest
	}

	return self
}

func (self *Table) RenderHeader(room int) string {
	titles := make([]string, len(self.columns))
	for index, column := range self.columns {
		titles[index] = column.Title
	}

	return self.renderLine(titles, room, false)
}

func (self *Table) RenderRow(cells []string, room int) string {
	return self.renderLine(cells, room, true)
}

func (self *Table) renderLine(cells []string, room int, isPainted bool) string {
	lastRank := self.chooseLastRank(room)
	parts := make([]fit.Part, 0, len(self.columns))
	for index, column := range self.columns {
		if column.Rank <= lastRank {
			parts = append(parts, column.buildPart(getCell(cells, index), isPainted))
		}
	}

	return fit.Line(room, strings.Repeat(" ", Gap), parts...)
}

func (self *Table) chooseLastRank(room int) int {
	lastRank := 0
	for _, column := range self.columns {
		lastRank = max(lastRank, column.Rank)
	}
	for lastRank > 0 && room > 0 && self.measureThroughRank(lastRank) > room {
		lastRank--
	}

	return lastRank
}

func (self *Table) measureThroughRank(lastRank int) int {
	room := -Gap
	for _, column := range self.columns {
		if column.Rank <= lastRank {
			room += column.Width + Gap
		}
	}

	return room
}

func (self Column) buildPart(text string, isPainted bool) fit.Part {
	if !self.IsFlex {
		text = fit.Cut(self.Width, text)
	}
	padding := strings.Repeat(" ", max(self.Width-width.Of(text), 0))
	if isPainted && self.Style != nil {
		text = self.Style.Over(text)
	}

	if self.IsFlex {
		return fit.Part{Text: text, Least: self.Width, Yields: 1, IsEssential: true, Fills: true}
	}
	if self.Align == Right {
		text = padding + text
	} else {
		text += padding
	}
	return fit.Part{Text: text, IsEssential: true}
}

func getCell(cells []string, index int) string {
	if index < len(cells) {
		return cells[index]
	}

	return ""
}
