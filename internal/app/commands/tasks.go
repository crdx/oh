package commands

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/dynamic"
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
	stopTaskKey        = 's'
	restartTaskKey     = 'r'
	discardTaskKey     = 'd'
	foregroundTasksKey = 'f'
)

const runKeySeparator = "/"

type Tasks struct {
	List         func() []tasks.Snapshot
	ListAll      func() []tasks.Snapshot
	Status       func(name string) (tasks.Snapshot, error)
	Output       func(name string) (tasks.Snapshot, error)
	Stop         func(name string, reason string) error
	Restart      func(name string) (tasks.Snapshot, error)
	Discard      func(name string) (tasks.Snapshot, error)
	DescribeCall func(snapshot tasks.Snapshot) call.Label
}

func (self Tasks) isConfigured() bool {
	return self.List != nil && self.ListAll != nil && self.Status != nil && self.Output != nil && self.Stop != nil &&
		self.Restart != nil && self.Discard != nil && self.DescribeCall != nil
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
	isForegroundShown := false
	items := func() []explorer.Item { return managedTasks.items(isForegroundShown) }
	return explorer.New(explorer.Options{
		Title:       tr.TasksDialogTitle,
		Empty:       tr.NoTasks,
		InitialItem: initialActivityItem(items()),
		Items:       items,
		Open: func(key string) overlay.Content {
			return modal.Live(func() (modal.Content, error) { return managedTasks.outputDialog(key) })
		},
		Actions: managedTasks.actions(context, &isForegroundShown),
	})
}

func (self Tasks) outputDialog(key string) (modal.Content, error) {
	name, run, isEarlierRun := parseRunKey(key)
	snapshot, err := self.Output(name)
	if err != nil {
		return modal.Content{}, err
	}
	if !isEarlierRun {
		return taskOutputDialog(snapshot, self.DescribeCall), nil
	}
	for _, previous := range snapshot.Previous {
		if previous.Run == run {
			return runOutputDialog(snapshot, previous, self.DescribeCall), nil
		}
	}
	return modal.Content{}, fmt.Errorf(tr.TaskRunGone, run, snapshot.ID)
}

func runKey(name string, run int) string {
	return name + runKeySeparator + strconv.Itoa(run)
}

func parseRunKey(key string) (string, int, bool) {
	name, runText, isRunKey := strings.Cut(key, runKeySeparator)
	if !isRunKey {
		return key, 0, false
	}
	run, err := strconv.Atoi(runText)
	return name, run, err == nil
}

func (self Tasks) actions(context slash.Context, isForegroundShown *bool) []explorer.Action {
	report := func(run func(slash.Context, Tasks, string) error) func(string) {
		return func(name string) {
			if _, _, isEarlierRun := parseRunKey(name); isEarlierRun {
				return
			}
			if err := run(context, self, name); err != nil {
				context.PlainNotice(style.Error(err))
			}
		}
	}
	return []explorer.Action{
		{Letter: stopTaskKey, Run: report(stopTask)},
		{Letter: restartTaskKey, Run: report(restartTask)},
		{Letter: discardTaskKey, Run: report(discardTask)},
		{Letter: foregroundTasksKey, Run: func(string) { *isForegroundShown = !*isForegroundShown }},
	}
}

func (self Tasks) items(isForegroundIncluded bool) []explorer.Item {
	list := self.List
	if isForegroundIncluded {
		list = self.ListAll
	}
	var activities []activity
	for _, task := range list() {
		activities = append(activities, taskActivity(task))
		for _, previous := range task.Previous {
			activities = append(activities, runActivity(task.ID, previous))
		}
	}
	return activityItems(activities)
}

