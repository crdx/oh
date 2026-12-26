package turn

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tool"
)

type streamProvider struct {
	send func(context.Context, agent.Yield) (agent.Reply, error)
}

func (self streamProvider) Configure(string, []tool.Definition)   {}
func (self streamProvider) AddUserMessage(string)                 {}
func (self streamProvider) AddToolResults([]agent.ToolCallResult) {}
func (self streamProvider) Send(ctx context.Context, yield agent.Yield) (agent.Reply, error) {
	return self.send(ctx, yield)
}

func TestStreamLifecycle(t *testing.T) {
	provider := streamProvider{send: func(_ context.Context, yield agent.Yield) (agent.Reply, error) {
		yield(agent.Output{Kind: agent.ModelMessageEvent, Text: "hello"})
		return agent.Reply{}, nil
	}}
	stream := Start(agent.New("", provider, nil), "begin", Timing{}, agent.Reminder{})
	var events []Event
	for event := range stream.GetEvents() {
		events = append(events, event)
	}
	if len(events) == 0 || !stream.IsRunning() {
		t.Fatal("stream did not deliver while running")
	}
	finishedAt := time.Now()
	stream.MarkFinished(finishedAt)
	if _, known := stream.GetTiming(); !known {
		t.Error("timing was lost when the turn finished")
	}
	stream.Finish()
	if stream.IsRunning() || stream.GetEvents() != nil {
		t.Error("stream remained active")
	}
}

func TestInterruptReachesProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := streamProvider{send: func(ctx context.Context, _ agent.Yield) (agent.Reply, error) {
			<-ctx.Done()
			return agent.Reply{}, ctx.Err()
		}}
		stream := Start(agent.New("", provider, nil), "begin", Timing{}, agent.Reminder{})
		synctest.Wait()
		if !stream.Interrupt(stop.Because("user pressed escape")) || !stream.IsCancelled() {
			t.Fatal("stream was not interrupted")
		}
		if stream.GetReason() == nil || stream.GetReason().Error() != "user pressed escape" {
			t.Errorf("got reason %v, want the one it was interrupted with", stream.GetReason())
		}
		for event := range stream.GetEvents() {
			stream.Observe(event)
		}
		if stream.GetError() == nil {
			t.Error("terminal cancellation error was lost")
		}
	})
}

func TestObserveAndExternalState(t *testing.T) {
	terminalError := errors.New("failed")
	startedAt := time.Now().Add(-time.Second)
	stream := Adopt(nil, func(error) {}, State{Running: true, StartedAt: startedAt})
	if stream.Observe(Event{Err: terminalError}) || !errors.Is(stream.GetError(), terminalError) {
		t.Error("error was not retained")
	}
	if !stream.Observe(Event{Update: agent.Update{}}) {
		t.Error("update was refused")
	}
}

func TestTimingRetainsTheInactiveTurnAndCountsUpTheActiveTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		startedAt := time.Now()
		stream := Adopt(make(chan Event), func(error) {}, State{
			Running:   true,
			StartedAt: startedAt,
			Timing:    Timing{UserTurn: 12 * time.Minute},
		})

		time.Sleep(30 * time.Second)
		if timing, known := stream.GetTiming(); !known || timing != (Timing{UserTurn: 12 * time.Minute, ModelTurn: 30 * time.Second}) {
			t.Errorf("got timing %+v, known=%v while model turn was active", timing, known)
		}

		stream.MarkFinished(time.Now())
		stream.Finish()

		time.Sleep(5 * time.Second)
		if timing, known := stream.GetTiming(); !known || timing != (Timing{UserTurn: 5 * time.Second, ModelTurn: 30 * time.Second}) {
			t.Errorf("got timing %+v, known=%v while user turn was active", timing, known)
		}
	})
}

func TestAbsentStreamIsIdle(t *testing.T) {
	var stream *Stream
	if stream.IsRunning() || stream.IsCancelled() || stream.GetError() != nil || stream.GetEvents() != nil {
		t.Error("absent stream is active")
	}
	if _, known := stream.GetTiming(); known {
		t.Error("absent stream has timing")
	}
}

func TestATurnUsesMonotonicTimeSoSuspensionDoesNotCount(t *testing.T) {
	const monotonicReading = " m=+"

	assistant := agent.New("", streamProvider{
		send: func(context.Context, agent.Yield) (agent.Reply, error) { return agent.Reply{}, nil },
	}, nil)

	stream := Start(assistant, "go on", Timing{}, agent.Reminder{})
	stream.MarkFinished(time.Now())

	for name, at := range map[string]time.Time{
		"the moment the turn started":  stream.state.StartedAt,
		"the moment the turn finished": stream.state.FinishedAt,
	} {
		if got := at.String(); !strings.Contains(got, monotonicReading) {
			t.Errorf("%s: got %q, want a monotonic reading", name, got)
		}
	}
}
