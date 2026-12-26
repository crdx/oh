package eventkind

import (
	"strconv"
	"strings"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/conditions"
	"crdx.org/oh/internal/app/environment"
	"crdx.org/oh/internal/app/hostcommand"
	"crdx.org/oh/internal/app/metrics"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/internal/app/turn"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
)

type Spec struct {
	Title                     string
	Region                    string
	Part                      output.ViewPart
	IsAlwaysShown             bool
	Notices                   func(agent.Event) ([]string, bool)
	RecordedNotice            func(agent.Event) (string, bool)
	ModelNotices              func(agent.Event) ([]string, bool)
	NoteKind                  agent.NoteKind
	Summary                   func(agent.Event) []string
	IsDrawnBesideOpenCalls    bool
	IsAccessChange            bool
	IsSubagentFact            bool
	IsRecordOnly              bool
	IsUntranscribed           bool
	IsUntranscribedUnlessSaid bool
	IsSaidByThePerson         bool
	IsUndoneWithTheTurn       bool
}

func (self Spec) IsNotice() bool {
	return self.Notices != nil
}

var specs = map[agent.Kind]Spec{
	agent.StartupEvent: {
		Title:         "Startup",
		Region:        "banner",
		IsAlwaysShown: true,
	},
	agent.UserMessageEvent: {
		Title:             "User",
		Region:            "user",
		Part:              output.UserPart,
		IsSaidByThePerson: true,
	},
	agent.SilentTurnEvent: {
		Title: "Silent turn",
		Part:  output.FailurePart,
	},
	agent.PrefixRewriteEvent: {
		Title:               "Prefix rewrite",
		Part:                output.NoticePart,
		IsUndoneWithTheTurn: true,
	},
	agent.ModelReasoningEvent: {
		Title:               "Reasoning",
		Region:              "reasoning",
		Part:                output.ReasoningPart,
		IsUntranscribed:     true,
		IsUndoneWithTheTurn: true,
	},
	agent.ModelMessageEvent: {
		Title:               "Assistant",
		Region:              "answer",
		Part:                output.AnswerPart,
		IsUndoneWithTheTurn: true,
	},
	agent.ToolCallRequestEvent: {
		Title: "Tool call",
		Part:  output.ToolPart,
	},
	agent.ToolCallResultEvent: {
		Title: "Tool result",
		Part:  output.ToolPart,
	},
	agent.StateChangeEvent: {
		Part:            output.NoticePart,
		IsUntranscribed: true,
	},
	agent.InterruptionEvent: {
		Title:  "Interrupted",
		Region: "interruption",
		Part:   output.FailurePart,
	},
	agent.RetryingEvent: {
		Title:               "Retrying",
		Region:              "retry",
		Part:                output.NoticePart,
		Summary:             retrySummary,
		IsUndoneWithTheTurn: true,
	},
	agent.FailureEvent: {
		Title:               "Failure",
		Region:              "failure",
		Part:                output.FailurePart,
		IsUndoneWithTheTurn: true,
	},
	caps.ModeChange: {
		Title:          "Mode",
		Part:           output.NoticePart,
		Notices:        caps.FormatModeNotices,
		NoteKind:       agent.EnvironmentNote,
		Summary:        summariseMode,
		IsAccessChange: true,
	},
	caps.TaskStop: {
		Title:          "Task stopped",
		Part:           output.TaskPart,
		Notices:        wrapNotice(caps.FormatTaskStopNotice),
		NoteKind:       agent.TaskNote,
		IsAccessChange: true,
	},
	conditions.Change: {
		Title:                     "Conditions",
		Part:                      output.NoticePart,
		Notices:                   conditions.FormatNotices,
		NoteKind:                  agent.EnvironmentNote,
		Summary:                   wrapSummary(conditions.Summarise),
		IsUntranscribedUnlessSaid: true,
	},
	environment.Change: {
		Title:                     "Environment",
		Part:                      output.NoticePart,
		Notices:                   environment.FormatNotices,
		ModelNotices:              environment.FormatModelNotices,
		NoteKind:                  agent.EnvironmentNote,
		Summary:                   wrapSummary(environment.Summarise),
		IsAccessChange:            true,
		IsUntranscribedUnlessSaid: true,
	},
	toolset.AvailabilityChange: {
		Title:          "Tool availability",
		Part:           output.NoticePart,
		Notices:        toolset.FormatAvailabilityNotices,
		NoteKind:       agent.EnvironmentNote,
		Summary:        wrapSummary(toolset.SummariseAvailability),
		IsAccessChange: true,
	},
	pathgrant.Change: {
		Title:          "Path grant",
		Part:           output.NoticePart,
		Notices:        wrapNotice(pathgrant.FormatNotice),
		NoteKind:       agent.EnvironmentNote,
		Summary:        wrapChangeSummary(pathgrant.Summarise, "changed "),
		IsAccessChange: true,
	},
	portgrant.ForwardChange: {
		Title:                  "Port forward",
		Part:                   output.NoticePart,
		Notices:                wrapNotice(portgrant.FormatForwardNotice),
		NoteKind:               agent.EnvironmentNote,
		Summary:                wrapChangeSummary(portgrant.ForwardSummary, "changed port "),
		IsDrawnBesideOpenCalls: true,
		IsAccessChange:         true,
	},
	turn.ContinueRequest: {
		Title:    "Continue request",
		Part:     output.NoticePart,
		Notices:  wrapNotice(turn.FormatContinueNotice),
		NoteKind: agent.ContinueNote,
	},
	turn.TimePassage: {
		Title:    "Time passage",
		Part:     output.NoticePart,
		Notices:  wrapNotice(turn.FormatPassageNotice),
		NoteKind: agent.EnvironmentNote,
	},
	hostcommand.Ran: {
		Title:                  "Host command",
		Part:                   output.CommandPart,
		Notices:                wrapNotice(hostcommand.FormatNotice),
		NoteKind:               agent.HostCommandNote,
		IsDrawnBesideOpenCalls: true,
		IsSaidByThePerson:      true,
	},
	taskrecord.RunEnded: {
		Title:                  "Task run ended",
		Part:                   output.TaskPart,
		Notices:                wrapNotice(taskrecord.FormatEndedModelNotice),
		RecordedNotice:         taskrecord.FormatEndedNotice,
		NoteKind:               agent.TaskNote,
		IsDrawnBesideOpenCalls: true,
	},
	taskrecord.Finished: {
		Part:            output.NoticePart,
		IsRecordOnly:    true,
		IsUntranscribed: true,
	},
	taskrecord.Listing: {
		Part:            output.NoticePart,
		IsRecordOnly:    true,
		IsUntranscribed: true,
	},
	taskrecord.EndedWithSession: {
		Title:    "Tasks ended with the session",
		Part:     output.TaskPart,
		Notices:  wrapNotice(taskrecord.FormatEndedWithSessionNotice),
		NoteKind: agent.TaskNote,
	},
	subagentrecord.Started: {
		Title:          "Subagent started",
		Part:           output.NoticePart,
		Summary:        summariseStarted,
		IsSubagentFact: true,
	},
	subagentrecord.Sent: {
		Title:          "Subagent message",
		Part:           output.NoticePart,
		Summary:        summariseSubagent,
		IsSubagentFact: true,
	},
	subagentrecord.Received: {
		Title:          "Message from subagent",
		Part:           output.NoticePart,
		Summary:        summariseSubagent,
		IsSubagentFact: true,
	},
	subagentrecord.Finished: {
		Title:          "Subagent finished",
		Part:           output.NoticePart,
		Summary:        summariseFinished,
		IsSubagentFact: true,
	},
	subagentrecord.ReportsDelivered: {
		Title:                  "Subagent reports",
		Part:                   output.SubagentPart,
		Notices:                formatReportNotices,
		NoteKind:               agent.SubagentNote,
		IsDrawnBesideOpenCalls: true,
	},
	subagentrecord.AccessWithdrawnStop: {
		Title:    "Subagents stopped",
		Part:     output.SubagentPart,
		Notices:  wrapNotice(subagentrecord.FormatAccessWithdrawnStopNotice),
		NoteKind: agent.SubagentNote,
	},
	metrics.RequestCompressionRejected: {
		Part:            output.NoticePart,
		IsUntranscribed: true,
	},
}

