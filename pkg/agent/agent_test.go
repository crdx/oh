package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/internal/waiting"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/tool"
)

type callProvider struct {
	sent    int
	results []agent.ToolCallResult
}

func (self *callProvider) Configure(string, []tool.Definition) {}
func (self *callProvider) AddUserMessage(string)               {}

func (self *callProvider) AddToolResults(results []agent.ToolCallResult) {
	self.results = append(self.results, results...)
}

func (self *callProvider) Send(_ context.Context, yield agent.Yield) (agent.Reply, error) {
	self.sent++

	if self.sent > 1 {
		return agent.Reply{}, nil
	}

	yield(agent.Output{Kind: agent.ModelMessageEvent, Text: "thinking out loud"})
	yield(agent.Output{Kind: agent.ModelMessageEvent, Done: true})

	return agent.Reply{Calls: []agent.ToolCall{
		{ID: "a", Name: "noop", Arguments: `{}`},
		{ID: "b", Name: "noop", Arguments: `{}`},
	}}, nil
}

func noop() tool.Tool {
	return tool.Implement(
		tool.Definition{
			Name:        "noop",
			Description: "",
			Schema:      tool.Schema{},
		},
		func(struct{}) tool.CallRendering {
			return tool.CallRendering{Subject: "", Qualifier: ""}
		},
	).IsEmbarrassinglyParallel().Plain(func(context.Context, struct{}) (string, error) {
		return "done", nil
	})
}

func resultOutputs(provider *callProvider) []string {
	var outputs []string

	for _, result := range provider.results {
		outputs = append(outputs, result.ID+":"+result.Output)
	}

	return outputs
}

func TestStreamAnswersEveryCallOfAnAbandonedTurn(t *testing.T) {
	tests := map[string]agent.Kind{
		"dropped while streaming text": agent.ModelMessageEvent,
		"dropped on the first call":    agent.ToolCallRequestEvent,
	}

	for name, stopOn := range tests {
		t.Run(name, func(t *testing.T) {
			provider := &callProvider{}
			assistant := agent.New("", provider, []tool.Tool{noop()})

			for update, err := range assistant.Stream(t.Context(), "go", nil) {
				if err != nil {
					t.Fatal(err)
				}

				if update.Event == nil {
					continue
				}

				if update.Event.Kind == stopOn {
					break
				}
			}

			want := []string{"a:" + agent.CancelledOutput, "b:" + agent.CancelledOutput}

			if got := resultOutputs(provider); !slices.Equal(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

type closingProvider struct {
	reply agent.Reply
}

func (self *closingProvider) Configure(string, []tool.Definition)   {}
func (self *closingProvider) AddUserMessage(string)                 {}
func (self *closingProvider) AddToolResults([]agent.ToolCallResult) {}

func (self *closingProvider) Send(context.Context, agent.Yield) (agent.Reply, error) {
	return self.reply, nil
}

func TestStreamStopsWhenDroppedOnAClosingNotice(t *testing.T) {
	for stopOn, reply := range map[agent.Kind]agent.Reply{
		agent.PrefixRewriteEvent: {PrefixRewrite: "changed"},
		agent.CacheRebuildEvent:  {Usage: cachedAs(0, 1000)},
	} {
		t.Run(string(stopOn), func(t *testing.T) {
			assistant := agent.New("", &closingProvider{reply: reply}, nil)
			moment := time.Unix(123456, 0)
			assistant.TakeTimeFrom(func() time.Time { return moment })
			assistant.RestoreCache(agent.CacheReading{ReadTokens: 1000, At: moment.Add(-time.Minute)})

			for update, err := range assistant.Stream(t.Context(), "go", nil) {
				if err != nil {
					t.Fatal(err)
				}
				if update.Event != nil && update.Event.Kind == stopOn {
					return
				}
			}
			t.Fatalf("expected %s", stopOn)
		})
	}
}

func TestStreamAnswersWithWhateverRanBeforeTheTurnWasDropped(t *testing.T) {
	provider := &callProvider{}
	assistant := agent.New("", provider, []tool.Tool{noop()})

	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}

		if update.Event == nil {
			continue
		}

		if update.Event.Kind == agent.ToolCallResultEvent {
			break
		}
	}

	want := []string{"a:done", "b:done"}
	if got := resultOutputs(provider); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestStreamRunsEveryCallOfAReplyAtOnce(t *testing.T) {
	var arrivalBarrier sync.WaitGroup

	arrivalBarrier.Add(2)

	release := make(chan struct{})

	go func() {
		arrivalBarrier.Wait()
		close(release)
	}()

	var concurrentCalls atomic.Int32

	barrierTool := tool.Implement(
		tool.Definition{
			Name:        "noop",
			Description: "",
			Schema:      tool.Schema{},
		},
		func(struct{}) tool.CallRendering {
			return tool.CallRendering{Subject: "", Qualifier: ""}
		},
	).IsEmbarrassinglyParallel().Plain(func(context.Context, struct{}) (string, error) {
		arrivalBarrier.Done()

		select {
		case <-release:
			concurrentCalls.Add(1)
		case <-time.After(time.Second):
		}

		return "done", nil
	})

	provider := &callProvider{}

	if _, err := agent.New("", provider, []tool.Tool{barrierTool}).Send(t.Context(), "go"); err != nil {
		t.Fatal(err)
	}

	if got := concurrentCalls.Load(); got != 2 {
		t.Errorf("expected both calls to be in flight at once, got %d", got)
	}
}

type batchProvider struct {
	calls   int
	sent    int
	results []agent.ToolCallResult
}

func (self *batchProvider) Configure(string, []tool.Definition) {}
func (self *batchProvider) AddUserMessage(string)               {}

func (self *batchProvider) AddToolResults(results []agent.ToolCallResult) {
	self.results = append(self.results, results...)
}

func (self *batchProvider) Send(_ context.Context, _ agent.Yield) (agent.Reply, error) {
	if self.sent++; self.sent > 1 {
		return agent.Reply{}, nil
	}

	calls := make([]agent.ToolCall, self.calls)
	for i := range calls {
		calls[i] = agent.ToolCall{ID: string(rune('a' + i)), Name: "noop", Arguments: `{}`}
	}

	return agent.Reply{Calls: calls}, nil
}

func TestStreamCapsConcurrentCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const concurrencyLimit = 16

		started := make(chan struct{}, concurrencyLimit+1)
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseCalls := func() {
			releaseOnce.Do(func() { close(release) })
		}
		t.Cleanup(releaseCalls)

		barrierTool := tool.Implement(
			tool.Definition{
				Name:        "noop",
				Description: "",
				Schema:      tool.Schema{},
			},
			func(struct{}) tool.CallRendering {
				return tool.CallRendering{Subject: "", Qualifier: ""}
			},
		).IsEmbarrassinglyParallel().Plain(func(context.Context, struct{}) (string, error) {
			started <- struct{}{}
			<-release
			return "done", nil
		})

		provider := &batchProvider{calls: concurrencyLimit + 1}
		done := make(chan error, 1)
		go func() {
			_, err := agent.New("", provider, []tool.Tool{barrierTool}).Send(t.Context(), "go")
			done <- err
		}()

		for range concurrencyLimit {
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("timed out waiting for calls to start")
			}
		}

		select {
		case <-started:
			t.Fatal("more calls than the concurrency limit started")
		case <-time.After(20 * time.Millisecond):
		}

		releaseCalls()
		if err := <-done; err != nil {
			t.Fatal(err)
		}

		if got := len(provider.results); got != concurrencyLimit+1 {
			t.Errorf("got %d results, want %d", got, concurrencyLimit+1)
		}
	})
}

func TestTheCallsOfOneBatchLapseTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const lapse = time.Minute

		broker := question.NewBroker()
		t.Cleanup(broker.Open())
		askingTool := tool.Implement(
			tool.Definition{Name: "noop", Description: "", Schema: tool.Schema{}},
			func(struct{}) tool.CallRendering { return tool.CallRendering{Subject: "", Qualifier: ""} },
		).IsEmbarrassinglyParallel().Plain(func(ctx context.Context, _ struct{}) (string, error) {
			_, err := broker.AskWithTimeout(ctx, question.Confirmation{Label: "Allow?"}.Question(), lapse)
			return "", err
		})

		startedAt := time.Now()
		if _, err := agent.New("", &batchProvider{calls: 3}, []tool.Tool{askingTool}).Send(t.Context(), "go"); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(startedAt); took != lapse {
			t.Errorf("the calls took %s, want one %s lapse", took, lapse)
		}
	})
}

func TestStreamLeavesACallThatIsNotConcurrentOnItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mutex sync.Mutex

		runningCalls, maxRunningCalls := 0, 0

		serialTool := tool.Implement(
			tool.Definition{
				Name:        "noop",
				Description: "",
				Schema:      tool.Schema{},
			},
			func(struct{}) tool.CallRendering {
				return tool.CallRendering{Subject: "", Qualifier: ""}
			},
		).Plain(func(context.Context, struct{}) (string, error) {
			mutex.Lock()
			runningCalls++
			maxRunningCalls = max(maxRunningCalls, runningCalls)
			mutex.Unlock()

			time.Sleep(20 * time.Millisecond)

			mutex.Lock()
			runningCalls--
			mutex.Unlock()

			return "done", nil
		})

		provider := &callProvider{}

		if _, err := agent.New("", provider, []tool.Tool{serialTool}).Send(t.Context(), "go"); err != nil {
			t.Fatal(err)
		}

		if maxRunningCalls != 1 {
			t.Errorf("expected the calls to be run one at a time, got %d at once", maxRunningCalls)
		}

		if got := resultOutputs(provider); !slices.Equal(got, []string{"a:done", "b:done"}) {
			t.Errorf("expected both to be answered, got %v", got)
		}
	})
}

func TestAResultSaysHowLongItsCallTook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const slept = 50 * time.Millisecond

		slow := tool.Implement(
			tool.Definition{
				Name:        "noop",
				Description: "",
				Schema:      tool.Schema{},
			},
			func(struct{}) tool.CallRendering {
				return tool.CallRendering{Subject: "", Qualifier: ""}
			},
		).IsEmbarrassinglyParallel().Plain(func(context.Context, struct{}) (string, error) {
			time.Sleep(slept)
			return "done", nil
		})

		assistant := agent.New("", &callProvider{}, []tool.Tool{slow})

		timedResults := 0

		for update, err := range assistant.Stream(t.Context(), "go", nil) {
			if err != nil {
				t.Fatal(err)
			}

			if update.Event == nil {
				continue
			}

			if update.Event.Kind == agent.ToolCallResultEvent {
				timedResults++

				if update.Event.Took < slept {
					t.Errorf("expected the call to have taken at least %s, got %s", slept, update.Event.Took)
				}
			}
		}

		if timedResults != 2 {
			t.Errorf("expected both calls to have been timed, got %d", timedResults)
		}
	})
}

func TestAResultLeavesOutTheTimeItSpentWaitingOnThePerson(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const asked = time.Minute
		const worked = 2 * time.Second

		patient := tool.Implement(
			tool.Definition{
				Name:        "noop",
				Description: "",
				Schema:      tool.Schema{},
			},
			func(struct{}) tool.CallRendering {
				return tool.CallRendering{Subject: "", Qualifier: ""}
			},
		).IsEmbarrassinglyParallel().Plain(func(ctx context.Context, _ struct{}) (string, error) {
			finishWaiting := waiting.Begin(ctx)
			time.Sleep(asked)
			finishWaiting()
			time.Sleep(worked)

			return "done", nil
		})

		assistant := agent.New("", &callProvider{}, []tool.Tool{patient})

		timedResults := 0

		for update, err := range assistant.Stream(t.Context(), "go", nil) {
			if err != nil {
				t.Fatal(err)
			}

			if update.Event == nil || update.Event.Kind != agent.ToolCallResultEvent {
				continue
			}

			timedResults++

			if update.Event.Took != worked {
				t.Errorf("got %s, want the working time of %s alone", update.Event.Took, worked)
			}
		}

		if timedResults != 2 {
			t.Errorf("expected both calls to have been timed, got %d", timedResults)
		}
	})
}

func TestStreamAnswersEveryCallOfAFinishedTurn(t *testing.T) {
	provider := &callProvider{}
	assistant := agent.New("", provider, []tool.Tool{noop()})

	for _, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}
	}

	want := []string{"a:done", "b:done"}
	if got := resultOutputs(provider); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

type oneCallProvider struct {
	call        agent.ToolCall
	sent        int
	definitions []tool.Definition
	results     []agent.ToolCallResult
}

func (self *oneCallProvider) Configure(_ string, definitions []tool.Definition) {
	self.definitions = definitions
}
func (self *oneCallProvider) AddUserMessage(string)   {}
func (self *oneCallProvider) Dump() []json.RawMessage { return nil }
func (self *oneCallProvider) Load([]json.RawMessage)  {}

func (self *oneCallProvider) AddToolResults(results []agent.ToolCallResult) {
	self.results = append(self.results, results...)
}

func (self *oneCallProvider) Send(_ context.Context, _ agent.Yield) (agent.Reply, error) {
	if self.sent++; self.sent > 1 {
		return agent.Reply{}, nil
	}

	call := self.call
	if call.Name == "" {
		call = agent.ToolCall{ID: "a", Name: "failing", Arguments: `{}`}
	}
	return agent.Reply{Calls: []agent.ToolCall{call}}, nil
}

func TestOnlyEnabledToolsAreOfferedAndCallable(t *testing.T) {
	enabledTool := noop()
	disabledTool := failingTool()
	provider := &oneCallProvider{call: agent.ToolCall{ID: "a", Name: disabledTool.Name(), Arguments: `{}`}}
	assistant := agent.NewWithEnabledTools("", provider, []tool.Tool{enabledTool, disabledTool}, []tool.Tool{enabledTool})

	if len(provider.definitions) != 1 || provider.definitions[0].Name != enabledTool.Name() {
		t.Fatalf("expected only %s to be offered, got %v", enabledTool.Name(), provider.definitions)
	}
	if _, isKnown := assistant.Tool(disabledTool.Name()); !isKnown {
		t.Fatalf("expected %s to remain known", disabledTool.Name())
	}

	for _, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(provider.results) != 1 || !strings.Contains(provider.results[0].Output, "there is no tool called") {
		t.Errorf("expected the disabled call to be refused, got %v", provider.results)
	}
}

