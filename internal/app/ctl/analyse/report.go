package analyse

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/table"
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
		buildCacheSection(analysis.PromptCache, report.isByModel),
		buildContextSection(analysis.PromptCache, report.isByModel),
		buildSpendSection(analysis.Models, report.currency, report.isByModel),
		buildActivitySection(analysis.Activity, report.isByModel),
		buildFaultSection(analysis.Faults, report.isByModel),
		buildToolSection(analysis.Tools),
	}
	if report.isPerSession {
		sections = append(sections, buildSessionSection(analysis.Sessions, report.currency))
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

func buildGroupHeader(isByModel bool, columns ...string) []string {
	if isByModel {
		return append([]string{tr.ProviderColumn, tr.ModelColumn}, columns...)
	}

	return append([]string{tr.ProviderColumn}, columns...)
}

func countGroupTextColumns(isByModel bool) int {
	if isByModel {
		return 2
	}

	return 1
}

func listGroupNames(isByModel bool, providerName string, modelName string) []string {
	if isByModel {
		return []string{model.GetProviderName(providerName), modelName}
	}

	return []string{model.GetProviderName(providerName)}
}

func listTotalNames(isByModel bool) []string {
	if isByModel {
		return []string{tr.TotalRow, ""}
	}

	return []string{tr.TotalRow}
}

func chooseGroups[Statistics any](isByModel bool, providers []Statistics, models []Statistics) []Statistics {
	if isByModel {
		return models
	}

	return providers
}

func buildCacheSection(analysis PromptCacheAnalysis, isByModel bool) section {
	entries := chooseGroups(isByModel, analysis.Providers, analysis.Models)
	rows := make([]reportRow, 0, len(entries)+1)
	for _, statistics := range entries {
		rows = append(rows, buildCacheRow(listGroupNames(isByModel, statistics.Provider, statistics.Model), statistics, style.Answer))
	}
	if len(entries) > 1 {
		rows = append(rows, buildCacheRow(listTotalNames(isByModel), analysis.Total, style.Info))
	}

	return section{
		title:       tr.CacheSection,
		textColumns: countGroupTextColumns(isByModel),
		header: buildGroupHeader(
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

func buildCacheRow(names []string, statistics CacheStatistics, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: append(names,
			util.FormatCount(statistics.Sessions),
			util.FormatCount(statistics.Requests),
			util.FormatCount(statistics.Hits),
			util.FormatCount(statistics.Misses),
			formatPercentage(statistics.Hits, statistics.Requests),
			formatPercentage(statistics.CachedTokens, statistics.InputTokens),
			util.FormatTokens(statistics.CachedTokens),
		),
	}
}

func buildContextSection(analysis PromptCacheAnalysis, isByModel bool) section {
	entries := chooseGroups(isByModel, analysis.Providers, analysis.Models)
	rows := make([]reportRow, 0, len(entries)+1)
	for _, statistics := range entries {
		rows = append(rows, buildContextRow(listGroupNames(isByModel, statistics.Provider, statistics.Model), statistics, style.Answer))
	}
	if len(entries) > 1 {
		rows = append(rows, buildContextRow(listTotalNames(isByModel), analysis.Total, style.Info))
	}

	return section{
		title:       tr.TokensSection,
		textColumns: countGroupTextColumns(isByModel),
		header: buildGroupHeader(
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

func buildContextRow(names []string, statistics CacheStatistics, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: append(names,
			util.FormatTokens(statistics.CalculateAverageInputTokens()),
			util.FormatTokens(statistics.PeakInputTokens),
			util.FormatTokens(statistics.InputTokens),
			util.FormatTokens(statistics.CachedTokens),
			util.FormatTokens(statistics.WrittenTokens),
			util.FormatTokens(statistics.CountFreshTokens()),
			util.FormatTokens(statistics.OutputTokens),
		),
	}
}

func buildSpendSection(analysis ModelAnalysis, currency money.Currency, isByModel bool) section {
	entries := chooseGroups(isByModel, analysis.Providers, analysis.Models)
	rows := make([]reportRow, 0, len(entries)+1)
	for _, statistics := range entries {
		rows = append(rows, buildSpendRow(listGroupNames(isByModel, statistics.Provider, statistics.Model), statistics, currency, style.Answer))
	}
	if len(entries) > 1 {
		rows = append(rows, buildSpendRow(listTotalNames(isByModel), analysis.Total, currency, style.Info))
	}

	spend := section{
		title:       tr.SpendSection,
		textColumns: countGroupTextColumns(isByModel),
		header: buildGroupHeader(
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

func buildSpendRow(names []string, statistics ModelStatistics, currency money.Currency, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: append(names,
			util.FormatCount(statistics.Sessions),
			util.FormatCount(statistics.Requests),
			util.FormatTokens(statistics.CountFreshTokens()),
			util.FormatTokens(statistics.CachedTokens),
			util.FormatTokens(statistics.WrittenTokens),
			util.FormatTokens(statistics.OutputTokens),
			formatSpend(statistics.Spend, statistics.IsPriced, currency),
		),
	}
}

func buildActivitySection(analysis ActivityAnalysis, isByModel bool) section {
	entries := chooseGroups(isByModel, analysis.Providers, analysis.Models)
	rows := make([]reportRow, 0, len(entries)+1)
	for _, statistics := range entries {
		rows = append(rows, buildActivityRow(listGroupNames(isByModel, statistics.Provider, statistics.Model), statistics, style.Answer))
	}
	if len(entries) > 1 {
		rows = append(rows, buildActivityRow(listTotalNames(isByModel), analysis.Total, style.Info))
	}

	return section{
		title:       tr.ConversationSection,
		textColumns: countGroupTextColumns(isByModel),
		header: buildGroupHeader(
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

func buildActivityRow(names []string, statistics ActivityStatistics, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: append(names,
			util.FormatCount(statistics.Sessions),
			util.FormatCount(statistics.Turns),
			util.FormatCount(statistics.Prompts),
			util.FormatCount(statistics.Replies),
			util.FormatCount(statistics.ReasoningBlocks),
			util.FormatCount(statistics.ToolCalls),
			formatTurn(statistics.CalculateAverageTurn(), statistics.Turns > 0),
			formatTurn(statistics.LongestTurn, statistics.Turns > 0),
			formatDuration(statistics.SessionTime),
		),
	}
}

func buildFaultSection(analysis FaultAnalysis, isByModel bool) section {
	if analysis.Total.IsQuiet() {
		return section{}
	}

	entries := chooseGroups(isByModel, analysis.Providers, analysis.Models)
	rows := make([]reportRow, 0, len(entries)+1)
	for _, statistics := range entries {
		if statistics.IsQuiet() {
			continue
		}
		rows = append(rows, buildFaultRow(listGroupNames(isByModel, statistics.Provider, statistics.Model), statistics, style.Answer))
	}
	if len(rows) > 1 {
		rows = append(rows, buildFaultRow(listTotalNames(isByModel), analysis.Total, style.Info))
	}

	return section{
		title:       tr.FaultsSection,
		textColumns: countGroupTextColumns(isByModel),
		header: buildGroupHeader(
			isByModel,
			tr.RetriesColumn,
			tr.InterruptionsColumn,
			tr.FailuresColumn,
			tr.CompressionRejectionsColumn,
			tr.SilentTurnsColumn,
			tr.RewritesColumn,
		),
		rows: rows,
	}
}

func buildFaultRow(names []string, statistics FaultStatistics, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: append(names,
			util.FormatCount(statistics.Retries),
			util.FormatCount(statistics.Interruptions),
			util.FormatCount(statistics.Failures),
			util.FormatCount(statistics.CompressionRejections),
			util.FormatCount(statistics.SilentTurns),
			util.FormatCount(statistics.PrefixRewrites),
		),
	}
}

func buildToolSection(analysis ToolAnalysis) section {
	rows := make([]reportRow, 0, len(analysis.Tools)+1)
	for _, statistics := range analysis.Tools {
		rows = append(rows, buildToolRow(statistics.Name, statistics, style.Answer))
	}
	if len(analysis.Tools) > 1 {
		rows = append(rows, buildToolRow(tr.TotalRow, analysis.Total, style.Info))
	}

	return section{
		title:  tr.ToolsSection,
		header: []string{tr.ToolColumn, tr.CallsColumn, tr.FailuresColumn, tr.CancelledColumn, tr.FailureRateColumn, tr.TotalTimeColumn, tr.AverageCallColumn},
		rows:   rows,
	}
}

func buildToolRow(name string, statistics ToolStatistics, appearance style.Style) reportRow {
	return reportRow{
		appearance: appearance,
		cells: []string{
			name,
			util.FormatCount(statistics.Calls),
			util.FormatCount(statistics.Failures),
			util.FormatCount(statistics.Cancellations),
			formatPercentage(statistics.Failures, statistics.Calls),
			formatDuration(statistics.Took),
			formatDuration(statistics.CalculateAverageCall()),
		},
	}
}

func buildSessionSection(sessions []SessionStatistics, currency money.Currency) section {
	rows := make([]reportRow, 0, len(sessions))
	for _, statistics := range sessions {
		rows = append(rows, buildSessionRow(includeSubagents(statistics), currency))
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

func buildSessionRow(statistics SessionStatistics, currency money.Currency) reportRow {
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
			formatPercentage(statistics.Cache.Hits, statistics.Cache.Requests),
			util.FormatTokens(statistics.Cache.InputTokens),
			util.FormatTokens(statistics.Cache.OutputTokens),
			util.FormatCount(statistics.Activity.ToolCalls),
			formatDuration(statistics.MeasureDuration()),
			formatSpend(statistics.Spend, statistics.IsPriced, currency),
		},
	}
}

func buildReportTable(part section, rows []reportRow) *table.Table {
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
	reportedTable := buildReportTable(part, rows)

	if _, err := fmt.Fprintln(writer, style.Column(reportedTable.RenderHeader(0))); err != nil {
		return err
	}

	for _, row := range rows {
		if _, err := fmt.Fprintln(writer, row.appearance(reportedTable.RenderRow(row.cells, 0))); err != nil {
			return err
		}
	}

	return nil
}

func formatDuration(took time.Duration) string {
	if took <= 0 {
		return "0s"
	}

	return util.FormatCompactDuration(took)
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

func formatPercentage[Count ~int | ~int64](part Count, whole Count) string {
	if whole <= 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", float64(part)*100/float64(whole))
}
