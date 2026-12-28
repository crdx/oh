package taskrecord

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/app/access"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
)

const (
	RunEnded         agent.Kind = "task_run_ended"
	Finished         agent.Kind = "task_run_finished"
	Listing          agent.Kind = "task_listing"
	EndedWithSession agent.Kind = "tasks_ended_with_session"
)

type Completion struct {
	Snapshot       tasks.Snapshot `json:"snapshot"`
	IsFinal        bool           `json:"is_final"`
	IsSilent       bool           `json:"silent,omitempty"`
	IsSessionEnded bool           `json:"ended_with_session,omitempty"`
}

func BuildEndedEvent(conclusion tasks.Conclusion) agent.Event {
	fact := Completion{
		Snapshot:       conclusion.Snapshot,
		IsFinal:        conclusion.IsFinal,
		IsSilent:       conclusion.IsSilent,
		IsSessionEnded: conclusion.IsSessionEnded,
	}
	payload, err := json.Marshal(fact)
	if err != nil {
		return agent.Event{}
	}
	return agent.Event{Kind: RunEnded, Name: conclusion.Snapshot.ID, State: payload}
}

func BuildFinishedEvent(conclusion tasks.Conclusion) agent.Event {
	event := BuildEndedEvent(conclusion)
	event.Kind = Finished
	return event
}

type runReference struct {
	name string
	run  int
}

func ListPendingNotices(events []agent.Event) []agent.Event {
	pendingCompletions := make(map[runReference]Completion)
	var order []runReference
	for _, event := range events {
		if event.Kind == Finished || event.Kind == RunEnded {
			var completion Completion
			if json.Unmarshal(event.State, &completion) != nil || completion.Snapshot.ID == "" {
				continue
			}
			reference := runReference{name: completion.Snapshot.ID, run: completion.Snapshot.Run}
			if event.Kind == RunEnded {
				delete(pendingCompletions, reference)
				continue
			}
			if completion.IsSilent && !completion.IsSessionEnded {
				continue
			}
			if _, isPending := pendingCompletions[reference]; !isPending {
				order = append(order, reference)
			}
			pendingCompletions[reference] = completion
			continue
		}
		var names []string
		if event.Kind == EndedWithSession && json.Unmarshal(event.State, &names) == nil {
			for reference, completion := range pendingCompletions {
				if completion.IsSessionEnded && slices.Contains(names, reference.name) {
					delete(pendingCompletions, reference)
				}
			}
		}
	}
	listing, isListingRecorded := FindLastRecorded(events)
	var notices []agent.Event
	var stoppedNames []string
	for _, reference := range order {
		completion, isPending := pendingCompletions[reference]
		isRemoved := isListingRecorded && !slices.ContainsFunc(listing, func(snapshot tasks.Snapshot) bool { return snapshot.ID == reference.name })
		if !isPending || isRemoved {
			continue
		}
		delete(pendingCompletions, reference)
		if completion.IsSessionEnded {
			if !slices.Contains(stoppedNames, reference.name) {
				stoppedNames = append(stoppedNames, reference.name)
			}
			continue
		}
		payload, err := json.Marshal(completion)
		if err == nil {
			notices = append(notices, agent.Event{Kind: RunEnded, Name: reference.name, State: payload})
		}
	}
	if len(stoppedNames) > 0 {
		notices = append(notices, BuildEndedWithSessionEvent(stoppedNames))
	}
	return notices
}

func CompletionOf(event agent.Event) (Completion, bool) {
	var fact Completion
	if event.Kind != RunEnded || json.Unmarshal(event.State, &fact) != nil || fact.Snapshot.ID == "" {
		return Completion{}, false
	}
	return fact, true
}

func FormatEndedNotice(event agent.Event) (string, bool) {
	return formatEndedNotice(event, false)
}

func FormatEndedModelNotice(event agent.Event) (string, bool) {
	return formatEndedNotice(event, true)
}

func formatEndedNotice(event agent.Event, includesApprovalWait bool) (string, bool) {
	fact, isEnded := CompletionOf(event)
	if !isEnded {
		return "", false
	}
	return fact.formatNotice(strings.TrimRight(fact.Snapshot.Output, "\n"), includesApprovalWait), true
}

func (self Completion) GetIntent() string {
	if self.Snapshot.Invocation == nil {
		return ""
	}
	var arguments struct {
		Intent string `json:"intent"`
	}
	if json.Unmarshal([]byte(self.Snapshot.Invocation.Arguments), &arguments) != nil {
		return ""
	}
	return tool.FormatIntent(strutil.Flatten(arguments.Intent))
}

