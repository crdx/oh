package approval

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/question"
	"crdx.org/oh/pkg/tool"
)

func startApproval(ctx context.Context, broker *Broker, key string) <-chan error {
	result := make(chan error, 1)
	go func() {
		result <- broker.Ask(ctx, askingForMinute, Prompt{Key: key, Label: key})
	}()
	return result
}

func TestTimedApprovalsCoverWaitingCallsAndExpireWithoutExtending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker()
		t.Cleanup(broker.Open())
		first := startApproval(t.Context(), broker, "fetch")
		synctest.Wait()
		second := startApproval(t.Context(), broker, "fetch")
		synctest.Wait()
		broker.GetCurrent().Choose(AllowForMinutes)
		if err := <-first; err != nil {
			t.Fatal(err)
		}
		if err := <-second; err != nil {
			t.Fatal(err)
		}
		if broker.GetCurrent() != nil {
			t.Fatal("a waiting call asked again")
		}
		time.Sleep(time.Minute)
		if err := <-startApproval(t.Context(), broker, "fetch"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(rememberFor - time.Minute)
		third := startApproval(t.Context(), broker, "fetch")
		synctest.Wait()
		if broker.GetCurrent() == nil {
			t.Fatal("the approval did not expire at its original deadline")
		}
		broker.GetCurrent().Choose(Deny)
		requireRefusal(t, <-third, denied)
	})
}

func TestTimedApprovalsStayWithinTheirScopeAndBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker()
		t.Cleanup(broker.Open())
		first := startApproval(t.Context(), broker, "fetch")
		synctest.Wait()
		broker.GetCurrent().Choose(AllowForMinutes)
		if err := <-first; err != nil {
			t.Fatal(err)
		}
		other := startApproval(t.Context(), broker, "lookup")
		synctest.Wait()
		if broker.GetCurrent() == nil {
			t.Fatal("a different scope inherited the approval")
		}
		broker.GetCurrent().Choose(Deny)
		requireRefusal(t, <-other, denied)
		fresh := NewBroker()
		t.Cleanup(fresh.Open())
		again := startApproval(t.Context(), fresh, "fetch")
		synctest.Wait()
		if fresh.GetCurrent() == nil {
			t.Fatal("a new broker inherited the approval")
		}
		fresh.GetCurrent().Choose(Deny)
		requireRefusal(t, <-again, denied)
	})
}

func TestOrdinaryAndInvalidAnswersNeverCreateTimedApprovals(t *testing.T) {
	for _, choice := range []Choice{Allow, Deny} {
		t.Run(choice.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				broker := NewBroker()
				t.Cleanup(broker.Open())
				first := startApproval(t.Context(), broker, "fetch")
				synctest.Wait()
				request := broker.GetCurrent()
				request.Choose(-1)
				request.Choose(10)
				if broker.GetCurrent() != request {
					t.Fatal("an invalid choice answered the approval")
				}
				request.Choose(choice)
				if err := <-first; (err == nil) != (choice == Allow) {
					t.Fatal(err)
				}
				second := startApproval(t.Context(), broker, "fetch")
				synctest.Wait()
				if broker.GetCurrent() == nil {
					t.Fatal("an ordinary answer created a timed approval")
				}
				broker.GetCurrent().Choose(Deny)
				requireRefusal(t, <-second, denied)
			})
		})
	}
}

func TestApprovalGateWaitCanBeCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker()
		t.Cleanup(broker.Open())
		first := startApproval(t.Context(), broker, "fetch")
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		second := startApproval(ctx, broker, "fetch")
		synctest.Wait()
		cancel()
		if err := <-second; !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want cancellation", err)
		}
		broker.GetCurrent().Choose(Deny)
		requireRefusal(t, <-first, denied)
	})
}

func TestExpiredOrCancelledApprovalsCannotGrantTime(t *testing.T) {
	for _, shouldCancel := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			broker := NewBroker()
			t.Cleanup(broker.Open())
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			first := startApproval(ctx, broker, "fetch")
			synctest.Wait()
			request := broker.GetCurrent()
			if shouldCancel {
				cancel()
			} else {
				time.Sleep(time.Minute)
			}
			request.Choose(AllowForMinutes)
			if err := <-first; shouldCancel && !errors.Is(err, context.Canceled) || !shouldCancel && tool.ReasonOf(err) != lapsedAfterMinute {
				t.Fatalf("got %v for a stale prompt", err)
			}
			second := startApproval(t.Context(), broker, "fetch")
			synctest.Wait()
			if broker.GetCurrent() == nil {
				t.Fatal("a stale question created a timed approval")
			}
			broker.GetCurrent().Choose(Deny)
			requireRefusal(t, <-second, denied)
		})
	}
}

func TestForgettingWhileAnApprovalStandsPreventsItRestoringMemory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker()
		t.Cleanup(broker.Open())
		result := startApproval(t.Context(), broker, "fetch")
		synctest.Wait()
		broker.Forget("fetch")
		broker.GetCurrent().Choose(AllowForMinutes)
		if err := <-result; err != nil {
			t.Fatal(err)
		}
		if len(broker.ListRemembered()) != 0 {
			t.Fatal("an answer restored forgotten memory")
		}
	})
}

func TestRememberedAnswersExpireAndRespectCancellationAndInteractivity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker()
		closeBroker := broker.Open()
		first := startApproval(t.Context(), broker, "fetch")
		synctest.Wait()
		broker.GetCurrent().Choose(AllowForMinutes)
		if err := <-first; err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := <-startApproval(ctx, broker, "fetch"); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled call returned %v", err)
		}
		closeBroker()
		requireRefusal(t, <-startApproval(t.Context(), broker, "fetch"), unavailable)
		time.Sleep(rememberFor)
		if len(broker.ListRemembered()) != 0 || broker.Forget("fetch") {
			t.Fatal("expired answers remained active")
		}
	})
}

