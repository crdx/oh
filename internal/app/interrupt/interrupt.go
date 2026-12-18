package interrupt

import (
	"errors"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/agent"
)

type Cause string

const (
	Escape          Cause = "escape"
	ControlD        Cause = "ctrl_d"
	ControlZ        Cause = "ctrl_z"
	Replacement     Cause = "replacement"
	AccessChange    Cause = "access_change"
	SessionClose    Cause = "session_close"
	SignalInterrupt Cause = "signal_interrupt"
	ProcessExit     Cause = "process_exit"
)

var sentences = map[Cause]string{
	Escape:          "user pressed escape",
	ControlD:        "user pressed ctrl+d",
	ControlZ:        "user pressed ctrl+z",
	Replacement:     "user sent another message",
	AccessChange:    "access changed",
	SessionClose:    "session closed",
	SignalInterrupt: "process received SIGINT",
	ProcessExit:     "previous oh process ended unexpectedly",
}

func Sentence(cause Cause) string {
	return sentences[cause]
}

type interruption struct {
	cause Cause
	err   error
}

func (self interruption) Error() string { return self.err.Error() }
func (self interruption) Unwrap() error { return self.err }

func Because(cause Cause) error {
	return interruption{cause: cause, err: stop.Because(Sentence(cause))}
}

func CauseOf(err error) (Cause, bool) {
	if found, isInterruption := errors.AsType[interruption](err); isInterruption {
		return found.cause, true
	}

	return "", false
}

func Event(cause Cause) agent.Event {
	return agent.Event{Kind: agent.InterruptionEvent, Name: string(cause)}
}

func Reason(event agent.Event) string {
	if sentence := Sentence(Cause(event.Name)); sentence != "" {
		return sentence
	}

	return event.Text
}

func IsAnnounced(event agent.Event) bool {
	switch Cause(event.Name) {
	case Replacement, AccessChange, SessionClose, ControlZ:
		return false
	case Escape, ControlD, SignalInterrupt, ProcessExit:
		return true
	}

	return true
}

func Notice(event agent.Event) string {
	if Cause(event.Name) == ProcessExit {
		return "The previous oh process ended unexpectedly."
	}
	if reason := Reason(event); reason != "" {
		return "Turn stopped (" + reason + ")."
	}

	return "Turn stopped."
}
