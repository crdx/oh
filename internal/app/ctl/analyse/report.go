package analyse

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/table"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/internal/util"
)

func writeJSON(analysis Analysis, writer io.Writer) error {
	encoder := json.NewEncoder(writer)
	encoder.SetIndent("", "    ")
	return encoder.Encode(analysis)
}

type reportRow struct {
	cells      []string
	appearance style.Style
}

type section struct {
	title       string
	header      []string
	textColumns int
	rows        []reportRow
	note        string
}

type presentation struct {
	currency     money.Currency
	isPerSession bool
	isByModel    bool
}

const (
	unknownCell = "—"
)

func writeText(analysis Analysis, report presentation, writer io.Writer) error {
	restoreStyle := style.Init(writer)
	defer restoreStyle()

	return drawText(analysis, report, writer)
}

func drawText(analysis Analysis, report presentation, writer io.Writer) error {
	sections := []section{
		cacheSection(analysis.PromptCache, report.isByModel),
		contextSection(analysis.PromptCache, report.isByModel),
		spendSection(analysis.Models, report.currency, report.isByModel),
		activitySection(analysis.Activity, report.isByModel),
		faultSection(analysis.Faults, report.isByModel),
		toolSection(analysis.Tools),
	}
	if report.isPerSession {
		sections = append(sections, sessionSection(analysis.Sessions, report.currency))
	}

	if err := writeSections(writer, sections, analysis.SkippedSessions, len(analysis.Sessions)+analysis.SkippedSessions); err != nil {
		return err
	}
	if analysis.MissingSubagents == 0 {
		return nil
	}
	_, err := fmt.Fprintf(writer, "\n%s\n", style.Subtle(fmt.Sprintf(
		pluralise(analysis.MissingSubagents, tr.MissingSubagentJournal, tr.MissingSubagentJournals),
		util.FormatCount(analysis.MissingSubagents),
	)))
	return err
}

func writeSections(writer io.Writer, sections []section, skippedCount int, sessionCount int) error {
	isFirstSection := true

	for _, part := range sections {
		if len(part.rows) == 0 {
			continue
		}
		if !isFirstSection {
			if _, err := fmt.Fprintln(writer); err != nil {
				return err
			}
		}
		isFirstSection = false

		if _, err := fmt.Fprintf(writer, "%s\n\n", style.MarkdownHeading(part.title)); err != nil {
			return err
		}
		if err := writeReportTable(writer, part, part.rows); err != nil {
			return err
		}
		if part.note != "" {
			if _, err := fmt.Fprintln(writer, style.Subtle(part.note)); err != nil {
				return err
			}
		}
	}

	if isFirstSection {
		if _, err := fmt.Fprintln(writer, style.Subtle(tr.NothingRecorded)); err != nil {
			return err
		}
	}

	return writeSkipped(writer, skippedCount, sessionCount, isFirstSection)
}

func writeSkipped(writer io.Writer, skippedCount int, sessionCount int, isReportEmpty bool) error {
	if skippedCount == 0 {
		return nil
	}

	if !isReportEmpty {
		if _, err := fmt.Fprintln(writer); err != nil {
			return err
		}
	}

	pattern := tr.LegacySessions
	switch {
	case sessionCount == 1:
		pattern = tr.LegacySession
	case skippedCount == 1:
		pattern = tr.LegacySessionOfMany
	}
	_, err := fmt.Fprintln(writer, style.Subtle(fmt.Sprintf(
		pattern,
		util.FormatCount(skippedCount),
		util.FormatCount(sessionCount),
	)))

	return err
}

func groupHeader(isByModel bool, columns ...string) []string {
	if isByModel {
		return append([]string{tr.ProviderColumn, tr.ModelColumn}, columns...)
	}

	return append([]string{tr.ProviderColumn}, columns...)
}

func groupTextColumns(isByModel bool) int {
	if isByModel {
		return 2
	}

	return 1
}

func groupNames(isByModel bool, providerName string, modelName string) []string {
	if isByModel {
		return []string{model.ProviderName(providerName), modelName}
	}

	return []string{model.ProviderName(providerName)}
}

