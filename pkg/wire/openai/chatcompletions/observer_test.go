package chatcompletions_test

import "crdx.org/oh/internal/req"

type countingObserver struct {
	requests int
}

func (self *countingObserver) OnRequest(req.Request) req.ExchangeObserver {
	self.requests++

	return nil
}
