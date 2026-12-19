package question_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/waiting"
	"crdx.org/oh/pkg/question"
)

func TestAQuestionIsUnavailableOutsideInteractiveMode(t *testing.T) {
	broker := question.NewBroker()

	if _, err := broker.Ask(t.Context(), question.Question{}); !errors.Is(err, question.ErrUnavailable) {
		t.Errorf("got %v, want somebody to be required", err)
	}
}

func TestAnAnswerSettlesOneRequest(t *testing.T) {
	for name, test := range map[string]struct {
		answer    func(request *question.Request)
		wantIndex int
		wantErr   error
	}{
		"first option":  {answer: func(request *question.Request) { request.Choose(0) }},
		"second option": {answer: func(request *question.Request) { request.Choose(1) }, wantIndex: 1},
		"cancelled":     {answer: (*question.Request).Cancel, wantIndex: -1, wantErr: question.ErrCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			broker := question.NewBroker()
			closeBroker := broker.Open()
			defer closeBroker()

			question := question.Confirmation{
				Label:    "Run this command?",
				Detail:   "curl example.com",
				Language: "bash",
			}.Question()

			result := make(chan int, 1)
			failure := make(chan error, 1)
			go func() {
				index, err := broker.Ask(t.Context(), question)
				result <- index
				failure <- err
			}()

			<-broker.Changes()
			request := broker.Current()
			if request == nil {
				t.Fatal("the request was immediately cleared")
			}
			if !reflect.DeepEqual(request.Question, question) {
				t.Errorf("got question %+v, want %+v", request.Question, question)
			}
			test.answer(request)

			if index := <-result; index != test.wantIndex {
				t.Errorf("got index %d, want %d", index, test.wantIndex)
			}
			if err := <-failure; !errors.Is(err, test.wantErr) {
				t.Errorf("got %v, want %v", err, test.wantErr)
			}
			if request := broker.Current(); request != nil {
				t.Errorf("the answered question remained current: %+v", request.Question)
			}
		})
	}
}

func TestAnOptionNobodyWasOfferedIsIgnored(t *testing.T) {
	broker := question.NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()

	go func() { _, _ = broker.Ask(t.Context(), question.Confirmation{Label: "Continue?"}.Question()) }()
	<-broker.Changes()

	request := broker.Current()
	request.Choose(7)

	if broker.Current() != request {
		t.Error("an option outside the offered ones answered the question")
	}
}

func TestConcurrentRequestsReachTheAnswererInOrder(t *testing.T) {
	broker := question.NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()

	firstResult := make(chan error, 1)
	go func() {
		_, err := broker.Ask(t.Context(), question.Confirmation{Label: "First?"}.Question())
		firstResult <- err
	}()
	<-broker.Changes()

	secondResult := make(chan error, 1)
	go func() {
		_, err := broker.Ask(t.Context(), question.Confirmation{Label: "Second?"}.Question())
		secondResult <- err
	}()
	<-broker.Changes()

	first := broker.Current()
	if first == nil || first.Question.Label != "First?" {
		t.Fatalf("got first request %+v", first)
	}
	first.Choose(0)
	if err := <-firstResult; err != nil {
		t.Fatalf("the first request failed: %v", err)
	}

	second := broker.Current()
	if second == nil || second.Question.Label != "Second?" {
		t.Fatalf("got second request %+v", second)
	}
	second.Cancel()
	if err := <-secondResult; !errors.Is(err, question.ErrCancelled) {
		t.Errorf("got %v, want the second request to be cancelled", err)
	}
}

