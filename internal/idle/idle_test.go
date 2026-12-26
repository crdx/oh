package idle_test

import (
	"testing"
	"time"

	"crdx.org/oh/internal/idle"
)

type clock struct {
	at time.Time
}

func (self *clock) now() time.Time {
	return self.at
}

func (self *clock) advance(duration time.Duration) {
	self.at = self.at.Add(duration)
}

func TestTheIdleTimeCountsFromTheStart(t *testing.T) {
	timer := &clock{at: time.Unix(1_000, 0)}
	activity := idle.NewActivity(timer.now)

	timer.advance(time.Minute)

	idleTime, isKnown := activity.GetIdleTime()
	if !isKnown || idleTime != time.Minute {
		t.Fatalf("got %s (known %t), want 1m0s known", idleTime, isKnown)
	}
}

func TestActivityStartsTheIdleTimeAgain(t *testing.T) {
	timer := &clock{at: time.Unix(1_000, 0)}
	activity := idle.NewActivity(timer.now)

	timer.advance(time.Minute)
	activity.Observe()
	timer.advance(5 * time.Second)

	idleTime, _ := activity.GetIdleTime()
	if idleTime != 5*time.Second {
		t.Fatalf("got %s, want 5s", idleTime)
	}
}

func TestAClockThatStepsBackLeavesNoNegativeIdleTime(t *testing.T) {
	timer := &clock{at: time.Unix(1_000, 0)}
	activity := idle.NewActivity(timer.now)

	timer.advance(-time.Minute)

	idleTime, _ := activity.GetIdleTime()
	if idleTime != 0 {
		t.Fatalf("got %s, want 0s", idleTime)
	}
}
