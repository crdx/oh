package question_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/pkg/question"
)

const (
	presenceGrace = 30 * time.Second
	presenceLapse = time.Minute
)

type fakePresence struct {
	mutex           sync.Mutex
	activeUntil     time.Time
	isIdleTimeKnown bool
}

func (self *fakePresence) IdleTime() (time.Duration, bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	return max(time.Since(self.activeUntil), 0), self.isIdleTimeKnown
}

func (self *fakePresence) keepActiveFor(duration time.Duration) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.activeUntil = time.Now().Add(duration)
}

func askWithLapse(t *testing.T, broker *question.Broker) (*question.Request, <-chan error) {
	t.Helper()

	result := make(chan error, 1)
	go func() {
		_, err := broker.AskWithTimeout(t.Context(), question.Confirmation{Label: "Continue?"}.Question(), presenceLapse)
		result <- err
	}()
	<-broker.Changes()
	synctest.Wait()

	return broker.Current(), result
}

func requireStanding(t *testing.T, result <-chan error, when string) {
	t.Helper()

	synctest.Wait()
	select {
	case err := <-result:
		t.Fatalf("the question lapsed %s: %v", when, err)
	default:
	}
}

func requireLapsed(t *testing.T, result <-chan error) {
	t.Helper()

	synctest.Wait()
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got %v, want the question to lapse", err)
		}
	default:
		t.Fatal("the question did not lapse")
	}
}

func TestALapseCountsOnlyWhileThePersonIsIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const active = 10 * time.Minute

		presence := &fakePresence{isIdleTimeKnown: true}
		presence.keepActiveFor(active)
		broker := question.NewBrokerWithPresence(presence)
		t.Cleanup(broker.Open())

		request, result := askWithLapse(t, broker)

		time.Sleep(active)
		requireStanding(t, result, "while the person was active")
		countdown, _ := request.Countdown(time.Now())
		if countdown.TimeLeft != presenceLapse || !countdown.IsPaused {
			t.Fatalf("got countdown %+v while the person was active, want %s paused", countdown, presenceLapse)
		}

		time.Sleep(presenceGrace)
		requireStanding(t, result, "within the idle grace")
		countdown, _ = request.Countdown(time.Now())
		if countdown.TimeLeft != presenceLapse || countdown.IsPaused {
			t.Fatalf("got countdown %+v once idle, want %s counting", countdown, presenceLapse)
		}

		time.Sleep(presenceLapse - time.Second)
		requireStanding(t, result, "early")
		time.Sleep(time.Second)
		requireLapsed(t, result)
	})
}

func TestALapseResumesWhereItPaused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const before = 20 * time.Second

		presence := &fakePresence{isIdleTimeKnown: true}
		presence.keepActiveFor(-presenceGrace)
		broker := question.NewBrokerWithPresence(presence)
		t.Cleanup(broker.Open())

		request, result := askWithLapse(t, broker)

		time.Sleep(before)
		synctest.Wait()
		presence.keepActiveFor(5 * time.Minute)
		time.Sleep(5*time.Minute + presenceGrace)
		requireStanding(t, result, "while the person was active")
		if countdown, _ := request.Countdown(time.Now()); countdown.TimeLeft != presenceLapse-before {
			t.Fatalf("got countdown %+v after the pause, want %s left", countdown, presenceLapse-before)
		}

		time.Sleep(presenceLapse - before)
		requireLapsed(t, result)
	})
}

func TestAnAnswerAfterThePlainLapseCountsWhileThePersonIsActive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		presence := &fakePresence{isIdleTimeKnown: true}
		presence.keepActiveFor(time.Hour)
		broker := question.NewBrokerWithPresence(presence)
		t.Cleanup(broker.Open())

		request, result := askWithLapse(t, broker)

		time.Sleep(2 * presenceLapse)
		request.Choose(0)
		synctest.Wait()
		if err := <-result; err != nil {
			t.Errorf("got %v, want the answer to count", err)
		}
	})
}

func TestALapseCountsDownWhenIdleTimeIsUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := question.NewBrokerWithPresence(&fakePresence{})
		t.Cleanup(broker.Open())

		request, result := askWithLapse(t, broker)
		if countdown, _ := request.Countdown(time.Now()); countdown.IsPaused {
			t.Fatal("a question paused without knowing the idle time")
		}

		time.Sleep(presenceLapse - time.Second)
		requireStanding(t, result, "early")
		time.Sleep(time.Second)
		requireLapsed(t, result)
	})
}
