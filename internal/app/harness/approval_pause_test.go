package harness

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/pkg/question"
)

const (
	approvalIdleGrace = 30 * time.Second
	approvalActive    = 3 * time.Minute
	approvalIdle      = time.Minute
)

type activePresence struct {
	mutex       sync.Mutex
	activeUntil time.Time
}

func (self *activePresence) IdleTime() (time.Duration, bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	return max(time.Since(self.activeUntil), 0), true
}

func pausedApprovalStream(t *testing.T, isIdle bool) string {
	t.Helper()

	var stream string
	synctest.Test(t, func(t *testing.T) {
		var screenOutput strings.Builder
		self := slashCommandFixture(t, caps.Read)
		self.screen = output.NewTerminalOfSize(&screenOutput, replayColumns, replayLines)
		inputLine := edit.NewInput(nil)

		presence := &activePresence{activeUntil: time.Now().Add(approvalActive)}
		broker := question.NewBrokerWithPresence(presence)
		t.Cleanup(broker.Open())
		self.question.broker = broker

		result := make(chan error, 1)
		go func() {
			result <- fetchApproval.ask(t.Context(), broker, permission.Setting{Rule: permission.Ask}, "some page")
		}()
		<-broker.Changes()
		self.onQuestionChange()

		time.Sleep(approvalActive)
		if isIdle {
			time.Sleep(approvalIdleGrace + approvalIdle)
		}
		synctest.Wait()
		self.show(inputLine)
		stream = screenOutput.String()

		allowApprovalOnce(self)
		if err := <-result; err != nil {
			t.Fatalf("the approval failed: %v", err)
		}
	})

	return stream
}

func TestGoldenAnApprovalCountsDownOnlyWhileThePersonIsIdle(t *testing.T) {
	passes := map[string]func() string{
		"paused while the person is active": func() string { return pausedApprovalStream(t, false) },
		"counting once the person is idle":  func() string { return pausedApprovalStream(t, true) },
	}

	compareWithGolden(t, "approval-pause", ".ansi", passes)
	compareWithGolden(t, "approval-pause", ".screen", shownPasses(t, passes))
}
