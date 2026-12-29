package subagentrecord

import (
	"encoding/json"
	"strings"
	"time"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
)

const (
	Started             agent.Kind = "subagent_started"
	Sent                agent.Kind = "subagent_message_sent"
	Received            agent.Kind = "subagent_message_received"
	Finished            agent.Kind = "subagent_finished"
	ReportsDelivered    agent.Kind = "subagent_completion_submitted"
	AccessWithdrawnStop agent.Kind = "subagent_access_stop"
)

type State string

const (
	Running  State = "running"
	Done     State = "done"
	Failed   State = "failed"
	Stopping State = "stopping"
	Stopped  State = "stopped"
	Ended    State = "ended"
)

func (self State) IsLive() bool {
	return self == Running || self == Stopping
}

func (self State) GetStatus() agent.Status {
	switch self {
	case Done:
		return agent.SuccessStatus
	case Failed:
		return agent.ErrorStatus
	case Running, Stopping, Stopped, Ended:
		return agent.CancelledStatus
	}
	return agent.CancelledStatus
}

type Origin struct {
	Choice    model.Choice `json:"choice"`
	Label     string       `json:"label,omitempty"`
	Workspace string       `json:"workspace"`
	Intent    string       `json:"intent,omitempty"`
	Alias     string       `json:"alias,omitempty"`
}

func BuildStartedEvent(name string, sessionID string, task string, origin Origin) agent.Event {
	encodedOrigin, err := json.Marshal(origin)
	if err != nil {
		return agent.Event{}
	}
	return agent.Event{Kind: Started, Subagent: name, ID: sessionID, Text: task, State: encodedOrigin}
}

func DecodeOrigin(event agent.Event) (Origin, bool) {
	var origin Origin
	if event.Kind != Started || json.Unmarshal(event.State, &origin) != nil {
		return Origin{}, false
	}
	return origin, true
}

func BuildSentEvent(name string, message string) agent.Event {
	return agent.Event{Kind: Sent, Subagent: name, Text: message}
}

func BuildReceivedEvent(name string, message string) agent.Event {
	return agent.Event{Kind: Received, Subagent: name, Text: message}
}

func FormatTitle(name string, alias string) string {
	if alias == "" {
		return name
	}
	return name + " (" + alias + ")"
}

func FormatShortTitle(name string, alias string) string {
	animal, _ := session.ParseAnimal(name)
	return FormatTitle(animal, alias)
}

func FormatMessageHeading(title string) string {
	return "Subagent " + title + " interjects:"
}

type Outcome struct {
	Usage     *agent.Usage  `json:"usage,omitempty"`
	Spend     *float64      `json:"spend,omitempty"`
	TimeTaken time.Duration `json:"time_taken,omitempty"`
}

func BuildFinishedEvent(name string, state State, answer string, failure *agent.Failure, outcome Outcome) agent.Event {
	encodedOutcome, err := json.Marshal(outcome)
	if err != nil {
		return agent.Event{}
	}
	return agent.Event{Kind: Finished, Subagent: name, Name: string(state), Text: answer, Failure: failure, Status: state.GetStatus(), State: encodedOutcome}
}

func UsageOf(event agent.Event) *agent.Usage {
	return outcomeOf(event).Usage
}

func SpendOf(event agent.Event) *float64 {
	return outcomeOf(event).Spend
}

func TimeTakenOf(event agent.Event) time.Duration {
	return outcomeOf(event).TimeTaken
}

func outcomeOf(event agent.Event) Outcome {
	var outcome Outcome
	if event.Kind != Finished || json.Unmarshal(event.State, &outcome) != nil {
		return Outcome{}
	}
	return outcome
}

func BuildFailure(message string) *agent.Failure {
	return &agent.Failure{Kind: agent.GenericFailure, Message: message}
}

func FailureOf(event agent.Event) string {
	if event.Failure == nil {
		return ""
	}
	return event.Failure.FormatText()
}

func AddUsage(total *agent.Usage, usage agent.Usage) {
	total.InputTokens += usage.InputTokens
	total.OutputTokens += usage.OutputTokens
	if usage.Cache == nil {
		return
	}
	if total.Cache == nil {
		total.Cache = &agent.CacheUsage{}
	}
	total.Cache.ReadTokens += usage.Cache.ReadTokens
	total.Cache.WriteTokens += usage.Cache.WriteTokens
	total.Cache.HourWriteTokens += usage.Cache.HourWriteTokens
}

func IsCounted(event agent.Event) bool {
	return event.Usage != nil
}

func BuildAccessWithdrawnStopEvent(names []string, withdrawnCaps caps.Set) agent.Event {
	encodedFlag, err := json.Marshal(withdrawnCaps.GetFlag())
	if err != nil {
		return agent.Event{}
	}
	return agent.Event{Kind: AccessWithdrawnStop, Name: strings.Join(names, ","), State: encodedFlag}
}

func FormatAccessWithdrawnStopNotice(event agent.Event) (string, bool) {
	return FormatAccessWithdrawnStopNoticeTitled(event, func(name string) string { return name })
}

func FormatAccessWithdrawnStopNoticeTitled(event agent.Event, titleOf func(string) string) (string, bool) {
	if event.Kind != AccessWithdrawnStop || event.Name == "" {
		return "", false
	}
	var flag string
	if err := json.Unmarshal(event.State, &flag); err != nil {
		return "", false
	}
	withdrawnCaps, isKnown := caps.FindByFlag(flag)
	reason := FormatWithdrawal(withdrawnCaps)
	if !isKnown || reason == "" {
		return "", false
	}
	var titles []string
	for name := range strings.SplitSeq(event.Name, ",") {
		titles = append(titles, titleOf(name))
	}
	return formatNamedSubagents(titles) + " stopped (" + reason + ").", true
}

func FormatWithdrawal(withdrawnCaps caps.Set) string {
	switch {
	case withdrawnCaps.Has(caps.Subagents):
		return "subagents withdrawn"
	case withdrawnCaps.Has(caps.Shell):
		return "shell execution withdrawn"
	default:
		return ""
	}
}

func FormatCompletionHeading(titles []string) string {
	return formatNamedSubagents(titles) + " finished:"
}

func formatNamedSubagents(titles []string) string {
	if len(titles) > 1 {
		return "Subagents " + strings.Join(titles, ", ")
	}
	return "Subagent " + strings.Join(titles, "")
}

type Report struct {
	Name      string        `json:"name"`
	State     State         `json:"state,omitempty"`
	Answer    string        `json:"answer,omitempty"`
	Failure   string        `json:"failure,omitempty"`
	Message   string        `json:"message,omitempty"`
	TimeTaken time.Duration `json:"time_taken,omitempty"`
}

type delivery struct {
	Reports []Report `json:"reports"`
}

func BuildDeliveryEvent(names []string, text string, reports []Report) agent.Event {
	encodedDelivery, err := json.Marshal(delivery{Reports: reports})
	if err != nil {
		return agent.Event{}
	}
	return agent.Event{Kind: ReportsDelivered, Name: strings.Join(names, ","), Text: text, State: encodedDelivery}
}

func ReportsOf(event agent.Event) ([]Report, bool) {
	var record delivery
	if event.Kind != ReportsDelivered || json.Unmarshal(event.State, &record) != nil || len(record.Reports) == 0 {
		return nil, false
	}
	return record.Reports, true
}

func (self Report) IsMessage() bool {
	return self.State == ""
}
