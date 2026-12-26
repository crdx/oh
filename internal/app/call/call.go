package call

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/bashlayout"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	durationWidth    = 7
	bytesPerMegabyte = 1 << 20

	noTimeAtAll = "0s"

	tabStop           = 4
	wrappedStepIndent = 4
	bashLanguage      = "bash"
)

var tabExpander = strings.NewReplacer("\t", strings.Repeat(" ", tabStop))

type Label struct {
	Name            string
	Subject         string
	Emphasis        tool.Emphasis
	Qualifier       string
	ModelIntent     string
	StockIntent     string
	Mentions        []string
	NameStyle       style.Style
	FocusStyle      style.Style
	ShowOutput      bool
	MarksSuccess    bool
	ReportsStatus   bool
	TimeLimit       time.Duration
	PathRoots       link.Roots
	Continuation    []Label
	lineRange       string
	pathSubject     string
	linkSource      link.Source
	renderedSubject string
}

func (self Label) MeasureLeadWidth() int {
	lead := self.renderLead()
	if lead == "" {
		return 0
	}

	return width.Of(lead) + 1
}

func (self Label) MakeLean() dynamic.Label {
	self.StockIntent = ""

	return self
}

func (self Label) Elide(room int) dynamic.Label {
	return self.elide(room)
}

func (self Label) Render() string {
	line := self.compose()
	if !self.linkSource.IsZero() {
		return link.RenderFromSource(line, self.linkSource, self.PathRoots)
	}

	return link.Render(line, self.PathRoots)
}

func (self Label) RenderRows(columns int) []string {
	intent := self.ModelIntent
	self.ModelIntent = ""
	self.StockIntent = ""
	return RenderRowsUnderIntent(intent, self.renderCallRows(columns), columns)
}

func RenderRowsUnderIntent(intent string, rows []string, columns int) []string {
	if intent == "" {
		return rows
	}
	intentRows := width.Wrap(style.Reasoning(intent), columns)
	if len(rows) == 0 {
		return intentRows
	}
	return slices.Concat(intentRows, []string{""}, rows)
}

func parseLineRangeStart(lineRange string) string {
	if separator := strings.IndexAny(lineRange, "-+"); separator >= 0 {
		lineRange = lineRange[:separator]
	}
	if _, err := strconv.ParseUint(lineRange, 10, 64); err != nil {
		return ""
	}

	return lineRange
}

func (self Label) MeasureWidth() int {
	total := width.Of(self.Name)

	if self.Subject != "" {
		total += 1 + width.Of(self.Subject)
	}

	if self.Qualifier != "" {
		total += 1 + width.Of(self.Qualifier)
	}

	for _, continuation := range self.Continuation {
		partWidth := continuation.MeasureWidth()
		if partWidth == 0 {
			continue
		}
		if total > 0 {
			total++
		}
		total += partWidth
	}

	if lead := self.renderLead(); lead != "" {
		if total > 0 {
			total++
		}
		total += width.Of(lead)
	}

	return total
}

func (self Label) renderLead() string {
	return cmp.Or(self.ModelIntent, self.StockIntent)
}

func (self Label) renderCallRows(columns int) []string {
	if self.Emphasis.Kind != tool.EmphasisSyntax || self.Emphasis.Value != bashLanguage || len(self.Continuation) > 0 {
		if self.MeasureWidth() == 0 {
			return nil
		}
		return width.WrapIndented(self.Render(), columns, min(width.Of(self.Name)+1, columns-1))
	}

	var lines []string
	for _, line := range bashlayout.LayOutLines(cmp.Or(self.Emphasis.Source, self.Subject), columns-width.Of(self.Name)-1) {
		lines = append(lines, strutil.MakePrintable(tabExpander.Replace(line)))
	}
	return RenderGutterRows(self.getStyle()(self.Name), markdown.HighlightBashLines(lines), columns)
}

func RenderGutterRows(mark string, lines []string, columns int) []string {
	gutter := mark + " "
	indent := strings.Repeat(" ", width.Of(gutter))
	room := columns - len(indent)
	if columns > 0 {
		room = max(room, 1)
	}
	var rows []string
	for _, line := range lines {
		lineIndent := width.Of(line) - width.Of(strings.TrimLeft(style.Strip(line), " "))
		for _, row := range width.WrapIndented(line, room, min(lineIndent+wrappedStepIndent, room-1)) {
			rows = append(rows, gutter+row)
			gutter = indent
		}
	}

	return rows
}