func Of(kind agent.Kind) Spec {
	spec, isKnown := specs[kind]
	if !isKnown {
		spec.Part = output.NoticePart
	}
	if spec.Title == "" {
		spec.Title = string(kind)
	}
	if spec.Region == "" {
		spec.Region = string(kind)
	}

	return spec
}

func FormatNotices(event agent.Event) ([]string, bool) {
	spec := Of(event.Kind)
	if !spec.IsNotice() {
		return nil, false
	}

	return spec.Notices(event)
}

func FormatModelNotices(event agent.Event) ([]string, bool) {
	if spec := Of(event.Kind); spec.ModelNotices != nil {
		return spec.ModelNotices(event)
	}

	return FormatNotices(event)
}

func FormatRecordedNotice(event agent.Event) (string, bool) {
	if spec := Of(event.Kind); spec.RecordedNotice != nil {
		return spec.RecordedNotice(event)
	}

	notices, areSaid := FormatNotices(event)
	if !areSaid {
		return "", false
	}

	return strings.Join(notices, "\n"), true
}

func Summarise(event agent.Event) []string {
	if spec := Of(event.Kind); spec.Summary != nil {
		return spec.Summary(event)
	}

	return nil
}

func wrapNotice(notice func(agent.Event) (string, bool)) func(agent.Event) ([]string, bool) {
	return func(event agent.Event) ([]string, bool) {
		text, isSaid := notice(event)
		if !isSaid {
			return nil, false
		}

		return []string{text}, true
	}
}

func formatReportNotices(event agent.Event) ([]string, bool) {
	return []string{event.Text}, true
}

func wrapSummary(summarise func(agent.Event) (string, bool)) func(agent.Event) []string {
	return func(event agent.Event) []string {
		text, _ := summarise(event)
		return []string{text}
	}
}

func wrapChangeSummary(summarise func(agent.Event) (string, bool), prefix string) func(agent.Event) []string {
	return func(event agent.Event) []string {
		text, _ := summarise(event)
		return []string{text, addPrefix(prefix, event.Name)}
	}
}

func summariseMode(event agent.Event) []string {
	flags, err := caps.DecodeFlags(event)
	if err != nil {
		flags = ""
	}

	return []string{flags, addPrefix("toggled ", event.Name)}
}

func summariseStarted(event agent.Event) []string {
	origin, _ := subagentrecord.DecodeOrigin(event)
	return []string{subagentrecord.FormatTitle(event.Subagent, origin.Alias)}
}

func summariseSubagent(event agent.Event) []string {
	return []string{event.Subagent}
}

func summariseFinished(event agent.Event) []string {
	return []string{event.Subagent, event.Name}
}

func retrySummary(event agent.Event) []string {
	return []string{"attempt " + strconv.Itoa(event.Attempt), addPrefix("waited ", util.FormatCompactDuration(event.Took))}
}

func addPrefix(prefix string, value string) string {
	if value == "" {
		return ""
	}

	return prefix + value
}