func TestConcurrentTimedRequestsEachGetTheirWholeLapse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			lapse      = time.Minute
			firstStood = 45 * time.Second
		)

		broker := question.NewBroker()
		closeBroker := broker.Open()
		defer closeBroker()

		firstResult := make(chan error, 1)
		go func() {
			_, err := broker.AskWithTimeout(t.Context(), question.Confirmation{Label: "First?"}.Question(), lapse)
			firstResult <- err
		}()
		<-broker.Changes()

		first := broker.Current()
		if countdown, hasCountdown := first.Countdown(time.Now()); !hasCountdown || countdown.TimeLeft != lapse {
			t.Fatalf("first countdown = %+v (%t), want %s", countdown, hasCountdown, lapse)
		}

		secondContext, secondWaitedTime := waiting.Track(t.Context())
		secondResult := make(chan error, 1)
		go func() {
			_, err := broker.AskWithTimeout(secondContext, question.Confirmation{Label: "Second?"}.Question(), lapse)
			secondResult <- err
		}()
		<-broker.Changes()
		synctest.Wait()

		time.Sleep(firstStood)
		first.Choose(0)
		if err := <-firstResult; err != nil {
			t.Fatalf("the first request failed: %v", err)
		}

		second := broker.Current()
		if second == nil || second.Question.Label != "Second?" {
			t.Fatalf("got second request %+v", second)
		}
		if countdown, hasCountdown := second.Countdown(time.Now()); !hasCountdown || countdown.TimeLeft != lapse {
			t.Fatalf("second countdown = %+v (%t), want %s", countdown, hasCountdown, lapse)
		}

		time.Sleep(lapse - time.Second)
		synctest.Wait()
		select {
		case err := <-secondResult:
			t.Fatalf("the second request lapsed early: %v", err)
		default:
		}

		time.Sleep(time.Second)
		synctest.Wait()
		if err := <-secondResult; !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("got %v, want the second request to lapse", err)
		}
		if got, want := secondWaitedTime(), firstStood+lapse; got != want {
			t.Errorf("recorded %s waiting, want the %s queued and standing", got, want)
		}
	})
}

func TestCancellationWithdrawsARequest(t *testing.T) {
	broker := question.NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()

	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() {
		_, err := broker.Ask(ctx, question.Confirmation{Label: "Continue?"}.Question())
		result <- err
	}()
	<-broker.Changes()

	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want cancellation", err)
	}
	if request := broker.Current(); request != nil {
		t.Errorf("the cancelled question remained current: %+v", request.Question)
	}
}

func TestARequestCountsDownToTheDeadlineItWasAskedUnder(t *testing.T) {
	broker := question.NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	go func() { _, _ = broker.Ask(ctx, question.Confirmation{Label: "Continue?"}.Question()) }()
	<-broker.Changes()

	wanted, _ := ctx.Deadline()
	at := time.Now()
	countdown, hasCountdown := broker.Current().Countdown(at)
	if !hasCountdown || countdown.TimeLeft != wanted.Sub(at) || countdown.IsPaused {
		t.Errorf("got countdown %+v (%t), want %s", countdown, hasCountdown, wanted.Sub(at))
	}
}

func TestARequestWithoutADeadlineReportsNoCountdown(t *testing.T) {
	broker := question.NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()

	go func() { _, _ = broker.Ask(t.Context(), question.Confirmation{Label: "Continue?"}.Question()) }()
	<-broker.Changes()

	if _, hasCountdown := broker.Current().Countdown(time.Now()); hasCountdown {
		t.Error("a question asked without a deadline reported a countdown")
	}
}

func TestAQuestionRecordsHowLongItStoodAgainstWhoeverAskedIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const stood = time.Minute

		broker := question.NewBroker()
		closeBroker := broker.Open()
		defer closeBroker()

		ctx, waitedTime := waiting.Track(t.Context())

		answered := make(chan struct{})
		go func() {
			defer close(answered)
			_, _ = broker.Ask(ctx, question.Confirmation{Label: "Continue?"}.Question())
		}()
		<-broker.Changes()

		time.Sleep(stood)
		broker.Current().Choose(0)
		<-answered

		if got := waitedTime(); got != stood {
			t.Errorf("got %s, want the whole time the question stood", got)
		}
	})
}