func (self Label) compose() string {
	var name string
	if self.Name != "" {
		name = self.getStyle()(self.Name)
	}
	line := name
	if lead := self.renderLead(); lead != "" {
		line = strings.TrimSuffix(style.Reasoning(lead)+" "+line, " ")
	}
	isQualifierLinked := false

	if self.Subject != "" {
		subject := self.renderSubject()
		if firstLine := parseLineRangeStart(self.lineRange); firstLine != "" {
			if self.Qualifier != "" {
				subject += " " + self.renderQualifier()
				isQualifierLinked = true
			}
			pathSubject := cmp.Or(self.pathSubject, self.Subject)
			subject = link.RenderPathAtLine(subject, pathSubject, self.PathRoots, firstLine)
		}
		line += " " + subject
	}

	if self.Qualifier != "" && !isQualifierLinked {
		line += " " + self.renderQualifier()
	}

	for _, continuation := range self.Continuation {
		if part := continuation.Render(); part != "" {
			if line != "" {
				line += " "
			}
			line += part
		}
	}

	return line
}

func (self Label) elide(room int) Label {
	self.linkSource = link.Source{}
	linkSource := link.Locate(self.compose(), self.PathRoots)
	self.renderedSubject = ""
	if parseLineRangeStart(self.lineRange) != "" {
		self.pathSubject = self.Subject
	}

	switch {
	case self.ModelIntent != "":
		self.StockIntent = ""
		self.ModelIntent = width.Elide(self.ModelIntent, room)
		room -= width.Of(self.ModelIntent) + 1
	case self.StockIntent != "":
		self.StockIntent = width.Elide(self.StockIntent, room)
		room -= width.Of(self.StockIntent) + 1
	}

	self.Name = width.Elide(self.Name, max(room, 0))
	room -= width.Of(self.Name) + 1

	if room > 0 {
		completeSubject := self.Subject
		emphasisSource := self.getSource()
		self.Subject = width.Elide(self.Subject, room)
		if self.Emphasis.Kind == tool.EmphasisSyntax && self.Subject != completeSubject {
			subject := strings.TrimSuffix(self.Subject, width.Ellipsis)
			self.renderedSubject = markdown.Highlight(emphasisSource, subject, self.Emphasis.Value, true)
		}
		room -= width.Of(self.Subject) + 1
	} else {
		self.Subject = ""
		room = 0
	}

	if room > 0 && self.Qualifier != "" {
		self.Qualifier = width.Elide(self.Qualifier, room)
		room -= width.Of(self.Qualifier) + 1
	} else {
		self.Qualifier = ""
	}

	continuation := slices.Clone(self.Continuation)
	self.Continuation = make([]Label, 0, len(continuation))
	for _, part := range continuation {
		if room <= 0 {
			break
		}

		part = part.elide(room)
		partWidth := part.MeasureWidth()
		if partWidth == 0 {
			break
		}

		self.Continuation = append(self.Continuation, part)
		room -= partWidth + 1
	}

	self.linkSource = linkSource
	return self
}

func (self Label) getSource() string {
	if self.Emphasis.Source != "" {
		return self.Emphasis.Source
	}

	return self.Subject
}

func (self Label) renderSubject() string {
	if self.renderedSubject != "" {
		return self.renderedSubject
	}
	if self.Emphasis.Kind == tool.EmphasisSyntax {
		return markdown.Highlight(self.getSource(), self.Subject, self.Emphasis.Value, false)
	}

	type span struct {
		start int
		end   int
		style style.Style
	}

	spans := []span{}
	focus := self.getFocus()
	if at := self.findFocusStart(focus); focus != "" && at >= 0 {
		focusStyle := self.FocusStyle
		if focusStyle == nil {
			focusStyle = style.Subject
		}
		spans = append(spans, span{start: at, end: at + len(focus), style: focusStyle})
	}

	if len(spans) == 0 {
		return renderScratchAlias(self.Subject, style.Subject)
	}

	slices.SortFunc(spans, func(first span, second span) int {
		return cmp.Compare(first.start, second.start)
	})

	var out strings.Builder
	at := 0
	for _, markedSpan := range spans {
		if markedSpan.start < at {
			continue
		}
		if at < markedSpan.start {
			out.WriteString(renderScratchAlias(self.Subject[at:markedSpan.start], style.Subtle))
		}
		out.WriteString(renderScratchAlias(self.Subject[markedSpan.start:markedSpan.end], markedSpan.style))
		at = markedSpan.end
	}
	if at < len(self.Subject) {
		out.WriteString(renderScratchAlias(self.Subject[at:], style.Subtle))
	}

	return out.String()
}

func renderScratchAlias(text string, textStyle style.Style) string {
	rest, hasAlias := strings.CutPrefix(text, link.ScratchAlias)
	if !hasAlias {
		return textStyle(text)
	}

	return style.ScratchAlias(link.ScratchAlias) + textStyle(rest)
}

func (self Label) getFocus() string {
	if self.Emphasis.Kind == tool.EmphasisFocus || self.Emphasis.Kind == tool.EmphasisLead {
		return self.Emphasis.Value
	}

	return ""
}

func (self Label) findFocusStart(focus string) int {
	if self.Emphasis.Kind != tool.EmphasisLead {
		return strings.LastIndex(self.Subject, focus)
	}
	if !strings.HasPrefix(self.Subject, focus) {
		return -1
	}

	return 0
}

