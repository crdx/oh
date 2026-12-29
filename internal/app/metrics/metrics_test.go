package metrics

import (
	"context"
	"math"
	"testing"

	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
)

func contextUsageAt(events []agent.Event, contextWindowTokens int) (int, int) {
	tracker := New(Settings{ContextWindowTokens: contextWindowTokens})
	tracker.Restore(events, nil)
	return tracker.GetContextUsage()
}

func TestContextUsageComesFromTheLatestReportInTheViewedHistory(t *testing.T) {
	events := []agent.Event{
		{Kind: agent.ModelMessageEvent, Usage: &agent.Usage{InputTokens: 5000}},
		{Kind: agent.UserMessageEvent},
		{Kind: agent.ToolCallRequestEvent, Usage: &agent.Usage{InputTokens: 12_000}},
	}

	usedTokens, totalTokens := contextUsageAt(events[:2], 200_000)
	if usedTokens != 5000 || totalTokens != 200_000 {
		t.Errorf("historical prefix gave %d/%d", usedTokens, totalTokens)
	}

	usedTokens, totalTokens = contextUsageAt(events, 200_000)
	if usedTokens != 12_000 || totalTokens != 200_000 {
		t.Errorf("full history gave %d/%d", usedTokens, totalTokens)
	}
}

func TestContextUsageIsUnknownBeforeTheFirstReport(t *testing.T) {
	usedTokens, totalTokens := contextUsageAt([]agent.Event{{Kind: agent.UserMessageEvent}}, 200_000)
	if usedTokens != 0 || totalTokens != 200_000 {
		t.Errorf("got %d/%d", usedTokens, totalTokens)
	}
}

func TestTrackerCountsEveryStartedTurn(t *testing.T) {
	tracker := New(Settings{})
	for range 3 {
		tracker.BeginTurn()
	}

	if got := tracker.GetTurnCount(); got != 3 {
		t.Errorf("expected three turns, got %d", got)
	}
}

func TestTrackerRestoresCompletedTurnsIndependentlyOfMessages(t *testing.T) {
	tracker := New(Settings{})
	tracker.Restore(
		[]agent.Event{{Kind: agent.UserMessageEvent}, {Kind: agent.UserMessageEvent}},
		[]session.TurnSummary{{}},
	)

	if got := tracker.GetTurnCount(); got != 1 {
		t.Errorf("expected one turn, got %d", got)
	}
}

func TestTrackerPrefersTheContextTheLastTurnEndedOn(t *testing.T) {
	tracker := New(Settings{})
	tracker.Restore(
		[]agent.Event{{Kind: agent.ModelMessageEvent, Usage: &agent.Usage{InputTokens: 5000}}},
		[]session.TurnSummary{{InputTokens: 12_000}},
	)

	if got, _ := tracker.GetContextUsage(); got != 12_000 {
		t.Errorf("expected the context the turn ended on, got %d", got)
	}
}

var testPrices = agent.TokenPrices{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75}

func TestSpendIsUnknownWithoutPrices(t *testing.T) {
	tracker := New(Settings{})
	tracker.Record(agent.Event{Kind: agent.ModelMessageEvent, Usage: &agent.Usage{InputTokens: 1000}})

	if _, isKnown := tracker.Spend(); isKnown {
		t.Error("expected an unpriced model to spend nothing knowable")
	}
}

func TestSpendChargesFreshInputCacheAndOutputSeparately(t *testing.T) {
	prices := testPrices
	tracker := New(Settings{Prices: &prices})

	tracker.Record(agent.Event{
		Kind: agent.ModelMessageEvent,
		Usage: &agent.Usage{
			InputTokens:  1_000_000,
			OutputTokens: 1_000_000,
			Cache:        &agent.CacheUsage{ReadTokens: 500_000, WriteTokens: 100_000},
		},
	})

	spend, isKnown := tracker.Spend()
	if !isKnown {
		t.Fatal("expected a priced model to report its spend")
	}

	want := 0.4*3 + 0.5*0.3 + 0.1*3.75 + 15
	if math.Abs(spend-want) > 1e-9 {
		t.Errorf("expected %v, got %v", want, spend)
	}
}

func TestSpendChargesHourLongCacheWritesAtTwiceTheInputPrice(t *testing.T) {
	spend := calculateSpend(testPrices.TokenRates, agent.Usage{
		InputTokens: 1_000_000,
		Cache:       &agent.CacheUsage{ReadTokens: 500_000, WriteTokens: 400_000, HourWriteTokens: 300_000},
	})

	want := 0.1*3 + 0.5*0.3 + 0.1*3.75 + 0.3*3*2
	if math.Abs(spend-want) > 1e-9 {
		t.Errorf("expected %v, got %v", want, spend)
	}
}

