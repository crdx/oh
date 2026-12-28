package approval

import (
	"context"
	"errors"
	"maps"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/internal/waiting"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/protocol"
)

const lapsedAfterMinute = lapsed + "1m"

var askingForMinute = permission.Setting{Rule: permission.Ask, Timeout: time.Minute}

func requireRefusal(t *testing.T, err error, reason string) {
	t.Helper()

	if tool.ReasonOf(err) != reason {
		t.Errorf("got %v, want a refusal because %q", err, reason)
	}
}

func TestNobodyIsAskedOutsideInteractiveMode(t *testing.T) {
	for _, prompt := range []Prompt{{}, ForLookup("weather", "")} {
		requireRefusal(t, NewBroker().Ask(t.Context(), askingForMinute, prompt), unavailable)
	}
}

func TestAnAllowedSettingAsksNobody(t *testing.T) {
	prompt := ForTool("post", "", protocol.Approval{Fields: []protocol.Field{{Name: "message", Value: "hello"}}})
	values, err := NewBroker().AskForValues(t.Context(), permission.Setting{Rule: permission.Allow}, prompt)
	if err != nil || !maps.Equal(values, map[string]string{"message": "hello"}) {
		t.Errorf("got %v, %v, want the values as they were proposed", values, err)
	}
}

func TestAnAnswerSettlesOneRequest(t *testing.T) {
	for _, test := range []struct {
		prompt     Prompt
		choice     Choice
		wantReason string
	}{
		{prompt: Prompt{Label: "Continue?"}, choice: Allow},
		{prompt: Prompt{Label: "Continue?"}, choice: Deny, wantReason: denied},
		{prompt: ForLookup("weather", ""), choice: Allow},
		{prompt: ForLookup("weather", ""), choice: Deny, wantReason: denied},
		{prompt: ForDestination("curl example.com", "", "example.com", "443"), choice: Deny, wantReason: "user denied it example.com:443"},
	} {
		broker := NewBroker()
		closeBroker := broker.Open()
		result := make(chan error, 1)
		go func() { result <- broker.Ask(t.Context(), askingForMinute, test.prompt) }()

		<-broker.GetChanges()
		broker.GetCurrent().Choose(test.choice)

		requireRefusal(t, <-result, test.wantReason)
		if request := broker.GetCurrent(); request != nil {
			t.Errorf("the answered prompt remained current: %+v", request.Prompt)
		}
		closeBroker()
	}
}

func TestAPromptWithoutAKeyCannotBeRemembered(t *testing.T) {
	broker := NewBroker()
	defer broker.Open()()

	result := make(chan error, 1)
	go func() { result <- broker.Ask(t.Context(), askingForMinute, Prompt{Label: "Continue?"}) }()
	<-broker.GetChanges()

	request := broker.GetCurrent()
	request.Choose(AllowForSession)
	if broker.GetCurrent() != request {
		t.Error("a choice that was not offered answered the prompt")
	}
	request.Choose(Allow)
	requireRefusal(t, <-result, "")
}

func TestConcurrentRequestsReachTheAnswererInOrder(t *testing.T) {
	broker := NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()

	firstResult := make(chan error, 1)
	go func() {
		err := broker.Ask(t.Context(), askingForMinute, Prompt{Label: "First?"})
		firstResult <- err
	}()
	<-broker.GetChanges()

	secondResult := make(chan error, 1)
	go func() {
		err := broker.Ask(t.Context(), askingForMinute, Prompt{Label: "Second?"})
		secondResult <- err
	}()
	<-broker.GetChanges()

	first := broker.GetCurrent()
	if first == nil || first.Prompt.Label != "First?" {
		t.Fatalf("got first request %+v", first)
	}
	first.Choose(Allow)
	if err := <-firstResult; err != nil {
		t.Fatalf("the first request failed: %v", err)
	}

	second := broker.GetCurrent()
	if second == nil || second.Prompt.Label != "Second?" {
		t.Fatalf("got second request %+v", second)
	}
	second.Choose(Deny)
	requireRefusal(t, <-secondResult, denied)
}