func (self Label) renderQualifier() string {
	focus := self.getFocus()
	if focus == "" || strings.Contains(self.Subject, focus) {
		return renderScratchAlias(self.Qualifier, style.Qualifier)
	}

	at := strings.LastIndex(self.Qualifier, focus)
	if at < 0 {
		return renderScratchAlias(self.Qualifier, style.Qualifier)
	}

	end := at + len(focus)

	var out strings.Builder
	if at > 0 {
		out.WriteString(renderScratchAlias(self.Qualifier[:at], style.Qualifier))
	}
	out.WriteString(renderScratchAlias(self.Qualifier[at:end], style.Subject))
	if end < len(self.Qualifier) {
		out.WriteString(renderScratchAlias(self.Qualifier[end:], style.Qualifier))
	}

	return out.String()
}

func (self Label) getStyle() style.Style {
	if self.NameStyle != nil {
		return self.NameStyle
	}
	return style.Call
}

func FormatMeasurements(metrics *tool.ToolCallMetrics) string {
	if metrics == nil {
		return ""
	}

	switch metrics.Kind {
	case tool.MetricOutput:
		return formatOutputMetrics(metrics)
	case tool.MetricResources:
		return formatResourcesMetrics(metrics)
	case tool.MetricRead:
		return formatReadMetrics(metrics)
	case tool.MetricList:
		return formatListMetrics(metrics)
	case tool.MetricImage:
		return formatImageMetrics(metrics)
	case tool.MetricWrite:
		return formatWriteMetrics(metrics)
	case tool.MetricDiff:
		return formatDiffMetrics(metrics)
	case tool.MetricSearch:
		return formatSearchMetrics(metrics)
	}

	return ""
}

func formatOutputMetrics(metrics *tool.ToolCallMetrics) string {
	return style.Subtle(formatOutputMeasure(metrics))
}

func formatOutputMeasure(metrics *tool.ToolCallMetrics) string {
	if metrics.Bytes == 0 && metrics.Lines == 0 {
		return "no output"
	}

	truncationMarker := ""
	if metrics.IsTruncated {
		truncationMarker = "+"
	}

	return strutil.JoinNonEmpty(fmt.Sprintf("%dL%s", metrics.Lines, truncationMarker), formatTokenEstimate(metrics))
}

func formatResourcesMetrics(metrics *tool.ToolCallMetrics) string {
	cpuTime := util.FormatCompactDuration(metrics.CPUTime)
	if cpuTime == noTimeAtAll {
		cpuTime = ""
	}

	peakMemory := ""
	if megabytes := metrics.PeakMemory / bytesPerMegabyte; megabytes > 0 {
		peakMemory = strconv.FormatUint(megabytes, 10) + "M"
	}

	return style.Subtle.Join(cpuTime, formatOutputMeasure(metrics), peakMemory)
}

func formatReadMetrics(metrics *tool.ToolCallMetrics) string {
	return style.Subtle.Join(strconv.FormatInt(metrics.Lines, 10)+"L", formatTokenEstimate(metrics))
}

func formatListMetrics(metrics *tool.ToolCallMetrics) string {
	return style.Subtle(strconv.FormatInt(metrics.Lines, 10) + "L")
}

func formatImageMetrics(metrics *tool.ToolCallMetrics) string {
	return style.Subtle(util.FormatEstimatedTokens(metrics.EstimatedTokens))
}

func formatWriteMetrics(metrics *tool.ToolCallMetrics) string {
	return style.Subtle.Join(strconv.FormatInt(metrics.Lines, 10)+"L", formatTokenEstimate(metrics))
}

func formatDiffMetrics(metrics *tool.ToolCallMetrics) string {
	return style.InsertedText("+%d", metrics.AddedLines) +
		style.Subtle(" ") + style.DeletedText("−%d", metrics.RemovedLines)
}

func formatSearchMetrics(metrics *tool.ToolCallMetrics) string {
	if metrics.Lines == 0 && !metrics.IsTruncated {
		return style.Subtle("no matches")
	}

	capMarker := ""
	if metrics.IsTruncated {
		capMarker = "+"
	}
	return style.Subtle.Join(fmt.Sprintf("%dL%s", metrics.Lines, capMarker), formatTokenEstimate(metrics))
}

func formatTokenEstimate(metrics *tool.ToolCallMetrics) string {
	const maximumHiddenTokenEstimate = 100

	returnedTokens := util.EstimateTokenCount(metrics.Bytes)
	isTotalSaid := metrics.TotalBytes > metrics.Bytes &&
		util.EstimateTokenCount(metrics.TotalBytes) > maximumHiddenTokenEstimate

	if returnedTokens <= maximumHiddenTokenEstimate && !isTotalSaid {
		return ""
	}

	returnedText := util.FormatEstimatedTokens(returnedTokens)
	if isTotalSaid {
		return returnedText + " of " + util.FormatEstimatedTokens(util.EstimateTokenCount(metrics.TotalBytes))
	}

	return returnedText
}
