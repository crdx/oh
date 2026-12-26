package document

import (
	"slices"
	"strings"

	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/table"
	"crdx.org/oh/pkg/ui/width"
)

const (
	indentCells       = 2
	minimumValueCells = 20
)

type Section struct {
	Heading     string
	Document    string
	Rows        [][]string
	FirstColumn table.Alignment
}

func (self *Section) Add(cells ...string) {
	self.Rows = append(self.Rows, cells)
}

func (self *Section) AddLabelledRow(label string, detail string) {
	self.Add(style.Normal(label), style.Subtle.Join(detail))
}

func BuildSections(sections ...Section) Body {
	return func(columns int) []string {
		return renderSectionRows(sections, columns)
	}
}

func BuildEmpty(title string, message string) Content {
	return Content{Title: title, Body: BuildText(style.Subtle(message))}
}

func BuildListing(title string, empty string, sections ...Section) Content {
	if !slices.ContainsFunc(sections, hasRows) {
		return BuildEmpty(title, empty)
	}
	return Content{Title: title, Body: BuildSections(sections...)}
}

func hasRows(section Section) bool {
	return section.Document != "" || len(section.Rows) > 0
}

func (self *Section) measureIndent() int {
	if self.Heading != "" {
		return indentCells
	}
	return 0
}

func findValueColumn(sections []Section) int {
	start := 0
	for _, section := range sections {
		for _, cells := range section.Rows {
			if len(cells) != 2 {
				return 0
			}
			start = max(start, section.measureIndent()+width.Of(cells[0])+table.Gap)
		}
	}
	return start
}

func renderSectionRows(sections []Section, columns int) []string {
	start := findValueColumn(sections)
	var rows []string
	for _, section := range sections {
		if !hasRows(section) {
			continue
		}
		if len(rows) != 0 {
			rows = append(rows, "")
		}
		if section.Heading != "" {
			rows = append(rows, width.Wrap(style.Info(section.Heading), columns)...)
			if section.Document != "" {
				rows = append(rows, "")
			}
		}
		rows = append(rows, section.render(columns, start)...)
	}
	return rows
}

func (self *Section) render(columns int, start int) []string {
	if self.Document != "" {
		return width.Wrap(self.Document, columns)
	}
	indent := self.measureIndent()
	if columns > 0 {
		indent = min(indent, max(0, columns-2))
	}
	var rows []string
	labels, labelWidth := self.buildLabels(max(0, start-indent-table.Gap))
	start = max(start, indent+labelWidth+table.Gap)
	for index, cells := range self.Rows {
		if len(cells) == 0 {
			continue
		}
		value := cells[len(cells)-1]
		if len(cells) == 1 {
			rows = append(rows, indentRows(value, columns, indent)...)
			continue
		}
		label := labels[index]
		if value == "" || columns > 0 && columns-start < minimumValueCells {
			if label != "" {
				rows = append(rows, indentRows(label, columns, indent)...)
			}
			if value != "" {
				rows = append(rows, indentRows(value, columns, indent+indentCells)...)
			}
			continue
		}
		prefix := strings.Repeat(" ", indent) + label
		prefix += strings.Repeat(" ", start-width.Of(prefix))
		rows = append(rows, width.WrapIndented(prefix+value, columns, start)...)
	}
	return rows
}

func (self *Section) buildLabels(firstWidth int) ([]string, int) {
	count := 0
	for _, cells := range self.Rows {
		count = max(count, len(cells)-1)
	}
	if count == 0 {
		return nil, 0
	}
	columns := make([]table.Column, count)
	columns[0] = table.Column{Align: self.FirstColumn, Width: firstWidth}
	layout := table.New(columns...).Fit(self.Rows)
	labels := make([]string, len(self.Rows))
	widest := 0
	for index, cells := range self.Rows {
		if len(cells) > 1 {
			labels[index] = strings.TrimRight(layout.RenderRow(cells[:len(cells)-1], 0), " ")
			widest = max(widest, width.Of(labels[index]))
		}
	}
	return labels, widest
}

func indentRows(text string, columns int, indent int) []string {
	if columns > 0 {
		indent = min(indent, max(0, columns-2))
	}
	prefix := strings.Repeat(" ", indent)
	rows := width.Wrap(text, columns-indent)
	for index, row := range rows {
		if row != "" {
			rows[index] = prefix + row
		}
	}
	return rows
}
