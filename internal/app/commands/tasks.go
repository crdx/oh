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
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/explorer"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

const (
	TasksCommandName = "tasks"
	ToolsCommandName = "tools"
)

const (
	stopTaskKey    = 's'
	restartTaskKey = 'r'
	discardTaskKey = 'd'
)

const runKeySeparator = "/"

type Tasks struct {
	List         func() []tasks.Snapshot
	Status       func(name string) (tasks.Snapshot, error)
	Output       func(name string) (tasks.Snapshot, error)
	Stop         func(name string, reason string) error
	Restart      func(name string) (tasks.Snapshot, error)
	Discard      func(name string) (tasks.Snapshot, error)
	Calls        func() []ToolCall
	DescribeCall func(request agent.Event) call.Label
}

func (self Tasks) isConfigured() bool {
	return self.List != nil && self.Status != nil && self.Output != nil && self.Stop != nil &&
		self.Restart != nil && self.Discard != nil && self.Calls != nil && self.DescribeCall != nil
}

func buildTaskCommands(managedTasks Tasks) []slash.Command {
	return []slash.Command{
		buildActivityCommand(ToolsCommandName, tr.ToolsDescription, managedTasks, 0),
		buildActivityCommand(TasksCommandName, tr.TasksDescription, managedTasks, 1),
	}
}

func buildActivityCommand(name string, description string, managedTasks Tasks, index int) slash.Command {
	return slash.Command{
		Name:        name,
		Description: description,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if arguments.Text != "" {
				return slash.BuildUsageError()
			}
			context.OpenDialog(&switchedView{
				views: [2]*explorer.View{buildToolsDialog(managedTasks), buildTasksDialog(context, managedTasks)},
				index: index,
			})
			return nil
		},
	}
}

func buildTasksDialog(context slash.Context, managedTasks Tasks) *explorer.View {
	return explorer.New(explorer.Options{
		Title:       tr.TasksDialogTitle,
		Empty:       tr.NoTasks,
		InitialItem: chooseInitialActivityItem(managedTasks.buildItems()),
		Items:       managedTasks.buildItems,
		Open: func(key string) overlay.Content {
			return document.LoadLive(func() (document.Content, error) { return managedTasks.buildOutputDialog(key) })
		},
		Actions: managedTasks.listActions(context),
	})
}

func (self Tasks) buildOutputDialog(key string) (document.Content, error) {
	name, run, isEarlierRun := parseRunKey(key)
	snapshot, err := self.Output(name)
	if err != nil {
		return document.Content{}, err
	}
	if !isEarlierRun {
		return buildTaskOutputDialog(snapshot, self.DescribeCall), nil
	}
	for _, previous := range snapshot.Previous {
		if previous.Run == run {
			return buildRunOutputDialog(snapshot, previous, self.DescribeCall), nil
		}
	}
	return document.Content{}, fmt.Errorf(tr.TaskRunGone, run, snapshot.ID)
}

func formatRunKey(name string, run int) string {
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

func (self Tasks) listActions(context slash.Context) []explorer.Action {
	report := func(run func(slash.Context, Tasks, string) error) func(string) {
		return func(name string) {
			if _, _, isEarlierRun := parseRunKey(name); isEarlierRun {
				return
			}
			if err := run(context, self, name); err != nil {
				context.ShowPlainNotice(style.FormatError(err))
			}
		}
	}
	return []explorer.Action{
		{Letter: stopTaskKey, Run: report(stopTask)},
		{Letter: restartTaskKey, Run: report(restartTask)},
		{Letter: discardTaskKey, Run: report(discardTask)},
	}
}

func (self Tasks) buildItems() []explorer.Item {
	var activities []activity
	for _, task := range self.List() {
		activities = append(activities, buildTaskActivity(task))
		for _, previous := range task.Previous {
			activities = append(activities, buildRunActivity(task.ID, previous))
		}
	}
	return buildActivityItems(activities)
}

func buildTaskActivity(snapshot tasks.Snapshot) activity {
	return activity{
		key:      snapshot.ID,
		label:    formatRunLabel(snapshot.ID, snapshot.Run),
		state:    snapshot.State.FormatSpoken(),
		outcome:  resolveTaskRowState(snapshot.State),
		isLive:   snapshot.State.IsLive(),
		isHeld:   snapshot.State == tasks.Queued || snapshot.State == tasks.Stopping,
		isTimed:  !snapshot.StartedAt.IsZero() && (snapshot.State.IsLive() || !snapshot.EndedAt.IsZero()),
		duration: snapshot.MeasureActiveDuration(time.Now()),
		endedAt:  snapshot.EndedAt,
	}
}

func buildRunActivity(name string, previous tasks.RunOutcome) activity {
	isTimed := !previous.StartedAt.IsZero() && !previous.EndedAt.IsZero()
	return activity{
		key:      formatRunKey(name, previous.Run),
		label:    formatRunLabel(name, previous.Run),
		state:    previous.State.FormatSpoken(),
		outcome:  resolveTaskRowState(previous.State),
		isTimed:  isTimed,
		duration: previous.EndedAt.Sub(previous.StartedAt),
		endedAt:  previous.EndedAt,
	}
}

func formatRunLabel(name string, run int) string {
	if run <= 1 {
		return strutil.Flatten(name)
	}
	return fmt.Sprintf(tr.TaskRunItem, strutil.Flatten(name), run)
}

func resolveTaskRowState(state tasks.State) dynamic.RowState {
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
		context.ShowNotice(describeTask(snapshot))
		return nil
	}
	if err := managedTasks.Stop(name, caps.FormatTaskStopReason(caps.BuildTaskStoppedByUserEvent(name))); err != nil {
		return err
	}
	context.Emit(caps.BuildTaskStoppedByUserEvent(name))
	return nil
}

