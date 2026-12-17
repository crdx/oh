package commands

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/explorer"
	"crdx.org/oh/pkg/ui/modal"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

const TasksCommandName = "tasks"

const (
	stopTaskKey    = 's'
	restartTaskKey = 'r'
	discardTaskKey = 'd'
	pruneTasksKey  = 'p'
)

type Tasks struct {
	List          func() []tasks.Snapshot
	Status        func(name string) (tasks.Snapshot, error)
	Output        func(name string) (tasks.Snapshot, error)
	Stop          func(name string, reason string) error
	Restart       func(name string) (tasks.Snapshot, error)
	Discard       func(name string) (tasks.Snapshot, error)
	PruneFinished func() []string
	DescribeCall  func(snapshot tasks.Snapshot) call.Label
}

func (self Tasks) isConfigured() bool {
	return self.List != nil && self.Status != nil && self.Output != nil && self.Stop != nil &&
		self.Restart != nil && self.Discard != nil && self.PruneFinished != nil && self.DescribeCall != nil
}

func taskCommands(managedTasks Tasks) []slash.Command {
	return []slash.Command{tasksCommand(managedTasks)}
}

func tasksCommand(managedTasks Tasks) slash.Command {
	return slash.Command{
		Name:        TasksCommandName,
		Description: tr.TasksDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if arguments.Text != "" {
				return slash.Usage()
			}
			context.Dialog(tasksDialog(context, managedTasks))
			return nil
		},
	}
}

func tasksDialog(context slash.Context, managedTasks Tasks) *explorer.View {
	items := managedTasks.items()
	return explorer.New(explorer.Options{
		Title:       tr.TasksDialogTitle,
		Empty:       tr.NoTasks,
		InitialItem: initialTaskItem(items),
		Items:       managedTasks.items,
		Open: func(name string) overlay.Content {
			return modal.Live(func() (modal.Content, error) { return managedTasks.outputDialog(name) })
		},
		Actions: managedTasks.actions(context),
	})
}

func (self Tasks) outputDialog(name string) (modal.Content, error) {
	snapshot, err := self.Output(name)
	if err != nil {
		return modal.Content{}, err
	}
	var command call.Label
	if snapshot.Invocation != nil {
		command = self.DescribeCall(snapshot)
	}
	return taskOutputDialog(snapshot, command), nil
}

func (self Tasks) actions(context slash.Context) []explorer.Action {
	report := func(run func(slash.Context, Tasks, string) error) func(string) {
		return func(name string) {
			if err := run(context, self, name); err != nil {
				context.PlainNotice(style.Error(err))
			}
		}
	}
	return []explorer.Action{
		{Letter: stopTaskKey, Run: report(stopTask)},
		{Letter: restartTaskKey, Run: report(restartTask)},
		{Letter: discardTaskKey, Run: report(discardTask)},
		{Letter: pruneTasksKey, Run: func(string) { pruneEveryFinishedTask(context, self) }},
	}
}

func initialTaskItem(items []explorer.Item) string {
	initialItem := ""
	for _, item := range items {
		if item.Heading == tr.RunningHeading || initialItem == "" {
			initialItem = item.Key
		}
	}
	return initialItem
}

func (self Tasks) items() []explorer.Item {
	item := func(task tasks.Snapshot, heading string) explorer.Item {
		return explorer.Item{Key: task.ID, Heading: heading, Label: strutil.Flatten(task.ID), Status: styleTaskTime(task)}
	}
	var items []explorer.Item
	var finishedTasks []tasks.Snapshot
	for _, task := range self.List() {
		if task.State.IsLive() {
			items = append(items, item(task, tr.RunningHeading))
		} else {
			finishedTasks = append(finishedTasks, task)
		}
	}
	slices.SortStableFunc(finishedTasks, func(first tasks.Snapshot, second tasks.Snapshot) int {
		return second.EndedAt.Compare(first.EndedAt)
	})
	for _, task := range finishedTasks {
		items = append(items, item(task, tr.FinishedHeading))
	}
	return items
}