func TestAQuestionNobodyIsTimingIsAnsweredAllTheSame(t *testing.T) {
	broker := question.NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()

	answer := make(chan int, 1)
	failure := make(chan error, 1)
	go func() {
		index, err := broker.Ask(t.Context(), question.Confirmation{Label: "Continue?"}.Question())
		answer <- index
		failure <- err
	}()
	<-broker.Changes()

	broker.Current().Choose(0)

	if err := <-failure; err != nil {
		t.Fatalf("got %v, want the question answered", err)
	}
	if index := <-answer; index != 0 {
		t.Errorf("got option %d, want the first", index)
	}
}

func TestAQuestionCutShortStillRecordsWhatItTook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const stood = 30 * time.Second

		broker := question.NewBroker()
		closeBroker := broker.Open()
		defer closeBroker()

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ctx, waitedTime := waiting.Track(ctx)

		refused := make(chan error, 1)
		go func() {
			_, err := broker.Ask(ctx, question.Confirmation{Label: "Continue?"}.Question())
			refused <- err
		}()
		<-broker.Changes()

		time.Sleep(stood)
		cancel()
		if err := <-refused; !errors.Is(err, context.Canceled) {
			t.Errorf("got %v, want cancellation", err)
		}

		if got := waitedTime(); got != stood {
			t.Errorf("got %s, want the time it stood before it was cut short", got)
		}
	})
}

func TestCancellationWithdrawsAQueuedQuestionBeforeItBecomesCurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := question.NewBroker()
		closeBroker := broker.Open()
		defer closeBroker()
		firstResult := make(chan error, 1)
		go func() {
			_, err := broker.Ask(t.Context(), question.Confirmation{Label: "First?"}.Question())
			firstResult <- err
		}()
		<-broker.Changes()
		first := broker.Current()
		if first == nil || first.Question.Label != "First?" {
			t.Fatalf("the first request is not current: %+v", first)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		secondResult := make(chan error, 1)
		go func() {
			_, err := broker.Ask(ctx, question.Confirmation{Label: "Second?"}.Question())
			secondResult <- err
		}()
		<-broker.Changes()
		synctest.Wait()
		cancel()
		synctest.Wait()
		if err := <-secondResult; !errors.Is(err, context.Canceled) {
			t.Errorf("queued cancellation returned %v, want context cancelled", err)
		}
		if broker.Current() != first {
			t.Error("cancelling the queued question changed the current question")
		}
		first.Choose(0)
		if err := <-firstResult; err != nil {
			t.Errorf("the current question failed after queued cancellation: %v", err)
		}
	})
}

func TestAnAnswerCarriesTheEditedFields(t *testing.T) {
	broker := question.NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()

	asked := question.Question{
		Label: "Commit onto main?",
		Fields: []question.Field{
			{Name: "subject", Value: "Drop krea", Kind: question.FieldInput},
			{Name: "stat", Value: "krea | 61 ---"},
			{Name: "body", Value: "Remove the tool.", Kind: question.FieldEditor},
		},
		Options: []question.Option{{Key: 'y', Label: "Yes"}, {Key: 'n', Label: "No"}},
	}
	type result struct {
		index  int
		values []string
		err    error
	}
	results := make(chan result, 1)
	go func() {
		index, values, err := broker.AskForValues(t.Context(), asked, time.Minute)
		results <- result{index, values, err}
	}()

	<-broker.Changes()
	request := broker.Current()
	request.SetValue(0, "Drop the krea tool")
	request.SetValue(1, "a read-only field keeps its value")
	request.SetValue(2, "Remove the tool and its config.")
	if request.Value(0) != "Drop the krea tool" || request.Value(1) != "krea | 61 ---" {
		t.Errorf("got values %q and %q", request.Value(0), request.Value(1))
	}
	request.Choose(0)

	got := <-results
	want := []string{"Drop the krea tool", "krea | 61 ---", "Remove the tool and its config."}
	if got.err != nil || got.index != 0 || !reflect.DeepEqual(got.values, want) {
		t.Errorf("got %+v, want values %q", got, want)
	}
}
