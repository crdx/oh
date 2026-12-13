package commands

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/modal"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/internal/util/strutil"
	"crdx.org/oh/pkg/tasks"
)

const pruneTaskAction = "prune"

var namedTaskActions = []string{"status", "cat", "stop", "restart", "discard"}

type Tasks struct {
	List          func() []tasks.Snapshot
	Status        func(name string) (tasks.Snapshot, error)
	Output        func(name string) (tasks.Snapshot, error)
	Stop          func(name string, reason string) error
	Restart       func(name string) (tasks.Snapshot, error)
	Discard       func(name string) (tasks.Snapshot, error)
	PruneFinished func() []string
	DescribeCall  func(snapshot tasks.Snapshot) string
}

func (self Tasks) isConfigured() bool {
	return self.List != nil && self.Status != nil && self.Output != nil && self.Stop != nil &&
		self.Restart != nil && self.Discard != nil && self.PruneFinished != nil && self.DescribeCall != nil
}

func taskCommands(managedTasks Tasks) []slash.Command {
	return []slash.Command{
		tasksCommand(managedTasks),
		taskCommand(managedTasks),
	}
}

func tasksCommand(managedTasks Tasks) slash.Command {
	return slash.Command{
		Name:        "tasks",
		Description: tr.TasksDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if arguments.Text != "" {
				return slash.Usage()
			}
			return modal.ShowLive(context.Dialog, func() (modal.Content, error) {
				activities := managedTasks.activities()
				content := activities.dialog(tr.TasksDialogTitle, tr.NoTasks)
				if len(content.Sections) > 0 {
					content.PrintHeading = style.Info(tr.TasksHeading)
				}
				return content, nil
			})
		},
	}
}

func (self Tasks) activities() activityList {
	var activities activityList
	add := func(task tasks.Snapshot, isLive bool) {
		command := self.DescribeCall(task) + taskExitSuffix(task.Failure)
		activities.add(isLive, task.ID, styleTaskTime(task), command)
	}
	var finishedTasks []tasks.Snapshot
	for _, task := range self.List() {
		if isLiveTask(task) {
			add(task, true)
		} else {
			finishedTasks = append(finishedTasks, task)
		}
	}
	slices.SortStableFunc(finishedTasks, func(first tasks.Snapshot, second tasks.Snapshot) int {
		return second.EndedAt.Compare(first.EndedAt)
	})
	for _, task := range finishedTasks {
		add(task, false)
	}
	return activities
}

func taskCommand(managedTasks Tasks) slash.Command {
	return slash.Command{
		Name:        "task",
		Description: tr.TaskDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			action, name, isNamed := strings.Cut(arguments.Text, " ")
			name = strings.TrimSpace(name)
			if action == pruneTaskAction {
				if name != "" {
					return slash.Usage()
				}
				return pruneEveryFinishedTask(context, managedTasks)
			}
			if !isNamed || name == "" {
				return slash.Usage()
			}

			return runTaskAction(context, managedTasks, action, name)
		},
	}.
		WithArgumentUsage("{status|cat|stop|restart|discard} <name> | prune").
		WithArgumentChoices(func(writtenArguments []string, partial string) []slash.ArgumentChoice {
			switch {
			case len(writtenArguments) == 0:
				actions := append(slices.Clone(namedTaskActions), pruneTaskAction)
				choices := describedChoices(slash.MatchingPrefixes(partial, actions), tr.TaskActionDescriptions)
				for i := range choices {
					choices[i].TakesValue = choices[i].Text != pruneTaskAction
				}
				return choices
			case len(writtenArguments) == 1 && slices.Contains(namedTaskActions, writtenArguments[0]):
				var choices []slash.ArgumentChoice
				for _, task := range managedTasks.List() {
					choices = append(choices, slash.ArgumentChoice{Text: task.ID, Detail: strutil.Flatten(managedTasks.DescribeCall(task))})
				}
				return slash.MatchingChoices(partial, choices)
			default:
				return nil
			}
		}).
		WithCompletionUsage("<action>")
}

