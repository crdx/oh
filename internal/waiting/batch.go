package waiting

import (
	"context"
	"sync"
)

type batchKey struct{}

type Batch struct {
	lapse sync.Once
	end   chan struct{}
}

func WithBatch(ctx context.Context) context.Context {
	return context.WithValue(ctx, batchKey{}, &Batch{end: make(chan struct{})})
}

func BatchOf(ctx context.Context) *Batch {
	batch, _ := ctx.Value(batchKey{}).(*Batch)
	return batch
}

func (self *Batch) Lapse() {
	self.lapse.Do(func() { close(self.end) })
}

func (self *Batch) GetLapsed() <-chan struct{} {
	if self == nil {
		return nil
	}
	return self.end
}
