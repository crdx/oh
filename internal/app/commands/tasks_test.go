package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/toolbox/bash"
)

var errNoSuchTask = errors.New("there is no task named ghost")

type taskActions struct {
	stopped   []string
	restarted []string
	discarded []string
}

func bashInvocation(command string) *tasks.Invocation {
	arguments, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		panic(err)
	}
	return &tasks.Invocation{Arguments: string(arguments)}
}

func describeFixtureCall(snapshot tasks.Snapshot) string {
	var arguments struct {
		Command string `json:"command"`
	}
	if snapshot.Invocation != nil {
		_ = json.Unmarshal([]byte(snapshot.Invocation.Arguments), &arguments)
	}
	return call.LabelForRendering(bash.DescribeCommand(arguments.Command)).Render()
}

func fixtureTasks() (Tasks, *taskActions) {
	actions := &taskActions{}
	listing := []tasks.Snapshot{
		{
			ID:         "docs",
			ToolName:   "bash",
			Invocation: bashInvocation("python3 -m http.server 8080"),
			State:      tasks.Running,
			Run:        1,
			StartedAt:  time.Now().Add(-30 * time.Second),
		},
		{
			ID:         "build",
			ToolName:   "bash",
			Invocation: bashInvocation("just build"),
			State:      tasks.Failed,
			Run:        1,
			StartedAt:  time.Now().Add(-90 * time.Second),
			EndedAt:    time.Now().Add(-88 * time.Second),
			Failure:    "exit status 1",
		},
	}

	find := func(name string) (tasks.Snapshot, error) {
		for _, snapshot := range listing {
			if snapshot.ID == name {
				return snapshot, nil
			}
		}

		return tasks.Snapshot{}, errNoSuchTask
	}

	managedTasks := Tasks{
		List:   func() []tasks.Snapshot { return listing },
		Status: find,
		Output: func(name string) (tasks.Snapshot, error) {
			snapshot, err := find(name)
			snapshot.Output = "Serving HTTP on localhost port 8080 ...\n"
			return snapshot, err
		},
		Stop: func(name string, _ string) error {
			if _, err := find(name); err != nil {
				return err
			}
			actions.stopped = append(actions.stopped, name)
			return nil
		},
		Restart: func(name string) (tasks.Snapshot, error) {
			snapshot, err := find(name)
			if err != nil {
				return snapshot, err
			}
			actions.restarted = append(actions.restarted, name)
			snapshot.Run++
			snapshot.State = tasks.Queued
			return snapshot, nil
		},
		Discard: func(name string) (tasks.Snapshot, error) {
			snapshot, err := find(name)
			if err != nil {
				return snapshot, err
			}
			actions.discarded = append(actions.discarded, name)
			if snapshot.State.IsLive() {
				snapshot.State = tasks.Stopped
			}
			return snapshot, nil
		},
		PruneFinished: func() []string {
			pruned := []string{}
			for _, snapshot := range listing {
				if !snapshot.State.IsLive() {
					pruned = append(pruned, snapshot.ID)
				}
			}

			return pruned
		},
		DescribeCall: describeFixtureCall,
	}

	return managedTasks, actions
}

func invokeTaskCommand(t *testing.T, managedTasks Tasks, input string) (*commandTestContext, error) {
	t.Helper()

	registry := newCommandRegistry(t, commandEnvironment{tasks: managedTasks})
	invocation, isFound := registry.Find(input)
	if !isFound {
		t.Fatalf("did not find %s", input)
	}
	context := newCommandTestContext(t)

	return context, invocation.Command.Run(context, invocation.Arguments)
}