func runTaskAction(context slash.Context, managedTasks Tasks, action string, name string) error {
	switch action {
	case "status":
		snapshot, err := managedTasks.Status(name)
		if err != nil {
			return err
		}
		context.Notice(describeTask(snapshot))

		return nil

	case "cat":
		return modal.ShowLive(context.Dialog, func() (modal.Content, error) {
			snapshot, err := managedTasks.Output(name)
			if err != nil {
				return modal.Content{}, err
			}
			return taskOutputDialog(snapshot), nil
		})

	case "stop":
		snapshot, err := managedTasks.Status(name)
		if err != nil {
			return err
		}
		if !isLiveTask(snapshot) {
			context.Notice(describeTask(snapshot))

			return nil
		}
		if err := managedTasks.Stop(name, caps.TaskStopReason(caps.TaskStoppedByUserEvent(name))); err != nil {
			return err
		}
		context.Emit(caps.TaskStoppedByUserEvent(name))

		return nil

	case "restart":
		snapshot, err := managedTasks.Restart(name)
		if err != nil {
			return err
		}
		context.Success(fmt.Sprintf(tr.TaskRestarted, snapshot.ID, snapshot.Run))

		return nil

	case "discard":
		snapshot, err := managedTasks.Status(name)
		if err != nil {
			return err
		}
		discardedTask, err := managedTasks.Discard(name)
		if err != nil {
			return err
		}
		if isLiveTask(snapshot) {
			context.Emit(caps.TaskStoppedByUserEvent(name))
		}
		context.Success(fmt.Sprintf(tr.TaskDiscarded, describeTask(discardedTask)))

		return nil

	default:
		return slash.Usage()
	}
}

func pruneEveryFinishedTask(context slash.Context, managedTasks Tasks) error {
	prunedNames := managedTasks.PruneFinished()
	if len(prunedNames) == 0 {
		context.Notice(tr.NoFinishedTasks)

		return nil
	}

	context.Success(fmt.Sprintf(tr.TasksPruned, strings.Join(prunedNames, ", ")))

	return nil
}

func styleTaskTime(snapshot tasks.Snapshot) string {
	isTimed := !snapshot.StartedAt.IsZero() && (isLiveTask(snapshot) || !snapshot.EndedAt.IsZero())
	duration := activityTime(snapshot.ActiveDuration(time.Now()), isTimed)
	return taskLabel(snapshot.State, duration)
}

func taskExitSuffix(failure string) string {
	if status, isExit := taskrecord.ExitStatus(failure); isExit {
		return " " + style.Failure(fmt.Sprintf(tr.TaskExitStatus, status))
	}
	return ""
}

func taskLabel(state tasks.State, label string) string {
	label = activityLabel(label, state.Spoken())
	switch state {
	case tasks.Failed, tasks.TimedOut:
		return style.Failure(label)
	case tasks.Queued, tasks.Stopped, tasks.Stopping:
		return style.Warning(label)
	case tasks.Running:
		return style.Normal(label)
	case tasks.Done:
		return style.Dim(label)
	}
	return style.Normal(label)
}

func isLiveTask(snapshot tasks.Snapshot) bool {
	return snapshot.State == tasks.Queued || snapshot.State == tasks.Running || snapshot.State == tasks.Stopping
}

func describeTask(snapshot tasks.Snapshot) string {
	return snapshot.ID + ": " + taskOutcome(snapshot, false)
}

