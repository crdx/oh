package call

import (
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/bash"
	"crdx.org/oh/pkg/toolbox/task"
	"crdx.org/oh/pkg/ui/style"
)

type ToolLookup func(string) (tool.Tool, bool)

func Summary(event agent.Event, shouldShowOutput bool) string {
	if event.Status != agent.SuccessStatus && event.Reason != "" {
		return event.Reason
	}
	if event.Status != agent.SuccessStatus || shouldShowOutput {
		return event.Text
	}

	return ""
}

func ResultMeasurements(event agent.Event, doesReportStatus bool) string {
	if event.Metrics == nil {
		return ""
	}
	isFailure := event.Status != agent.SuccessStatus
	if (doesReportStatus || isFailure) && event.Metrics.Kind == tool.MetricOutput {
		return ""
	}
	return Measurements(event.Metrics)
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
		return plain(shortenPaths(rendering, workspace)), 0
	}

	rendering, timeLimit := describeKnownTool(event, rendering, calledTool)
	return plain(shortenPaths(rendering, workspace)), timeLimit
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
	rendering.ReadOnly = calledTool.ReadOnly()
	rendering.MarksSuccess = tool.MarksSuccess(calledTool)
	parsedToolCall, err := calledTool.Parse(event.Arguments)
	if err == nil {
		rendering.Describe(parsedToolCall)
		return rendering, parsedToolCall.TimeLimit()
	}

	fallback, argumentsWereDecoded := calledTool.Render(event.Arguments)
	rendering.SetRendering(fallback)
	if !argumentsWereDecoded || !fallback.HasArguments() {
		rendering.Subject = tool.DescribeUnparsedArguments(calledTool, event.Arguments)
	}
	return rendering, 0
}

func plain(rendering agent.FallbackRendering) agent.FallbackRendering {
	primary := printableCallRendering(tool.CallRendering{
		Subject:   rendering.Subject,
		Qualifier: rendering.Note,
		Emphasis:  rendering.Emphasis,
	})
	rendering.Subject = primary.Subject
	rendering.Note = primary.Qualifier
	rendering.Emphasis = primary.Emphasis
	rendering.Intent = strings.Join(strings.Fields(strutil.Printable(rendering.Intent)), " ")
	rendering.Continuation = slices.Clone(rendering.Continuation)
	for i := range rendering.Continuation {
		rendering.Continuation[i] = printableCallRendering(rendering.Continuation[i])
	}

	return rendering
}

func printableCallRendering(rendering tool.CallRendering) tool.CallRendering {
	rendering.Subject = strings.TrimSpace(strutil.Printable(rendering.Subject))
	rendering.Qualifier = strings.TrimSpace(strutil.Printable(rendering.Qualifier))
	return rendering
}

func LabelFor(event agent.Event, getTool ToolLookup, workspace *work.Space) Label {
	rendering, timeLimit := describe(event, getTool, workspace)
	return labelFrom(event.Name, rendering, timeLimit)
}

func labelFrom(name string, rendering agent.FallbackRendering, timeLimit time.Duration) Label {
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
	}, name, rendering.ReadOnly)
	label.TimeLimit = timeLimit
	label.Intent = rendering.Intent
	label.IntentLeads = intentLeads(rendering.RenderingKind)
	label.Mentions = slices.Clone(rendering.Mentions)
	label.MarksSuccess = rendering.MarksSuccess
	label.ReportsStatus = rendering.ReportsStatus
	label.lineRange = rendering.PathLine
	label.Continuation = make([]Label, 0, len(rendering.Continuation))
	for _, part := range rendering.Continuation {
		label.Continuation = append(label.Continuation, getLabel(part, part.Kind, false))
	}

	return label
}

func LabelForRendering(rendering tool.CallRendering) Label {
	label := getLabel(rendering, rendering.Kind, false)
	label.lineRange = rendering.PathLine
	return label
}

func intentLeads(renderingKind string) bool {
	switch {
	case renderingKind == "":
		return true
	case bash.IsRenderingKind(renderingKind):
		return true
	case task.IsRenderingKind(renderingKind):
		return true
	default:
		return false
	}
}

func getLabel(rendering tool.CallRendering, fallbackName string, isReadOnly bool) Label {
	name, nameStyle, focusStyle := style.ToolCallAppearance(rendering.Kind, fallbackName, isReadOnly)
	return Label{
		Name:       name,
		Subject:    rendering.Subject,
		Emphasis:   rendering.Emphasis,
		Qualifier:  rendering.Qualifier,
		ReadOnly:   isReadOnly,
		NameStyle:  nameStyle,
		FocusStyle: focusStyle,
		ShowOutput: rendering.ShowOutput,
	}
}

func ToolMark(kind string) (string, style.Style) {
	name, nameStyle, _ := style.ToolCallAppearance(kind, "", false)
	return name, nameStyle
}