func TestTheTasksCommandGroupsEveryTaskByState(t *testing.T) {
	managedTasks, _ := fixtureTasks()
	listing := []tasks.Snapshot{}
	for _, state := range []tasks.State{tasks.Done, tasks.Queued, tasks.Failed, tasks.Running, tasks.Stopped, tasks.Stopping, tasks.TimedOut} {
		listing = append(listing, tasks.Snapshot{
			ID: string(state), ToolName: "bash", Invocation: bashInvocation("echo " + string(state)), State: state,
		})
	}
	managedTasks.List = func() []tasks.Snapshot { return listing }

	context, err := invokeTaskCommand(t, managedTasks, "/tasks")
	if err != nil {
		t.Fatal(err)
	}
	if !context.isListing || !context.hasOwnStyle {
		t.Error("tasks were not drawn as a listing in their own style")
	}
	if !strings.Contains(context.notice, style.Subject("queued")) {
		t.Error("task name was not styled as a subject")
	}

	notice := style.Plain(context.notice)
	groups := strings.Split(notice, "\n\n")
	if len(groups) != 2 {
		t.Fatalf("expected separate running and finished groups, got %q", notice)
	}
	for index, group := range []struct {
		heading string
		tasks   []string
	}{
		{tr.RunningHeading, []string{"queued", "running", "stopping"}},
		{tr.FinishedHeading, []string{"done", "failed", "stopped", "timed_out"}},
	} {
		lines := strings.Split(groups[index], "\n")
		if len(lines) != len(group.tasks)+1 || lines[0] != group.heading {
			t.Fatalf("unexpected group: %q", lines)
		}
		for at, task := range group.tasks {
			line := lines[at+1]
			if !strings.HasPrefix(line, "  "+task+" ") || !strings.HasSuffix(line, "$ echo "+task) {
				t.Errorf("wrong name or command for %s: %q", task, line)
			}
			if strings.Index(lines[1], "$ ") != strings.Index(line, "$ ") {
				t.Error("command columns are not aligned")
			}
		}
	}
	for index, state := range []tasks.State{tasks.Done, tasks.Queued, tasks.Failed, tasks.Running, tasks.Stopped, tasks.Stopping, tasks.TimedOut} {
		if listing[index].State != state {
			t.Fatal("listing changed the stored tasks")
		}
	}

	if strings.Contains(notice, tr.TasksHeading) || context.dialog == nil || context.dialog.Title != tr.TasksDialogTitle ||
		style.Plain(context.dialog.PrintText()) != tr.TasksHeading+"\n\n"+notice {
		t.Error("expected a dialog title and a separate heading in print mode")
	}
}

func TestTaskOutcomesCarryTheirStateStyle(t *testing.T) {
	for _, test := range []struct {
		state tasks.State
		paint style.Style
	}{
		{state: tasks.Done, paint: style.Dim},
		{state: tasks.Stopped, paint: style.Warning},
		{state: tasks.Running, paint: style.Normal},
		{state: tasks.Queued, paint: style.Warning},
		{state: tasks.Failed, paint: style.Failure},
		{state: tasks.TimedOut, paint: style.Failure},
	} {
		snapshot := tasks.Snapshot{State: test.state}
		want := test.paint(tr.UnknownDuration)
		if got := styleTaskTime(snapshot); got != want {
			t.Errorf("%s outcome was %q, want %q", test.state, got, want)
		}
	}
}

func TestTheTasksCommandSaysSoWhenThereAreNone(t *testing.T) {
	managedTasks, _ := fixtureTasks()
	managedTasks.List = func() []tasks.Snapshot { return nil }

	context, err := invokeTaskCommand(t, managedTasks, "/tasks")
	if err != nil {
		t.Fatal(err)
	}

	if notice := context.notice; notice != style.Subtle(tr.NoTasks) {
		t.Errorf("got %q, want it to say there are none", notice)
	}
}

func TestTheTasksCommandKeepsTheFinishedGroupAfterTheLastTaskEnds(t *testing.T) {
	managedTasks, _ := fixtureTasks()
	listing := []tasks.Snapshot{}
	for _, state := range []tasks.State{tasks.Done, tasks.Failed, tasks.Stopped, tasks.TimedOut} {
		listing = append(listing, tasks.Snapshot{ID: string(state), State: state})
	}
	managedTasks.List = func() []tasks.Snapshot { return listing }

	context, err := invokeTaskCommand(t, managedTasks, "/tasks")
	if err != nil {
		t.Fatal(err)
	}
	listingText := style.Plain(context.notice)
	if !context.isListing || !strings.HasPrefix(listingText, tr.FinishedHeading+"\n") || strings.Contains(listingText, tr.RunningHeading) {
		t.Errorf("expected only the finished group, got %q", listingText)
	}
	for _, task := range listing {
		if !strings.Contains(listingText, task.ID) || !strings.Contains(context.notice, styleTaskTime(task)) {
			t.Errorf("missing finished task or state colour for %s", task.ID)
		}
	}
}

func TestTheTaskCommandCanInspectAFinishedTask(t *testing.T) {
	managedTasks, _ := fixtureTasks()
	if _, err := invokeTaskCommand(t, managedTasks, "/tasks"); err != nil {
		t.Fatal(err)
	}
	context, err := invokeTaskCommand(t, managedTasks, "/task status build")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(context.notice, "build: failed") {
		t.Errorf("got %q, want the finished task's status", context.notice)
	}
}

func TestTheTaskCommandReportsOneStatus(t *testing.T) {
	managedTasks, _ := fixtureTasks()

	context, err := invokeTaskCommand(t, managedTasks, "/task status docs")
	if err != nil {
		t.Fatal(err)
	}

	if notice := context.notice; notice != "docs: running for 30s" {
		t.Errorf("got %q, want the task's own status", notice)
	}
}

