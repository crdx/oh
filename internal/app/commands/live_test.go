package commands

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/app/vt"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

func checkLiveDialog(t *testing.T, environment commandEnvironment, command string, goldenName string, changes ...func()) {
	t.Helper()
	checkLiveDialogAfter(t, environment, command, key.Key{Code: key.Unknown}, goldenName, changes...)
}

func checkLiveDialogAfter(
	t *testing.T, environment commandEnvironment, command string, keypress key.Key, goldenName string, changes ...func(),
) {
	t.Helper()
	const columns, lines = 86, 8
	content := openDialog(t, environment, newCommandRegistry(t, environment), command)
	dialog := overlay.New(content)
	if keypress.Code != key.Unknown && dialog.Apply(keypress) {
		t.Fatalf("%v closed %s", keypress, command)
	}
	var output strings.Builder
	now := time.Unix(100, 0)
	for frame, change := range append([]func(){nil}, changes...) {
		if change != nil {
			change()
			now = dialog.GetNextRefresh()
			if now.IsZero() {
				t.Fatalf("%s is not live", command)
			}
		}
		dialog.Refresh(now)
		screen := vt.New(columns, lines)
		if err := screen.Play(dialog.RenderFrame(columns, lines)); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&output, "=== %s / %d ===\n%s\n", command, frame+1, strings.Join(screen.OnScreen(), "\n"))
	}
	golden.Assert(t, goldenName+".txt", output.String())
}

func TestGoldenLiveTools(t *testing.T) {
	environment := fixtureEnvironment(t)
	callOf := func(number int, name string, path string) ToolCall {
		return ToolCall{Number: number, Request: agent.Event{Name: name, Arguments: fmt.Sprintf(`{"path":%q}`, path)}}
	}
	calls := []ToolCall{callOf(1, "read", "main.go"), callOf(3, "write", "notes.txt")}
	environment.tasks = withListing(environment.tasks, func() []tasks.Snapshot { return nil })
	environment.tasks.Calls = func() []ToolCall { return calls }
	checkLiveDialog(t, environment, "/tools", "live-tools",
		func() {
			calls[1].Result = &agent.Event{Status: agent.SuccessStatus, Took: 2 * time.Second, Text: "wrote notes.txt", RecordedAt: toolCallsStart.Add(2 * time.Second)}
		},
		func() {
			refused := callOf(2, "bash", "")
			refused.Result = &agent.Event{Status: agent.ErrorStatus, Text: "command is required", RecordedAt: toolCallsStart.Add(time.Second)}
			calls = []ToolCall{calls[0], refused, calls[1], callOf(4, "ls", "src")}
		},
		func() { calls = calls[:1] },
	)
}

func TestGoldenLiveTasks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		environment := fixtureEnvironment(t)
		task := tasks.Snapshot{ID: "docs", State: tasks.Queued, ToolName: "bash", Invocation: bashInvocation("just docs")}
		environment.tasks = withListing(environment.tasks, func() []tasks.Snapshot { return []tasks.Snapshot{task} })
		checkLiveDialog(t, environment, "/tools", "live-tasks",
			func() {
				task.State = tasks.Running
				task.StartedAt = time.Now().Add(-2 * time.Second)
			},
			func() {
				task.State = tasks.Done
				task.EndedAt = task.StartedAt.Add(4 * time.Second)
			},
			func() {
				task.State = tasks.Queued
				task.StartedAt, task.EndedAt = time.Time{}, time.Time{}
			},
		)
	})
}

func TestGoldenLiveTaskOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		environment := fixtureEnvironment(t)
		task := tasks.Snapshot{ID: "docs", State: tasks.Running, StartedAt: time.Now().Add(-2 * time.Second)}
		environment.tasks.Output = func(string) (tasks.Snapshot, error) { return task, nil }
		checkLiveDialog(t, environment, taskOutputLabel+"docs", "live-task-output",
			func() { task.Output = "first line\n\x1b[2Jpart" },
			func() { task.Output += "ial line\n" },
			func() {
				task.State = tasks.Done
				task.EndedAt = task.StartedAt.Add(5 * time.Second)
			},
		)
	})
}

func TestGoldenLiveSubagents(t *testing.T) {
	environment := fixtureEnvironment(t)
	var progress []SubagentProgress
	environment.subagents.Progress = func() []SubagentProgress { return progress }
	checkLiveDialog(t, environment, "/subs", "live-subs",
		func() {
			progress = []SubagentProgress{{Name: "tame-impala", State: "running", IsLive: true, IsTimed: true, Model: "Nova"}}
		},
		func() {
			progress[0].Duration = 4 * time.Second
		},
		func() {
			progress[0].State = "done"
			progress[0].IsLive = false
		},
	)
}

func TestGoldenLiveSessionInfo(t *testing.T) {
	environment := fixtureEnvironment(t)
	count := "#1"
	environment.getInfo = func() (document.Section, error) {
		return document.Section{Rows: [][]string{{"turn-count", count}}}, nil
	}
	checkLiveDialog(t, environment, "/info", "live-info", func() { count = "#2" })
}

