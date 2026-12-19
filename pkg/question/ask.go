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

const (
	noChoice     = -1
	idleGrace    = 30 * time.Second
	presencePoll = time.Second
)

type Presence interface {
	IdleTime() (time.Duration, bool)
}

type Countdown struct {
	TimeLeft time.Duration
	IsPaused bool
}

type answer struct {
	index        int
	until        time.Time
	isForSession bool
	values       []string
}

type Request struct {
	Question      Question
	options       []Option
	cancellation  <-chan struct{}
	deadline      time.Time
	lapseAfter    time.Duration
	hasLapse      bool
	batch         chan struct{}
	presence      Presence
	lapseMutex    sync.Mutex
	lapseLeft     time.Duration
	countedAt     time.Time
	isPaused      bool
	currentSignal chan struct{}
	answer        chan answer
	answerOnce    sync.Once
	valueMutex    sync.Mutex
	values        []string
	startOnce     sync.Once
	finishOnce    sync.Once
	finish        func()
}

func (self *Request) Countdown(at time.Time) (Countdown, bool) {
	self.lapseMutex.Lock()
	defer self.lapseMutex.Unlock()

	var countdown Countdown
	hasCountdown := self.hasLapse && !self.countedAt.IsZero()
	if hasCountdown {
		countdown = Countdown{TimeLeft: self.lapseLeftAt(at), IsPaused: self.isPaused}
	}
	if !self.deadline.IsZero() {
		untilDeadline := self.deadline.Sub(at)
		if !hasCountdown || untilDeadline < countdown.TimeLeft {
			countdown = Countdown{TimeLeft: untilDeadline}
			hasCountdown = true
		}
	}

	return countdown, hasCountdown
}

func (self *Request) Value(index int) string {
	self.valueMutex.Lock()
	defer self.valueMutex.Unlock()
	if index < 0 || index >= len(self.values) {
		return ""
	}
	return self.values[index]
}

func (self *Request) SetValue(index int, value string) {
	self.valueMutex.Lock()
	defer self.valueMutex.Unlock()
	if index >= 0 && index < len(self.values) && self.Question.Fields[index].IsEditable() {
		self.values[index] = value
	}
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

func (self *Request) currentValues() []string {
	self.valueMutex.Lock()
	defer self.valueMutex.Unlock()
	return slices.Clone(self.values)
}

func (self *Request) lapseLeftAt(at time.Time) time.Duration {
	if self.isPaused {
		return self.lapseLeft
	}

	return self.lapseLeft - at.Sub(self.countedAt)
}

func (self *Request) hasExpired(at time.Time) bool {
	if !self.deadline.IsZero() && !at.Before(self.deadline) {
		return true
	}

	self.lapseMutex.Lock()
	defer self.lapseMutex.Unlock()

	return self.hasLapse && !self.countedAt.IsZero() && self.lapseLeftAt(at) <= 0
}

func (self *Request) observe(at time.Time) time.Duration {
	idleTime, isIdleTimeKnown := time.Duration(0), false
	if self.presence != nil {
		idleTime, isIdleTimeKnown = self.presence.IdleTime()
	}

	self.lapseMutex.Lock()
	defer self.lapseMutex.Unlock()

	countedTime := at.Sub(self.countedAt)
	if isIdleTimeKnown {
		countedTime = min(countedTime, idleTime-idleGrace)
	}
	self.lapseLeft -= max(countedTime, 0)
	self.countedAt = at
	self.isPaused = isIdleTimeKnown && idleTime < idleGrace

	if self.lapseLeft <= 0 || self.presence == nil {
		return self.lapseLeft
	}

	return min(self.lapseLeft, presencePoll)
}

func (self *Request) start(at time.Time) {
	self.startOnce.Do(func() {
		if self.hasLapse {
			self.lapseMutex.Lock()
			self.lapseLeft = self.lapseAfter
			self.countedAt = at
			self.lapseMutex.Unlock()
		}
		close(self.currentSignal)
	})
}

func (self *Request) settle(index int) {
	self.answerOnce.Do(func() {
		result := answer{index: index, values: self.currentValues()}
		if index != noChoice {
			select {
			case <-self.cancellation:
				return
			default:
			}
			at := time.Now()
			if self.hasExpired(at) {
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
	presence        Presence
}

func NewBroker() *Broker {
	return NewBrokerWithPresence(nil)
}

func NewBrokerWithPresence(presence Presence) *Broker {
	return &Broker{changes: make(chan struct{}, 1), presence: presence}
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

func (self *Broker) AskForValues(
	ctx context.Context,
	question Question,
	lapseAfter time.Duration,
) (int, []string, error) {
	result, err := self.ask(ctx, question, lapseAfter, true)
	if result.values == nil {
		result.values = fieldValues(question.Fields)
	}
	return result.index, result.values, err
}

func fieldValues(fields []Field) []string {
	values := make([]string, len(fields))
	for index, field := range fields {
		values[index] = field.Value
	}
	return values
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
		presence:      self.presence,
		currentSignal: make(chan struct{}),
		answer:        make(chan answer, 1),
		values:        fieldValues(question.Fields),
	}
	request.Question.Options = slices.Clone(question.Options)
	request.finish = func() { self.finish(request) }
	if hasLapse {
		request.batch, _ = ctx.Value(batchKey{}).(chan struct{})
	}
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
	select {
	case <-request.batch:
		self.mutex.Unlock()
		return answer{index: noChoice}, context.DeadlineExceeded
	default:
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
		result, err := request.waitForAnswer(ctx)
		if errors.Is(err, context.DeadlineExceeded) {
			self.abandonBatch(request)
		}
		return result, err
	case <-request.batch:
		return answer{index: noChoice}, context.DeadlineExceeded
	case <-ctx.Done():
		return answer{index: noChoice}, ctx.Err()
	}
}

type batchKey struct{}

func WithBatch(ctx context.Context) context.Context {
	return context.WithValue(ctx, batchKey{}, make(chan struct{}))
}

func (self *Broker) abandonBatch(request *Request) {
	if request.batch == nil {
		return
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()
	select {
	case <-request.batch:
	default:
		close(request.batch)
	}
	self.requests = slices.DeleteFunc(self.requests, func(other *Request) bool {
		return other != request && other.batch == request.batch
	})
}

func (self *Request) waitForAnswer(ctx context.Context) (answer, error) {
	var check <-chan time.Time
	var timer *time.Timer
	if self.hasLapse {
		timer = time.NewTimer(self.observe(time.Now()))
		check = timer.C
		defer timer.Stop()
	}

	for {
		select {
		case result := <-self.answer:
			if result.index == noChoice {
				return result, ErrCancelled
			}
			return result, nil
		case <-check:
			wait := self.observe(time.Now())
			if wait <= 0 {
				return answer{index: noChoice}, context.DeadlineExceeded
			}
			timer.Reset(wait)
		case <-ctx.Done():
			return answer{index: noChoice}, ctx.Err()
		}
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