func taskOutcome(snapshot tasks.Snapshot, isSilent bool) string {
	stateWithDuration := snapshot.State.Spoken()
	switch {
	case snapshot.IsWaitingForUser:
		stateWithDuration = tr.TaskWaitingForApproval
	case snapshot.StartedAt.IsZero():
	case isLiveTask(snapshot):
		stateWithDuration = fmt.Sprintf(tr.StateForDuration, stateWithDuration, util.CompactDuration(snapshot.ActiveDuration(time.Now()).Round(time.Second)))
	case !snapshot.EndedAt.IsZero():
		duration := util.CompactDuration(snapshot.ActiveDuration(snapshot.EndedAt).Round(time.Second))
		if snapshot.State == tasks.Done {
			stateWithDuration = fmt.Sprintf(tr.TaskDoneIn, duration)
		} else {
			stateWithDuration = fmt.Sprintf(tr.StateAfterDuration, stateWithDuration, duration)
		}
	}
	if isSilent {
		stateWithDuration = fmt.Sprintf(tr.SilentTask, stateWithDuration)
	}

	parts := []string{stateWithDuration}
	if snapshot.Run > 1 {
		parts = append(parts, fmt.Sprintf(tr.TaskRun, snapshot.Run))
	}
	if snapshot.IsRespawning {
		parts = append(parts, tr.TaskRespawns)
	}
	if snapshot.IsRespawnLimitReached {
		parts = append(parts, tasks.RespawnLimitReason())
	}
	if snapshot.Failure != "" {
		parts = append(parts, snapshot.Failure)
	}

	return strings.Join(parts, ", ")
}

func taskFrameStatus(snapshot tasks.Snapshot) string {
	status := styleTaskTime(snapshot)
	if snapshot.Run > 1 {
		status = style.Dim(fmt.Sprintf(tr.TaskRunMarker, snapshot.Run)+",") + " " + status
	}
	if snapshot.IsWaitingForUser {
		return status + style.Warning(", "+tr.TaskWaitingForApproval)
	}
	return status + taskFailureSuffix(snapshot.Failure)
}

func taskFailureSuffix(failure string) string {
	if suffix := taskExitSuffix(failure); suffix != "" || failure == "" {
		return suffix
	}
	return style.Failure(", " + strutil.Flatten(failure))
}

func taskOutputDialog(snapshot tasks.Snapshot) modal.Content {
	title := fmt.Sprintf(tr.TaskOutputTitle, strutil.Flatten(snapshot.ID))
	text := taskOutput(snapshot.Output, snapshot.Failure)
	status := taskOutcome(snapshot, text == "")
	content := modal.Content{
		Title:         title,
		Status:        taskFrameStatus(snapshot),
		StartAtBottom: true,
		Text:          text,
	}
	headings := []string{title}
	for _, previous := range snapshot.Previous {
		heading := fmt.Sprintf(tr.PreviousTaskRun, previous.Run, previous.State.Spoken())
		if previous.Failure != "" {
			heading += ", " + previous.Failure
		}
		output := taskOutput(previous.Output, previous.Failure)
		content.Previous = append(content.Previous, modal.Page{
			Number: previous.Run,
			Status: taskLabel(previous.State, fmt.Sprintf(tr.TaskRunMarker, previous.Run)) + taskFailureSuffix(previous.Failure),
			Text:   output,
		})
		headings = append(headings, style.Info(edit.Drawable(heading)))
		if output != "" {
			headings = append(headings, output)
		}
	}
	if len(snapshot.Previous) > 0 {
		headings = append(headings, style.Info(tr.CurrentTaskRun))
	}
	content.PrintHeading = strings.Join(append(headings, style.Subtle(edit.Drawable(status))), "\n\n")
	return content
}

func taskOutput(text string, failure string) string {
	if status, isExit := taskrecord.ExitStatus(failure); isExit {
		header := "exit(" + status + ")"
		if text == header {
			return ""
		}
		text = strings.TrimPrefix(text, header+":\n")
	} else if failure != "" {
		if text == failure {
			return ""
		}
		text = strings.TrimSuffix(text, "\nnote: "+strings.TrimSuffix(failure, ".")+".")
	}
	text = strings.TrimRight(edit.Drawable(text), "\n")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}
