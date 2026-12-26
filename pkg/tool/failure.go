package tool

import (
	"errors"
	"io/fs"
)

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

type pathError struct {
	path  string
	cause error
}

func BuildPathFailure(path string, err error) error {
	if pathError, isPathError := errors.AsType[*fs.PathError](err); isPathError {
		err = pathError.Err
	}
	return pathError{path: path, cause: err}
}

func (self pathError) Error() string { return self.path + ": " + self.cause.Error() }

func (self pathError) Unwrap() error { return self.cause }

func (self pathError) GetReason() string { return self.cause.Error() }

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
