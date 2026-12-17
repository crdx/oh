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
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/toolbox/bash"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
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

func describeFixtureCall(snapshot tasks.Snapshot) call.Label {
	var arguments bash.Args
	if snapshot.Invocation != nil {
		_ = json.Unmarshal([]byte(snapshot.Invocation.Arguments), &arguments)
	}
	rendering := bash.Describe(arguments)
	label := call.LabelForRendering(rendering)
	label.Intent = rendering.Intent
	return label
}

func bashInvocationWithIntent(command string, intent string) *tasks.Invocation {
	arguments, err := json.Marshal(map[string]string{"command": command, "intent": intent})
	if err != nil {
		panic(err)
	}
	return &tasks.Invocation{Arguments: string(arguments)}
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
		List:    func() []tasks.Snapshot { return listing },
		ListAll: func() []tasks.Snapshot { return listing },
		Status:  find,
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
		DescribeCall: describeFixtureCall,
	}

	return managedTasks, actions
}

func withListing(managedTasks Tasks, list func() []tasks.Snapshot) Tasks {
	find := func(name string) (tasks.Snapshot, error) {
		for _, snapshot := range list() {
			if snapshot.ID == name {
				return snapshot, nil
			}
		}

		return tasks.Snapshot{}, errNoSuchTask
	}
	managedTasks.List = list
	managedTasks.ListAll = list
	managedTasks.Status = find
	managedTasks.Output = find
	return managedTasks
}