func singleResult(t *testing.T, calledTool tool.Tool) agent.Event {
	t.Helper()

	provider := &oneCallProvider{call: agent.ToolCall{ID: "a", Name: calledTool.Name(), Arguments: `{}`}}
	assistant := agent.New("", provider, []tool.Tool{calledTool})

	var results []agent.Event
	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}

		if update.Event == nil {
			continue
		}
		if update.Event.Kind == agent.ToolCallResultEvent {
			results = append(results, *update.Event)
		}
	}

	if len(results) != 1 {
		t.Fatalf("expected one result, got %d", len(results))
	}
	return results[0]
}

func failingTool() tool.Tool {
	return tool.Implement(
		tool.Definition{
			Name:        "failing",
			Description: "",
			Schema:      tool.Schema{},
		},
		func(struct{}) tool.CallRendering {
			return tool.CallRendering{Subject: "", Qualifier: ""}
		},
	).Plain(func(context.Context, struct{}) (string, error) {
		return "permission denied\nexit status 1", errors.New("the command failed")
	})
}

func TestACallThatFailedWithSomethingToSaySaysItAndIsMarkedFailed(t *testing.T) {
	result := singleResult(t, failingTool())

	if result.Status != agent.ErrorStatus {
		t.Error("expected the call to be marked as having failed")
	}

	if !strings.Contains(result.Text, "permission denied") {
		t.Errorf("expected what the command printed, got %q", result.Text)
	}
}

func TestAnExplainedFailureRecordsItsReasonBesideWhatTheModelReads(t *testing.T) {
	denial := tool.Refused("the user denied it")
	result := singleResult(t, plainOutputTool("", denial))
	if result.Text != denial.Error() || result.Reason != "the user denied it" {
		t.Errorf("got text %q and reason %q", result.Text, result.Reason)
	}

	if plain := singleResult(t, failingTool()); plain.Reason != "" {
		t.Errorf("a failure with no reason of its own recorded %q", plain.Reason)
	}
}

func TestAFailedCallIsHandedBackToTheModelAsAFailure(t *testing.T) {
	tests := map[string]struct {
		calledTool  tool.Tool
		wantIsError bool
	}{
		"a call that failed": {calledTool: failingTool(), wantIsError: true},
		"a call that worked": {calledTool: plainOutputTool("done", nil), wantIsError: false},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			provider := &oneCallProvider{
				call: agent.ToolCall{ID: "a", Name: test.calledTool.Name(), Arguments: `{}`},
			}
			assistant := agent.New("", provider, []tool.Tool{test.calledTool})

			for _, err := range assistant.Stream(t.Context(), "go", nil) {
				if err != nil {
					t.Fatal(err)
				}
			}

			if len(provider.results) != 1 {
				t.Fatalf("expected one result, got %d", len(provider.results))
			}

			if provider.results[0].IsError != test.wantIsError {
				t.Errorf("expected IsError %t, got %t", test.wantIsError, provider.results[0].IsError)
			}
		})
	}
}

func TestACompleteSemanticRenderingIsStoredWithTheCall(t *testing.T) {
	continuation := tool.CallRendering{Kind: "bash", Subject: "echo done"}
	calledTool := tool.Implement(
		tool.Definition{Name: "work", Description: "", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering {
			return tool.CallRendering{
				Kind:         "job_start",
				Subject:      "/skills/work/SKILL.md",
				Qualifier:    "detail",
				PathLine:     "12-14",
				Emphasis:     tool.Emphasis{Kind: tool.EmphasisFocus, Value: "work"},
				Continuation: []tool.CallRendering{continuation},
				ShowOutput:   true,
			}
		},
	).Plain(func(context.Context, struct{}) (string, error) { return "done", nil })
	provider := &oneCallProvider{call: agent.ToolCall{ID: "a", Name: calledTool.Name(), Arguments: `{}`}}
	assistant := agent.New("", provider, []tool.Tool{calledTool})

	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}
		if update.Event == nil || update.Event.Kind != agent.ToolCallRequestEvent {
			continue
		}
		event := update.Event
		if event.RenderingKind != "job_start" ||
			event.Subject != "/skills/work/SKILL.md" || event.Note != "detail" ||
			event.PathLine != "12-14" || event.Emphasis.Value != "work" || !event.ShowOutput ||
			!reflect.DeepEqual(event.Continuation, []tool.CallRendering{continuation}) {
			t.Errorf("stored incomplete rendering: %+v", event.FallbackRendering)
		}
		return
	}

	t.Fatal("expected a tool call request")
}

func TestASuccessfulCallIsMarkedSuccessful(t *testing.T) {
	result := singleResult(t, plainOutputTool("done", nil))

	if result.Status != agent.SuccessStatus {
		t.Errorf("got status %q", result.Status)
	}
}

func TestAReadOnlyCallStoresReadOnlyFallbackRendering(t *testing.T) {
	calledTool := tool.Implement(
		tool.Definition{Name: "inspect", Description: "", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering {
			return tool.CallRendering{Subject: "target", Qualifier: ""}
		},
	).ChangesNothing().Plain(func(context.Context, struct{}) (string, error) {
		return "done", nil
	})
	provider := &oneCallProvider{
		call: agent.ToolCall{ID: "a", Name: calledTool.Name(), Arguments: `{}`},
	}
	assistant := agent.New("", provider, []tool.Tool{calledTool})

	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}
		if update.Event != nil && update.Event.Kind == agent.ToolCallRequestEvent {
			if !update.Event.ReadOnly {
				t.Error("read-only call did not store read-only fallback rendering")
			}
			return
		}
	}

	t.Fatal("expected a tool call request")
}

