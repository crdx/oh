package thread

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/req"
	"crdx.org/oh/internal/util"
)

const Beta = "message-threads-2026-08-12"

const betaHeader = "Anthropic-Beta"

const Lifetime = 5 * time.Minute

const earlyLossLimit = 3

const (
	Create   = "create"
	Continue = "continue"
)

const (
	NotFound            = "thread_not_found"
	AlreadyContinued    = "thread_already_continued"
	ContinueInFlight    = "thread_continue_in_flight"
	FingerprintMismatch = "thread_fingerprint_mismatch"
	Unsupported         = "thread_unsupported_request"
)

type Parameter struct {
	Type              string `json:"type"`
	PreviousMessageID string `json:"previous_message_id,omitempty"`
}

type Conversation struct {
	Fingerprint string
	Messages    []json.RawMessage
}

type Attempt struct {
	Parameter *Parameter
	Messages  []json.RawMessage
}

func (self Attempt) IsContinuation() bool {
	return self.Parameter != nil && self.Parameter.Type == Continue
}

func (self Attempt) Mark(header http.Header) {
	if self.Parameter == nil {
		return
	}

	header.Set(betaHeader, strings.Join([]string{header.Get(betaHeader), Beta}, ","))
}

func (self Attempt) isCreation() bool {
	return self.Parameter != nil && self.Parameter.Type == Create
}

type Reply struct {
	ID     string
	Answer json.RawMessage
}

type Exchange[T any] func(attempt Attempt) (T, Reply, error)

type Thread struct {
	address      string
	isOff        bool
	earlyLosses  int
	previousID   string
	fingerprint  string
	conversation []json.RawMessage
	answeredAt   time.Time
	now          func() time.Time
}

func New(address string) Thread {
	return Thread{address: address, now: time.Now}
}

func (self *Thread) TakeTimeFrom(clock func() time.Time) {
	self.now = clock
}

func Send[T any](thread *Thread, address string, conversation Conversation, exchange Exchange[T]) (T, error) {
	whole := Attempt{Messages: conversation.Messages}
	if !thread.isUsable(address) {
		answer, _, err := exchange(whole)

		return answer, err
	}

	attempt := thread.prepare(conversation)
	for {
		answer, reply, err := exchange(attempt)
		if err == nil {
			thread.advance(attempt, conversation, reply)

			return answer, nil
		}

		next, isRecovered := thread.recover(attempt, conversation, err)
		if !isRecovered && attempt.isCreation() && isRejected(err) {
			return tryUnthreaded(thread, whole, exchange)
		}
		if !isRecovered {
			thread.forget()

			return answer, err
		}
		if next.Parameter == nil {
			answer, _, err := exchange(next)

			return answer, err
		}

		attempt = next
	}
}

func tryUnthreaded[T any](thread *Thread, attempt Attempt, exchange Exchange[T]) (T, error) {
	answer, _, err := exchange(attempt)
	if err == nil {
		thread.turnOff()
	} else {
		thread.forget()
	}

	return answer, err
}

func (self *Thread) isUsable(address string) bool {
	return !self.isOff && self.address != "" && self.address == address
}

func (self *Thread) prepare(conversation Conversation) Attempt {
	if self.previousID != "" &&
		conversation.Fingerprint == self.fingerprint &&
		extends(conversation.Messages, self.conversation) {
		return Attempt{
			Parameter: &Parameter{Type: Continue, PreviousMessageID: self.previousID},
			Messages:  conversation.Messages[len(self.conversation):],
		}
	}

	return self.create(conversation)
}

func (self *Thread) create(conversation Conversation) Attempt {
	self.forget()

	return Attempt{Parameter: &Parameter{Type: Create}, Messages: conversation.Messages}
}

func (self *Thread) recover(attempt Attempt, conversation Conversation, err error) (Attempt, bool) {
	switch extractErrorCode(err) {
	case Unsupported:
		self.turnOff()

		return Attempt{Messages: conversation.Messages}, true

	case NotFound:
		if !attempt.IsContinuation() {
			return Attempt{}, false
		}
		if !self.hasExpired() {
			self.earlyLosses++
		}
		if self.earlyLosses >= earlyLossLimit {
			self.turnOff()

			return Attempt{Messages: conversation.Messages}, true
		}

		return self.create(conversation), true

	case AlreadyContinued, ContinueInFlight, FingerprintMismatch:
		if !attempt.IsContinuation() {
			return Attempt{}, false
		}

		return self.create(conversation), true
	}

	return Attempt{}, false
}

func (self *Thread) advance(attempt Attempt, conversation Conversation, reply Reply) {
	if reply.ID == "" || reply.Answer == nil {
		self.forget()

		return
	}

	if attempt.IsContinuation() {
		self.earlyLosses = 0
	}

	self.answeredAt = util.StripMonotonic(self.now())
	self.previousID = reply.ID
	self.fingerprint = conversation.Fingerprint
	self.conversation = append(slices.Clone(conversation.Messages), reply.Answer)
}

func (self *Thread) hasExpired() bool {
	return util.StripMonotonic(self.now()).Sub(self.answeredAt) >= Lifetime
}

func (self *Thread) turnOff() {
	self.isOff = true
	self.forget()
}

func (self *Thread) forget() {
	self.previousID = ""
	self.fingerprint = ""
	self.conversation = nil
}

func extends(messages []json.RawMessage, prefix []json.RawMessage) bool {
	if len(messages) <= len(prefix) {
		return false
	}

	for i, item := range prefix {
		if !bytes.Equal(messages[i], item) {
			return false
		}
	}

	return true
}

func isRejected(err error) bool {
	var refusedRequest *req.StatusError

	return errors.As(err, &refusedRequest) && refusedRequest.Status == http.StatusBadRequest
}

func extractErrorCode(err error) string {
	var refusedRequest *req.StatusError
	if !errors.As(err, &refusedRequest) {
		return ""
	}

	var payload struct {
		Error struct {
			Details struct {
				ErrorCode string `json:"error_code"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(refusedRequest.Body), &payload) != nil {
		return ""
	}

	return payload.Error.Details.ErrorCode
}