func TestGoldenLiveGrants(t *testing.T) {
	environment := fixtureEnvironment(t)
	forwards, ports := fixturePortGrants()
	environment.forwards = forwards
	checkLiveDialog(t, environment, "/grants", "live-grants",
		func() { *ports = []uint16{8080} },
		func() { *ports = nil },
	)
}

func TestGoldenLiveContext(t *testing.T) {
	environment := fixtureEnvironment(t)
	sources := ContextSources{SystemPrompt: "# Environment"}
	environment.getContextSources = func() ContextSources { return sources }
	checkLiveDialog(t, environment, "/ctx", "live-context", func() {
		sources.SessionSources = []contextsource.Source{{Path: "/config/skills/notes/SKILL.md", EstimatedTokens: 200}}
	})
}

func TestGoldenTaskOutputStartsAtTheLatestLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		environment := fixtureEnvironment(t)
		task := tasks.Snapshot{ID: "build", State: tasks.Running, StartedAt: time.Now(), Output: "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight"}
		environment.tasks.Output = func(string) (tasks.Snapshot, error) { return task, nil }
		checkLiveDialog(t, environment, taskOutputLabel+"build", "task-output-tail",
			func() { task.Output += "\nnine\nten" },
			func() {
				task.Previous = []tasks.RunOutcome{{Run: 1, State: tasks.Failed, Output: task.Output + "\nBUILD FAILED"}}
				task.Run = 2
				task.Output = ""
			},
			func() { task.Output = "Starting again" },
		)
	})
}

func TestGoldenTaskStatusStaysInTheBorder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		environment := fixtureEnvironment(t)
		task := tasks.Snapshot{ID: "build", State: tasks.Running, StartedAt: time.Now().Add(-10 * time.Second)}
		environment.tasks.Output = func(string) (tasks.Snapshot, error) { return task, nil }
		dialog := overlay.New(taskOutputContent(t, environment.tasks, "build"))
		var frames strings.Builder
		capture := func(label string, columns int) {
			dialog.Refresh(time.Now())
			fmt.Fprintf(&frames, "=== %s ===\n%s\n", label, strutil.ShowEscapes(dialog.RenderFrame(columns, 4)))
			time.Sleep(time.Second)
		}
		capture("running without output", 60)
		task.Output = "first\nsecond"
		capture("running with output", 60)
		task.State, task.EndedAt = tasks.Done, time.Now()
		capture("done", 60)
		task.State, task.Failure = tasks.Failed, "the command exited with status 127"
		task.Output = "exit(127):\nnot found"
		capture("failed", 60)
		capture("failed in a narrow frame", 34)
		task.State, task.Failure = tasks.TimedOut, "time limit reached\n\x1b[2Jafter 12s"
		task.Output = ""
		capture("timed out without output", 34)
		golden.Assert(t, "task-status.ansi", frames.String())
	})
}

func TestGoldenLiveTasksStayAtTheTopWhenTheLastTaskFinishes(t *testing.T) {
	environment := fixtureEnvironment(t)
	var listing []tasks.Snapshot
	for _, name := range []string{"alpha", "bravo", "charlie", "delta", "echo"} {
		listing = append(listing, tasks.Snapshot{ID: name, State: tasks.Running, Invocation: bashInvocation("just check")})
	}
	environment.tasks = withListing(environment.tasks, func() []tasks.Snapshot { return listing })
	checkLiveDialogAfter(t, environment, "/tools", key.Key{Code: key.Home}, "live-tasks-overflow",
		func() { listing[4].State = tasks.Done },
		func() { listing[4].State = tasks.Running },
	)
}

func TestGoldenLongFailuresStayReadableAcrossRuns(t *testing.T) {
	const failure = "The command stopped (received SIGKILL)"
	start := time.Unix(100, 0)
	snapshot := tasks.Snapshot{
		ID:        "docs",
		Run:       2,
		State:     tasks.Failed,
		StartedAt: start,
		EndedAt:   start.Add(time.Minute),
		Failure:   failure,
		Output:    failure,
		Previous:  []tasks.RunOutcome{{Run: 1, State: tasks.Failed, Output: "starting", Failure: failure}},
	}
	contents := []document.Content{
		buildTaskOutputDialog(snapshot, describeNoCall),
		buildRunOutputDialog(snapshot, snapshot.Previous[0], describeNoCall),
	}
	var frames strings.Builder
	for _, columns := range []int{52, 120} {
		for _, content := range contents {
			screen := vt.New(columns, 6)
			if err := screen.Play(overlay.New(document.New(content)).RenderFrame(columns, 6)); err != nil {
				t.Fatal(err)
			}
			frame := strings.Join(screen.OnScreen(), "\n")
			if strings.Count(frame, "SIGKILL") != 1 {
				t.Fatalf("expected the complete reason exactly once:\n%s", frame)
			}
			fmt.Fprintln(&frames, frame)
		}
	}
	golden.Assert(t, "task-failure.txt", frames.String())
}