func plainOutputTool(output string, executionError error) tool.Tool {
	return tool.Implement(
		tool.Definition{Name: "output", Description: "", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering {
			return tool.CallRendering{Subject: "", Qualifier: ""}
		},
	).Plain(func(context.Context, struct{}) (string, error) {
		return output, executionError
	})
}

func metricsOutputTool(output string, metrics tool.ToolCallMetrics) tool.Tool {
	return tool.Implement(
		tool.Definition{Name: "output", Description: "", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering {
			return tool.CallRendering{Subject: "", Qualifier: ""}
		},
	).Exec(func(context.Context, struct{}) (string, tool.ToolCallMetrics, error) {
		return output, metrics, nil
	})
}

func requireMetrics(t *testing.T, result agent.Event, want tool.ToolCallMetrics) {
	t.Helper()

	if result.Metrics == nil {
		t.Fatal("expected result metrics")
	}
	if *result.Metrics != want {
		t.Errorf("got metrics %#v, want %#v", *result.Metrics, want)
	}
}

func TestAPlainCallReceivesOutputMetrics(t *testing.T) {
	const output = "one\ntwo\n"
	result := singleResult(t, plainOutputTool(output, nil))

	requireMetrics(t, result, tool.GetMetrics(output))
}

func TestAnEmptyPlainCallReceivesEmptyOutputMetrics(t *testing.T) {
	result := singleResult(t, plainOutputTool("", nil))

	requireMetrics(t, result, tool.GetMetrics(""))
}

func TestACallTheUserStoppedIsMarkedApartFromOneThatFailed(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)

	stoppedTool := tool.Implement(
		tool.Definition{Name: "output", Description: "", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering {
			return tool.CallRendering{Subject: "", Qualifier: ""}
		},
	).Plain(func(callContext context.Context, _ struct{}) (string, error) {
		cancel(stop.Because("the user pressed escape"))
		return "half done", callContext.Err()
	})

	provider := &oneCallProvider{call: agent.ToolCall{ID: "a", Name: "output", Arguments: `{}`}}
	assistant := agent.New("", provider, []tool.Tool{stoppedTool})

	var result *agent.Event
	for update, err := range assistant.Stream(ctx, "go", nil) {
		if err != nil {
			t.Fatal(err)
		}
		if update.Event != nil && update.Event.Kind == agent.ToolCallResultEvent {
			result = update.Event
		}
	}

	if result == nil {
		t.Fatal("expected the stopped call to report a result")
	}
	if result.Status != agent.CancelledStatus {
		t.Errorf("got status %q, want the call marked as stopped rather than failed", result.Status)
	}
}

func TestAFailedExecutedCallReceivesOutputMetrics(t *testing.T) {
	const output = "permission denied\nexit status 1"
	result := singleResult(t, plainOutputTool(output, errors.New("failed")))

	if result.Status != agent.ErrorStatus {
		t.Error("expected the call to be marked as having failed")
	}
	requireMetrics(t, result, tool.GetMetrics(output))
}

func TestSpecialisedMetricsTakePrecedenceOverOutputMetrics(t *testing.T) {
	want := tool.ToolCallMetrics{Kind: tool.MetricSearch, Lines: 17, Bytes: 1200, TotalBytes: 2400, IsTruncated: true}
	result := singleResult(t, metricsOutputTool("generic output", want))

	requireMetrics(t, result, want)
}

func TestAnEmptySpecialisedMeasurementFallsBackToOutputMetrics(t *testing.T) {
	const output = "generic output"
	result := singleResult(t, metricsOutputTool(output, tool.ToolCallMetrics{}))

	requireMetrics(t, result, tool.GetMetrics(output))
}

func TestARefusedCallDoesNotReceiveOutputMetrics(t *testing.T) {
	result := singleResult(t, refusingTool())

	if result.Status != agent.ErrorStatus {
		t.Error("expected the call to be marked as having failed")
	}
	if result.Metrics != nil {
		t.Errorf("refused call got metrics %#v", result.Metrics)
	}
}

type unparsedToolCallProvider struct {
	name      string
	arguments string
	sent      int
}

func (self *unparsedToolCallProvider) Configure(string, []tool.Definition)   {}
func (self *unparsedToolCallProvider) AddUserMessage(string)                 {}
func (self *unparsedToolCallProvider) Dump() []json.RawMessage               { return nil }
func (self *unparsedToolCallProvider) Load([]json.RawMessage)                {}
func (self *unparsedToolCallProvider) AddToolResults([]agent.ToolCallResult) {}

func (self *unparsedToolCallProvider) Send(_ context.Context, _ agent.Yield) (agent.Reply, error) {
	if self.sent++; self.sent > 1 {
		return agent.Reply{}, nil
	}

	return agent.Reply{Calls: []agent.ToolCall{
		{ID: "a", Name: self.name, Arguments: self.arguments},
	}}, nil
}

func unparsedToolCallSubject(t *testing.T, tools []tool.Tool, name string, arguments string) string {
	t.Helper()

	provider := &unparsedToolCallProvider{name: name, arguments: arguments}
	assistant := agent.New("", provider, tools)

	var calls []agent.Event

	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}

		if update.Event == nil {
			continue
		}

		if update.Event.Kind == agent.ToolCallRequestEvent {
			calls = append(calls, *update.Event)
		}
	}

	if len(calls) != 1 {
		t.Fatalf("expected one call, got %d", len(calls))
	}

	return calls[0].Subject
}

type shoutArgs struct {
	Message string `json:"message"`
	Target  string `json:"target"`
}

func refusingTool() tool.Tool {
	return tool.Implement(
		tool.Definition{
			Name:        "shout",
			Description: "",
			Schema: tool.Schema{
				tool.String("message", "what to shout"),
				tool.String("target", "who to shout at"),
			},
		},
		func(shoutArgs) tool.CallRendering {
			return tool.CallRendering{Subject: "", Qualifier: ""}
		},
	).Validate(func(shoutArgs) error {
		return errors.New("not in the mood")
	}).Plain(func(context.Context, shoutArgs) (string, error) { return "", nil })
}

func TestACallTooMalformedToParseIsStillShownAsItArrived(t *testing.T) {
	got := unparsedToolCallSubject(t, []tool.Tool{noop()}, "noop", "{not json\nand more besides")

	if got != "{not json" {
		t.Errorf("expected the arguments as they arrived, cut to one line, got %q", got)
	}
}

func TestARefusedCallIsShownAsItsArgumentsInTheOrderTheToolDeclaresThem(t *testing.T) {
	arguments := `{"target":"you","message":"oi"}`
	got := unparsedToolCallSubject(t, []tool.Tool{refusingTool()}, "shout", arguments)

	if got != "oi you" {
		t.Errorf("expected the values in schema order, got %q", got)
	}
}

func TestARefusedCallWithOnlyBlankArgumentsHasNoSubject(t *testing.T) {
	arguments := `{"message":"   "}`
	got := unparsedToolCallSubject(t, []tool.Tool{refusingTool()}, "shout", arguments)

	if got != "" {
		t.Errorf("expected no subject, got %q", got)
	}
}

type notingProvider struct {
	messages []string
}

func (self *notingProvider) Configure(string, []tool.Definition)   {}
func (self *notingProvider) AddUserMessage(text string)            { self.messages = append(self.messages, text) }
func (self *notingProvider) AddToolResults([]agent.ToolCallResult) {}

func (self *notingProvider) Send(context.Context, agent.Yield) (agent.Reply, error) {
	return agent.Reply{}, nil
}