func openTasks(t *testing.T, managedTasks Tasks) (*commandTestContext, error) {
	t.Helper()

	registry := newCommandRegistry(t, commandEnvironment{tasks: managedTasks})
	invocation, isFound := registry.Find("/" + TasksCommandName)
	if !isFound {
		t.Fatal("did not find /tasks")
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
	managedTasks = withListing(managedTasks, func() []tasks.Snapshot { return listing })

	context, err := openTasks(t, managedTasks)
	if err != nil {
		t.Fatal(err)
	}
	notice := strings.Replace(style.Plain(context.notice), "› ", "  ", 1)
	groups := strings.Split(notice, "\n\n")
	if len(groups) != 2 {
		t.Fatalf("expected separate running and finished groups, got %q", notice)
	}
	for index, group := range []struct {
		heading string
		tasks   []string
	}{
		{tr.RunningHeading, []string{"queued", "running", "stopping"}},
		{tr.FinishedHeading, []string{"done ✓", "failed ✗", "stopped –", "timed_out ✗"}},
	} {
		lines := strings.Split(groups[index], "\n")
		if len(lines) != len(group.tasks)+1 || lines[0] != group.heading {
			t.Fatalf("unexpected group: %q", lines)
		}
		for at, task := range group.tasks {
			if !strings.HasPrefix(lines[at+1]+"  ", "  "+task+"  ") {
				t.Errorf("wrong row for %s: %q", task, lines[at+1])
			}
		}
	}
	for index, state := range []tasks.State{tasks.Done, tasks.Queued, tasks.Failed, tasks.Running, tasks.Stopped, tasks.Stopping, tasks.TimedOut} {
		if listing[index].State != state {
			t.Fatal("listing changed the stored tasks")
		}
	}

	if context.view == nil || !strings.HasPrefix(context.view.Title(), tr.TasksDialogTitle) {
		t.Error("expected a dialog title")
	}
}

func TestTaskOutcomesCarryAQuietTimeAndTheCallRowMark(t *testing.T) {
	for _, test := range []struct {
		state tasks.State
		paint style.Style
		mark  string
	}{
		{state: tasks.Done, paint: style.Dim, mark: style.Success("✓")},
		{state: tasks.Stopped, paint: style.Dim, mark: style.CancelledCall("–")},
		{state: tasks.Failed, paint: style.Dim, mark: style.Failure("✗")},
		{state: tasks.TimedOut, paint: style.Dim, mark: style.Failure("✗")},
	} {
		item := taskActivity(tasks.Snapshot{State: test.state}).item("")
		if want := test.paint(tr.UnknownDuration); item.Status != want {
			t.Errorf("%s time was %q, want %q", test.state, item.Status, want)
		}
		if item.Mark != test.mark {
			t.Errorf("%s mark was %q, want %q", test.state, item.Mark, test.mark)
		}
	}
}

func TestTheTasksCommandKeepsTheFinishedGroupAfterTheLastTaskEnds(t *testing.T) {
	managedTasks, _ := fixtureTasks()
	listing := []tasks.Snapshot{}
	for _, state := range []tasks.State{tasks.Done, tasks.Failed, tasks.Stopped, tasks.TimedOut} {
		listing = append(listing, tasks.Snapshot{ID: string(state), State: state})
	}
	managedTasks = withListing(managedTasks, func() []tasks.Snapshot { return listing })

	context, err := openTasks(t, managedTasks)
	if err != nil {
		t.Fatal(err)
	}
	listingText := style.Plain(context.notice)
	if !strings.HasPrefix(listingText, tr.FinishedHeading+"\n") || strings.Contains(listingText, tr.RunningHeading) {
		t.Errorf("expected only the finished group, got %q", listingText)
	}
	for _, task := range listing {
		item := taskActivity(task).item(tr.FinishedHeading)
		if !strings.Contains(listingText, task.ID) || !strings.Contains(context.notice, item.Mark) {
			t.Errorf("missing finished task or its mark for %s", task.ID)
		}
	}
}

func pressOnTask(t *testing.T, managedTasks Tasks, name string, letter rune) *commandTestContext {
	t.Helper()
	context, err := openTasks(t, managedTasks)
	if err != nil {
		t.Fatal(err)
	}
	view := context.view
	view.Apply(key.Key{Code: key.Home})
	for range managedTasks.List() {
		if strings.HasSuffix(view.Title(), " "+name) {
			break
		}
		view.Apply(key.Key{Code: key.Down})
	}
	if !strings.HasSuffix(view.Title(), " "+name) {
		t.Fatalf("could not choose %s, got %q", name, view.Title())
	}
	if !view.Apply(key.Key{Code: key.Rune, Value: letter}) {
		t.Fatalf("the dialog did not use %c", letter)
	}
	return context
}

func TestTheTaskPaneShowsItsCommandAndWhatATaskPrinted(t *testing.T) {
	managedTasks, _ := fixtureTasks()

	content, err := managedTasks.outputDialog("docs")
	if err != nil {
		t.Fatal(err)
	}

	if content.Title != fmt.Sprintf(tr.TaskOutputTitle, "docs") {
		t.Fatal("the title should identify the task")
	}
	if content.Status != style.Normal("30s") {
		t.Errorf("got %q in the frame, want the running time", content.Status)
	}
	want := "$ python3 -m http.server 8080\n\nServing HTTP on localhost port 8080 ..."
	if text := style.Plain(strings.Join(content.Rows(0), "\n")); text != want {
		t.Errorf("got %q, want the task's command and output", text)
	}
}

func TestATaskThatPrintedNothingHasAnEmptyPane(t *testing.T) {
	managedTasks, _ := fixtureTasks()
	managedTasks.Output = func(string) (tasks.Snapshot, error) {
		return tasks.Snapshot{ID: "docs", State: tasks.Running, Output: "   \n"}, nil
	}

	content, err := managedTasks.outputDialog("docs")
	if err != nil {
		t.Fatal(err)
	}

	if content.Status != "" || len(content.Rows(0)) != 0 {
		t.Fatalf("want an empty body and an empty frame before the task starts, got %+v", content)
	}
}

func TestStoppingATaskFromTheKeyboardTellsTheModel(t *testing.T) {
	managedTasks, actions := fixtureTasks()

	context := pressOnTask(t, managedTasks, "docs", stopTaskKey)

	if len(actions.stopped) != 1 || actions.stopped[0] != "docs" {
		t.Errorf("got stopped %v, want the chosen task alone", actions.stopped)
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

	context := pressOnTask(t, managedTasks, "build", stopTaskKey)

	if len(actions.stopped) != 0 || len(context.events) != 0 {
		t.Errorf("stopped %v and recorded %#v, want a finished task left alone", actions.stopped, context.events)
	}
	if !strings.HasPrefix(context.notice, "build: failed") {
		t.Errorf("got %q, want the finished task's status", context.notice)
	}
}

func TestATaskCanBeRestartedFromTheKeyboard(t *testing.T) {
	managedTasks, actions := fixtureTasks()

	context := pressOnTask(t, managedTasks, "build", restartTaskKey)

	if len(actions.restarted) != 1 || actions.restarted[0] != "build" {
		t.Errorf("got restarted %v, want the chosen task alone", actions.restarted)
	}
	if context.success != fmt.Sprintf(tr.TaskRestarted, "build", 2) {
		t.Errorf("got %q, want the restart confirmed with its run", context.success)
	}
}

func TestDiscardingALiveTaskTellsTheModelItStopped(t *testing.T) {
	managedTasks, actions := fixtureTasks()

	context := pressOnTask(t, managedTasks, "docs", discardTaskKey)

	if len(actions.discarded) != 1 || actions.discarded[0] != "docs" {
		t.Errorf("got discarded %v, want the chosen task alone", actions.discarded)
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

	context := pressOnTask(t, managedTasks, "build", discardTaskKey)

	if !strings.Contains(context.success, "build") {
		t.Errorf("got %q, want it to confirm the task was discarded", context.success)
	}
	if len(context.events) != 0 {
		t.Errorf("got events %#v, want discarding a finished task to record nothing", context.events)
	}
}

func TestAFailedTaskActionIsShownAsAnError(t *testing.T) {
	managedTasks, _ := fixtureTasks()
	managedTasks.Restart = func(string) (tasks.Snapshot, error) { return tasks.Snapshot{}, errNoSuchTask }

	context := pressOnTask(t, managedTasks, "build", restartTaskKey)

	if context.notice != style.Error(errNoSuchTask) || context.success != "" {
		t.Errorf("got notice %q and success %q, want the failure alone", context.notice, context.success)
	}
}

func TestTheTasksCommandIsAbsentWithoutAManager(t *testing.T) {
	registry := newCommandRegistry(t, commandEnvironment{})

	if _, isFound := registry.Find("/tasks"); isFound {
		t.Error("/tasks was offered with no task manager")
	}
}

func foregroundTasksFixture(t *testing.T) Tasks {
	t.Helper()

	managedTasks, _ := fixtureTasks()
	foreground := tasks.Snapshot{
		ID: "bash-9", ToolName: "bash", Invocation: bashInvocation("echo hi"), State: tasks.Done, Run: 1,
		StartedAt: time.Now().Add(-time.Second), EndedAt: time.Now(),
	}
	managedTasks = withListing(managedTasks, func() []tasks.Snapshot { return nil })
	managedTasks.ListAll = func() []tasks.Snapshot { return []tasks.Snapshot{foreground} }
	return managedTasks
}

func TestTheForegroundKeyShowsAndHidesForegroundCalls(t *testing.T) {
	context, err := openTasks(t, foregroundTasksFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	view := context.view
	rows := func() string {
		return style.Plain(strings.Join(view.Draw(120, 20), "\n"))
	}

	if rows() != tr.NoTasks || strings.Contains(rows(), "bash-9") {
		t.Fatalf("got %q, want no tasks listed before f", rows())
	}
	if !view.Apply(key.Key{Code: key.Rune, Value: foregroundTasksKey}) {
		t.Fatal("the dialog did not use f")
	}
	if !strings.Contains(rows(), "bash-9") {
		t.Errorf("f did not show the foreground call: %q", rows())
	}
	if view.Apply(key.Key{Code: key.Rune, Value: foregroundTasksKey}) {
		t.Fatal("the dialog kept the pane after f hid it")
	}
	if strings.Contains(rows(), "bash-9") {
		t.Errorf("f did not hide the foreground call: %q", rows())
	}
}

func TestTheShortcutReferenceListsEveryTaskKey(t *testing.T) {
	managedTasks, _ := fixtureTasks()
	listed := map[string]bool{}
	for _, section := range tr.KeyboardShortcuts(false, "") {
		for _, shortcut := range section.Shortcuts {
			listed[section.Heading+" "+shortcut.Keys] = true
		}
	}
	for _, action := range managedTasks.actions(newCommandTestContext(t), new(bool)) {
		if !listed["Tasks "+string(action.Letter)] {
			t.Errorf("the shortcut reference leaves out %c", action.Letter)
		}
	}
}

func TestTaskTimesExcludeApprovalAndQuietlyNameTheExitCode(t *testing.T) {
	start := time.Unix(100, 0)
	task := tasks.Snapshot{
		State: tasks.Failed, StartedAt: start, EndedAt: start.Add(16 * time.Second), QuestionWait: 6 * time.Second,
		Run: 2, IsRespawning: true,
	}
	for _, test := range []struct{ failure, want string }{
		{"the command exited with status 1", style.Dim(fmt.Sprintf(tr.TaskExitStatus, "1"))},
		{"exit status 127", style.Dim(fmt.Sprintf(tr.TaskExitStatus, "127"))},
		{"exit status 1\nsecond line", style.Dim("exit status 1 second line")},
		{"SIGKILL stopped the command", style.Dim("SIGKILL stopped the command")},
		{"exit status 99999", style.Dim("exit status 99999")},
	} {
		task.Failure = test.failure
		if got := taskActivity(task).status(); got != style.Dim("10s") {
			t.Errorf("failure %q: expected only a dim time, got %q", task.Failure, got)
		}
		if got := taskFailureDetail(task.Failure); got != test.want {
			t.Errorf("failure %q: got detail %q, want %q", task.Failure, got, test.want)
		}
		if !strings.Contains(describeTask(task), task.Failure) {
			t.Errorf("the task description omitted %q", task.Failure)
		}
	}
	task.State, task.Failure = tasks.Done, ""
	if got := taskActivity(task).status(); got != style.Dim("10s") {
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

func TestALiveTaskWithoutATimeShowsNoDash(t *testing.T) {
	for _, state := range []tasks.State{tasks.Queued, tasks.Running, tasks.Stopping} {
		snapshot := tasks.Snapshot{ID: "docs", State: state, Run: 2}
		if item := taskActivity(snapshot).item(""); item.Status != "" || item.Mark != "" {
			t.Errorf("%s drew %q and %q, want nothing beside its name", state, item.Mark, item.Status)
		}
		if got, want := taskFrameStatus(snapshot), style.Dim(fmt.Sprintf(tr.TaskRun, 2)); got != want {
			t.Errorf("%s framed %q, want only its run", state, got)
		}
	}
	started := tasks.Snapshot{ID: "docs", State: tasks.Running, StartedAt: time.Now()}
	if got := taskActivity(started).status(); got != style.Normal("0s") {
		t.Errorf("a started task drew %q, want its time", got)
	}
}