func TestGoldenColourlessActivityStates(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	defer style.Init(nil)()
	synctest.Test(t, func(t *testing.T) {
		environment := fixtureEnvironment(t)
		var listing []tasks.Snapshot
		var output strings.Builder
		for _, state := range []tasks.State{tasks.Running, tasks.Queued, tasks.Stopping, tasks.Done, tasks.Failed, tasks.Stopped, tasks.TimedOut} {
			task := tasks.Snapshot{ID: fmt.Sprintf("task-%d", len(listing)+1), State: state, Invocation: bashInvocation("just check")}
			if state != tasks.Queued {
				task.StartedAt = time.Now().Add(-time.Minute)
			}
			if !task.State.IsLive() {
				task.EndedAt = time.Now()
			}
			if state == tasks.Failed {
				task.Failure = "exit status 1"
			}
			listing = append(listing, task)
			fmt.Fprintln(&output, buildTaskOutputDialog(task, describeNoCall).Status)
		}
		environment.tasks = withListing(environment.tasks, func() []tasks.Snapshot { return listing })
		environment.subagents.Progress = func() []SubagentProgress {
			return []SubagentProgress{
				{Name: "calm-owl", State: "running", IsTimed: true, Duration: time.Minute, IsLive: true, Model: "Nova"},
				{Name: "calm-wren", State: "done", Model: "Nova"},
				{Name: "calm-duck", State: "failed", Model: "Nova"},
				{Name: "calm-hen", State: "stopped", Model: "Nova"},
			}
		}
		for _, command := range []string{"/tools", "/subs"} {
			content := openDialog(t, environment, newCommandRegistry(t, environment), command)
			fmt.Fprintln(&output, drawListing(content))
		}
		golden.Assert(t, "activity-no-colour.txt", output.String())
	})
}

func TestGoldenNewlyFinishedTasksAppearFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		environment := fixtureEnvironment(t)
		start := time.Now().Add(-10 * time.Second)
		listing := []tasks.Snapshot{
			{ID: "first", State: tasks.Running, StartedAt: start, Invocation: bashInvocation("just build")},
			{ID: "second", State: tasks.Done, StartedAt: start, EndedAt: start.Add(time.Second), Invocation: bashInvocation("just docs")},
			{ID: "third", State: tasks.Running, StartedAt: start, Invocation: bashInvocation("just check")},
			{ID: "fourth", State: tasks.Failed, StartedAt: start, EndedAt: start.Add(4 * time.Second), Failure: "exit status 1", Invocation: bashInvocation("just test")},
		}
		environment.tasks = withListing(environment.tasks, func() []tasks.Snapshot { return listing })
		checkLiveDialog(t, environment, "/tools", "task-finish-order",
			func() {
				listing[0].State = tasks.Done
				listing[0].EndedAt = time.Now()
			},
			func() {
				listing[2].State = tasks.Stopped
				listing[2].EndedAt = time.Now()
			},
		)
		var names []string
		for _, task := range listing {
			names = append(names, task.ID)
		}
		if got := strings.Join(names, " "); got != "first second third fourth" {
			t.Errorf("the dialog reordered the manager's tasks: %s", got)
		}
	})
}

func TestGoldenIdenticalTaskOutputRewrapsWhenHistoryChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const columns, lines = 24, 6
		environment := fixtureEnvironment(t)
		task := tasks.Snapshot{ID: "docs", State: tasks.Running, Run: 1, StartedAt: time.Now(), Output: "1234567890123456"}
		environment.tasks.Output = func(string) (tasks.Snapshot, error) { return task, nil }
		dialog := overlay.New(taskOutputContent(t, environment.tasks, "docs"))
		var output strings.Builder
		capture := func(label string) {
			t.Helper()
			dialog.Refresh(time.Now())
			frame := dialog.RenderFrame(columns, lines)
			reopened := overlay.New(document.New(buildTaskOutputDialog(task, describeNoCall))).RenderFrame(columns, lines)
			if frame != reopened {
				t.Errorf("%s: live output differs from reopening the task:\n%s\nwant:\n%s", label, style.Strip(frame), style.Strip(reopened))
			}
			screen := vt.New(columns, lines)
			if err := screen.Play(frame); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&output, "=== %s ===\n%s\n", label, strings.Join(screen.OnScreen(), "\n"))
			time.Sleep(time.Second)
		}
		capture("first run")
		task.Previous = []tasks.RunOutcome{{Run: 1, State: tasks.Done, Output: task.Output}}
		task.Run, task.StartedAt = 2, time.Now()
		capture("same output after respawn")
		task.Previous = nil
		task.Run, task.StartedAt = 1, time.Now()
		capture("same output without history")
		golden.Assert(t, "task-output-respawn.txt", output.String())
	})
}

func describeNoCall(agent.Event) call.Label {
	return call.Label{}
}
