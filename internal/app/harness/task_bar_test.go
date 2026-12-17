package harness

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
)

type taskBarGoldenWorld struct {
	endedTasks     []tasks.Snapshot
	liveTasks      []string
	foreground     int
	liveForeground int
	taskedPorts    map[uint16]string
}

func TestGoldenTheTaskSegmentsDrawTheTaskManagerThroughTheBar(t *testing.T) {
	passes := map[string]func() string{
		"a busy session shows only live and lingering tasks": func() string {
			return taskBarGoldenStream(t, func(now time.Time) taskBarGoldenWorld {
				var endedTasks []tasks.Snapshot
				for index := range 40 {
					endedTasks = append(endedTasks, tasks.Snapshot{
						ID:      fmt.Sprintf("build-%d", index+1),
						Run:     1,
						State:   tasks.Done,
						EndedAt: now.Add(-time.Hour),
					})
				}
				endedTasks = append(endedTasks, tasks.Snapshot{ID: "lint", Run: 1, State: tasks.Failed, EndedAt: now.Add(-2 * time.Second)})
				return taskBarGoldenWorld{endedTasks: endedTasks, liveTasks: []string{"serve"}}
			})
		},
		"a ghost just inside its linger": func() string {
			return taskBarGoldenStream(t, func(now time.Time) taskBarGoldenWorld {
				return taskBarGoldenWorld{endedTasks: []tasks.Snapshot{
					{ID: "check", Run: 1, State: tasks.Done, EndedAt: now.Add(-9 * time.Second)},
				}}
			})
		},
		"a ghost at the end of its linger": func() string {
			return taskBarGoldenStream(t, func(now time.Time) taskBarGoldenWorld {
				return taskBarGoldenWorld{endedTasks: []tasks.Snapshot{
					{ID: "check", Run: 1, State: tasks.Done, EndedAt: now.Add(-10 * time.Second)},
				}}
			})
		},
		"a port held by a live task": func() string {
			return taskBarGoldenStream(t, func(time.Time) taskBarGoldenWorld {
				return taskBarGoldenWorld{liveTasks: []string{"docs"}, taskedPorts: map[uint16]string{8000: "docs"}}
			})
		},
		"a port held by a task that ended long ago": func() string {
			return taskBarGoldenStream(t, func(now time.Time) taskBarGoldenWorld {
				return taskBarGoldenWorld{
					endedTasks:  []tasks.Snapshot{{ID: "docs", Run: 1, State: tasks.Failed, EndedAt: now.Add(-time.Hour)}},
					taskedPorts: map[uint16]string{8000: "docs"},
				}
			})
		},
		"a foreground call stays out of the bar": func() string {
			return taskBarGoldenStream(t, func(time.Time) taskBarGoldenWorld {
				return taskBarGoldenWorld{foreground: 1, liveForeground: 1}
			})
		},
	}
	compareWithGolden(t, "task-bar", ".ansi", passes)
	compareWithGolden(t, "task-bar", ".screen", shownPasses(t, passes))
}

func taskBarGoldenStream(t *testing.T, build func(now time.Time) taskBarGoldenWorld) string {
	t.Helper()

	return drawnOnAStoppedClock(t, func(t *testing.T) string {
		t.Helper()

		world := build(time.Now())
		manager := tasks.New(t.Context())
		defer manager.Close()
		manager.Restore(world.endedTasks)

		release := make(chan struct{})
		defer synctest.Wait()
		defer close(release)
		for _, name := range world.liveTasks {
			_, err := manager.Start(t.Context(), name, "bash", true, false, func(context.Context) (tool.ToolCallResult, error) {
				<-release
				return tool.ToolCallResult{}, nil
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
		}
		for range world.liveForeground {
			_, err := manager.Start(t.Context(), "", "bash", false, false, func(context.Context) (tool.ToolCallResult, error) {
				<-release
				return tool.ToolCallResult{}, nil
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
		}
		for range world.foreground {
			snapshot, err := manager.Start(t.Context(), "", "bash", false, false, func(context.Context) (tool.ToolCallResult, error) {
				return tool.ToolCallResult{Output: "done"}, nil
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := manager.WaitOrDetach(t.Context(), snapshot.ID); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()

		forwards := portgrant.NewForwards(portgrant.Forwarder{
			Forward: func(uint16) error { return nil },
			Revoke:  func(uint16) error { return nil },
		}, "127.9.9.9")
		forwards.SetOwners(manager)
		for port, taskName := range world.taskedPorts {
			if _, err := forwards.ForwardRoute(portgrant.Route{Port: port, TaskName: taskName}); err != nil {
				t.Fatal(err)
			}
		}

		held := &App{
			mode:     caps.NewMode(caps.All()),
			tasks:    manager,
			forwards: forwards,
		}
		layout, err := configFrom(t, `
			[bar.top]
			left = []
			center = []
			right = []

			[bar.bottom]
			left = [{ segment = "tasks" }, { segment = "forwards" }]
			center = []
			right = []
		`).BuildLayout(availableSegments(work.At(workspaceMarker), held))
		if err != nil {
			t.Fatal(err)
		}

		return renderBar(layout, segment.BottomLeft)
	})
}