func TestConcurrentTimedRequestsEachGetTheirWholeLapse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			lapse      = time.Minute
			firstStood = 45 * time.Second
		)

		broker := NewBroker()
		closeBroker := broker.Open()
		defer closeBroker()

		firstResult := make(chan error, 1)
		go func() {
			err := broker.Ask(t.Context(), askingForMinute, Prompt{Label: "First?"})
			firstResult <- err
		}()
		<-broker.GetChanges()

		first := broker.GetCurrent()
		if countdown, hasCountdown := first.GetCountdown(time.Now()); !hasCountdown || countdown.TimeLeft != lapse {
			t.Fatalf("first countdown = %+v (%t), want %s", countdown, hasCountdown, lapse)
		}

		secondContext, secondWaitedTime := waiting.Track(t.Context())
		secondResult := make(chan error, 1)
		go func() {
			err := broker.Ask(secondContext, askingForMinute, Prompt{Label: "Second?"})
			secondResult <- err
		}()
		<-broker.GetChanges()
		synctest.Wait()

		time.Sleep(firstStood)
		first.Choose(Allow)
		if err := <-firstResult; err != nil {
			t.Fatalf("the first request failed: %v", err)
		}

		second := broker.GetCurrent()
		if second == nil || second.Prompt.Label != "Second?" {
			t.Fatalf("got second request %+v", second)
		}
		if countdown, hasCountdown := second.GetCountdown(time.Now()); !hasCountdown || countdown.TimeLeft != lapse {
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
		requireRefusal(t, <-secondResult, lapsedAfterMinute)
		if got, want := secondWaitedTime(), firstStood+lapse; got != want {
			t.Errorf("recorded %s waiting, want the %s queued and standing", got, want)
		}
	})
}

func TestCancellationWithdrawsARequest(t *testing.T) {
	broker := NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()

	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() {
		err := broker.Ask(ctx, askingForMinute, Prompt{Label: "Continue?"})
		result <- err
	}()
	<-broker.GetChanges()

	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want cancellation", err)
	}
	if request := broker.GetCurrent(); request != nil {
		t.Errorf("the cancelled question remained current: %+v", request.Prompt)
	}
}

func TestARequestCountsDownToTheDeadlineItWasAskedUnder(t *testing.T) {
	broker := NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	go func() { _ = broker.Ask(ctx, askingForMinute, Prompt{Label: "Continue?"}) }()
	<-broker.GetChanges()

	wanted, _ := ctx.Deadline()
	at := time.Now()
	countdown, hasCountdown := broker.GetCurrent().GetCountdown(at)
	if !hasCountdown || countdown.TimeLeft != wanted.Sub(at) || countdown.IsPaused {
		t.Errorf("got countdown %+v (%t), want %s", countdown, hasCountdown, wanted.Sub(at))
	}
}

func TestAnApprovalRecordsHowLongItStoodAgainstWhoeverAskedIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const stood = 45 * time.Second

		broker := NewBroker()
		closeBroker := broker.Open()
		defer closeBroker()

		ctx, waitedTime := waiting.Track(t.Context())

		answered := make(chan struct{})
		go func() {
			defer close(answered)
			_ = broker.Ask(ctx, askingForMinute, Prompt{Label: "Continue?"})
		}()
		<-broker.GetChanges()

		time.Sleep(stood)
		broker.GetCurrent().Choose(Allow)
		<-answered

		if got := waitedTime(); got != stood {
			t.Errorf("got %s, want the whole time the approval stood", got)
		}
	})
}

func TestAnApprovalCutShortStillRecordsWhatItTook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const stood = 30 * time.Second

		broker := NewBroker()
		closeBroker := broker.Open()
		defer closeBroker()

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ctx, waitedTime := waiting.Track(ctx)

		refused := make(chan error, 1)
		go func() {
			err := broker.Ask(ctx, askingForMinute, Prompt{Label: "Continue?"})
			refused <- err
		}()
		<-broker.GetChanges()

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

func TestCancellationWithdrawsAQueuedApprovalBeforeItBecomesCurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker()
		closeBroker := broker.Open()
		defer closeBroker()
		firstResult := make(chan error, 1)
		go func() {
			err := broker.Ask(t.Context(), askingForMinute, Prompt{Label: "First?"})
			firstResult <- err
		}()
		<-broker.GetChanges()
		first := broker.GetCurrent()
		if first == nil || first.Prompt.Label != "First?" {
			t.Fatalf("the first request is not current: %+v", first)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		secondResult := make(chan error, 1)
		go func() {
			err := broker.Ask(ctx, askingForMinute, Prompt{Label: "Second?"})
			secondResult <- err
		}()
		<-broker.GetChanges()
		synctest.Wait()
		cancel()
		synctest.Wait()
		if err := <-secondResult; !errors.Is(err, context.Canceled) {
			t.Errorf("queued cancellation returned %v, want context cancelled", err)
		}
		if broker.GetCurrent() != first {
			t.Error("cancelling the queued approval changed the current approval")
		}
		first.Choose(Allow)
		if err := <-firstResult; err != nil {
			t.Errorf("the current approval failed after queued cancellation: %v", err)
		}
	})
}