func restartTask(context slash.Context, managedTasks Tasks, name string) error {
	snapshot, err := managedTasks.Restart(name)
	if err != nil {
		return err
	}
	context.ShowSuccess(fmt.Sprintf(tr.TaskRestarted, snapshot.ID, snapshot.Run))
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
		context.Emit(caps.BuildTaskStoppedByUserEvent(name))
	}
	context.ShowSuccess(fmt.Sprintf(tr.TaskDiscarded, describeTask(discardedTask)))
	return nil
}

func describeTask(snapshot tasks.Snapshot) string {
	return snapshot.ID + ": " + formatTaskOutcome(snapshot)
}

func formatTaskOutcome(snapshot tasks.Snapshot) string {
	stateWithDuration := snapshot.State.FormatSpoken()
	switch {
	case snapshot.IsWaitingForUser:
		stateWithDuration = tr.TaskWaitingForApproval
	case snapshot.StartedAt.IsZero():
	case snapshot.State.IsLive():
		stateWithDuration = fmt.Sprintf(tr.StateForDuration, stateWithDuration, util.FormatCompactDuration(snapshot.MeasureActiveDuration(time.Now()).Round(time.Second)))
	case !snapshot.EndedAt.IsZero():
		duration := util.FormatCompactDuration(snapshot.MeasureActiveDuration(snapshot.EndedAt).Round(time.Second))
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
		parts = append(parts, tasks.FormatRespawnLimitReason())
	}
	if snapshot.Failure != "" {
		parts = append(parts, snapshot.Failure)
	}

	return strings.Join(parts, ", ")
}

func formatTaskFrameStatus(snapshot tasks.Snapshot) string {
	subject := buildTaskActivity(snapshot)
	runMarker := ""
	if snapshot.Run > 1 {
		runMarker = formatActivityDetail(fmt.Sprintf(tr.TaskRun, snapshot.Run))
	}
	if snapshot.IsWaitingForUser {
		return subject.formatFrameStatus(subject.formatStatus(), runMarker, style.Warning(tr.TaskWaitingForApproval))
	}
	return subject.formatFrameStatus(subject.formatStatus(), runMarker, formatTaskFailureDetail(snapshot.Failure))
}

func formatPreviousRunStatus(previous tasks.RunOutcome) string {
	subject := activity{state: previous.State.FormatSpoken(), outcome: resolveTaskRowState(previous.State)}
	return subject.formatFrameStatus(subject.styleLabel(fmt.Sprintf(tr.TaskRun, previous.Run)), formatTaskFailureDetail(previous.Failure))
}

func formatTaskFailureDetail(failure string) string {
	if status, isExit := taskrecord.ParseExitStatus(failure); isExit {
		return formatActivityDetail(fmt.Sprintf(tr.TaskExitStatus, status))
	}
	return formatActivityDetail(strutil.Flatten(failure))
}

func buildTaskOutputDialog(snapshot tasks.Snapshot, describeCall func(agent.Event) call.Label) document.Content {
	return document.Content{
		Title:         fmt.Sprintf(tr.TaskOutputTitle, strutil.Flatten(snapshot.ID)),
		Status:        formatTaskFrameStatus(snapshot),
		StartAtBottom: true,
		Head:          renderTaskCommand(snapshot.ToolName, snapshot.Invocation, describeCall),
		Body:          document.BuildText(formatTaskOutput(snapshot.Output, snapshot.Failure)),
	}
}

func buildRunOutputDialog(snapshot tasks.Snapshot, previous tasks.RunOutcome, describeCall func(agent.Event) call.Label) document.Content {
	return document.Content{
		Title:         fmt.Sprintf(tr.TaskOutputTitle, strutil.Flatten(snapshot.ID)),
		Status:        formatPreviousRunStatus(previous),
		StartAtBottom: true,
		Head:          renderTaskCommand(snapshot.ToolName, previous.Invocation, describeCall),
		Body:          document.BuildText(formatTaskOutput(previous.Output, previous.Failure)),
	}
}

func renderTaskCommand(toolName string, invocation *tasks.Invocation, describeCall func(agent.Event) call.Label) document.Body {
	if invocation == nil {
		return nil
	}
	return describeCall(agent.Event{Name: toolName, Arguments: invocation.Arguments}).RenderRows
}

func formatTaskOutput(text string, failure string) string {
	if status, isExit := taskrecord.ParseExitStatus(failure); isExit {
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
	text = strings.TrimRight(edit.MakeDrawable(text), "\n")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}
