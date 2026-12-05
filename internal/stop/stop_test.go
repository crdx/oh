package stop_test

import (
	"context"
	"errors"
	"testing"

	"crdx.org/oh/internal/stop"
)

func TestAReasonIsReadBackFromTheContext(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("the user pressed escape"))

	if got := stop.Sentence(ctx); got != "the user pressed escape" {
		t.Errorf("got %q, want the reason it was cancelled with", got)
	}
	if got := stop.Phrase(ctx); got != " because the user pressed escape" {
		t.Errorf("got %q, want a clause to append", got)
	}
}

func TestAReasonStillLooksLikeACancellation(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("the session is being replaced"))

	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Error("expected the context to report an ordinary cancellation")
	}
	if !errors.Is(context.Cause(ctx), context.Canceled) {
		t.Error("expected the cause to unwrap to a cancellation")
	}
}

func TestNothingIsSaidWithoutAReason(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if got := stop.Sentence(ctx); got != "" {
		t.Errorf("got %q, want nothing said", got)
	}
	if got := stop.Phrase(ctx); got != "" {
		t.Errorf("got %q, want no clause", got)
	}
}

func TestALiveContextSaysNothing(t *testing.T) {
	if got := stop.Sentence(t.Context()); got != "" {
		t.Errorf("got %q from a live context", got)
	}
}

func TestStoppedWorkIsExplainedInProse(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("the user sent another message"))

	err := stop.Error(ctx, "the search")
	want := "The search stopped because the user sent another message"
	if err.Error() != want {
		t.Errorf("got %q, want %q", err.Error(), want)
	}
	if !errors.Is(err, context.Canceled) {
		t.Error("expected the prose to answer as a cancellation")
	}
}

func TestStoppedWorkNeedsNoSubjectWhenTheCallNamesIt(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("access changed"))

	err := stop.Error(ctx, "")
	if got, want := err.Error(), "The tool call stopped because access changed"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if !errors.Is(err, context.Canceled) {
		t.Error("expected the prose to answer as a cancellation")
	}
}

func TestUnexplainedStoppedWorkSaysOnlyThat(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if got := stop.Error(ctx, "the notification").Error(); got != "The notification stopped" {
		t.Errorf("got %q", got)
	}
}

func TestWorkThatReachesItsTimeLimitSaysSo(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	<-ctx.Done()

	err := stop.Error(ctx, "the search")
	if err.Error() != "The search stopped because it reached its time limit" {
		t.Errorf("got %q", err.Error())
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Error("expected the prose to answer as a deadline")
	}
}

func TestAnErrorFromStoppedWorkUsesTheStopReason(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("the user pressed escape"))

	err := stop.ErrorFrom(ctx, "the fetch", errors.New("Get: context canceled"))
	if got, want := err.Error(), "The fetch stopped because the user pressed escape"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if !errors.Is(err, context.Canceled) {
		t.Error("expected the prose to answer as a cancellation")
	}
}

func TestAnErrorFromLiveWorkStaysUnchanged(t *testing.T) {
	failure := errors.New("connection refused")

	if got := stop.ErrorFrom(t.Context(), "the fetch", failure); !errors.Is(got, failure) {
		t.Errorf("got %v, want the original error", got)
	}
}

func TestSuccessfulWorkStaysSuccessfulAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := stop.ErrorFrom(ctx, "the fetch", nil); err != nil {
		t.Errorf("got %v, want no error", err)
	}
}

func TestAStopReportKeepsPartialOutput(t *testing.T) {
	failure := errors.New("The command stopped because the user pressed escape")
	want := "partial output\nnote: The command stopped because the user pressed escape."

	if got := stop.Report("partial output\n", failure); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := stop.Report("", failure); got != failure.Error() {
		t.Errorf("got %q, want only the failure", got)
	}
}

func TestWorkThatNeverRanSaysSo(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("the user pressed escape"))

	err := stop.NotRun(ctx)
	if got, want := err.Error(), "The tool call did not run because the user pressed escape"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if !errors.Is(err, context.Canceled) {
		t.Error("expected the prose to answer as a cancellation")
	}

	failure := errors.New("approval: context canceled")
	if got := stop.NotRunFrom(ctx, failure); got.Error() != err.Error() {
		t.Errorf("got %q from a failure after the stop", got)
	}
	if got := stop.NotRunFrom(t.Context(), failure); !errors.Is(got, failure) {
		t.Errorf("got %v, want the original error from live work", got)
	}
	if got := stop.NotRunFrom(ctx, nil); got != nil {
		t.Errorf("got %v, want no error", got)
	}
}

func TestWorkThatNeverRanBeforeItsTimeLimitSaysSo(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	<-ctx.Done()

	err := stop.NotRun(ctx)
	if err.Error() != "The tool call did not run because its time limit passed" || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %q", err.Error())
	}
}

func TestAStopGivesItsReasonApartFromItsSentence(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("the user pressed escape"))

	for _, err := range []error{stop.Error(ctx, "the search"), stop.NotRun(ctx)} {
		reasoned, isReasoned := err.(interface{ Reason() string })
		if !isReasoned || reasoned.Reason() != "the user pressed escape" {
			t.Errorf("%q gave no reason of its own", err)
		}
	}

	limited, cancelLimit := context.WithTimeout(t.Context(), 0)
	defer cancelLimit()
	<-limited.Done()
	if reasoned, _ := stop.Error(limited, "the search").(interface{ Reason() string }); reasoned.Reason() != "it reached its time limit" {
		t.Errorf("got reason %q", reasoned.Reason())
	}
}
