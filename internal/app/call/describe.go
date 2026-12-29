package call

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/ui/style"
)

type ToolLookup func(string) (tool.Tool, bool)

func Summarise(event agent.Event, shouldShowOutput bool) string {
	if event.Status == agent.InfoStatus && event.Task != "" {
		if event.Run > 1 {
			return fmt.Sprintf(tr.BackgroundedRun, event.Task, event.Run)
		}
		return fmt.Sprintf(tr.Backgrounded, event.Task)
	}
	if event.Status != agent.SuccessStatus && event.Reason != "" {
		return event.Reason
	}
	if event.Status != agent.SuccessStatus || shouldShowOutput {
		return event.Text
	}

	return ""
}

func FormatResultMeasurements(event agent.Event, doesReportStatus bool) string {
	if event.Metrics == nil {
		return ""
	}
	isFailure := event.Status != agent.SuccessStatus
	if (doesReportStatus || isFailure) && event.Metrics.Kind == tool.MetricOutput {
		return ""
	}
	return FormatMeasurements(event.Metrics)
}

func Describe(event agent.Event, getTool ToolLookup, workspace *work.Space) agent.FallbackRendering {
	rendering, _ := describe(event, getTool, workspace)
	return rendering
}

func describe(
	event agent.Event,
	getTool ToolLookup,
	workspace *work.Space,
) (agent.FallbackRendering, time.Duration) {
	rendering := event.FallbackRendering
	calledTool, isKnown := findTool(getTool, event.Name)
	if !isKnown {
		return makePlain(shortenPaths(rendering, workspace)), 0
	}

	rendering, timeLimit := describeKnownTool(event, rendering, calledTool)
	return makePlain(shortenPaths(rendering, workspace)), timeLimit
}

func findTool(getTool ToolLookup, name string) (tool.Tool, bool) {
	if getTool == nil {
		return nil, false
	}
	return getTool(name)
}

func describeKnownTool(
	event agent.Event,
	rendering agent.FallbackRendering,
	calledTool tool.Tool,
) (agent.FallbackRendering, time.Duration) {
	rendering.MarksSuccess = tool.MarksSuccess(calledTool)
	parsedToolCall, err := calledTool.Parse(event.Arguments)
	if err == nil {
		rendering.Describe(parsedToolCall)
		return rendering, parsedToolCall.GetTimeLimit()
	}

	fallback, argumentsWereDecoded := calledTool.Render(event.Arguments)
	rendering.SetRendering(fallback)
	if !argumentsWereDecoded || !fallback.HasArguments() {
		rendering.Subject = tool.DescribeUnparsedArguments(calledTool, event.Arguments)
	}
	return rendering, 0
}

func makePlain(rendering agent.FallbackRendering) agent.FallbackRendering {
	primary := makeCallRenderingPrintable(tool.CallRendering{
		Subject:   rendering.Subject,
		Qualifier: rendering.Note,
		Emphasis:  rendering.Emphasis,
	})
	rendering.Subject = primary.Subject
	rendering.Note = primary.Qualifier
	rendering.Emphasis = primary.Emphasis
	rendering.Intent = strings.Join(strings.Fields(strutil.MakePrintable(rendering.Intent)), " ")
	rendering.Continuation = slices.Clone(rendering.Continuation)
	for i := range rendering.Continuation {
		rendering.Continuation[i] = makeCallRenderingPrintable(rendering.Continuation[i])
	}

	return rendering
}

func makeCallRenderingPrintable(rendering tool.CallRendering) tool.CallRendering {
	rendering.Subject = strings.TrimSpace(strutil.MakePrintable(rendering.Subject))
	rendering.Qualifier = strings.TrimSpace(strutil.MakePrintable(rendering.Qualifier))
	return rendering
}

func BuildLabel(event agent.Event, getTool ToolLookup, workspace *work.Space) Label {
	rendering, timeLimit := describe(event, getTool, workspace)
	return assembleLabel(event.Name, rendering, timeLimit)
}

func assembleLabel(name string, rendering agent.FallbackRendering, timeLimit time.Duration) Label {
	renderingKind := rendering.RenderingKind
	if renderingKind == "" {
		renderingKind = name
	}
	label := getLabel(tool.CallRendering{
		Kind:       renderingKind,
		Subject:    rendering.Subject,
		Qualifier:  rendering.Note,
		PathLine:   rendering.PathLine,
		Emphasis:   rendering.Emphasis,
		ShowOutput: rendering.ShowOutput,
	}, name)
	label.TimeLimit = timeLimit
	label.ModelIntent = rendering.Intent
	label.StockIntent = findStockIntent(renderingKind, name, rendering.Subject)
	label.Mentions = slices.Clone(rendering.Mentions)
	label.MarksSuccess = rendering.MarksSuccess
	label.ReportsStatus = rendering.ReportsStatus
	label.lineRange = rendering.PathLine
	label.Continuation = make([]Label, 0, len(rendering.Continuation))
	for _, part := range rendering.Continuation {
		label.Continuation = append(label.Continuation, getLabel(part, part.Kind))
	}

	return label
}

func BuildLabelForRendering(rendering tool.CallRendering) Label {
	label := getLabel(rendering, rendering.Kind)
	label.lineRange = rendering.PathLine
	return label
}

func getLabel(rendering tool.CallRendering, fallbackName string) Label {
	name, nameStyle, focusStyle := style.ResolveToolCallAppearance(rendering.Kind, fallbackName)
	return Label{
		Name:       name,
		Subject:    rendering.Subject,
		Emphasis:   rendering.Emphasis,
		Qualifier:  rendering.Qualifier,
		NameStyle:  nameStyle,
		FocusStyle: focusStyle,
		ShowOutput: rendering.ShowOutput,
	}
}