type heldApprovalContext struct {
	release      <-chan struct{}
	cancellation <-chan struct{}
}

func (self heldApprovalContext) Deadline() (time.Time, bool) {
	return time.Time{}, false
}

func (self heldApprovalContext) Done() <-chan struct{} {
	return self.cancellation
}

func (self heldApprovalContext) Err() error {
	<-self.release
	select {
	case <-self.cancellation:
		return context.Canceled
	default:
		return nil
	}
}

func (self heldApprovalContext) Value(any) any {
	return nil
}

func TestTheLastWaitingApprovalWakesTheInterfaceWhenItNeedsNoApproval(t *testing.T) {
	for _, shouldCancel := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			broker := NewBroker()
			t.Cleanup(broker.Open())
			first := startApproval(t.Context(), broker, "fetch")
			<-broker.GetChanges()
			cancellation := make(chan struct{})
			release := make(chan struct{})
			releaseApproval := sync.OnceFunc(func() { close(release) })
			defer releaseApproval()
			second := startApproval(heldApprovalContext{release: release, cancellation: cancellation}, broker, "fetch")
			synctest.Wait()

			view := broker.buildPresentation()
			if view.state != asking || view.request == nil {
				t.Fatal("the first approval was not presented")
			}
			view.request.Choose(AllowForMinutes)
			if err := <-first; err != nil {
				t.Fatal(err)
			}
			<-broker.GetChanges()
			if view := broker.buildPresentation(); view.state != handingOff || view.request != nil {
				t.Fatal("the queue lost the approval preparing to ask")
			}

			var wantedError error
			if shouldCancel {
				close(cancellation)
				wantedError = context.Canceled
			}
			releaseApproval()
			if err := <-second; !errors.Is(err, wantedError) {
				t.Fatalf("got %v, want %v", err, wantedError)
			}
			select {
			case <-broker.GetChanges():
			default:
				t.Fatal("the interface was not told that the queue cleared")
			}
			if view := broker.buildPresentation(); view.state != idle || view.request != nil {
				t.Fatal("the queue still had an approval after both finished")
			}
		})
	}
}

func TestARequestLeavingItsMemoryGateJoinsTheBackOfTheDisplayQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker()
		defer broker.Open()()

		first := startApproval(t.Context(), broker, "fetch")
		synctest.Wait()
		firstRequest := broker.GetCurrent()
		second := startApproval(t.Context(), broker, "fetch")
		synctest.Wait()
		other := startApproval(t.Context(), broker, "lookup")
		synctest.Wait()

		firstRequest.Choose(Allow)
		if err := <-first; err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		view := broker.buildPresentation()
		if view.state != asking || view.request.Prompt.Key != "lookup" {
			t.Fatalf("the gate waiter overtook an already queued approval: %+v", view)
		}
		view.request.Choose(Allow)
		if err := <-other; err != nil {
			t.Fatal(err)
		}
		view = broker.buildPresentation()
		if view.state != asking || view.request == firstRequest || view.request.Prompt.Key != "fetch" {
			t.Fatalf("the second fetch was not promoted as its own request: %+v", view)
		}
		view.request.Choose(Allow)
		if err := <-second; err != nil {
			t.Fatal(err)
		}
		if view := broker.buildPresentation(); view.state != idle {
			t.Fatalf("the broker did not return to idle: %+v", view)
		}
	})
}

func TestALapseAbandonsTheRestOfItsBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker()
		t.Cleanup(broker.Open())
		batchContext := question.WithRounds(t.Context())
		var results []<-chan error
		for _, key := range []string{"commit", "fetch", "commit"} {
			results = append(results, startApproval(batchContext, broker, key))
			synctest.Wait()
		}
		outsider := startApproval(t.Context(), broker, "bash")
		synctest.Wait()

		time.Sleep(time.Minute)
		synctest.Wait()
		for i, result := range results {
			select {
			case err := <-result:
				if tool.ReasonOf(err) != lapsedAfterMinute {
					t.Errorf("request %d got %v, want it to lapse", i, err)
				}
			default:
				t.Errorf("request %d still waits after its batch lapsed", i)
			}
		}

		current := broker.GetCurrent()
		if current == nil || current.Prompt.Label != "bash" {
			t.Fatalf("got %+v, want the approval outside the batch", current)
		}
		if countdown, _ := current.GetCountdown(time.Now()); countdown.TimeLeft != time.Minute {
			t.Errorf("got %s left, want a full minute", countdown.TimeLeft)
		}
		current.Choose(Allow)
		if err := <-outsider; err != nil {
			t.Fatal(err)
		}
	})
}

func TestARequestRaisedAfterItsBatchLapsedIsAskedAfresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := NewBroker()
		t.Cleanup(broker.Open())
		batchContext := question.WithRounds(t.Context())
		for range 2 {
			unanswered := startApproval(batchContext, broker, "proxy")
			synctest.Wait()
			if current := broker.GetCurrent(); current == nil {
				t.Fatal("the request was refused without being asked")
			}
			time.Sleep(time.Minute)
			requireRefusal(t, <-unanswered, lapsedAfterMinute)
		}

		answered := startApproval(batchContext, broker, "proxy")
		synctest.Wait()
		broker.GetCurrent().Choose(Allow)
		if err := <-answered; err != nil {
			t.Errorf("got %v, want the later request allowed", err)
		}
	})
}