func TestANoteGoesAheadOfTheNextPrompt(t *testing.T) {
	provider := &notingProvider{}
	self := agent.New("", provider, nil)

	self.AddUserMessage("something changed")

	if len(provider.messages) != 1 {
		t.Fatalf("expected the note to have been added, got %v", provider.messages)
	}

	if _, err := self.Send(t.Context(), "do the thing"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{"something changed", "do the thing"}

	if !slices.Equal(provider.messages, want) {
		t.Errorf("expected %v, got %v", want, provider.messages)
	}
}

func TestHowACallLookedIsWrittenFlatSoOldSessionsStillRead(t *testing.T) {
	const stored = `{"kind":"call","id":"1","name":"write","arguments":"{}","render":"a","detail":"1 KB","emphasis":{"kind":"syntax","value":"bash"},"read_only":true}`

	const written = `{"render":"a","detail":"1 KB","emphasis":{"kind":"syntax","value":"bash"},"read_only":true,"kind":"call","id":"1","name":"write","arguments":"{}"}`

	var event agent.Event
	if err := json.Unmarshal([]byte(stored), &event); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if event.Subject != "a" || event.Note != "1 KB" || !event.ReadOnly {
		t.Errorf("expected a stored appearance to read back, got %#v", event.FallbackRendering)
	}

	got, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if string(got) != written {
		t.Errorf("expected the event written as one flat object, got %s", got)
	}
}

type outputProvider struct {
	outputs []agent.Output
	reply   agent.Reply
	err     error
}

func (*outputProvider) Configure(string, []tool.Definition)   {}
func (*outputProvider) AddUserMessage(string)                 {}
func (*outputProvider) AddToolResults([]agent.ToolCallResult) {}
func (self *outputProvider) Send(_ context.Context, yield agent.Yield) (agent.Reply, error) {
	for _, output := range self.outputs {
		if !yield(output) {
			return agent.Reply{}, nil
		}
	}

	return self.reply, self.err
}

func TestStreamAttachesUsageToOneExistingResponseEvent(t *testing.T) {
	usage := agent.Usage{InputTokens: 5000}
	provider := &outputProvider{
		outputs: []agent.Output{
			{Kind: agent.ModelReasoningEvent, Text: "thought"},
			{Kind: agent.ModelReasoningEvent, Done: true, Usage: &usage},
			{Kind: agent.ModelMessageEvent, Text: "answer"},
			{Kind: agent.ModelMessageEvent, Done: true, Usage: &usage},
		},
		reply: agent.Reply{Usage: usage},
	}
	assistant := agent.New("", provider, nil)

	var reported []agent.Event
	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}
		if update.Event != nil && update.Event.Usage != nil {
			reported = append(reported, *update.Event)
		}
	}

	if len(reported) != 1 || reported[0].Kind != agent.ModelReasoningEvent ||
		reported[0].Usage.InputTokens != 5000 {
		t.Errorf("got usage on %+v", reported)
	}
}

func TestStreamSeparatesCompletedProseBlocksFromDeltas(t *testing.T) {
	provider := &outputProvider{outputs: []agent.Output{
		{Kind: agent.ModelReasoningEvent, Text: "first "},
		{Kind: agent.ModelReasoningEvent, Text: "thought"},
		{Kind: agent.ModelReasoningEvent, Done: true},
		{Kind: agent.ModelReasoningEvent, Text: "second thought"},
		{Kind: agent.ModelReasoningEvent, Done: true},
		{Kind: agent.ModelMessageEvent, Text: "answer"},
		{Kind: agent.ModelMessageEvent, Done: true},
	}}
	assistant := agent.New("", provider, nil)

	var got []string
	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}

		switch {
		case update.Delta != nil:
			got = append(got, "delta:"+string(update.Delta.Kind)+":"+update.Delta.Text)
		case update.Event != nil:
			got = append(got, "event:"+string(update.Event.Kind)+":"+update.Event.Text)
		}
	}

	want := []string{
		"event:user_message:go",
		"delta:model_reasoning:first ",
		"delta:model_reasoning:thought",
		"event:model_reasoning:first thought",
		"delta:model_reasoning:second thought",
		"event:model_reasoning:second thought",
		"delta:model_message:answer",
		"event:model_message:answer",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestStreamDiscardsIncompleteReasoning(t *testing.T) {
	failure := errors.New("stream failed")
	provider := &outputProvider{
		outputs: []agent.Output{{Kind: agent.ModelReasoningEvent, Text: "half a thought"}},
		err:     failure,
	}
	assistant := agent.New("", provider, nil)

	var hasCompletedReasoning bool
	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			if !errors.Is(err, failure) {
				t.Fatalf("got %v, want %v", err, failure)
			}
			continue
		}
		hasCompletedReasoning = hasCompletedReasoning || update.Event != nil && update.Event.Kind == agent.ModelReasoningEvent
	}

	if hasCompletedReasoning {
		t.Error("incomplete reasoning became a durable event")
	}
}

func TestStreamDropsIncompleteProseWhenItsKindChanges(t *testing.T) {
	provider := &outputProvider{outputs: []agent.Output{
		{Kind: agent.ModelReasoningEvent, Text: "unfinished thought"},
		{Kind: agent.ModelMessageEvent, Text: "answer"},
		{Kind: agent.ModelMessageEvent, Done: true},
	}}
	assistant := agent.New("", provider, nil)

	var completed []agent.Event
	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}
		if update.Event != nil && (update.Event.Kind == agent.ModelReasoningEvent || update.Event.Kind == agent.ModelMessageEvent) {
			completed = append(completed, *update.Event)
		}
	}

	if len(completed) != 1 || completed[0].Kind != agent.ModelMessageEvent || completed[0].Text != "answer" {
		t.Errorf("got completed prose %+v", completed)
	}
}

func TestStreamPreservesAnIncompleteAnswerBeforeTheFailure(t *testing.T) {
	failure := errors.New("stream failed")
	provider := &outputProvider{
		outputs: []agent.Output{{Kind: agent.ModelMessageEvent, Text: "half an answer"}},
		err:     failure,
	}
	assistant := agent.New("", provider, nil)

	var answer string
	var reportedFailure error
	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			reportedFailure = err
			continue
		}
		if update.Event != nil && update.Event.Kind == agent.ModelMessageEvent {
			answer = update.Event.Text
		}
	}

	if answer != "half an answer" {
		t.Errorf("got answer %q", answer)
	}
	if !errors.Is(reportedFailure, failure) {
		t.Errorf("got failure %v, want %v", reportedFailure, failure)
	}
}

func silentTurnNotices(t *testing.T, assistant *agent.Agent) []agent.Event {
	t.Helper()

	var notices []agent.Event
	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			continue
		}
		if update.Event != nil && update.Event.Kind == agent.SilentTurnEvent {
			notices = append(notices, *update.Event)
		}
	}

	return notices
}

func TestATurnThatOnlyThinksSaysItEndedWithoutAnAnswer(t *testing.T) {
	provider := &outputProvider{outputs: []agent.Output{
		{Kind: agent.ModelReasoningEvent, Text: "a thought nobody asked for"},
		{Kind: agent.ModelReasoningEvent, Done: true},
	}}

	notices := silentTurnNotices(t, agent.New("", provider, nil))

	if len(notices) != 1 {
		t.Fatalf("got %+v, want the turn to say it ended without an answer", notices)
	}
}

func TestATurnThatSaysNothingAtAllSaysItEndedWithoutAnAnswer(t *testing.T) {
	notices := silentTurnNotices(t, agent.New("", &outputProvider{}, nil))

	if len(notices) != 1 {
		t.Fatalf("got %+v, want the turn to say it ended without an answer", notices)
	}
}

func TestATurnThatAnswersSaysNothingMore(t *testing.T) {
	provider := &outputProvider{outputs: []agent.Output{
		{Kind: agent.ModelMessageEvent, Text: "an answer"},
		{Kind: agent.ModelMessageEvent, Done: true},
	}}

	if notices := silentTurnNotices(t, agent.New("", provider, nil)); len(notices) != 0 {
		t.Errorf("got %+v, want an answered turn to say nothing more", notices)
	}
}

