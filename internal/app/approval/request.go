package approval

import (
	"context"
	"slices"
	"sync"
	"time"

	"crdx.org/oh/internal/question"
)

const (
	idleGrace    = 30 * time.Second
	presencePoll = time.Second
)

type Presence interface {
	GetIdleTime() (time.Duration, bool)
}

type Countdown struct {
	TimeLeft time.Duration
	IsPaused bool
}

type Request struct {
	Prompt        Prompt
	cancellation  <-chan struct{}
	deadline      time.Time
	round         *question.Round
	presence      Presence
	lapseMutex    sync.Mutex
	lapseLeft     time.Duration
	countedAt     time.Time
	isPaused      bool
	currentSignal chan struct{}
	answer        chan Choice
	answerOnce    sync.Once
	startOnce     sync.Once
	finishOnce    sync.Once
	finish        func()
}

func newRequest(ctx context.Context, prompt Prompt, timeout time.Duration, presence Presence) *Request {
	prompt.Fields = slices.Clone(prompt.Fields)
	deadline, _ := ctx.Deadline()
	return &Request{
		Prompt:        prompt,
		cancellation:  ctx.Done(),
		deadline:      deadline,
		round:         question.JoinRound(ctx),
		presence:      presence,
		lapseLeft:     timeout,
		currentSignal: make(chan struct{}),
		answer:        make(chan Choice, 1),
	}
}

func (self *Request) GetCountdown(at time.Time) (Countdown, bool) {
	self.lapseMutex.Lock()
	defer self.lapseMutex.Unlock()

	var countdown Countdown
	hasCountdown := !self.countedAt.IsZero()
	if hasCountdown {
		countdown = Countdown{TimeLeft: self.measureLapseLeft(at), IsPaused: self.isPaused}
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

func (self *Request) Choose(choice Choice) {
	if !slices.Contains(self.Prompt.listChoices(), choice) {
		return
	}

	self.answerOnce.Do(func() {
		if choice != Deny {
			select {
			case <-self.cancellation:
				return
			default:
			}
			if countdown, hasCountdown := self.GetCountdown(time.Now()); hasCountdown && countdown.TimeLeft <= 0 {
				return
			}
		}
		self.answer <- choice
		self.finishRequest()
	})
}

func (self *Request) measureLapseLeft(at time.Time) time.Duration {
	if self.isPaused {
		return self.lapseLeft
	}

	return self.lapseLeft - at.Sub(self.countedAt)
}

func (self *Request) observe(at time.Time) time.Duration {
	idleTime, isIdleTimeKnown := time.Duration(0), false
	if self.presence != nil {
		idleTime, isIdleTimeKnown = self.presence.GetIdleTime()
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
		self.lapseMutex.Lock()
		self.countedAt = at
		self.lapseMutex.Unlock()
		close(self.currentSignal)
	})
}

func (self *Request) finishRequest() {
	self.finishOnce.Do(self.finish)
}

func (self *Request) waitForAnswer(ctx context.Context) (Choice, error) {
	timer := time.NewTimer(self.observe(time.Now()))
	defer timer.Stop()

	for {
		select {
		case choice := <-self.answer:
			return choice, nil
		case <-timer.C:
			wait := self.observe(time.Now())
			if wait <= 0 {
				return Deny, context.DeadlineExceeded
			}
			timer.Reset(wait)
		case <-ctx.Done():
			return Deny, ctx.Err()
		}
	}
}