func totalNames(isByModel bool) []string {
	if isByModel {
		return []string{tr.TotalRow, ""}
	}

	return []string{tr.TotalRow}
}

func groups[Statistics any](isByModel bool, providers []Statistics, models []Statistics) []Statistics {
	if isByModel {
		return models
	}

	return providers
}

func cacheSection(analysis PromptCacheAnalysis, isByModel bool) section {
	entries := groups(isByModel, analysis.Providers, analysis.Models)
	rows := make([]reportRow, 0, len(entries)+1)
	for _, statistics := range entries {
		rows = append(rows, cacheRow(groupNames(isByModel, statistics.Provider, statistics.Model), statistics, style.Answer))
	}
	if len(entries) > 1 {
		rows = append(rows, cacheRow(totalNames(isByModel), analysis.Total, style.Info))
	}

	return section{
		title:       tr.CacheSection,
		textColumns: groupTextColumns(isByModel),
		header: groupHeader(
			isByModel,
			tr.SessionsColumn,
			tr.RequestsColumn,
			tr.HitsColumn,
			tr.MissesColumn,
			tr.HitRateColumn,
			tr.InputCachedColumn,
			tr.TokensReadColumn,
		),
		rows: rows,
	}
}

func cacheRow(names []string, statistics CacheStatistics, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: append(names,
			util.FormatCount(statistics.Sessions),
			util.FormatCount(statistics.Requests),
			util.FormatCount(statistics.Hits),
			util.FormatCount(statistics.Misses),
			percentage(statistics.Hits, statistics.Requests),
			percentage(statistics.CachedTokens, statistics.InputTokens),
			util.FormatTokens(statistics.CachedTokens),
		),
	}
}

func contextSection(analysis PromptCacheAnalysis, isByModel bool) section {
	entries := groups(isByModel, analysis.Providers, analysis.Models)
	rows := make([]reportRow, 0, len(entries)+1)
	for _, statistics := range entries {
		rows = append(rows, contextRow(groupNames(isByModel, statistics.Provider, statistics.Model), statistics, style.Answer))
	}
	if len(entries) > 1 {
		rows = append(rows, contextRow(totalNames(isByModel), analysis.Total, style.Info))
	}

	return section{
		title:       tr.TokensSection,
		textColumns: groupTextColumns(isByModel),
		header: groupHeader(
			isByModel,
			tr.AverageInputColumn,
			tr.PeakInputColumn,
			tr.TotalInputColumn,
			tr.CacheReadsColumn,
			tr.CacheWritesColumn,
			tr.FreshInputColumn,
			tr.OutputColumn,
		),
		rows: rows,
	}
}

func contextRow(names []string, statistics CacheStatistics, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: append(names,
			util.FormatTokens(statistics.AverageInputTokens()),
			util.FormatTokens(statistics.PeakInputTokens),
			util.FormatTokens(statistics.InputTokens),
			util.FormatTokens(statistics.CachedTokens),
			util.FormatTokens(statistics.WrittenTokens),
			util.FormatTokens(statistics.FreshTokens()),
			util.FormatTokens(statistics.OutputTokens),
		),
	}
}

func spendSection(analysis ModelAnalysis, currency money.Currency, isByModel bool) section {
	entries := groups(isByModel, analysis.Providers, analysis.Models)
	rows := make([]reportRow, 0, len(entries)+1)
	for _, statistics := range entries {
		rows = append(rows, spendRow(groupNames(isByModel, statistics.Provider, statistics.Model), statistics, currency, style.Answer))
	}
	if len(entries) > 1 {
		rows = append(rows, spendRow(totalNames(isByModel), analysis.Total, currency, style.Info))
	}

	spend := section{
		title:       tr.SpendSection,
		textColumns: groupTextColumns(isByModel),
		header: groupHeader(
			isByModel,
			tr.SessionsColumn,
			tr.RequestsColumn,
			tr.FreshInputColumn,
			tr.CacheReadsColumn,
			tr.CacheWritesColumn,
			tr.OutputColumn,
			tr.SpendColumn,
		),
		rows: rows,
	}
	if analysis.UnpricedModels > 0 {
		spend.note = fmt.Sprintf(
			pluralise(analysis.UnpricedModels, tr.UnpricedModel, tr.UnpricedModels),
			util.FormatCount(analysis.UnpricedModels),
		)
	}

	return spend
}