func TestAResponseThatSaysNothingAfterACallSaysTheTurnEndedWithoutAnAnswer(t *testing.T) {
	assistant := agent.New("", &callProvider{}, []tool.Tool{noop()})

	if notices := silentTurnNotices(t, assistant); len(notices) != 1 {
		t.Errorf("got %+v, want the silent response after the calls to say so", notices)
	}
}

func TestAFailedTurnIsNotAlsoCalledSilent(t *testing.T) {
	provider := &outputProvider{err: errors.New("stream failed")}

	if notices := silentTurnNotices(t, agent.New("", provider, nil)); len(notices) != 0 {
		t.Errorf("got %+v, want a failed turn to be left to its failure", notices)
	}
}

type usageProvider struct {
	replies []agent.Usage
	sent    int
}

func (*usageProvider) Configure(string, []tool.Definition)   {}
func (*usageProvider) AddUserMessage(string)                 {}
func (*usageProvider) AddToolResults([]agent.ToolCallResult) {}
func (*usageProvider) Dump() []json.RawMessage               { return nil }
func (*usageProvider) Load([]json.RawMessage)                {}

func (self *usageProvider) Send(_ context.Context, yield agent.Yield) (agent.Reply, error) {
	if self.sent >= len(self.replies) {
		return agent.Reply{}, nil
	}

	usage := self.replies[self.sent]
	self.sent++
	yield(agent.Output{Text: "said something", Kind: agent.ModelMessageEvent})

	return agent.Reply{Usage: usage}, nil
}

func cachedAs(readTokens int, writeTokens int) agent.Usage {
	return agent.Usage{
		InputTokens: readTokens + writeTokens,
		Cache:       &agent.CacheUsage{ReadTokens: readTokens, WriteTokens: writeTokens},
	}
}

func readAs(readTokens int, inputTokens int) agent.Usage {
	return agent.Usage{InputTokens: inputTokens, Cache: &agent.CacheUsage{ReadTokens: readTokens}}
}

func cacheNotices(t *testing.T, replies []agent.Usage, gap time.Duration) []agent.Event {
	t.Helper()

	assistant := agent.New("", &usageProvider{replies: replies}, nil)

	moment := time.Unix(0, 0)
	assistant.TakeTimeFrom(func() time.Time {
		moment = moment.Add(gap)

		return moment
	})

	var notices []agent.Event
	for range replies {
		for update, err := range assistant.Stream(t.Context(), "go on", nil) {
			if err != nil {
				t.Fatal(err)
			}
			if update.Event != nil && update.Event.Kind == agent.CacheRebuildEvent {
				notices = append(notices, *update.Event)
			}
		}
	}

	return notices
}

func TestEveryPromptCacheRebuildIsReportedWithItsCause(t *testing.T) {
	for name, test := range map[string]struct {
		replies []agent.Usage
		gap     time.Duration
		want    agent.CacheCause
	}{
		"a cache that expired between turns": {
			replies: []agent.Usage{cachedAs(48000, 900), cachedAs(0, 49000)},
			gap:     20 * time.Minute,
			want:    agent.CacheExpired,
		},
		"a prefix rewritten within the lifetime": {
			replies: []agent.Usage{cachedAs(48000, 900), cachedAs(21000, 28000)},
			gap:     45 * time.Second,
			want:    agent.CacheRebuilt,
		},
		"an entry that had not settled": {
			replies: []agent.Usage{cachedAs(48000, 900), cachedAs(47900, 300)},
			gap:     4 * time.Second,
			want:    agent.CacheSettling,
		},
		"a cache lost by an endpoint that reports no writes": {
			replies: []agent.Usage{readAs(48000, 48900), readAs(0, 49300)},
			gap:     45 * time.Second,
			want:    agent.CacheRebuilt,
		},
		"a cache expired at an endpoint that reports no writes": {
			replies: []agent.Usage{readAs(48000, 48900), readAs(0, 49300)},
			gap:     7 * time.Hour,
			want:    agent.CacheExpired,
		},
	} {
		t.Run(name, func(t *testing.T) {
			notices := cacheNotices(t, test.replies, test.gap)
			if len(notices) != 1 {
				t.Fatalf("got %d notices, want 1", len(notices))
			}
			if got := agent.CacheCause(notices[0].Name); got != test.want {
				t.Errorf("got cause %q, want %q", got, test.want)
			}
			if agent.CacheRebuildNotice(notices[0], "") == "" {
				t.Error("the notice said nothing")
			}
		})
	}
}