func TestSpendIsRestoredFromTheWholeHistory(t *testing.T) {
	prices := testPrices
	tracker := New(Settings{Prices: &prices})

	tracker.Restore([]agent.Event{
		{Kind: agent.ModelMessageEvent, Usage: &agent.Usage{InputTokens: 1_000_000}},
		{Kind: agent.ToolCallRequestEvent, Usage: &agent.Usage{OutputTokens: 1_000_000}},
	}, []session.TurnSummary{{InputTokens: 12_000}})

	spend, _ := tracker.Spend()
	if math.Abs(spend-18) > 1e-9 {
		t.Errorf("expected the whole history to be counted, got %v", spend)
	}
}

func TestCacheUsageIsRestoredFromTheWholeHistory(t *testing.T) {
	tracker := New(Settings{})
	tracker.Record(agent.Event{Kind: agent.ModelMessageEvent, Usage: &agent.Usage{InputTokens: 7}})

	tracker.Restore([]agent.Event{
		{Kind: agent.ModelMessageEvent, Usage: &agent.Usage{InputTokens: 1_000, Cache: &agent.CacheUsage{ReadTokens: 800}}},
		{Kind: agent.ModelMessageEvent, Usage: &agent.Usage{InputTokens: 2_000, Cache: &agent.CacheUsage{ReadTokens: 1_900}}},
	}, nil)

	if read, asked := tracker.GetCacheUsage(); read != 2_700 || asked != 3_000 {
		t.Errorf("got %d read of %d asked, want 2700 of 3000 from the stored requests", read, asked)
	}
}

type windowProbe struct {
	tokens int
	err    error
}

func (self *windowProbe) FetchContextWindow(context.Context) (int, error) {
	return self.tokens, self.err
}

func TestTheMeterNeverSubstitutesTheCatalogueForALiveAllocation(t *testing.T) {
	tracker := New(Settings{ContextWindowTokens: 1_048_576})
	probe := &windowProbe{tokens: 32_768}
	tracker.FollowContextWindow(t.Context(), probe)
	tracker.Restore(nil, []session.TurnSummary{{InputTokens: 31_725}})
	check := func(want int) {
		t.Helper()
		if used, total := tracker.GetContextUsage(); used != 31_725 || total != want {
			t.Fatalf("got %d/%d, want 31725/%d", used, total, want)
		}
	}
	check(0)
	tracker.SetContextWindow(<-tracker.ContextWindows)
	check(32_768)
	probe.err = context.DeadlineExceeded
	tracker.Record(agent.Event{Kind: agent.FailureEvent})
	tracker.SetContextWindow(<-tracker.ContextWindows)
	check(0)
	probe.tokens, probe.err = 262_144, nil
	tracker.Record(agent.Event{Kind: agent.InterruptionEvent})
	tracker.SetContextWindow(<-tracker.ContextWindows)
	check(262_144)
}

func TestATrackerChargesEachRequestAtItsOwnRates(t *testing.T) {
	prices := agent.TokenPrices{
		Input: 2, Output: 10,
		LongPrompt:     agent.LongPromptRates{AboveTokens: 100_000, Input: 4, Output: 15},
		FastMultiplier: 2,
	}
	events := []agent.Event{
		{Kind: agent.ModelReasoningEvent, Usage: &agent.Usage{InputTokens: 200_000}},
		{Kind: agent.ModelMessageEvent, Usage: &agent.Usage{OutputTokens: 1_000}},
		{Kind: agent.ModelMessageEvent, Usage: &agent.Usage{InputTokens: 50_000, OutputTokens: 1_000}},
	}
	const standardSpend = (200_000*4 + 1_000*15 + 50_000*2 + 1_000*10) / 1_000_000.0

	for _, test := range []struct {
		isFast bool
		want   float64
	}{
		{isFast: false, want: standardSpend},
		{isFast: true, want: 2 * standardSpend},
	} {
		tracker := New(Settings{Prices: &prices, IsFast: test.isFast})
		for _, event := range events {
			tracker.Record(event)
		}
		if spend, isPriced := tracker.Spend(); !isPriced || math.Abs(spend-test.want) > 1e-9 {
			t.Errorf("fast %t: recorded %v, priced %t, want %v", test.isFast, spend, isPriced, test.want)
		}

		tracker.Restore(events, nil)
		if spend, isPriced := tracker.Spend(); !isPriced || math.Abs(spend-test.want) > 1e-9 {
			t.Errorf("fast %t: restored %v, priced %t, want %v", test.isFast, spend, isPriced, test.want)
		}
	}
}
