package taskrecord

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/app/access"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/width"
	"crdx.org/oh/internal/state"
	"crdx.org/oh/internal/toolresult"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/tasks"
)

const (
	currentResultsName = "task-results.json"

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

func EndedEvent(conclusion tasks.Conclusion) agent.Event {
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

func FinishedEvent(conclusion tasks.Conclusion) agent.Event {
	event := EndedEvent(conclusion)
	event.Kind = Finished
	return event
}

type runReference struct {
	name string
	run  int
}

func PendingNotices(events []agent.Event) []agent.Event {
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
	listing, isListingRecorded := LastRecorded(events)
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
		notices = append(notices, EndedWithSessionEvent(stoppedNames))
	}
	return notices
}

var (
	errRunFound           = errors.New("task run found")
	errCurrentRunNotFound = errors.New("current task run not found")
)

func CompletionOf(event agent.Event) (Completion, bool) {
	var fact Completion
	if event.Kind != RunEnded || json.Unmarshal(event.State, &fact) != nil || fact.Snapshot.ID == "" {
		return Completion{}, false
	}
	return fact, true
}

func EndedNotice(event agent.Event) (string, bool) {
	return endedNotice(event, false)
}

func EndedModelNotice(event agent.Event) (string, bool) {
	return endedNotice(event, true)
}

func endedNotice(event agent.Event, includesApprovalWait bool) (string, bool) {
	fact, isEnded := CompletionOf(event)
	if !isEnded {
		return "", false
	}
	return fact.notice(strings.TrimRight(fact.Snapshot.Output, "\n"), includesApprovalWait), true
}

func (self Completion) NoticeWithin(edgeLines int) string {
	return self.notice(centralLines(strings.TrimRight(self.Snapshot.Output, "\n"), edgeLines), false)
}

func (self Completion) Intent() string {
	if self.Snapshot.Invocation == nil {
		return ""
	}
	var arguments struct {
		Intent string `json:"intent"`
	}
	if json.Unmarshal([]byte(self.Snapshot.Invocation.Arguments), &arguments) != nil {
		return ""
	}
	return strings.TrimSpace(arguments.Intent)
}

func (self Completion) Reference(sessionName string) toolresult.TaskReference {
	return toolresult.TaskReference{
		EndedAt:     self.Snapshot.EndedAt,
		SessionName: sessionName,
		TaskName:    self.Snapshot.ID,
		Run:         self.Snapshot.Run,
	}
}

func (self Completion) notice(output string, includesApprovalWait bool) string {
	snapshot := self.Snapshot
	status := "Task " + markdown.CodeSpan(snapshot.ID)
	if snapshot.ToolName != "" && !snapshot.HasGeneratedToolName() {
		status += " (" + markdown.CodeSpan(snapshot.ToolName) + ")"
	}
	if snapshot.Run > 1 {
		status += fmt.Sprintf(" run %d", snapshot.Run)
	}
	status += " " + noticeState(snapshot.State)
	if !snapshot.StartedAt.IsZero() && !snapshot.EndedAt.IsZero() && !snapshot.EndedAt.Before(snapshot.StartedAt) {
		status += " after " + util.FormatDuration(snapshot.ActiveDuration(snapshot.EndedAt))
	}
	if includesApprovalWait && snapshot.QuestionWait >= 100*time.Millisecond {
		status = fmt.Sprintf(tr.TaskApprovalWait, status, util.FormatDuration(snapshot.QuestionWait))
	}
	if !self.IsFinal {
		status += "; respawning"
	}
	if snapshot.IsRespawnLimitReached {
		status += "; " + tasks.RespawnLimitReason()
	}
	if snapshot.Failure != "" {
		status += ": " + noticeFailure(snapshot.Failure)
	}
	if output != "" {
		status += "\n\n" + markdown.CodeBlock("", output)
	}
	return status
}

func noticeState(state tasks.State) string {
	if state == tasks.Done {
		return "finished"
	}
	return state.Spoken()
}

func noticeFailure(failure string) string {
	if status, isExit := ExitStatus(failure); isExit {
		return "exited " + status
	}
	return failure
}

func ExitStatus(failure string) (string, bool) {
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

func centralLines(output string, edgeLines int) string {
	if output == "" || edgeLines <= 0 {
		return ""
	}
	lines := strings.Split(output, "\n")
	hiddenLines := len(lines) - 2*edgeLines
	if hiddenLines <= 1 {
		return output
	}
	keptLines := slices.Concat(
		lines[:edgeLines],
		[]string{fmt.Sprintf("%s %d more lines", width.VerticalEllipsis, hiddenLines)},
		lines[len(lines)-edgeLines:],
	)
	return strings.Join(keptLines, "\n")
}

func Read(directory string, reference toolresult.TaskReference) (tasks.Snapshot, error) {
	current, isFound, err := currentResult(directory, reference)
	if err != nil {
		return tasks.Snapshot{}, err
	}
	if isFound {
		return current, nil
	}

	var found tasks.Snapshot
	err = session.Records(directory, reference.SessionName, func(line session.Line) error {
		if line.Kind != session.Event || line.Event == nil || line.Event.Kind != Finished || line.Event.Name != reference.TaskName {
			return nil
		}
		var fact Completion
		isDecoded := json.Unmarshal(line.Event.State, &fact) == nil
		snapshot := fact.Snapshot
		if !isDecoded || snapshot.ID != reference.TaskName || snapshot.Run != reference.Run ||
			!reference.EndedAt.IsZero() && !snapshot.EndedAt.Equal(reference.EndedAt) {
			return nil
		}
		found = snapshot
		if !reference.EndedAt.IsZero() {
			return errRunFound
		}
		return nil
	})
	if errors.Is(err, errRunFound) || err == nil && found.ID != "" {
		return found, nil
	}
	if err != nil {
		return tasks.Snapshot{}, err
	}
	return tasks.Snapshot{}, errors.New("task run not found")
}

func currentResult(directory string, reference toolresult.TaskReference) (tasks.Snapshot, bool, error) {
	if !reference.EndedAt.IsZero() {
		return tasks.Snapshot{}, false, nil
	}
	isInUse, err := session.IsInUse(directory, reference.SessionName)
	if err != nil || !isInUse {
		return tasks.Snapshot{}, false, err
	}
	snapshot, err := readCurrent(session.Dir(directory, reference.SessionName), reference)
	if errors.Is(err, errCurrentRunNotFound) {
		return tasks.Snapshot{}, false, nil
	}
	return snapshot, err == nil, err
}

func WriteCurrent(sessionDirectory string, snapshots []tasks.Snapshot) error {
	live := slices.DeleteFunc(slices.Clone(snapshots), func(snapshot tasks.Snapshot) bool {
		return snapshot.State != tasks.Queued && snapshot.State != tasks.Running && snapshot.State != tasks.Stopping
	})
	path := filepath.Join(sessionDirectory, currentResultsName)
	if len(live) == 0 {
		err := os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	snapshotData, err := json.Marshal(live)
	if err != nil {
		return err
	}
	return state.WriteFile(path, snapshotData)
}

func readCurrent(directory string, reference toolresult.TaskReference) (tasks.Snapshot, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return tasks.Snapshot{}, err
	}
	defer func() { _ = root.Close() }()
	currentResults, err := root.ReadFile(currentResultsName)
	if errors.Is(err, fs.ErrNotExist) {
		return tasks.Snapshot{}, errCurrentRunNotFound
	}
	if err != nil {
		return tasks.Snapshot{}, err
	}
	var snapshots []tasks.Snapshot
	if err := json.Unmarshal(currentResults, &snapshots); err != nil {
		return tasks.Snapshot{}, fmt.Errorf("read current task results: %w", err)
	}
	for _, snapshot := range snapshots {
		if snapshot.ID == reference.TaskName && snapshot.Run == reference.Run {
			return snapshot, nil
		}
	}
	return tasks.Snapshot{}, errCurrentRunNotFound
}

func ListingEvent(snapshots []tasks.Snapshot) agent.Event {
	payload, err := json.Marshal(snapshots)
	if err != nil {
		return agent.Event{}
	}
	return agent.Event{Kind: Listing, State: payload}
}

func LastRecorded(events []agent.Event) ([]tasks.Snapshot, bool) {
	return access.LastRecorded(events, Listing, func(event agent.Event) ([]tasks.Snapshot, error) {
		var decodedSnapshots []tasks.Snapshot
		err := json.Unmarshal(event.State, &decodedSnapshots)
		return decodedSnapshots, err
	})
}

func RecordedIDs(events []agent.Event) []string {
	var ids []string
	for _, event := range events {
		if event.Kind == Finished || event.Kind == RunEnded {
			ids = append(ids, event.Name)
		}
		var snapshots []tasks.Snapshot
		if event.Kind == Listing && json.Unmarshal(event.State, &snapshots) == nil {
			for _, snapshot := range snapshots {
				ids = append(ids, snapshot.ID)
			}
		}
	}
	return ids
}

func EndedWithSessionEvent(names []string) agent.Event {
	payload, err := json.Marshal(names)
	if err != nil {
		return agent.Event{}
	}
	return agent.Event{Kind: EndedWithSession, State: payload}
}

func EndedWithSessionNotice(event agent.Event) (string, bool) {
	var names []string
	if event.Kind != EndedWithSession || json.Unmarshal(event.State, &names) != nil || len(names) == 0 {
		return "", false
	}
	formattedNames := make([]string, 0, len(names))
	for _, name := range names {
		formattedNames = append(formattedNames, markdown.CodeSpan(name))
	}
	subject, pronoun, wasRunning := "Task "+formattedNames[0], "it", " was running"
	if len(formattedNames) > 1 {
		subject = "Tasks " + strings.Join(formattedNames[:len(formattedNames)-1], ", ") + " and " + formattedNames[len(formattedNames)-1]
		pronoun, wasRunning = "each", " were running"
	}
	restart := "Restart " + pronoun + " if still needed."
	if event.Name != "" {
		return subject + wasRunning + " in session " + markdown.CodeSpan(event.Name) +
			" when this session was forked from it. " + restart, true
	}
	return "The session was closed and reopened after the last turn. " + subject + " stopped when it closed. " + restart, true
}
