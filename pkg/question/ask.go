package question

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

var (
	ErrCancelled   = errors.New("the question was cancelled")
	ErrUnavailable = errors.New("there is nobody to ask")
)

const noChoice = -1

type answer struct {
	index        int
	until        time.Time
	isForSession bool
}

type Request struct {
	Question      Question
	options       []Option
	cancellation  <-chan struct{}
	deadline      time.Time
	lapsesAt      time.Time
	lapseAfter    time.Duration
	hasLapse      bool
	currentSignal chan struct{}
	answer        chan answer
	answerOnce    sync.Once
	startOnce     sync.Once
	finishOnce    sync.Once
	finish        func()
}

func (self *Request) Deadline() (time.Time, bool) {
	return self.deadline, !self.deadline.IsZero()
}

func (self *Request) Choose(index int) {
	if index < 0 || index >= len(self.options) {
		return
	}

	self.settle(index)
}

func (self *Request) Cancel() {
	self.settle(noChoice)
}

func (self *Request) start(at time.Time) {
	self.startOnce.Do(func() {
		if self.hasLapse {
			self.lapsesAt = at.Add(self.lapseAfter)
			if self.deadline.IsZero() || self.lapsesAt.Before(self.deadline) {
				self.deadline = self.lapsesAt
			}
		}
		close(self.currentSignal)
	})
}

func (self *Request) settle(index int) {
	self.answerOnce.Do(func() {
		result := answer{index: index}
		if index != noChoice {
			select {
			case <-self.cancellation:
				return
			default:
			}
			at := time.Now()
			if !self.deadline.IsZero() && !at.Before(self.deadline) {
				return
			}
			option := self.options[index]
			result.isForSession = option.RememberForSession
			if option.RememberFor > 0 {
				result.until = at.Add(option.RememberFor)
			}
		}
		self.answer <- result
		self.finishRequest()
	})
}

func (self *Request) finishRequest() {
	self.finishOnce.Do(self.finish)
}

type PresentationState uint8

const (
	Idle PresentationState = iota
	Handoff
	Asking
)

type Presentation struct {
	State   PresentationState
	Request *Request
}

type Broker struct {
	mutex           sync.Mutex
	requests        []*Request
	waitingRequests map[*Request]struct{}
	changes         chan struct{}
	isInteractive   bool
	memories        map[string]*memoryGate
}

func NewBroker() *Broker {
	return &Broker{changes: make(chan struct{}, 1)}
}

func (self *Broker) Open() func() {
	self.mutex.Lock()
	self.isInteractive = true
	self.mutex.Unlock()

	return func() {
		self.mutex.Lock()
		self.isInteractive = false
		self.mutex.Unlock()
	}
}

func (self *Broker) Changes() <-chan struct{} {
	return self.changes
}

func (self *Broker) Current() *Request {
	return self.View().Request
}

func (self *Broker) View() Presentation {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	switch {
	case len(self.requests) > 0:
		return Presentation{State: Asking, Request: self.requests[0]}
	case len(self.waitingRequests) > 0:
		return Presentation{State: Handoff}
	default:
		return Presentation{State: Idle}
	}
}

func (self *Broker) Ask(ctx context.Context, question Question) (int, error) {
	result, err := self.ask(ctx, question, 0, false)
	return result.index, err
}

func (self *Broker) AskWithTimeout(
	ctx context.Context,
	question Question,
	lapseAfter time.Duration,
) (int, error) {
	result, err := self.ask(ctx, question, lapseAfter, true)
	return result.index, err
}

func (self *Broker) register(
	ctx context.Context,
	question Question,
	lapseAfter time.Duration,
	hasLapse bool,
) (*Request, *memoryGate) {
	request := &Request{
		Question:      question,
		options:       question.Options,
		cancellation:  ctx.Done(),
		lapseAfter:    lapseAfter,
		hasLapse:      hasLapse,
		currentSignal: make(chan struct{}),
		answer:        make(chan answer, 1),
	}
	request.Question.Options = slices.Clone(question.Options)
	request.finish = func() { self.finish(request) }
	if deadline, hasDeadline := ctx.Deadline(); hasDeadline {
		request.deadline = deadline
	}

	if question.Key == "" {
		return request, nil
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()
	if self.waitingRequests == nil {
		self.waitingRequests = make(map[*Request]struct{})
	}
	self.waitingRequests[request] = struct{}{}
	return request, self.memoryGateLocked(question.Key)
}

func (self *Broker) enqueue(ctx context.Context, request *Request) (answer, error) {
	self.mutex.Lock()
	if !self.isInteractive {
		self.mutex.Unlock()
		return answer{index: noChoice}, ErrUnavailable
	}
	delete(self.waitingRequests, request)
	self.requests = append(self.requests, request)
	if len(self.requests) == 1 {
		request.start(time.Now())
	}
	self.mutex.Unlock()
	self.changed()

	select {
	case <-request.currentSignal:
		return request.waitForAnswer(ctx)
	case <-ctx.Done():
		return answer{index: noChoice}, ctx.Err()
	}
}

func (self *Request) waitForAnswer(ctx context.Context) (answer, error) {
	var lapse <-chan time.Time
	var timer *time.Timer
	if self.hasLapse {
		timer = time.NewTimer(time.Until(self.lapsesAt))
		lapse = timer.C
		defer timer.Stop()
	}

	select {
	case result := <-self.answer:
		if result.index == noChoice {
			return result, ErrCancelled
		}
		return result, nil
	case <-lapse:
		return answer{index: noChoice}, context.DeadlineExceeded
	case <-ctx.Done():
		return answer{index: noChoice}, ctx.Err()
	}
}

func (self *Broker) finish(request *Request) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if _, isWaiting := self.waitingRequests[request]; isWaiting {
		delete(self.waitingRequests, request)
		if len(self.waitingRequests) == 0 && len(self.requests) == 0 {
			self.changed()
		}
		return
	}

	index := slices.Index(self.requests, request)
	if index < 0 {
		return
	}
	self.requests = slices.Delete(self.requests, index, index+1)
	if index == 0 && len(self.requests) > 0 {
		self.requests[0].start(time.Now())
	}
	self.changed()
}

func (self *Broker) changed() {
	select {
	case self.changes <- struct{}{}:
	default:
	}
}
