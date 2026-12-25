package umwelt

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/internal/idle"
	"crdx.org/oh/internal/waiting"
	"crdx.org/oh/pkg/ui/key"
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
		broker := approval.NewBrokerWithPresence(presence)
		t.Cleanup(broker.Open())
		self.approvals.Broker = broker

		result := make(chan error, 1)
		go func() {
			result <- broker.Ask(t.Context(), permission.Setting{Rule: permission.Ask}, fetchApproval("some page"))
		}()
		<-broker.Changes()
		self.onApprovalChange()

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
		broker := approval.NewBrokerWithPresence(presence)
		t.Cleanup(broker.Open())
		self.approvals.Broker = broker
		ctx := t.Context()
		if isBatched {
			ctx = waiting.WithBatch(ctx)
		}

		firstResult := make(chan error, 1)
		go func() {
			firstResult <- broker.Ask(ctx, permission.Setting{Rule: permission.Ask}, fetchApproval("first page"))
		}()
		<-broker.Changes()
		self.onApprovalChange()
		secondResult := make(chan error, 1)
		go func() {
			secondResult <- broker.Ask(ctx, permission.Setting{Rule: permission.Ask}, approval.ForLookup("second query"))
		}()
		synctest.Wait()

		time.Sleep(batchActive)
		synctest.Wait()
		select {
		case err := <-firstResult:
			t.Fatalf("the first approval lapsed while the person was active: %v", err)
		default:
		}

		time.Sleep(approvalIdleGrace + permission.DefaultApprovalTimeout)
		synctest.Wait()
		if err := <-firstResult; err == nil || !strings.Contains(err.Error(), "after 5m") {
			t.Fatalf("the first approval did not lapse once the person was idle: %v", err)
		}
		synctest.Wait()
		self.onApprovalChange()
		self.show(inputLine)
		stream = screenOutput.String()

		if isBatched {
			if err := <-secondResult; err == nil || !strings.Contains(err.Error(), "after 5m") {
				t.Fatalf("the second approval did not lapse with its batch: %v", err)
			}
			if !strings.Contains(stream, batchDraft) || self.approvals.IsStanding() {
				t.Fatalf("the lapsed batch did not return to the draft: %q", stream)
			}
			return
		}
		if !self.approvals.IsStanding() {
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

func TestKeypressesAndFocusChangesKeepAnApprovalFromLapsing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var screenOutput strings.Builder
		self := slashCommandFixture(t, caps.Read)
		self.screen = output.NewTerminalOfSize(&screenOutput, replayColumns, replayLines)
		inputLine := edit.NewInput(nil)
		history := edit.NewHistory("", historyLimit)

		activity := idle.NewActivity(time.Now)
		broker := approval.NewBrokerWithPresence(activity)
		t.Cleanup(broker.Open())
		self.approvals.Broker = broker
		self.activity = activity

		result := make(chan error, 1)
		go func() {
			result <- broker.Ask(t.Context(), permission.Setting{Rule: permission.Ask}, fetchApproval("some page"))
		}()
		<-broker.Changes()
		self.onApprovalChange()

		const gap = approvalIdleGrace - 10*time.Second
		presses := []key.Key{{Code: key.Up}, {Code: key.FocusOut}, {Code: key.FocusIn}}
		for elapsed := time.Duration(0); elapsed < 2*permission.DefaultApprovalTimeout; elapsed += gap {
			time.Sleep(gap)
			self.handleKeypressAndShowInput(inputLine, history, presses[int(elapsed/gap)%len(presses)])
			synctest.Wait()
			select {
			case err := <-result:
				t.Fatalf("the approval lapsed after %s of keypresses: %v", elapsed+gap, err)
			default:
			}
		}

		time.Sleep(approvalIdleGrace + permission.DefaultApprovalTimeout)
		synctest.Wait()
		if err := <-result; err == nil || !strings.Contains(err.Error(), "after 5m") {
			t.Fatalf("the approval did not lapse once the keypresses stopped: %v", err)
		}
	})
}
