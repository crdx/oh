package approval

import (
	"context"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/pkg/tool"
)

type Approval struct {
	Key       string
	Choice    Choice
	ExpiresAt time.Time
}

type memoryGate struct {
	token      chan struct{}
	approval   *Approval
	generation uint64
}

func (self *Broker) await(request *Request) *memoryGate {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.waitingRequests[request] = struct{}{}
	gate := self.memories[request.Prompt.Key]
	if gate == nil {
		gate = &memoryGate{token: make(chan struct{}, 1)}
		self.memories[request.Prompt.Key] = gate
	}
	return gate
}

func (self *Broker) askWithMemory(ctx context.Context, request *Request) (Choice, error) {
	gate := self.await(request)
	select {
	case gate.token <- struct{}{}:
		defer func() { <-gate.token }()
	case <-ctx.Done():
	}
	defer request.finishRequest()
	if err := ctx.Err(); err != nil {
		return Deny, err
	}

	self.mutex.Lock()
	isInteractive := self.isInteractive
	generation := gate.generation
	isApproved := gate.isActive(time.Now())
	self.mutex.Unlock()
	switch {
	case !isInteractive:
		return Deny, tool.BuildRefusal(unavailable)
	case isApproved:
		return Allow, nil
	}

	choice, err := self.enqueue(ctx, request)
	if err != nil {
		return Deny, err
	}
	if err := ctx.Err(); err != nil {
		return Deny, err
	}
	if expiresAt, isRemembered := choice.calculateExpiry(time.Now()); isRemembered {
		self.mutex.Lock()
		if gate.generation == generation {
			gate.approval = &Approval{Key: request.Prompt.Key, Choice: choice, ExpiresAt: expiresAt}
		}
		self.mutex.Unlock()
	}
	return choice, nil
}

func (self *memoryGate) isActive(at time.Time) bool {
	return self.approval != nil && (self.approval.ExpiresAt.IsZero() || at.Before(self.approval.ExpiresAt))
}

func (self *Broker) ListRemembered() []Approval {
	if self == nil {
		return nil
	}
	self.mutex.Lock()
	defer self.mutex.Unlock()

	at := time.Now()
	var approvals []Approval
	for _, gate := range self.memories {
		if gate.isActive(at) {
			approvals = append(approvals, *gate.approval)
		}
	}
	slices.SortFunc(approvals, func(first Approval, second Approval) int {
		return strings.Compare(first.Key, second.Key)
	})
	return approvals
}

func (self *Broker) Forget(key string) bool {
	if self == nil {
		return false
	}
	self.mutex.Lock()
	defer self.mutex.Unlock()

	gate := self.memories[key]
	if gate == nil {
		return false
	}
	wasActive := gate.isActive(time.Now())
	gate.approval = nil
	gate.generation++
	return wasActive
}
