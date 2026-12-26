package tool

import "errors"

var ErrCommandFailed = errors.New("the command failed")

type commandError string

func (self commandError) Error() string { return string(self) }

func (self commandError) Is(target error) bool { return target == ErrCommandFailed }

func BuildCommandFailure(reason string) error {
	return commandError(reason)
}

const notRunOutcome = "The tool call did not run"

type ExplanationError struct {
	Outcome  string
	Cause    string
	Guidance string
}

func BuildRefusal(cause string) *ExplanationError {
	return &ExplanationError{Outcome: notRunOutcome, Cause: cause}
}

func (self *ExplanationError) Guide(guidance string) *ExplanationError {
	explanation := *self
	explanation.Guidance = guidance
	return &explanation
}

func (self *ExplanationError) Error() string {
	sentence := self.Outcome
	if self.Cause != "" {
		sentence += " (" + self.Cause + ")"
	}
	sentence += "."
	if self.Guidance != "" {
		sentence += " " + self.Guidance
	}
	return sentence
}

func (self *ExplanationError) GetReason() string { return self.Cause }

type reasonGiver interface {
	error
	GetReason() string
}

func ReasonOf(err error) string {
	if theGiver, hasReason := errors.AsType[reasonGiver](err); hasReason {
		return theGiver.GetReason()
	}
	return ""
}