func taskActivity(snapshot tasks.Snapshot) activity {
	return activity{
		key:      snapshot.ID,
		label:    runLabel(snapshot.ID, snapshot.Run),
		state:    snapshot.State.Spoken(),
		outcome:  taskRowState(snapshot.State),
		isLive:   snapshot.State.IsLive(),
		isHeld:   snapshot.State == tasks.Queued || snapshot.State == tasks.Stopping,
		isTimed:  !snapshot.StartedAt.IsZero() && (snapshot.State.IsLive() || !snapshot.EndedAt.IsZero()),
		duration: snapshot.ActiveDuration(time.Now()),
		endedAt:  snapshot.EndedAt,
	}
}

func runActivity(name string, previous tasks.RunOutcome) activity {
	isTimed := !previous.StartedAt.IsZero() && !previous.EndedAt.IsZero()
	return activity{
		key:      runKey(name, previous.Run),
		label:    runLabel(name, previous.Run),
		state:    previous.State.Spoken(),
		outcome:  taskRowState(previous.State),
		isTimed:  isTimed,
		duration: previous.EndedAt.Sub(previous.StartedAt),
		endedAt:  previous.EndedAt,
	}
}

func runLabel(name string, run int) string {
	if run <= 1 {
		return strutil.Flatten(name)
	}
	return fmt.Sprintf(tr.TaskRunItem, strutil.Flatten(name), run)
}

func taskRowState(state tasks.State) dynamic.RowState {
	switch state {
	case tasks.Done:
		return dynamic.Succeeded
	case tasks.Failed, tasks.TimedOut:
		return dynamic.Failed
	case tasks.Stopped:
		return dynamic.Cancelled
	case tasks.Queued, tasks.Running, tasks.Stopping:
	}
	return dynamic.Running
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
	subject := taskActivity(snapshot)
	runMarker := ""
	if snapshot.Run > 1 {
		runMarker = activityDetail(fmt.Sprintf(tr.TaskRun, snapshot.Run))
	}
	if snapshot.IsWaitingForUser {
		return subject.frameStatus(subject.status(), runMarker, style.Warning(tr.TaskWaitingForApproval))
	}
	return subject.frameStatus(subject.status(), runMarker, taskFailureDetail(snapshot.Failure))
}

func previousRunStatus(previous tasks.RunOutcome) string {
	subject := activity{state: previous.State.Spoken(), outcome: taskRowState(previous.State)}
	return subject.frameStatus(subject.styleLabel(fmt.Sprintf(tr.TaskRun, previous.Run)), taskFailureDetail(previous.Failure))
}

func taskFailureDetail(failure string) string {
	if status, isExit := taskrecord.ExitStatus(failure); isExit {
		return activityDetail(fmt.Sprintf(tr.TaskExitStatus, status))
	}
	return activityDetail(strutil.Flatten(failure))
}

func taskOutputDialog(snapshot tasks.Snapshot, describeCall func(tasks.Snapshot) call.Label) modal.Content {
	return modal.Content{
		Title:         fmt.Sprintf(tr.TaskOutputTitle, strutil.Flatten(snapshot.ID)),
		Status:        taskFrameStatus(snapshot),
		StartAtBottom: true,
		Head:          taskCommand(snapshot.ToolName, snapshot.Invocation, describeCall),
		Body:          modal.Text(taskOutput(snapshot.Output, snapshot.Failure)),
	}
}

func runOutputDialog(snapshot tasks.Snapshot, previous tasks.RunOutcome, describeCall func(tasks.Snapshot) call.Label) modal.Content {
	return modal.Content{
		Title:         fmt.Sprintf(tr.TaskOutputTitle, strutil.Flatten(snapshot.ID)),
		Status:        previousRunStatus(previous),
		StartAtBottom: true,
		Head:          taskCommand(snapshot.ToolName, previous.Invocation, describeCall),
		Body:          modal.Text(taskOutput(previous.Output, previous.Failure)),
	}
}

func taskCommand(toolName string, invocation *tasks.Invocation, describeCall func(tasks.Snapshot) call.Label) modal.Body {
	if invocation == nil {
		return nil
	}
	return describeCall(tasks.Snapshot{ToolName: toolName, Invocation: invocation}).Rows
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