func TestTheTaskCommandShowsWhatATaskPrinted(t *testing.T) {
	managedTasks, _ := fixtureTasks()

	context, err := invokeTaskCommand(t, managedTasks, "/task cat docs")
	if err != nil {
		t.Fatal(err)
	}

	if context.dialog == nil || context.dialog.Title != fmt.Sprintf(tr.TaskOutputTitle, "docs") {
		t.Fatal("the title should identify the task")
	}
	if status := context.dialog.Status; status != style.Normal("30s") {
		t.Errorf("got %q in the frame, want the running time", status)
	}
	if notice := context.notice; notice != "Serving HTTP on localhost port 8080 ..." {
		t.Errorf("got %q, want only the task's output", notice)
	}
}

func TestATaskThatPrintedNothingSaysSo(t *testing.T) {
	managedTasks, _ := fixtureTasks()
	managedTasks.Output = func(string) (tasks.Snapshot, error) {
		return tasks.Snapshot{ID: "docs", State: tasks.Running, Output: "   \n"}, nil
	}

	context, err := invokeTaskCommand(t, managedTasks, "/task cat docs")
	if err != nil {
		t.Fatal(err)
	}

	if context.dialog == nil || context.dialog.Status != style.Normal(tr.UnknownDuration) || context.notice != "" {
		t.Fatalf("want an empty body with only the timer in the frame, got %+v", context.dialog)
	}
	if !strings.Contains(context.dialog.PrintText(), fmt.Sprintf(tr.SilentTask, "running")) {
		t.Error("the printed status did not mention the lack of output")
	}
}

func TestStoppingATaskFromTheKeyboardTellsTheModel(t *testing.T) {
	managedTasks, actions := fixtureTasks()

	context, err := invokeTaskCommand(t, managedTasks, "/task stop docs")
	if err != nil {
		t.Fatal(err)
	}

	if len(actions.stopped) != 1 || actions.stopped[0] != "docs" {
		t.Errorf("got stopped %v, want the named task alone", actions.stopped)
	}
	if len(context.events) != 1 || context.events[0].Kind != caps.TaskStop {
		t.Fatalf("got events %#v, want the stop recorded", context.events)
	}
	notice, isShown := caps.TaskStopNotice(context.events[0])
	if !isShown || !strings.Contains(notice, "docs") || !strings.Contains(notice, "keyboard") {
		t.Errorf("got %q, want the recorded stop to name the task and the keyboard", notice)
	}
}

func TestStoppingAFinishedTaskRecordsNothing(t *testing.T) {
	managedTasks, actions := fixtureTasks()

	context, err := invokeTaskCommand(t, managedTasks, "/task stop build")
	if err != nil {
		t.Fatal(err)
	}

	if len(actions.stopped) != 0 || len(context.events) != 0 {
		t.Errorf("stopped %v and recorded %#v, want a finished task left alone", actions.stopped, context.events)
	}
	if !strings.HasPrefix(context.notice, "build: failed") {
		t.Errorf("got %q, want the finished task's status", context.notice)
	}
}

func TestATaskCanBeRestartedFromTheKeyboard(t *testing.T) {
	managedTasks, actions := fixtureTasks()

	context, err := invokeTaskCommand(t, managedTasks, "/task restart build")
	if err != nil {
		t.Fatal(err)
	}

	if len(actions.restarted) != 1 || actions.restarted[0] != "build" {
		t.Errorf("got restarted %v, want the named task alone", actions.restarted)
	}
	if context.success != fmt.Sprintf(tr.TaskRestarted, "build", 2) {
		t.Errorf("got %q, want the restart confirmed with its run", context.success)
	}
}

func TestDiscardingALiveTaskTellsTheModelItStopped(t *testing.T) {
	managedTasks, actions := fixtureTasks()

	context, err := invokeTaskCommand(t, managedTasks, "/task discard docs")
	if err != nil {
		t.Fatal(err)
	}

	if len(actions.discarded) != 1 || actions.discarded[0] != "docs" {
		t.Errorf("got discarded %v, want the named task alone", actions.discarded)
	}
	if len(context.events) != 1 || context.events[0].Kind != caps.TaskStop {
		t.Errorf("got events %#v, want the stop recorded", context.events)
	}
	if context.success != fmt.Sprintf(tr.TaskDiscarded, "docs: stopped") {
		t.Errorf("got %q, want the discard confirmed", context.success)
	}
}

