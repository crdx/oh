package model

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/table"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/width"
)

const (
	providerColumn   = 12
	listedColumn     = 6
	selectableColumn = 10
	ignoredColumn    = 7
)

const nothingRecordedMark = "—"

type providerReport struct {
	Provider        string
	Source          string
	Why             string
	ListedCount     int
	SelectableCount int
	IgnoredModels   []ignoredModel
	ChangedModels   []modelChange
	IsRecorded      bool
}

func (self providerReport) hasRecorded() bool {
	return self.IsRecorded
}

func updateTable() *table.Table {
	return table.New(
		table.Column{Title: tr.ProviderColumn, Width: titled(tr.ProviderColumn, providerColumn)},
		table.Column{Title: tr.ModelsColumn, Width: titled(tr.ModelsColumn, listedColumn), Align: table.Right},
		table.Column{Title: tr.SelectableColumn, Width: titled(tr.SelectableColumn, selectableColumn), Align: table.Right},
		table.Column{Title: tr.IgnoredColumn, Width: titled(tr.IgnoredColumn, ignoredColumn), Align: table.Right},
		table.Column{Title: tr.SourceColumn},
	)
}

func ignoredTable(rows [][]string) *table.Table {
	return table.New(
		table.Column{Title: tr.ProviderColumn},
		table.Column{Title: tr.ModelColumn},
		table.Column{Title: tr.ReasonColumn, Style: style.Subtle},
	).Fit(rows)
}

func changeTable(rows [][]string) *table.Table {
	return table.New(
		table.Column{Title: tr.ProviderColumn},
		table.Column{Title: tr.ModelColumn},
		table.Column{Title: tr.ChangeColumn},
	).Fit(rows)
}

func writeLine(output io.Writer, line string) {
	_, _ = fmt.Fprintln(output, strings.TrimRight(line, " "))
}

func writeHeadings(output io.Writer) {
	writeLine(output, style.Column(updateTable().Header(0)))
}

func writeProviderReport(output io.Writer, report providerReport) {
	writeLine(output, updateTable().Row(providerCells(report), 0))
}

func ignoredRows(reports []providerReport) [][]string {
	var rows [][]string

	for _, report := range reports {
		for _, model := range report.IgnoredModels {
			rows = append(rows, []string{ProviderName(report.Provider), model.Name, model.Reason})
		}
	}

	return rows
}

func writeIgnoredModels(output io.Writer, reports []providerReport) {
	rows := ignoredRows(reports)
	if len(rows) == 0 {
		return
	}

	ignoredModelsTable := ignoredTable(rows)

	_, _ = fmt.Fprintln(output)
	writeLine(output, style.Column(ignoredModelsTable.Header(0)))

	for _, row := range rows {
		writeLine(output, ignoredModelsTable.Row(row, 0))
	}
}

func changeRows(reports []providerReport) [][]string {
	var rows [][]string

	for _, report := range reports {
		for _, change := range report.ChangedModels {
			rows = append(rows, []string{
				ProviderName(report.Provider),
				change.Name,
				changeCell(change),
			})
		}
	}

	return rows
}

func changeCell(change modelChange) string {
	if change.Change == removedChange {
		return style.DeletedText(change.Change)
	}

	cell := style.InsertedText(change.Change)
	if change.Reason != "" {
		cell += style.Subtle(" (") + style.Change(tr.IgnoredChange) + style.Subtle(": "+change.Reason+")")
	}

	return cell
}

func writeChangedModels(output io.Writer, reports []providerReport) bool {
	rows := changeRows(reports)
	if len(rows) == 0 {
		return false
	}

	changedModelsTable := changeTable(rows)

	_, _ = fmt.Fprintln(output)
	writeLine(output, style.Column(changedModelsTable.Header(0)))

	for _, row := range rows {
		writeLine(output, changedModelsTable.Row(row, 0))
	}

	return true
}

func providerCells(report providerReport) []string {
	if !report.hasRecorded() {
		return []string{
			ProviderName(report.Provider),
			style.Subtle(nothingRecordedMark), "", "",
			style.Subtle(report.Why),
		}
	}

	return []string{
		ProviderName(report.Provider),
		strconv.Itoa(report.ListedCount),
		selectableCount(report.SelectableCount),
		ignoredCount(len(report.IgnoredModels)),
		sourceCell(report),
	}
}

func sourceCell(report providerReport) string {
	source := style.Info(report.Source)
	if report.Why == "" {
		return source
	}

	return source + " " + style.Subtle("("+report.Why+")")
}

func selectableCount(count int) string {
	if count == 0 {
		return style.Subtle(count)
	}

	return style.Success(count)
}

func ignoredCount(count int) string {
	if count == 0 {
		return ""
	}

	return style.Change(count)
}

const ignoredHintCommand = "oh -u -I"

func writeIgnoredHint(output io.Writer, reports []providerReport) {
	var count int
	for _, report := range reports {
		count += len(report.IgnoredModels)
	}

	if count == 0 {
		return
	}

	_, _ = fmt.Fprintln(output, style.Subtle(tr.IgnoredHintLead)+
		style.Accent(ignoredHintCommand)+
		style.Subtle(ignoredHintEnd(count)))
}

func ignoredHintEnd(count int) string {
	if count == 1 {
		return tr.IgnoredHintEnd
	}

	return fmt.Sprintf(tr.IgnoredHintEndCount, count)
}

func titled(title string, minimum int) int {
	return max(minimum, width.Of(title))
}