func (self Completion) GetTimeTaken() (time.Duration, bool) {
	snapshot := self.Snapshot
	if snapshot.StartedAt.IsZero() || snapshot.EndedAt.IsZero() || snapshot.EndedAt.Before(snapshot.StartedAt) {
		return 0, false
	}
	return snapshot.MeasureActiveDuration(snapshot.EndedAt), true
}

func (self Completion) DescribeOutcome() []string {
	var outcome []string
	if self.Snapshot.Failure != "" {
		outcome = append(outcome, formatNoticeFailure(self.Snapshot.Failure))
	}
	return append(outcome, self.listAsides()...)
}

func (self Completion) listAsides() []string {
	var asides []string
	if !self.IsFinal {
		asides = append(asides, "respawning")
	}
	if self.Snapshot.IsRespawnLimitReached {
		asides = append(asides, tasks.FormatRespawnLimitReason())
	}
	return asides
}

func (self Completion) formatNotice(output string, includesApprovalWait bool) string {
	snapshot := self.Snapshot
	status := "Task " + markdown.FormatCodeSpan(snapshot.ID)
	if snapshot.ToolName != "" && !snapshot.HasGeneratedToolName() {
		status += " (" + markdown.FormatCodeSpan(snapshot.ToolName) + ")"
	}
	if snapshot.Run > 1 {
		status += fmt.Sprintf(" run %d", snapshot.Run)
	}
	status += " " + formatNoticeState(snapshot.State)
	if took, isTimed := self.GetTimeTaken(); isTimed {
		status += " after " + util.FormatDuration(took)
	}
	if includesApprovalWait && snapshot.QuestionWait >= 100*time.Millisecond {
		status = fmt.Sprintf(tr.TaskApprovalWait, status, util.FormatDuration(snapshot.QuestionWait))
	}
	if asides := self.listAsides(); len(asides) > 0 {
		status += "; " + strings.Join(asides, "; ")
	}
	if snapshot.Failure != "" {
		status += ": " + formatNoticeFailure(snapshot.Failure)
	}
	if output != "" {
		status += "\n\n" + markdown.FormatCodeBlock("", output)
	}
	return status
}

func formatNoticeState(state tasks.State) string {
	if state == tasks.Done {
		return "finished"
	}
	return state.FormatSpoken()
}

func formatNoticeFailure(failure string) string {
	if status, isExit := ParseExitStatus(failure); isExit {
		return "exited " + status
	}
	return failure
}

func ParseExitStatus(failure string) (string, bool) {
	for _, prefix := range []string{"the command exited with status ", "exit status "} {
		if status, isExit := strings.CutPrefix(failure, prefix); isExit {
			code, err := strconv.ParseUint(status, 10, 8)
			if err == nil {
				return strconv.FormatUint(code, 10), true
			}
		}
	}
	return "", false
}

func BuildListingEvent(snapshots []tasks.Snapshot) agent.Event {
	payload, err := json.Marshal(snapshots)
	if err != nil {
		return agent.Event{}
	}
	return agent.Event{Kind: Listing, State: payload}
}

func FindLastRecorded(events []agent.Event) ([]tasks.Snapshot, bool) {
	return access.FindLastRecorded(events, Listing, func(event agent.Event) ([]tasks.Snapshot, error) {
		var decodedSnapshots []tasks.Snapshot
		err := json.Unmarshal(event.State, &decodedSnapshots)
		return decodedSnapshots, err
	})
}

func BuildEndedWithSessionEvent(names []string) agent.Event {
	payload, err := json.Marshal(names)
	if err != nil {
		return agent.Event{}
	}
	return agent.Event{Kind: EndedWithSession, State: payload}
}

func FormatEndedWithSessionNotice(event agent.Event) (string, bool) {
	var names []string
	if event.Kind != EndedWithSession || json.Unmarshal(event.State, &names) != nil || len(names) == 0 {
		return "", false
	}
	formattedNames := make([]string, 0, len(names))
	for _, name := range names {
		formattedNames = append(formattedNames, markdown.FormatCodeSpan(name))
	}
	subject, pronoun, wasRunning := "Task "+formattedNames[0], "it", " was running"
	if len(formattedNames) > 1 {
		subject = "Tasks " + strings.Join(formattedNames[:len(formattedNames)-1], ", ") + " and " + formattedNames[len(formattedNames)-1]
		pronoun, wasRunning = "each", " were running"
	}
	restart := "Restart " + pronoun + " if still needed."
	if event.Name != "" {
		return subject + wasRunning + " in session " + markdown.FormatCodeSpan(event.Name) +
			" when this session was forked from it. " + restart, true
	}
	return "The session was closed and reopened after the last turn. " + subject + " stopped when it closed. " + restart, true
}