func spendRow(names []string, statistics ModelStatistics, currency money.Currency, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: append(names,
			util.FormatCount(statistics.Sessions),
			util.FormatCount(statistics.Requests),
			util.FormatTokens(statistics.FreshTokens()),
			util.FormatTokens(statistics.CachedTokens),
			util.FormatTokens(statistics.WrittenTokens),
			util.FormatTokens(statistics.OutputTokens),
			formatSpend(statistics.Spend, statistics.IsPriced, currency),
		),
	}
}

func activitySection(analysis ActivityAnalysis, isByModel bool) section {
	entries := groups(isByModel, analysis.Providers, analysis.Models)
	rows := make([]reportRow, 0, len(entries)+1)
	for _, statistics := range entries {
		rows = append(rows, activityRow(groupNames(isByModel, statistics.Provider, statistics.Model), statistics, style.Answer))
	}
	if len(entries) > 1 {
		rows = append(rows, activityRow(totalNames(isByModel), analysis.Total, style.Info))
	}

	return section{
		title:       tr.ConversationSection,
		textColumns: groupTextColumns(isByModel),
		header: groupHeader(
			isByModel,
			tr.SessionsColumn,
			tr.TurnsColumn,
			tr.PromptsColumn,
			tr.RepliesColumn,
			tr.ReasoningColumn,
			tr.ToolCallsColumn,
			tr.AverageTurnColumn,
			tr.LongestTurnColumn,
			tr.OpenForColumn,
		),
		rows: rows,
	}
}

func activityRow(names []string, statistics ActivityStatistics, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: append(names,
			util.FormatCount(statistics.Sessions),
			util.FormatCount(statistics.Turns),
			util.FormatCount(statistics.Prompts),
			util.FormatCount(statistics.Replies),
			util.FormatCount(statistics.ReasoningBlocks),
			util.FormatCount(statistics.ToolCalls),
			formatTurn(statistics.AverageTurn(), statistics.Turns > 0),
			formatTurn(statistics.LongestTurn, statistics.Turns > 0),
			formatDuration(statistics.SessionTime),
		),
	}
}

func faultSection(analysis FaultAnalysis, isByModel bool) section {
	if analysis.Total.IsQuiet() {
		return section{}
	}

	entries := groups(isByModel, analysis.Providers, analysis.Models)
	rows := make([]reportRow, 0, len(entries)+1)
	for _, statistics := range entries {
		if statistics.IsQuiet() {
			continue
		}
		rows = append(rows, faultRow(groupNames(isByModel, statistics.Provider, statistics.Model), statistics, style.Answer))
	}
	if len(rows) > 1 {
		rows = append(rows, faultRow(totalNames(isByModel), analysis.Total, style.Info))
	}

	return section{
		title:       tr.FaultsSection,
		textColumns: groupTextColumns(isByModel),
		header: groupHeader(
			isByModel,
			tr.RetriesColumn,
			tr.InterruptionsColumn,
			tr.FailuresColumn,
			tr.CompressionRejectionsColumn,
			tr.SilentTurnsColumn,
			tr.RewritesColumn,
			tr.RebuildsColumn,
			tr.RebuiltTokensColumn,
		),
		rows: rows,
	}
}

func faultRow(names []string, statistics FaultStatistics, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: append(names,
			util.FormatCount(statistics.Retries),
			util.FormatCount(statistics.Interruptions),
			util.FormatCount(statistics.Failures),
			util.FormatCount(statistics.CompressionRejections),
			util.FormatCount(statistics.SilentTurns),
			util.FormatCount(statistics.PrefixRewrites),
			util.FormatCount(statistics.CacheRebuilds.Count()),
			util.FormatTokens(statistics.CacheRebuilds.WrittenTokens),
		),
	}
}

