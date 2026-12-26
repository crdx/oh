package usage

import (
	"fmt"
	"strings"
	"time"

	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/ui/style"
)

const (
	gaugeWidth = 16
	paceWidth  = 1

	fillMark    = "█"
	trackMark   = "░"
	tickMark    = "┃"
	freshMark   = "●"
	waitingMark = "⧗"
	silentMark  = "○"
	failureMark = "✖"
	aheadMark   = "▲"
	behindMark  = "▼"
	evenMark    = "▪"
	limitedMark = "⊘"

	idleLabel    = "idle"
	staleLabel   = "stale"
	limitedLabel = "limited"
)

func Render(report Report, now time.Time, gauges *Gauges) string {
	sections := make([]string, 0, len(report.Providers))

	labelWidth := 0
	for _, provider := range report.Providers {
		for _, limit := range provider.Limits {
			labelWidth = max(labelWidth, style.MeasureWidth(limit.Label))
		}
	}

	for _, provider := range report.Providers {
		if provider.Status == StatusOK && len(provider.Limits) == 0 {
			continue
		}

		sections = append(sections, renderProvider(provider, now, labelWidth, gauges))
	}

	if len(sections) == 0 {
		return style.Dim("no usage to report") + "\n"
	}

	return strings.Join(sections, "\n\n") + "\n"
}

func renderProvider(provider Snapshot, now time.Time, labelWidth int, gauges *Gauges) string {
	lines := []string{renderHeader(provider, now)}

	for _, limit := range provider.Limits {
		pace := paceOf(limit)

		parts := []string{
			style.Normal(pad(limit.Label, labelWidth)),
			GetPaceStyle(pace)(fmt.Sprintf("%3d%%", limit.UsedPercent)),
			gauges.Draw(limit.UsedPercent, limit.ExpectedPercent, pace, gaugeWidth),
		}

		state := limit.ResolveState(now)
		reset := renderReset(limit, now)

		switch {
		case state == StateStale:
			parts = append(parts, pad("", paceWidth), reset)
		case reset != "":
			parts = append(parts, GetPaceStyle(pace)(pad(getPaceMark(limit, state), paceWidth)), reset)
		default:
			if mark := getPaceMark(limit, state); mark != "" {
				parts = append(parts, GetPaceStyle(pace)(mark))
			}
		}

		lines = append(lines, strings.Join(parts, " "))
	}

	return strings.Join(lines, "\n")
}

func renderHeader(provider Snapshot, now time.Time) string {
	name := style.Info(provider.Provider.Label)

	if provider.Status == StatusFailed {
		return style.Failure(failureMark) + " " + name + " " + style.Dim(provider.Message)
	}

	if provider.Status != StatusOK {
		return style.Dim(silentMark) + " " + name + " " + style.Dim(provider.Message)
	}

	age, isMeasured := ageOf(provider, now)
	if !isMeasured {
		return style.Dim(freshMark) + " " + name
	}

	mark, appearance, isAgeWorthSaying := describeFreshness(age, provider)
	if !isAgeWorthSaying {
		return appearance(mark) + " " + name
	}

	return appearance(mark) + " " + name + " " + style.Normal(util.FormatCoarseDuration(age))
}

func ageOf(provider Snapshot, now time.Time) (time.Duration, bool) {
	measuredAt, isMeasured := provider.ParseMeasuredTime()
	if !isMeasured {
		return 0, false
	}

	return max(0, now.Sub(measuredAt)), true
}

func describeFreshness(age time.Duration, provider Snapshot) (string, style.Style, bool) {
	return GetFreshnessMark(provider.ResolveFreshness(age))
}

func GetFreshnessMark(freshness string) (string, style.Style, bool) {
	switch freshness {
	case FreshnessDue:
		return freshMark, style.Change, true
	case FreshnessStale:
		return freshMark, style.Failure, true
	case FreshnessWaiting:
		return waitingMark, style.Change, true
	default:
		return freshMark, style.Success, false
	}
}

func renderBlockGauge(usedPercent int, expectedPercent *int, pace Pace, cells int) string {
	fillCells := usedPercent * cells / percentCeiling

	tickColumn := -1
	if expectedPercent != nil {
		tickColumn = min(cells-1, *expectedPercent*cells/percentCeiling)
	}

	var gauge strings.Builder
	var run strings.Builder

	runStyle := style.Dim

	for column := range cells {
		mark, cellStyle := trackMark, style.Dim

		switch {
		case column == tickColumn:
			mark = tickMark
		case column < fillCells:
			mark, cellStyle = fillMark, GetPaceStyle(pace)
		}

		if run.Len() > 0 && !isSameStyle(cellStyle, runStyle) {
			gauge.WriteString(runStyle(run.String()))
			run.Reset()
		}

		runStyle = cellStyle
		run.WriteString(mark)
	}

	gauge.WriteString(runStyle(run.String()))

	return gauge.String()
}

func renderReset(limit Limit, now time.Time) string {
	switch limit.ResolveState(now) {
	case StateLimited:
		if resetsAt, hasReset := limit.ParseResetTime(); hasReset {
			return formatCountdown(resetsAt.Sub(now))
		}

		return style.Failure(limitedLabel)
	case StateIdle:
		return style.Dim(idleLabel)
	case StateStale:
		return style.Dim(staleLabel)
	case StateUnknown:
		return ""
	}

	resetsAt, hasReset := limit.ParseResetTime()
	if !hasReset {
		return ""
	}

	return formatCountdown(resetsAt.Sub(now))
}

func formatCountdown(remainingTime time.Duration) string {
	switch {
	case remainingTime >= dayLength:
		return formatSpans(remainingTime/dayLength, "d", int(remainingTime.Hours())%24, "h")
	case remainingTime >= time.Hour:
		return formatSpans(time.Duration(remainingTime.Hours()), "h", int(remainingTime.Minutes())%60, "m")
	case remainingTime >= time.Minute:
		return formatSpans(time.Duration(remainingTime.Minutes()), "m", int(remainingTime.Seconds())%60, "s")
	default:
		return style.Normal(fmt.Sprintf("%ds", int(remainingTime.Seconds())))
	}
}

func formatSpans(major time.Duration, majorUnit string, minor int, minorUnit string) string {
	return style.Normal(fmt.Sprintf("%d%s", major, majorUnit)) + " " +
		style.Dim(fmt.Sprintf("%d%s", minor, minorUnit))
}

func getPaceMark(limit Limit, state string) string {
	if state == StateLimited {
		return limitedMark
	}

	if limit.ExpectedPercent == nil {
		return ""
	}

	delta := limit.UsedPercent - *limit.ExpectedPercent

	switch {
	case delta > 0:
		return aheadMark
	case delta < 0:
		return behindMark
	default:
		return evenMark
	}
}

func isSameStyle(left style.Style, right style.Style) bool {
	const marker = "\x00"

	return left(marker) == right(marker)
}

func pad(text string, cells int) string {
	if gap := cells - style.MeasureWidth(text); gap > 0 {
		return text + strings.Repeat(" ", gap)
	}

	return text
}
