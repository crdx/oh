package stop

import (
	"context"
	"errors"
	"strings"

	"crdx.org/oh/pkg/strutil"
)

const (
	notRunSentence     = "The tool call did not run"
	limitReachedReason = "time limit reached"
	limitElapsedReason = "time limit passed"
)

type stopError struct {
	sentence string
	reason   string
	cause    error
}

func (self stopError) Error() string { return self.sentence }

func (self stopError) GetReason() string { return self.reason }
func (self stopError) Unwrap() error     { return self.cause }

func Because(sentence string) error {
	return stopError{sentence: sentence, cause: context.Canceled}
}

func BecauseOf(sentence string, cause error) error {
	return stopError{sentence: sentence, cause: cause}
}

func GetSentence(ctx context.Context) string {
	if why, ok := errors.AsType[stopError](context.Cause(ctx)); ok {
		return why.sentence
	}

	return ""
}

func FormatPhrase(ctx context.Context) string {
	if sentence := GetSentence(ctx); sentence != "" {
		return " (" + sentence + ")"
	}

	return ""
}

func BuildError(ctx context.Context, subject string) error {
	subject = strutil.Capitalise(subject)
	if subject == "" {
		subject = "The tool call"
	}

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return stopError{sentence: subject + " stopped (" + limitReachedReason + ")", reason: limitReachedReason, cause: context.DeadlineExceeded}
	}

	return stopError{sentence: subject + " stopped" + FormatPhrase(ctx), reason: GetSentence(ctx), cause: context.Canceled}
}

func BuildErrorFrom(ctx context.Context, subject string, err error) error {
	if err != nil && ctx.Err() != nil {
		return BuildError(ctx, subject)
	}

	return err
}

func NotRun(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return stopError{sentence: notRunSentence + " (" + limitElapsedReason + ")", reason: limitElapsedReason, cause: context.DeadlineExceeded}
	}

	return stopError{sentence: notRunSentence + FormatPhrase(ctx), reason: GetSentence(ctx), cause: context.Canceled}
}

func NotRunFrom(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return NotRun(ctx)
	}

	return err
}

func Report(output string, err error) string {
	if strings.TrimSpace(output) == "" {
		return err.Error()
	}

	return strings.TrimRight(output, "\n") + "\nnote: " + strings.TrimSuffix(err.Error(), ".") + "."
}
