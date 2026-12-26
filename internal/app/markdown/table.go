package markdown

import (
	"slices"
	"strings"

	"crdx.org/col"

	"github.com/yuin/goldmark/extension/ast"

	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const widest = 30

func (self *renderer) renderTable(node *ast.Table) []string {
	var head []string
	var body [][]string

	for row := node.FirstChild(); row != nil; row = row.NextSibling() {
		cells := self.cellsOf(row)

		if _, is := row.(*ast.TableHeader); is {
			head = cells
			continue
		}

		body = append(body, cells)
	}

	if len(head) == 0 {
		return nil
	}

	columns := len(head)

	availableColumns := self.columns - (3*columns + 1)
	if availableColumns < columns {
		return self.renderPlainTableRows(head, body)
	}

	widths := layOutColumns(head, body, availableColumns)

	rows := []string{renderBorder(widths, "┌", "┬", "┐")}
	rows = append(rows, renderTableRows(head, node.Alignments, widths, true)...)
	rows = append(rows, renderBorder(widths, "├", "┼", "┤"))

	for i, one := range body {
		if i > 0 {
			rows = append(rows, renderBorder(widths, "├", "┼", "┤"))
		}

		rows = append(rows, renderTableRows(one, node.Alignments, widths, false)...)
	}

	return append(rows, renderBorder(widths, "└", "┴", "┘"))
}

func (self *renderer) renderPlainTableRows(head []string, body [][]string) []string {
	var rows []string

	for _, one := range append([][]string{head}, body...) {
		rows = append(rows, width.Wrap(strings.Join(one, style.Border(" | ")), self.columns)...)
	}

	return rows
}

func layOutColumns(head []string, body [][]string, availableColumns int) []int {
	columns := len(head)

	natural := make([]int, columns)
	minimum := make([]int, columns)

	for at := range columns {
		natural[at] = style.MeasureWidth(head[at])
		minimum[at] = measureLongestWord(head[at])

		for _, row := range body {
			if at >= len(row) {
				continue
			}

			natural[at] = max(natural[at], style.MeasureWidth(row[at]))
			minimum[at] = max(minimum[at], measureLongestWord(row[at]))
		}

		minimum[at] = min(max(minimum[at], 1), widest)
		natural[at] = max(natural[at], minimum[at])
	}

	if sum(natural) <= availableColumns {
		return natural
	}

	if sum(minimum) > availableColumns {
		return share(slices.Repeat([]int{1}, columns), minimum, availableColumns)
	}

	return share(minimum, natural, availableColumns)
}

func share(base []int, want []int, availableColumns int) []int {
	widths := slices.Clone(base)

	growth := sum(want) - sum(base)
	spare := availableColumns - sum(base)

	if growth > 0 && spare > 0 {
		for at := range widths {
			widths[at] += (want[at] - base[at]) * spare / growth
		}
	}

	for at := range availableColumns - sum(widths) {
		widths[at%len(widths)]++
	}

	return widths
}

func renderBorder(widths []int, left string, between string, right string) string {
	parts := make([]string, len(widths))

	for at, cells := range widths {
		parts[at] = strings.Repeat("─", cells+2)
	}

	return style.Border(left + strings.Join(parts, between) + right)
}

func renderTableRows(cells []string, aligns []ast.Alignment, widths []int, isHeading bool) []string {
	wrappedCells := make([][]string, len(widths))
	height := 1

	for at := range widths {
		styledCell := ""
		if at < len(cells) {
			styledCell = cells[at]
		}

		if isHeading {
			styledCell = over(col.Bold, styledCell)
		}

		wrappedCells[at] = width.Wrap(styledCell, widths[at])
		height = max(height, len(wrappedCells[at]))
	}

	bar := style.Border("│")
	rows := make([]string, height)

	for line := range height {
		var out strings.Builder

		out.WriteString(bar)

		for at := range widths {
			text := ""
			if line < len(wrappedCells[at]) {
				text = wrappedCells[at][line]
			}

			out.WriteString(" ")
			out.WriteString(pad(text, widths[at], getAlignment(aligns, at)))
			out.WriteString(" ")
			out.WriteString(bar)
		}

		rows[line] = out.String()
	}

	return rows
}

func getAlignment(aligns []ast.Alignment, at int) ast.Alignment {
	if at < len(aligns) {
		return aligns[at]
	}

	return ast.AlignNone
}

func pad(text string, cells int, align ast.Alignment) string {
	spare := cells - style.MeasureWidth(text)
	if spare <= 0 {
		return text
	}

	switch align {
	case ast.AlignRight:
		return strings.Repeat(" ", spare) + text
	case ast.AlignCenter:
		return strings.Repeat(" ", spare/2) + text + strings.Repeat(" ", spare-spare/2)
	case ast.AlignLeft, ast.AlignNone:
	}

	return text + strings.Repeat(" ", spare)
}

func measureLongestWord(cell string) int {
	most := 0

	for word := range strings.FieldsSeq(style.Strip(cell)) {
		most = max(most, width.Of(word))
	}

	return most
}

func sum(values []int) int {
	sum := 0

	for _, one := range values {
		sum += one
	}

	return sum
}
