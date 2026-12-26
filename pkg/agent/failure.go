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
	return self.DescribeFailure().FormatText()
}

func (self *StreamError) DescribeFailure() Failure {
	return Failure{Kind: StreamFailure, Code: self.Code, Message: self.Message}
}

func BuildFailure(err error) *Failure {
	if err == nil {
		return nil
	}

	if describer, isDescribed := errors.AsType[failureDescriber](err); isDescribed {
		failure := describer.DescribeFailure()
		failure.Context = extractFailureContext(err, describer)
		return &failure
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return &Failure{Kind: TimeoutFailure, Message: err.Error()}
	}

	return &Failure{Kind: GenericFailure, Message: err.Error()}
}

func FormatFailure(event Event) string {
	return FailurePartsOf(event).FormatText()
}

func FailurePartsOf(event Event) FailureParts {
	if event.Failure != nil {
		return event.Failure.BuildParts()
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

func (self Failure) FormatText() string {
	return self.BuildParts().FormatText()
}

type FailureParts struct {
	Mine   string
	Remote string
}

func (self Failure) BuildParts() FailureParts {
	switch self.Kind {
	case HTTPStatusFailure:
		remote := strings.TrimSpace(self.Message)
		if remote == "" {
			remote = strings.TrimSpace(self.Body)
		}

		return self.buildPartsWithContext(fmt.Sprintf(httpStatusText, self.HTTPStatus), remote)
	case StreamFailure:
		if remote := strings.TrimSpace(self.Message); remote != "" {
			return self.buildPartsWithContext("", remote)
		}

		return self.buildPartsWithContext(streamFailureFallback, "")
	case TimeoutFailure:
		return self.buildPartsWithContext(timeoutText, "")
	case GenericFailure:
	}

	return self.buildPartsWithContext(self.Message, "")
}

func (self Failure) buildPartsWithContext(mine string, remote string) FailureParts {
	return FailureParts{Mine: joinFailureText(self.Context, mine), Remote: remote}
}

func (self FailureParts) FormatText() string {
	if self.Mine == "" {
		return formatRemoteLines(self.Remote)
	}

	return self.After("")
}

func (self FailureParts) After(label string) string {
	return joinFailureText(joinFailureText(label, self.Mine), self.Remote)
}

func formatRemoteLines(text string) string {
	if text == "" {
		return ""
	}

	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(remoteLinePrefix+line, " ")
	}

	return strings.Join(lines, "\n")
}

func joinFailureText(preface string, message string) string {
	if preface == "" {
		return message
	}
	if message == "" {
		return preface
	}

	return preface + ": " + message
}

func extractFailureContext(outer error, inner error) string {
	context, found := strings.CutSuffix(outer.Error(), inner.Error())
	if !found {
		return ""
	}

	return strings.TrimSuffix(context, ": ")
}
