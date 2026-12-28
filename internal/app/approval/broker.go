package approval

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/internal/waiting"
	"crdx.org/oh/pkg/tool"
)

const (
	denied      = "user denied it"
	lapsed      = "approval unanswered after "
	unavailable = "no user to ask for approval"
)

type presentationState uint8

const (
	idle presentationState = iota
	handingOff
	asking
)

type presentation struct {
	state   presentationState
	request *Request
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
	return &Broker{
		waitingRequests: map[*Request]struct{}{},
		changes:         make(chan struct{}, 1),
		memories:        map[string]*memoryGate{},
		presence:        presence,
	}
}

func (self *Broker) Open() func() {
	self.setInteractive(true)

	return func() { self.setInteractive(false) }
}

func (self *Broker) GetChanges() <-chan struct{} {
	return self.changes
}

func (self *Broker) GetCurrent() *Request {
	return self.buildPresentation().request
}

func (self *Broker) Ask(ctx context.Context, setting permission.Setting, prompt Prompt) error {
	_, err := self.AskForValues(ctx, setting, prompt)
	return err
}

func (self *Broker) AskForValues(
	ctx context.Context,
	setting permission.Setting,
	prompt Prompt,
) (map[string]string, error) {
	if setting.IsAllowed() {
		return prompt.collectValues(), nil
	}

	request, _, err := self.pose(ctx, setting, prompt)
	if err != nil {
		return nil, err
	}
	return request.Prompt.collectValues(), nil
}

func (self *Broker) AskForChoice(ctx context.Context, prompt Prompt) (Choice, error) {
	_, choice, err := self.pose(ctx, permission.Setting{}, prompt)
	return choice, err
}

func (self *Broker) pose(ctx context.Context, setting permission.Setting, prompt Prompt) (*Request, Choice, error) {
	timeout := setting.GetTimeoutOr(permission.DefaultApprovalTimeout)
	request := newRequest(ctx, prompt, timeout, self.presence)
	request.finish = func() { self.finish(request) }

	choice, err := self.awaitAnswer(ctx, request)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return nil, Deny, tool.BuildRefusal(lapsed + util.FormatCompactDuration(timeout))
	case err != nil:
		return nil, Deny, err
	case choice == Deny:
		return nil, Deny, tool.BuildRefusal(cmp.Or(prompt.Denial, denied))
	}

	return request, choice, nil
}

func (self *Broker) setInteractive(isInteractive bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.isInteractive = isInteractive
}

func (self *Broker) buildPresentation() presentation {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	switch {
	case len(self.requests) > 0:
		return presentation{state: asking, request: self.requests[0]}
	case len(self.waitingRequests) > 0:
		return presentation{state: handingOff}
	default:
		return presentation{state: idle}
	}
}

func (self *Broker) awaitAnswer(ctx context.Context, request *Request) (Choice, error) {
	finishWaiting := waiting.Begin(ctx)
	defer finishWaiting()

	if request.Prompt.Key == "" {
		defer request.finishRequest()
		return self.enqueue(ctx, request)
	}

	return self.askWithMemory(ctx, request)
}

func (self *Broker) enqueue(ctx context.Context, request *Request) (Choice, error) {
	self.mutex.Lock()
	if !self.isInteractive {
		self.mutex.Unlock()
		return Deny, tool.BuildRefusal(unavailable)
	}
	select {
	case <-request.round.End:
		self.mutex.Unlock()
		return Deny, context.DeadlineExceeded
	default:
	}
	delete(self.waitingRequests, request)
	self.requests = append(self.requests, request)
	if len(self.requests) == 1 {
		request.start(time.Now())
	}
	self.mutex.Unlock()
	self.onChange()

	select {
	case <-request.currentSignal:
		choice, err := request.waitForAnswer(ctx)
		if errors.Is(err, context.DeadlineExceeded) {
			self.lapseRound(request)
		}
		return choice, err
	case <-request.round.End:
		return Deny, context.DeadlineExceeded
	case <-ctx.Done():
		return Deny, ctx.Err()
	}
}

func (self *Broker) lapseRound(request *Request) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	request.round.Lapse()
	self.requests = slices.DeleteFunc(self.requests, func(other *Request) bool {
		return other != request && other.round == request.round
	})
}

func (self *Broker) finish(request *Request) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if _, isWaiting := self.waitingRequests[request]; isWaiting {
		delete(self.waitingRequests, request)
		if len(self.waitingRequests) == 0 && len(self.requests) == 0 {
			self.onChange()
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
	self.onChange()
}

func (self *Broker) onChange() {
	select {
	case self.changes <- struct{}{}:
	default:
	}
}