func toolSection(analysis ToolAnalysis) section {
	rows := make([]reportRow, 0, len(analysis.Tools)+1)
	for _, statistics := range analysis.Tools {
		rows = append(rows, toolRow(statistics.Name, statistics, style.Answer))
	}
	if len(analysis.Tools) > 1 {
		rows = append(rows, toolRow(tr.TotalRow, analysis.Total, style.Info))
	}

	return section{
		title:  tr.ToolsSection,
		header: []string{tr.ToolColumn, tr.CallsColumn, tr.FailuresColumn, tr.CancelledColumn, tr.FailureRateColumn, tr.TotalTimeColumn, tr.AverageCallColumn},
		rows:   rows,
	}
}

func toolRow(name string, statistics ToolStatistics, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: []string{
			name,
			util.FormatCount(statistics.Calls),
			util.FormatCount(statistics.Failures),
			util.FormatCount(statistics.Cancellations),
			percentage(statistics.Failures, statistics.Calls),
			formatDuration(statistics.Took),
			formatDuration(statistics.AverageCall()),
		},
	}
}

func sessionSection(sessions []SessionStatistics, currency money.Currency) section {
	rows := make([]reportRow, 0, len(sessions))
	for _, statistics := range sessions {
		rows = append(rows, sessionRow(family(statistics), currency))
	}

	return section{
		title:       tr.SessionsSection,
		textColumns: 2,
		header: []string{
			tr.SessionColumn,
			tr.ModelColumn,
			tr.TurnsColumn,
			tr.RequestsColumn,
			tr.HitRateColumn,
			tr.InputColumn,
			tr.OutputColumn,
			tr.ToolCallsColumn,
			tr.OpenForColumn,
			tr.SpendColumn,
		},
		rows: rows,
	}
}

func sessionRow(statistics SessionStatistics, currency money.Currency) reportRow {
	modelName := statistics.Model
	if modelName == "" {
		modelName = unknownCell
	}

	return reportRow{
		appearance: style.Answer,
		cells: []string{
			statistics.Name,
			modelName,
			util.FormatCount(statistics.Activity.Turns),
			util.FormatCount(statistics.Cache.Requests),
			percentage(statistics.Cache.Hits, statistics.Cache.Requests),
			util.FormatTokens(statistics.Cache.InputTokens),
			util.FormatTokens(statistics.Cache.OutputTokens),
			util.FormatCount(statistics.Activity.ToolCalls),
			formatDuration(statistics.Duration()),
			formatSpend(statistics.Spend, statistics.IsPriced, currency),
		},
	}
}

func reportTable(part section, rows []reportRow) *table.Table {
	columns := make([]table.Column, len(part.header))
	for index, title := range part.header {
		columns[index] = table.Column{Title: title}
		if index >= max(part.textColumns, 1) {
			columns[index].Align = table.Right
		}
	}

	cells := make([][]string, len(rows))
	for index, row := range rows {
		cells[index] = row.cells
	}

	return table.New(columns...).Fit(cells)
}

func writeReportTable(writer io.Writer, part section, rows []reportRow) error {
	reportedTable := reportTable(part, rows)

	if _, err := fmt.Fprintln(writer, style.Column(reportedTable.Header(0))); err != nil {
		return err
	}

	for _, row := range rows {
		if _, err := fmt.Fprintln(writer, row.appearance(reportedTable.Row(row.cells, 0))); err != nil {
			return err
		}
	}

	return nil
}

func formatDuration(took time.Duration) string {
	if took <= 0 {
		return "0s"
	}

	return util.CompactDuration(took)
}

func formatTurn(took time.Duration, isTimed bool) string {
	if !isTimed {
		return unknownCell
	}

	return formatDuration(took)
}

func formatSpend(spend float64, isPriced bool, currency money.Currency) string {
	if !isPriced {
		return unknownCell
	}

	return currency.Format(spend)
}

func pluralise(count int, singular string, plural string) string {
	if count == 1 {
		return singular
	}

	return plural
}

func percentage[Count ~int | ~int64](part Count, whole Count) string {
	if whole <= 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", float64(part)*100/float64(whole))
}