func stopTask(context slash.Context, managedTasks Tasks, name string) error {
	snapshot, err := managedTasks.Status(name)
	if err != nil {
		return err
	}
	if !snapshot.State.IsLive() {
		context.Notice(describeTask(snapshot))
		return nil
	}
	if err := managedTasks.Stop(name, caps.TaskStopReason(caps.TaskStoppedByUserEvent(name))); err != nil {
		return err
	}
	context.Emit(caps.TaskStoppedByUserEvent(name))
	return nil
}

func restartTask(context slash.Context, managedTasks Tasks, name string) error {
	snapshot, err := managedTasks.Restart(name)
	if err != nil {
		return err
	}
	context.Success(fmt.Sprintf(tr.TaskRestarted, snapshot.ID, snapshot.Run))
	return nil
}

func discardTask(context slash.Context, managedTasks Tasks, name string) error {
	snapshot, err := managedTasks.Status(name)
	if err != nil {
		return err
	}
	discardedTask, err := managedTasks.Discard(name)
	if err != nil {
		return err
	}
	if snapshot.State.IsLive() {
		context.Emit(caps.TaskStoppedByUserEvent(name))
	}
	context.Success(fmt.Sprintf(tr.TaskDiscarded, describeTask(discardedTask)))
	return nil
}

func pruneEveryFinishedTask(context slash.Context, managedTasks Tasks) {
	prunedNames := managedTasks.PruneFinished()
	if len(prunedNames) == 0 {
		context.Notice(tr.NoFinishedTasks)
		return
	}
	context.Success(fmt.Sprintf(tr.TasksPruned, strings.Join(prunedNames, ", ")))
}

func styleTaskTime(snapshot tasks.Snapshot) string {
	isTimed := !snapshot.StartedAt.IsZero() && (snapshot.State.IsLive() || !snapshot.EndedAt.IsZero())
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

func describeTask(snapshot tasks.Snapshot) string {
	return snapshot.ID + ": " + taskOutcome(snapshot)
}

func taskOutcome(snapshot tasks.Snapshot) string {
	stateWithDuration := snapshot.State.Spoken()
	switch {
	case snapshot.IsWaitingForUser:
		stateWithDuration = tr.TaskWaitingForApproval
	case snapshot.StartedAt.IsZero():
	case snapshot.State.IsLive():
		stateWithDuration = fmt.Sprintf(tr.StateForDuration, stateWithDuration, util.CompactDuration(snapshot.ActiveDuration(time.Now()).Round(time.Second)))
	case !snapshot.EndedAt.IsZero():
		duration := util.CompactDuration(snapshot.ActiveDuration(snapshot.EndedAt).Round(time.Second))
		if snapshot.State == tasks.Done {
			stateWithDuration = fmt.Sprintf(tr.TaskDoneIn, duration)
		} else {
			stateWithDuration = fmt.Sprintf(tr.StateAfterDuration, stateWithDuration, duration)
		}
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

func taskOutputDialog(snapshot tasks.Snapshot, command call.Label) modal.Content {
	content := modal.Content{
		Title:         fmt.Sprintf(tr.TaskOutputTitle, strutil.Flatten(snapshot.ID)),
		Status:        taskFrameStatus(snapshot),
		StartAtBottom: true,
		Body:          taskRunBody(command, taskOutput(snapshot.Output, snapshot.Failure)),
	}
	for _, previous := range snapshot.Previous {
		content.Previous = append(content.Previous, modal.Page{
			Number: previous.Run,
			Status: taskLabel(previous.State, fmt.Sprintf(tr.TaskRunMarker, previous.Run)) + taskFailureSuffix(previous.Failure),
			Body:   taskRunBody(command, taskOutput(previous.Output, previous.Failure)),
		})
	}
	return content
}

func taskRunBody(command call.Label, output string) modal.Body {
	outputBody := modal.Text(output)
	return func(columns int) []string {
		rows := command.Rows(columns)
		outputRows := outputBody(columns)
		if len(rows) > 0 && len(outputRows) > 0 {
			rows = append(rows, "")
		}
		return append(rows, outputRows...)
	}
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
