package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type FailureKind string

const (
	GenericFailure    FailureKind = "generic_error"
	HTTPStatusFailure FailureKind = "http_status"
	StreamFailure     FailureKind = "stream_error"
	TimeoutFailure    FailureKind = "timeout"
)

type Failure struct {
	Kind       FailureKind `json:"kind"`
	Context    string      `json:"context,omitempty"`
	Message    string      `json:"message,omitempty"`
	HTTPStatus int         `json:"http_status,omitempty"`
	Code       string      `json:"code,omitempty"`
	Body       string      `json:"body,omitempty"`
	MediaType  string      `json:"media_type,omitempty"`
}

type failureDescriber interface {
	error

	DescribeFailure() Failure
}

type StreamError struct {
	Code    string
	Message string
}

func (self *StreamError) Error() string {
	return self.DescribeFailure().Text()
}

func (self *StreamError) DescribeFailure() Failure {
	return Failure{Kind: StreamFailure, Code: self.Code, Message: self.Message}
}

func FailureFrom(err error) *Failure {
	if err == nil {
		return nil
	}

	if describer, isDescribed := errors.AsType[failureDescriber](err); isDescribed {
		failure := describer.DescribeFailure()
		failure.Context = failureContext(err, describer)
		return &failure
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return &Failure{Kind: TimeoutFailure, Message: err.Error()}
	}

	return &Failure{Kind: GenericFailure, Message: err.Error()}
}

func FailureText(event Event) string {
	return FailurePartsOf(event).Text()
}

func FailurePartsOf(event Event) FailureParts {
	if event.Failure != nil {
		return event.Failure.Parts()
	}

	return FailureParts{Mine: event.Text}
}

var contextExceededCodes = map[string]bool{
	"context_length_exceeded":   true,
	"context_window_exceeded":   true,
	"exceed_context_size_error": true,
}

var contextExceededPhrases = []string{
	"context length",
	"context size",
	"context window",
	"input token count",
	"prompt is too long",
	"prompt too long",
}

func (self Failure) IsContextExceeded() bool {
	if self.Kind != HTTPStatusFailure || self.HTTPStatus < 400 || self.HTTPStatus >= 500 {
		return false
	}

	if contextExceededCodes[strings.ToLower(self.Code)] {
		return true
	}

	wording := strings.ToLower(self.Message + " " + self.Body)

	return slices.ContainsFunc(contextExceededPhrases, func(phrase string) bool {
		return strings.Contains(wording, phrase)
	})
}

func (self Failure) Text() string {
	return self.Parts().Text()
}

type FailureParts struct {
	Mine   string
	Remote string
}

func (self Failure) Parts() FailureParts {
	switch self.Kind {
	case HTTPStatusFailure:
		remote := strings.TrimSpace(self.Message)
		if remote == "" {
			remote = strings.TrimSpace(self.Body)
		}

		return self.partsWithContext(fmt.Sprintf(httpStatusText, self.HTTPStatus), remote)
	case StreamFailure:
		if remote := strings.TrimSpace(self.Message); remote != "" {
			return self.partsWithContext("", remote)
		}

		return self.partsWithContext(streamFailureFallback, "")
	case TimeoutFailure:
		return self.partsWithContext(timeoutText, "")
	case GenericFailure:
	}

	return self.partsWithContext(self.Message, "")
}

func (self Failure) partsWithContext(mine string, remote string) FailureParts {
	return FailureParts{Mine: joinedFailureText(self.Context, mine), Remote: remote}
}

func (self FailureParts) Text() string {
	if self.Mine == "" {
		return remoteLines(self.Remote)
	}

	return self.After("")
}

func (self FailureParts) After(label string) string {
	return joinedFailureText(joinedFailureText(label, self.Mine), self.Remote)
}

func remoteLines(text string) string {
	if text == "" {
		return ""
	}

	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(remoteLinePrefix+line, " ")
	}

	return strings.Join(lines, "\n")
}

func joinedFailureText(preface string, message string) string {
	if preface == "" {
		return message
	}
	if message == "" {
		return preface
	}

	return preface + ": " + message
}

func failureContext(outer error, inner error) string {
	context, found := strings.CutSuffix(outer.Error(), inner.Error())
	if !found {
		return ""
	}

	return strings.TrimSuffix(context, ": ")
}
