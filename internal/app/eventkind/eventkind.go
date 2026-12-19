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
	agent.CacheRebuildEvent: {
		Title:               "Cache rebuild",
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
		Notices:        caps.ModeNotice,
		NoteKind:       agent.EnvironmentNote,
		Summary:        modeSummary,
		IsAccessChange: true,
	},
	caps.TaskStop: {
		Title:          "Task stopped",
		Part:           output.TaskPart,
		Notices:        one(caps.TaskStopNotice),
		NoteKind:       agent.TaskNote,
		IsAccessChange: true,
	},
	conditions.Change: {
		Title:                     "Conditions",
		Part:                      output.NoticePart,
		Notices:                   conditions.Notice,
		NoteKind:                  agent.EnvironmentNote,
		Summary:                   summary(conditions.Summary),
		IsUntranscribedUnlessSaid: true,
	},
	environment.Change: {
		Title:                     "Environment",
		Part:                      output.NoticePart,
		Notices:                   environment.Notice,
		ModelNotices:              environment.ModelNotice,
		NoteKind:                  agent.EnvironmentNote,
		Summary:                   summary(environment.Summary),
		IsAccessChange:            true,
		IsUntranscribedUnlessSaid: true,
	},
	toolset.AvailabilityChange: {
		Title:          "Tool availability",
		Part:           output.NoticePart,
		Notices:        toolset.AvailabilityNotice,
		NoteKind:       agent.EnvironmentNote,
		Summary:        summary(toolset.AvailabilitySummary),
		IsAccessChange: true,
	},
	pathgrant.Change: {
		Title:          "Path grant",
		Part:           output.NoticePart,
		Notices:        one(pathgrant.Notice),
		NoteKind:       agent.EnvironmentNote,
		Summary:        changeSummary(pathgrant.Summary, "changed "),
		IsAccessChange: true,
	},
	portgrant.ForwardChange: {
		Title:                  "Port forward",
		Part:                   output.NoticePart,
		Notices:                one(portgrant.ForwardNotice),
		NoteKind:               agent.EnvironmentNote,
		Summary:                changeSummary(portgrant.ForwardSummary, "changed port "),
		IsDrawnBesideOpenCalls: true,
		IsAccessChange:         true,
	},
	turn.HarnessPoke: {
		Title:    "Poke",
		Part:     output.NoticePart,
		Notices:  one(turn.PokeNotice),
		NoteKind: agent.PokeNote,
	},
	turn.TimePassage: {
		Title:    "Time passage",
		Part:     output.NoticePart,
		Notices:  one(turn.PassageNotice),
		NoteKind: agent.EnvironmentNote,
	},
	hostcommand.Ran: {
		Title:                  "Host command",
		Part:                   output.CommandPart,
		Notices:                one(hostcommand.Notice),
		NoteKind:               agent.HostCommandNote,
		IsDrawnBesideOpenCalls: true,
		IsSaidByThePerson:      true,
	},
	taskrecord.RunEnded: {
		Title:                  "Task run ended",
		Part:                   output.TaskPart,
		Notices:                one(taskrecord.EndedModelNotice),
		RecordedNotice:         taskrecord.EndedNotice,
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
		Notices:  one(taskrecord.EndedWithSessionNotice),
		NoteKind: agent.TaskNote,
	},
	subagentrecord.Started: {
		Title:          "Subagent started",
		Part:           output.NoticePart,
		Summary:        startedSummary,
		IsSubagentFact: true,
	},
	subagentrecord.Sent: {
		Title:          "Subagent message",
		Part:           output.NoticePart,
		Summary:        subagentSummary,
		IsSubagentFact: true,
	},
	subagentrecord.Received: {
		Title:          "Message from subagent",
		Part:           output.NoticePart,
		Summary:        subagentSummary,
		IsSubagentFact: true,
	},
	subagentrecord.Finished: {
		Title:          "Subagent finished",
		Part:           output.NoticePart,
		Summary:        finishedSummary,
		IsSubagentFact: true,
	},
	subagentrecord.ReportsDelivered: {
		Title:                  "Subagent reports",
		Part:                   output.SubagentPart,
		Notices:                reportNotices,
		NoteKind:               agent.SubagentNote,
		IsDrawnBesideOpenCalls: true,
	},
	subagentrecord.AccessWithdrawnStop: {
		Title:    "Subagents stopped",
		Part:     output.SubagentPart,
		Notices:  one(subagentrecord.AccessWithdrawnStopNotice),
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

func Notices(event agent.Event) ([]string, bool) {
	spec := Of(event.Kind)
	if !spec.IsNotice() {
		return nil, false
	}

	return spec.Notices(event)
}

func ModelNotices(event agent.Event) ([]string, bool) {
	if spec := Of(event.Kind); spec.ModelNotices != nil {
		return spec.ModelNotices(event)
	}

	return Notices(event)
}

func RecordedNotice(event agent.Event) (string, bool) {
	if spec := Of(event.Kind); spec.RecordedNotice != nil {
		return spec.RecordedNotice(event)
	}

	notices, areSaid := Notices(event)
	if !areSaid {
		return "", false
	}

	return strings.Join(notices, "\n"), true
}

func Summary(event agent.Event) []string {
	if spec := Of(event.Kind); spec.Summary != nil {
		return spec.Summary(event)
	}

	return nil
}

func one(notice func(agent.Event) (string, bool)) func(agent.Event) ([]string, bool) {
	return func(event agent.Event) ([]string, bool) {
		text, isSaid := notice(event)
		if !isSaid {
			return nil, false
		}

		return []string{text}, true
	}
}

func reportNotices(event agent.Event) ([]string, bool) {
	return []string{event.Text}, true
}

func summary(summarise func(agent.Event) (string, bool)) func(agent.Event) []string {
	return func(event agent.Event) []string {
		text, _ := summarise(event)
		return []string{text}
	}
}

func changeSummary(summarise func(agent.Event) (string, bool), prefix string) func(agent.Event) []string {
	return func(event agent.Event) []string {
		text, _ := summarise(event)
		return []string{text, prefixed(prefix, event.Name)}
	}
}

func modeSummary(event agent.Event) []string {
	flags, err := caps.FlagsBy(event)
	if err != nil {
		flags = ""
	}

	return []string{flags, prefixed("toggled ", event.Name)}
}

func startedSummary(event agent.Event) []string {
	origin, _ := subagentrecord.DecodeOrigin(event)
	return []string{subagentrecord.Title(event.Subagent, origin.Alias)}
}

func subagentSummary(event agent.Event) []string {
	return []string{event.Subagent}
}

func finishedSummary(event agent.Event) []string {
	return []string{event.Subagent, event.Name}
}

func retrySummary(event agent.Event) []string {
	return []string{"attempt " + strconv.Itoa(event.Attempt), prefixed("waited ", util.CompactDuration(event.Took))}
}

func prefixed(prefix string, value string) string {
	if value == "" {
		return ""
	}

	return prefix + value
}
