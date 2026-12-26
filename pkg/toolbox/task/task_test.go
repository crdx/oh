package task_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/task"
)

func perform(t *testing.T, manager *tasks.Manager, arguments string) string {
	t.Helper()
	call, err := task.New(manager).Parse(arguments)
	if err != nil {
		t.Fatal(err)
	}
	result, err := call.Exec(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return result.Output
}

func TestTheTaskToolRetainsPreviousRunOutput(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	manager.Restore([]tasks.Snapshot{{ID: "task-3", State: tasks.Done, Run: 2, Output: "second", Previous: []tasks.RunOutcome{{Run: 1, State: tasks.Failed, Output: "first"}}}})
	output := perform(t, manager, `{"action":"output","name":"task-3"}`)
	if !strings.Contains(output, "first") || !strings.Contains(output, "second") {
		t.Errorf("run output omitted: %q", output)
	}
}

func TestTheTaskToolNamesTheArgumentsOfAnEarlierRunThatDiffer(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	old := &tasks.Invocation{Arguments: `{"command":"old"}`}
	current := &tasks.Invocation{Arguments: `{"command":"new"}`}
	manager.Restore([]tasks.Snapshot{{
		ID:         "dev",
		State:      tasks.Done,
		Run:        3,
		Output:     "third",
		Invocation: current,
		Previous: []tasks.RunOutcome{
			{Run: 1, State: tasks.Failed, Output: "first", Invocation: old},
			{Run: 2, State: tasks.Done, Output: "second", Invocation: current},
		},
	}})
	output := perform(t, manager, `{"action":"output","name":"dev"}`)
	for _, want := range []string{"run 1, with arguments {\"command\":\"old\"}: failed\nfirst", "run 2: done\nsecond", "third"} {
		if !strings.Contains(output, want) {
			t.Errorf("output %q lacks %q", output, want)
		}
	}
}

func TestTaskActionsRenderCompleteSubjects(t *testing.T) {
	for _, test := range []struct {
		arguments task.Args
		subject   string
		qualifier string
	}{
		{task.Args{Action: task.ActionStatus, Name: "task-7"}, "task-7", ""},
		{task.Args{Action: task.ActionOutput, Name: "task-7"}, "task-7", ""},
		{task.Args{Action: task.ActionStop, Name: "task-7"}, "task-7", ""},
		{task.Args{Action: task.ActionRestart, Name: "task-7"}, "task-7", ""},
		{task.Args{Action: task.ActionDiscard, Name: "task-7"}, "task-7", ""},
		{task.Args{Action: task.ActionList}, "tasks", ""},
	} {
		rendering := task.Describe(test.arguments)
		if rendering.Subject != test.subject || rendering.Qualifier != test.qualifier {
			t.Errorf("%s rendered %+v, want %q %q", test.arguments.Action, rendering, test.subject, test.qualifier)
		}
	}
}

func TestTheTaskInterfaceHasNoWaitActionOrDuration(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	subject := task.New(manager)
	action := subject.GetSchema().Find("action")
	if action == nil || !slices.Equal(action.Values, []string{"status", "output", "stop", "list", "restart", "discard"}) {
		t.Fatalf("unexpected task actions: %+v", action)
	}
	if subject.GetSchema().Find("seconds") != nil {
		t.Error("task schema still offers the removed wait duration")
	}
	for _, arguments := range []string{
		`{"action":"wait","name":"task-1"}`,
		`{"action":"status","name":"task-1","seconds":30}`,
	} {
		if _, err := subject.Parse(arguments); err == nil {
			t.Errorf("task accepted removed wait parameters: %s", arguments)
		}
	}
}

func TestTaskStatusNamesLaterRunsAndTheRespawnLimit(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	manager.Restore([]tasks.Snapshot{
		{ID: "first", State: tasks.Done, Run: 1},
		{ID: "second", State: tasks.Done, Run: 2},
		{ID: "watch", State: tasks.Done, Run: 3, IsRespawnLimitReached: true},
	})
	for name, want := range map[string]string{
		"first":  "first: done",
		"second": "second: done, run 2",
		"watch":  "watch: done, run 3, " + tasks.FormatRespawnLimitReason(),
	} {
		if status := perform(t, manager, `{"action":"status","name":"`+name+`"}`); status != want {
			t.Errorf("status said %q, want %q", status, want)
		}
	}
}

func TestAFinishedTaskWithoutOutputExpectsNoMore(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	manager.Restore([]tasks.Snapshot{{ID: "quiet", State: tasks.Done, Run: 1}})

	if output := perform(t, manager, `{"action":"output","name":"quiet"}`); output != "quiet: done; no output" {
		t.Errorf("got %q, want the finished task to report no output", output)
	}
}

func TestStoppingATaskNamesWhoStoppedIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		stopped := make(chan string, 1)
		if _, err := manager.Start(t.Context(), "watch", "bash", true, true, func(ctx context.Context) (tool.ToolCallResult, error) {
			<-ctx.Done()
			stopped <- stop.GetSentence(ctx)
			return tool.ToolCallResult{}, ctx.Err()
		}, nil); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		if status := perform(t, manager, `{"action":"stop","name":"watch"}`); status != "watch: stopping" {
			t.Errorf("got %q, want the stop without a promise to respawn", status)
		}
		if sentence := <-stopped; sentence != "agent stopped it" {
			t.Errorf("got %q, want the agent named as the reason", sentence)
		}
	})
}

func TestTaskOutputRefusesAnUnknownTask(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	call, err := task.New(manager).Parse(`{"action":"output","name":"missing-task"}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call.Exec(t.Context()); err == nil || !strings.Contains(err.Error(), "missing-task") {
		t.Errorf("unknown task output returned %v", err)
	}
}

func TestTaskListLeavesForegroundCallsAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		snapshot, err := manager.Start(t.Context(), "", "bash", false, false, func(context.Context) (tool.ToolCallResult, error) {
			return tool.ToolCallResult{Output: "done"}, nil
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := manager.WaitOrDetach(t.Context(), snapshot.ID); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if result := perform(t, manager, `{"action":"list"}`); !strings.Contains(result, "no background tasks") {
			t.Errorf("task list included a foreground call: %q", result)
		}
		if listed := manager.ListAll(); len(listed) != 1 || listed[0].ID != snapshot.ID {
			t.Errorf("the foreground call is gone: %+v", listed)
		}
	})
}
