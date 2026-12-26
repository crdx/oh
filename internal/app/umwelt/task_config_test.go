package umwelt

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/interrupt"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
)

func TestReloadingTheBackgroundDelayLeavesTheExistingManager(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeLiveConfig(t, path, "[experimental]\nbackground_after_seconds = 2\n")
	self := testConversation(t, &bytes.Buffer{})
	prepareLiveConfig(t, self, path)
	self.tasks = tasks.New(t.Context())
	t.Cleanup(self.tasks.Close)
	configureTaskManager(self.tasks, self.experimental)
	if got := self.tasks.GetForegroundLimit(); got != 2*time.Second {
		t.Fatalf("initial delay is %s", got)
	}
	writeLiveConfig(t, path, "[experimental]\nbackground_after_seconds = 7\n")
	settleLiveConfig(t, self)
	if got := self.tasks.GetForegroundLimit(); got != 2*time.Second {
		t.Errorf("reloaded delay is %s", got)
	}
}

func TestGoldenTaskAndTimeoutReloadConfirmationIsNextRun(t *testing.T) {
	passes := map[string]func() string{
		"task settings": func() string {
			return reloadConfirmation([]config.SourceChange{{Path: "config.toml", Settings: []string{"experimental.background_after_seconds", "experimental.maximum_running_tasks"}}}, config.ReachOf)
		},
		"request settings": func() string {
			return reloadConfirmation([]config.SourceChange{{Path: "config.toml", Settings: []string{"experimental.response_timeout", "experimental.stream_idle_timeout"}}}, config.ReachOf)
		},
	}
	compareWithGolden(t, "next-run-task-settings", ".screen", passes)
}

func TestOnlyASentMessageSendsARunningForegroundTaskToTheBackground(t *testing.T) {
	for _, test := range []struct {
		cause        interrupt.Cause
		isBackground bool
	}{
		{interrupt.Replacement, true},
		{interrupt.Escape, false},
		{interrupt.ControlD, false},
		{interrupt.ControlZ, false},
		{interrupt.AccessChange, false},
		{interrupt.SignalInterrupt, false},
	} {
		t.Run(string(test.cause), func(t *testing.T) {
			self := testConversation(t, &bytes.Buffer{})
			self.tasks = tasks.New(t.Context())
			t.Cleanup(self.tasks.Close)
			configureTaskManager(self.tasks, self.experimental)
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			started := make(chan struct{})
			snapshot, err := self.tasks.Start(ctx, "", "bash", false, false, func(ctx context.Context) (tool.ToolCallResult, error) {
				close(started)
				<-ctx.Done()
				return tool.ToolCallResult{}, ctx.Err()
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				<-started
				cancel(interrupt.Because(test.cause))
			}()
			_, isBackground, err := self.tasks.WaitOrDetach(ctx, snapshot.ID)
			if isBackground != test.isBackground {
				t.Fatalf("the interrupted task returned background=%t, %v", isBackground, err)
			}
			status, statusErr := self.tasks.GetStatus(snapshot.ID)
			if statusErr != nil {
				t.Fatal(statusErr)
			}
			if test.isBackground && status.State != tasks.Running {
				t.Errorf("the backgrounded task is %s", status.State)
			}
			if !test.isBackground && (err == nil || status.State == tasks.Running) {
				t.Errorf("the interrupted task was not stopped: %v, %s", err, status.State)
			}
		})
	}
}

func TestEveryBackgroundableBuiltinMakesTasksAvailable(t *testing.T) {
	settings, err := config.LoadSources()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range toolset.BackgroundableNames {
		if !areTaskStartsAvailable(settings, []string{"read", name}) {
			t.Errorf("a session offering %s cannot start a task", name)
		}
	}
	if areTaskStartsAvailable(settings, []string{"read", "edit"}) {
		t.Error("a session with no backgroundable tool can start a task")
	}
}
