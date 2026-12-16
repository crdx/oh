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

const (
	batchDraft  = "Keep this draft until the batch is settled."
	batchActive = 7 * time.Minute
)

func pausedBatchStream(t *testing.T, isBatched bool) string {
	t.Helper()

	var stream string
	synctest.Test(t, func(t *testing.T) {
		var screenOutput strings.Builder
		self := slashCommandFixture(t, caps.Read)
		self.screen = output.NewTerminalOfSize(&screenOutput, replayColumns, replayLines)
		inputLine := edit.NewInput(nil)
		inputLine.Insert(batchDraft)

		presence := &activePresence{activeUntil: time.Now().Add(batchActive)}
		broker := question.NewBrokerWithPresence(presence)
		t.Cleanup(broker.Open())
		self.question.broker = broker
		ctx := t.Context()
		if isBatched {
			ctx = question.WithBatch(ctx)
		}

		firstResult := make(chan error, 1)
		go func() {
			firstResult <- fetchApproval.ask(ctx, broker, permission.Setting{Rule: permission.Ask}, "first page")
		}()
		<-broker.Changes()
		self.onQuestionChange()
		secondResult := make(chan error, 1)
		go func() {
			secondResult <- lookupApproval.ask(ctx, broker, permission.Setting{Rule: permission.Ask}, "second query")
		}()
		synctest.Wait()

		time.Sleep(batchActive)
		synctest.Wait()
		select {
		case err := <-firstResult:
			t.Fatalf("the first approval lapsed while the person was active: %v", err)
		default:
		}

		time.Sleep(approvalIdleGrace + approvalLimit)
		synctest.Wait()
		if err := <-firstResult; err == nil || !strings.Contains(err.Error(), "within 5m") {
			t.Fatalf("the first approval did not lapse once the person was idle: %v", err)
		}
		synctest.Wait()
		self.onQuestionChange()
		self.show(inputLine)
		stream = screenOutput.String()

		if isBatched {
			if err := <-secondResult; err == nil || !strings.Contains(err.Error(), "within 5m") {
				t.Fatalf("the second approval did not lapse with its batch: %v", err)
			}
			if !strings.Contains(stream, batchDraft) || self.isAwaitingAnswer() {
				t.Fatalf("the lapsed batch did not return to the draft: %q", stream)
			}
			return
		}
		if !self.isAwaitingAnswer() {
			t.Fatal("the second approval was not shown")
		}
		allowApprovalOnce(self)
		if err := <-secondResult; err != nil {
			t.Fatalf("the second approval failed: %v", err)
		}
	})

	return stream
}

func TestGoldenABatchLapsesOnlyOnceThePersonIsIdle(t *testing.T) {
	passes := map[string]func() string{
		"a lone approval asks the next once the person is idle": func() string { return pausedBatchStream(t, false) },
		"a batch lapses together once the person is idle":       func() string { return pausedBatchStream(t, true) },
	}

	compareWithGolden(t, "approval-pause-batch", ".ansi", passes)
	compareWithGolden(t, "approval-pause-batch", ".screen", shownPasses(t, passes))
}
