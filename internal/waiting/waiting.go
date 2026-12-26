package waiting

import (
	"context"
	"sync"
	"time"
)

type key struct{}

type personWait struct {
	mutex   sync.Mutex
	total   time.Duration
	beganAt time.Time
	holds   int
	changes chan struct{}
}

func (self *personWait) get() time.Duration {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if self.holds > 0 {
		return self.total + time.Since(self.beganAt)
	}
	return self.total
}

func Track(ctx context.Context) (context.Context, func() time.Duration) {
	wait := &personWait{changes: make(chan struct{}, 1)}

	return context.WithValue(ctx, key{}, wait), wait.get
}

func EnsureTracked(ctx context.Context) context.Context {
	if _, isTracked := ctx.Value(key{}).(*personWait); isTracked {
		return ctx
	}
	ctx, _ = Track(ctx)
	return ctx
}

func Begin(ctx context.Context) func() {
	wait, isTracked := ctx.Value(key{}).(*personWait)
	if !isTracked {
		return func() {}
	}
	wait.mutex.Lock()
	if wait.holds == 0 {
		wait.beganAt = time.Now()
		wait.onChange()
	}
	wait.holds++
	wait.mutex.Unlock()
	return func() {
		wait.mutex.Lock()
		defer wait.mutex.Unlock()
		wait.holds--
		if wait.holds == 0 {
			wait.total += time.Since(wait.beganAt)
			wait.beganAt = time.Time{}
			wait.onChange()
		}
	}
}

func (self *personWait) onChange() {
	close(self.changes)
	self.changes = make(chan struct{})
}

type Observation struct {
	WaitTime  time.Duration
	IsWaiting bool
	Changes   <-chan struct{}
}

func BuildObserver(ctx context.Context) func() Observation {
	wait, _ := ctx.Value(key{}).(*personWait)
	return wait.observe
}

func (self *personWait) observe() Observation {
	if self == nil {
		return Observation{}
	}
	self.mutex.Lock()
	defer self.mutex.Unlock()
	waitTime := self.total
	if self.holds > 0 {
		waitTime += time.Since(self.beganAt)
	}
	return Observation{WaitTime: waitTime, IsWaiting: self.holds > 0, Changes: self.changes}
}