func TestDiscardingAFinishedTaskRecordsNothing(t *testing.T) {
	managedTasks, _ := fixtureTasks()

	context, err := invokeTaskCommand(t, managedTasks, "/task discard build")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(context.success, "build") {
		t.Errorf("got %q, want it to confirm the task was discarded", context.success)
	}
	if len(context.events) != 0 {
		t.Errorf("got events %#v, want discarding a finished task to record nothing", context.events)
	}
}

func TestAnUnknownTaskIsRefused(t *testing.T) {
	managedTasks, _ := fixtureTasks()

	for _, input := range []string{
		"/task status ghost",
		"/task cat ghost",
		"/task stop ghost",
		"/task restart ghost",
		"/task discard ghost",
	} {
		if _, err := invokeTaskCommand(t, managedTasks, input); !errors.Is(err, errNoSuchTask) {
			t.Errorf("%s gave %v, want the task not to be found", input, err)
		}
	}
}

func TestTheTaskCommandRefusesAnIncompleteInvocation(t *testing.T) {
	managedTasks, _ := fixtureTasks()

	for _, input := range []string{"/task", "/task status", "/task cat", "/task output docs", "/task docs", "/task frobnicate docs", "/task prune docs"} {
		if _, err := invokeTaskCommand(t, managedTasks, input); !slash.IsUsageError(err) {
			t.Errorf("%s gave %v, want the usage to be shown", input, err)
		}
	}
}

func TestTheTaskCommandsAreAbsentWithoutAManager(t *testing.T) {
	registry := newCommandRegistry(t, commandEnvironment{})

	for _, input := range []string{"/tasks", "/task status docs"} {
		if _, isFound := registry.Find(input); isFound {
			t.Errorf("%s was offered with no task manager", input)
		}
	}
}

func TestPruningSweepsEveryFinishedTask(t *testing.T) {
	managedTasks, _ := fixtureTasks()

	context, err := invokeTaskCommand(t, managedTasks, "/task prune")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(context.success, "build") {
		t.Errorf("got %q, want the sweep to name what it pruned", context.success)
	}
	if strings.Contains(context.success, "docs") {
		t.Errorf("got %q, want the running task left alone", context.success)
	}
}

func TestTaskTimesExcludeApprovalAndKeepTheExitCodeBesideTheCommand(t *testing.T) {
	start := time.Unix(100, 0)
	task := tasks.Snapshot{
		State: tasks.Failed, StartedAt: start, EndedAt: start.Add(16 * time.Second), QuestionWait: 6 * time.Second,
		Run: 2, IsRespawning: true,
	}
	for _, test := range []struct{ failure, want string }{
		{"the command exited with status 1", " " + style.Failure(fmt.Sprintf(tr.TaskExitStatus, "1"))},
		{"exit status 127", " " + style.Failure(fmt.Sprintf(tr.TaskExitStatus, "127"))},
		{"exit status 1\nsecond line", ""},
		{"SIGKILL stopped the command", ""},
		{"exit status 99999", ""},
	} {
		task.Failure = test.failure
		if got := styleTaskTime(task); got != style.Failure("10s") {
			t.Errorf("failure %q: expected only the time in red, got %q", task.Failure, got)
		}
		if got := taskExitSuffix(task.Failure); got != test.want {
			t.Errorf("failure %q: got suffix %q, want %q", task.Failure, got, test.want)
		}
		if !strings.Contains(describeTask(task), task.Failure) {
			t.Errorf("/task status omitted %q", task.Failure)
		}
	}
	task.State, task.Failure = tasks.Done, ""
	if got := styleTaskTime(task); got != style.Dim("10s") {
		t.Errorf("expected a dim duration, got %q", got)
	}
}

func TestTaskOutputRemovesOnlyTheMatchingToolStatus(t *testing.T) {
	const failure = "the command exited with status 1"
	for _, test := range []struct{ output, failure, want string }{
		{"exit(1)", failure, ""},
		{"exit(1):\n  failed here\n", failure, "  failed here"},
		{"exit(1):\nexit(1):\ncommand output", failure, "exit(1):\ncommand output"},
		{"exit(2):\ncommand output", failure, "exit(2):\ncommand output"},
		{"exit(1):\ncommand output", "", "exit(1):\ncommand output"},
		{"progress\nnote: stopped.", "stopped", "progress"},
		{"progress\nnote: genuine.", "stopped", "progress\nnote: genuine."},
		{"stopped", "stopped", ""},
	} {
		if got := taskOutput(test.output, test.failure); got != test.want {
			t.Errorf("output %q, failure %q: got %q, want %q", test.output, test.failure, got, test.want)
		}
	}
}
