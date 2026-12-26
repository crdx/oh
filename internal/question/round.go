package question

import (
	"context"
	"sync"
)

type key struct{}

type rounds struct {
	mutex   sync.Mutex
	current *Round
}

type Round struct {
	End   <-chan struct{}
	Lapse func()
}

func WithRounds(ctx context.Context) context.Context {
	return context.WithValue(ctx, key{}, &rounds{current: startRound()})
}

func JoinRound(ctx context.Context) *Round {
	if joinable, isShared := ctx.Value(key{}).(*rounds); isShared {
		return joinable.join()
	}
	return startRound()
}

func startRound() *Round {
	round, lapse := context.WithCancel(context.Background())
	return &Round{End: round.Done(), Lapse: lapse}
}

func (self *rounds) join() *Round {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	select {
	case <-self.current.End:
		self.current = startRound()
	default:
	}
	return self.current
}