func TestACacheRebuildIsQuantifiedInTokensAndWholeMinutes(t *testing.T) {
	for name, test := range map[string]struct {
		cause           agent.CacheCause
		rewrittenTokens int
		gap             time.Duration
		cost            string
		want            string
	}{
		"a reopening that cost something": {
			cause:           agent.CacheReopened,
			rewrittenTokens: 294_000,
			cost:            "£1.34",
			want:            "Cache gone: 294Kt sent for £1.34.",
		},
		"an entry rebuilt at a cost": {
			cause:           agent.CacheRebuilt,
			rewrittenTokens: 40_000,
			gap:             45 * time.Second,
			cost:            "$0.23",
			want:            "Cache rebuilt: 40Kt sent <1m later for $0.23.",
		},
		"an entry that expired at a cost": {
			cause:           agent.CacheExpired,
			rewrittenTokens: 294_000,
			gap:             11*time.Minute + 17*time.Second,
			cost:            "$1.69",
			want:            "Cache expired: 294Kt sent after 11m for $1.69.",
		},
		"a reopening recorded before readings were restored": {
			cause:           agent.CacheReopened,
			rewrittenTokens: 294_000,
			want:            "Cache gone: 294Kt sent.",
		},
		"an entry that expired": {
			cause:           agent.CacheExpired,
			rewrittenTokens: 294_000,
			gap:             11*time.Minute + 17*time.Second,
			want:            "Cache expired: 294Kt sent after 11m.",
		},
		"an entry rebuilt an hour later": {
			cause:           agent.CacheRebuilt,
			rewrittenTokens: 28_000,
			gap:             90 * time.Minute,
			want:            "Cache rebuilt: 28Kt sent 1h later.",
		},
		"an entry rebuilt within the minute": {
			cause:           agent.CacheRebuilt,
			rewrittenTokens: 28_000,
			gap:             45 * time.Second,
			want:            "Cache rebuilt: 28Kt sent <1m later.",
		},
		"an entry that had not settled": {
			cause:           agent.CacheSettling,
			rewrittenTokens: 300,
			gap:             4 * time.Second,
			want:            "Cache unsettled: 300t sent.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			usage := cachedAs(0, test.rewrittenTokens)
			event := agent.Event{
				Kind:  agent.CacheRebuildEvent,
				Name:  string(test.cause),
				Took:  test.gap,
				Usage: &usage,
			}

			if got := agent.CacheRebuildNotice(event, test.cost); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestACacheRebuildIsNoticedOnlyWhenItCostsSomething(t *testing.T) {
	for name, test := range map[string]struct {
		prices          *agent.TokenPrices
		rewrittenTokens int
		want            bool
	}{
		"a model with no prices": {
			prices:          nil,
			rewrittenTokens: 300,
			want:            true,
		},
		"a model whose prices are all unknown": {
			prices:          &agent.TokenPrices{},
			rewrittenTokens: 300,
			want:            true,
		},
		"a cheap model rewriting a small cache": {
			prices:          &agent.TokenPrices{Input: 0.1, Output: 0.2, CacheRead: 0.002},
			rewrittenTokens: 40_000,
			want:            false,
		},
		"a cheap model rewriting an enormous cache": {
			prices:          &agent.TokenPrices{Input: 0.1, Output: 0.2, CacheRead: 0.002},
			rewrittenTokens: 2_500_000,
			want:            true,
		},
		"a dear model rewriting a cache just short of the threshold": {
			prices:          &agent.TokenPrices{Input: 5, Output: 25, CacheRead: 0.5, CacheWrite: 6.25},
			rewrittenTokens: 30_000,
			want:            false,
		},
		"a dear model rewriting a small cache": {
			prices:          &agent.TokenPrices{Input: 5, Output: 25, CacheRead: 0.5, CacheWrite: 6.25},
			rewrittenTokens: 40_000,
			want:            true,
		},
		"a dear model rewriting a tiny cache": {
			prices:          &agent.TokenPrices{Input: 5, Output: 25, CacheRead: 0.5, CacheWrite: 6.25},
			rewrittenTokens: 5_000,
			want:            false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			usage := cachedAs(0, test.rewrittenTokens)
			event := agent.Event{Kind: agent.CacheRebuildEvent, Name: string(agent.CacheRebuilt), Usage: &usage}

			if got := agent.IsCacheRebuildWorthNoticing(event, test.prices); got != test.want {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestACacheRebuildCostsWhatTheCacheWouldHaveSaved(t *testing.T) {
	for name, test := range map[string]struct {
		prices agent.TokenPrices
		want   float64
	}{
		"a cache priced for writing": {
			prices: agent.TokenPrices{Input: 5, CacheRead: 0.5, CacheWrite: 6.25},
			want:   5.75,
		},
		"a cache written at the input price": {
			prices: agent.TokenPrices{Input: 3, CacheRead: 0.3},
			want:   2.7,
		},
	} {
		t.Run(name, func(t *testing.T) {
			usage := cachedAs(0, agent.TokensPerPricedUnit)
			event := agent.Event{Kind: agent.CacheRebuildEvent, Usage: &usage}

			if got := agent.CacheRebuildDollars(event, test.prices); math.Abs(got-test.want) > 1e-9 {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestAPromptCacheIsNotReportedWhenItHeld(t *testing.T) {
	for name, test := range map[string]struct {
		replies []agent.Usage
		gap     time.Duration
	}{
		"the first request of the session": {
			replies: []agent.Usage{cachedAs(0, 48000)},
			gap:     time.Second,
		},
		"a conversation that only grew": {
			replies: []agent.Usage{cachedAs(48000, 900), cachedAs(49000, 400)},
			gap:     time.Second,
		},
		"a read that fell with nothing written": {
			replies: []agent.Usage{cachedAs(48000, 900), cachedAs(21000, 0)},
			gap:     time.Second,
		},
		"a partial loss at an endpoint that reports no writes": {
			replies: []agent.Usage{readAs(48000, 48900), readAs(21000, 49300)},
			gap:     time.Second,
		},
		"an endpoint that reports no cache at all": {
			replies: []agent.Usage{{InputTokens: 100}, {InputTokens: 200}},
			gap:     time.Second,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if notices := cacheNotices(t, test.replies, test.gap); len(notices) != 0 {
				t.Errorf("got %d notices, want none", len(notices))
			}
		})
	}
}

func TestAPromptCacheGapIsMeasuredFromWhenTheRequestWasMade(t *testing.T) {
	notices := cacheNotices(
		t,
		[]agent.Usage{cachedAs(48000, 900), cachedAs(21000, 28000)},
		90*time.Second,
	)
	if len(notices) != 1 {
		t.Fatalf("got %d notices, want 1", len(notices))
	}
	if notices[0].Took != 90*time.Second {
		t.Errorf("got a gap of %s, want 90s", notices[0].Took)
	}
}

func TestACompleteCacheLossWithoutAWriteCountIsQuantifiedByWhatWasSentUncached(t *testing.T) {
	notices := cacheNotices(t, []agent.Usage{readAs(48000, 48900), readAs(0, 49300)}, 45*time.Second)
	if len(notices) != 1 {
		t.Fatalf("got %d notices, want 1", len(notices))
	}

	if want := "Cache rebuilt: 49Kt sent <1m later."; agent.CacheRebuildNotice(notices[0], "") != want {
		t.Errorf("got %q, want %q", agent.CacheRebuildNotice(notices[0], ""), want)
	}
}

type abandonedAttempt struct {
	usage agent.Usage
	err   error
}

type abandoningProvider struct {
	attempts []abandonedAttempt
	sent     int
}

func (*abandoningProvider) Configure(string, []tool.Definition)   {}
func (*abandoningProvider) AddUserMessage(string)                 {}
func (*abandoningProvider) AddToolResults([]agent.ToolCallResult) {}

func (self *abandoningProvider) Send(_ context.Context, yield agent.Yield) (agent.Reply, error) {
	attempt := self.attempts[self.sent]
	self.sent++

	usage := attempt.usage
	yield(agent.Output{Kind: agent.ModelReasoningEvent, Text: "thinking it over"})
	yield(agent.Output{Kind: agent.ModelReasoningEvent, Done: true, Usage: &usage})

	if attempt.err != nil {
		return agent.Reply{}, attempt.err
	}

	yield(agent.Output{Kind: agent.ModelMessageEvent, Text: "done"})
	yield(agent.Output{Kind: agent.ModelMessageEvent, Done: true})

	return agent.Reply{Usage: attempt.usage}, nil
}

func TestACacheLostByAnAttemptThatNeverCompletedIsReported(t *testing.T) {
	for name, test := range map[string]struct {
		attempts []abandonedAttempt
		want     []agent.Kind
	}{
		"an attempt retried after the stream died": {
			attempts: []abandonedAttempt{
				{usage: cachedAs(48000, 900)},
				{usage: cachedAs(0, 49300), err: wireDiedError{}},
				{usage: cachedAs(49300, 200)},
			},
			want: []agent.Kind{agent.ModelReasoningEvent, agent.CacheRebuildEvent, agent.RetryingEvent},
		},
		"an attempt that failed outright": {
			attempts: []abandonedAttempt{
				{usage: cachedAs(48000, 900)},
				{usage: cachedAs(0, 49300), err: flatRefusalError{}},
			},
			want: []agent.Kind{agent.ModelReasoningEvent, agent.CacheRebuildEvent},
		},
		"an attempt cut short by the person": {
			attempts: []abandonedAttempt{
				{usage: cachedAs(48000, 900)},
				{usage: cachedAs(0, 49300), err: context.Canceled},
			},
			want: []agent.Kind{agent.ModelReasoningEvent, agent.CacheRebuildEvent},
		},
		"an abandoned attempt that read the cache it was given": {
			attempts: []abandonedAttempt{
				{usage: cachedAs(48000, 900)},
				{usage: cachedAs(48900, 400), err: flatRefusalError{}},
			},
			want: []agent.Kind{agent.ModelReasoningEvent},
		},
	} {
		t.Run(name, func(t *testing.T) {
			assistant := agent.New("", &abandoningProvider{attempts: test.attempts}, nil)
			assistant.TakeRetryWaitsAtOnce()
			assistant.TakeTimeFrom(func() time.Time { return time.Unix(0, 0) })

			for _, err := range assistant.Stream(t.Context(), "go", nil) {
				if err != nil {
					t.Fatal(err)
				}
			}

			var actualFailure error
			var got []agent.Kind
			for update, err := range assistant.Stream(t.Context(), "go on", nil) {
				if err != nil {
					actualFailure = err
					continue
				}
				if update.Event == nil || update.Event.Kind == agent.UserMessageEvent {
					continue
				}
				got = append(got, update.Event.Kind)
				if update.Event.Kind == agent.RetryingEvent {
					break
				}
			}

			expectedFailure := test.attempts[len(test.attempts)-1].err
			switch {
			case actualFailure == nil && expectedFailure != nil:
				t.Errorf("got no failure, want %v", expectedFailure)
			case actualFailure != nil && expectedFailure == nil:
				t.Errorf("got failure %v, want none", actualFailure)
			case actualFailure != nil && actualFailure.Error() != expectedFailure.Error():
				t.Errorf("got failure %v, want %v", actualFailure, expectedFailure)
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

type longCacheProvider struct{ usageProvider }

func (*longCacheProvider) CacheLifetime() time.Duration { return time.Hour }

func TestAnAgentSaysWhichCacheLifetimeItHolds(t *testing.T) {
	if got := agent.New("", &longCacheProvider{}, nil).CacheLifetime(); got != time.Hour {
		t.Errorf("got %s, want the hour the provider asked for", got)
	}
	if got := agent.New("", &usageProvider{}, nil).CacheLifetime(); got != 5*time.Minute {
		t.Errorf("got %s, want the five minutes a silent provider means", got)
	}
}

func TestTheCacheLifetimeIsTheOneTheProviderAsksFor(t *testing.T) {
	replies := []agent.Usage{cachedAs(48000, 900), cachedAs(0, 49000)}

	for name, test := range map[string]struct {
		provider agent.Provider
		want     agent.CacheCause
	}{
		"a provider that says nothing keeps the short lifetime": {
			provider: &usageProvider{replies: replies},
			want:     agent.CacheExpired,
		},
		"a provider that asks for an hour is believed": {
			provider: &longCacheProvider{usageProvider{replies: replies}},
			want:     agent.CacheRebuilt,
		},
	} {
		t.Run(name, func(t *testing.T) {
			assistant := agent.New("", test.provider, nil)
			moment := time.Unix(0, 0)
			assistant.TakeTimeFrom(func() time.Time {
				moment = moment.Add(20 * time.Minute)

				return moment
			})

			var causes []agent.CacheCause
			for range replies {
				for update, err := range assistant.Stream(t.Context(), "go on", nil) {
					if err != nil {
						t.Fatal(err)
					}
					if update.Event != nil && update.Event.Kind == agent.CacheRebuildEvent {
						causes = append(causes, agent.CacheCause(update.Event.Name))
					}
				}
			}

			if len(causes) != 1 || causes[0] != test.want {
				t.Errorf("got %v, want one %q", causes, test.want)
			}
		})
	}
}

func TestAResumedConversationJudgesItsCacheAsAnOpenOneDoes(t *testing.T) {
	moment := time.Unix(1_800_000_000, 0)

	for name, test := range map[string]struct {
		reply     agent.Usage
		reading   agent.CacheReading
		wantCause agent.CacheCause
		wantGap   time.Duration
	}{
		"a cache lost while the session was closed for the day": {
			reply:     cachedAs(0, 280_000),
			reading:   agent.CacheReading{ReadTokens: 48_000, At: moment.Add(-24 * time.Hour)},
			wantCause: agent.CacheExpired,
			wantGap:   24 * time.Hour,
		},
		"a prefix lost while the session was closed for a moment": {
			reply:     cachedAs(21_000, 28_000),
			reading:   agent.CacheReading{ReadTokens: 48_000, At: moment.Add(-45 * time.Second)},
			wantCause: agent.CacheRebuilt,
			wantGap:   45 * time.Second,
		},
		"a cache that held across the close": {
			reply:   cachedAs(280_000, 400),
			reading: agent.CacheReading{ReadTokens: 48_000, At: moment.Add(-time.Minute)},
		},
		"a session with no reading to restore": {
			reply: cachedAs(0, 280_000),
		},
	} {
		t.Run(name, func(t *testing.T) {
			assistant := agent.New("", &usageProvider{replies: []agent.Usage{test.reply}}, nil)
			assistant.TakeTimeFrom(func() time.Time { return moment })

			if err := assistant.Load([]json.RawMessage{json.RawMessage(`{"role":"user"}`)}); err != nil {
				t.Fatal(err)
			}
			assistant.RestoreCache(test.reading)

			var notices []agent.Event
			for update, err := range assistant.Stream(t.Context(), "go on", nil) {
				if err != nil {
					t.Fatal(err)
				}
				if update.Event != nil && update.Event.Kind == agent.CacheRebuildEvent {
					notices = append(notices, *update.Event)
				}
			}

			if test.wantCause == "" {
				if len(notices) != 0 {
					t.Fatalf("got %d notices, want none", len(notices))
				}
				return
			}

			if len(notices) != 1 {
				t.Fatalf("got %d notices, want 1", len(notices))
			}
			if got := agent.CacheCause(notices[0].Name); got != test.wantCause {
				t.Errorf("got cause %q, want %q", got, test.wantCause)
			}
			if notices[0].Took != test.wantGap {
				t.Errorf("got a gap of %s, want %s", notices[0].Took, test.wantGap)
			}
		})
	}
}

func TestACallWhoseToolMarksSuccessStoresIt(t *testing.T) {
	calledTool := tool.Implement(
		tool.Definition{Name: "run", Description: "", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering { return tool.CallRendering{Subject: "target"} },
	).MarksSuccess().Plain(func(context.Context, struct{}) (string, error) {
		return "done", nil
	})
	provider := &oneCallProvider{
		call: agent.ToolCall{ID: "a", Name: calledTool.Name(), Arguments: `{}`},
	}
	assistant := agent.New("", provider, []tool.Tool{calledTool})

	for update, err := range assistant.Stream(t.Context(), "go", nil) {
		if err != nil {
			t.Fatal(err)
		}
		if update.Event != nil && update.Event.Kind == agent.ToolCallRequestEvent {
			if !update.Event.MarksSuccess {
				t.Error("a call whose tool marks success did not store it")
			}
			return
		}
	}

	t.Fatal("expected a tool call request")
}
