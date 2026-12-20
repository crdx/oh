package metrics

import (
	"context"

	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
)

const RequestCompressionRejected agent.Kind = "request_compression_rejected"

const hourCacheWriteMultiplier = 2

type Settings struct {
	ContextWindowTokens int
	Prices              *agent.TokenPrices
}

type Tracker struct {
	ContextWindows      <-chan int
	refreshWindow       chan<- struct{}
	contextWindowTokens int
	prices              *agent.TokenPrices
	inputTokens         int
	turnsTaken          int
	cacheReadTokens     int
	cacheAskedTokens    int
	spend               float64
}

func New(settings Settings) Tracker {
	return Tracker{contextWindowTokens: settings.ContextWindowTokens, prices: settings.Prices}
}

func (self *Tracker) FollowContextWindow(ctx context.Context, reporter agent.ContextWindowReporter) {
	refresh := make(chan struct{}, 1)
	windows := make(chan int)
	self.contextWindowTokens = 0
	self.refreshWindow = refresh
	self.ContextWindows = windows

	go func() {
		for {
			tokens, err := reporter.FetchContextWindow(ctx)
			if err != nil {
				tokens = 0
			}
			select {
			case windows <- tokens:
			case <-ctx.Done():
				return
			}
			select {
			case <-refresh:
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (self *Tracker) SetContextWindow(tokens int) {
	self.contextWindowTokens = tokens
}

func (self *Tracker) BeginTurn() {
	self.turnsTaken++
}

func (self *Tracker) Record(event agent.Event) {
	hasInput := event.Usage != nil && event.Usage.InputTokens > 0
	if hasInput {
		self.inputTokens = event.Usage.InputTokens
	}
	if hasInput || event.Kind == agent.FailureEvent || event.Kind == agent.InterruptionEvent {
		select {
		case self.refreshWindow <- struct{}{}:
		default:
		}
	}

	self.accumulate(event)
}

func (self *Tracker) GetCacheUsage() (int, int) {
	return self.cacheReadTokens, self.cacheAskedTokens
}

func (self *Tracker) Spend() (float64, bool) {
	if self.prices == nil {
		return 0, false
	}

	return self.spend, true
}

func (self *Tracker) Restore(events []agent.Event, turns []session.TurnSummary) {
	self.inputTokens = 0
	self.turnsTaken = len(turns)
	self.spend = 0
	self.cacheReadTokens = 0
	self.cacheAskedTokens = 0

	for _, event := range events {
		self.accumulate(event)
	}

	if len(turns) > 0 && turns[len(turns)-1].InputTokens > 0 {
		self.inputTokens = turns[len(turns)-1].InputTokens
		return
	}

	for _, event := range events {
		if event.Usage != nil && event.Usage.InputTokens > 0 {
			self.inputTokens = event.Usage.InputTokens
		}
	}
}

func (self *Tracker) GetTurnCount() int {
	return self.turnsTaken
}

func (self *Tracker) GetContextUsage() (int, int) {
	return self.inputTokens, self.contextWindowTokens
}

func (self *Tracker) accumulate(event agent.Event) {
	if event.Usage != nil && event.Usage.InputTokens > 0 {
		self.cacheAskedTokens += event.Usage.InputTokens
		if event.Usage.Cache != nil {
			self.cacheReadTokens += event.Usage.Cache.ReadTokens
		}
	}

	self.spend += self.spendOn(event)
}

func (self *Tracker) spendOn(event agent.Event) float64 {
	if self.prices == nil || event.Usage == nil {
		return 0
	}

	return Spend(*self.prices, *event.Usage)
}

func Spend(prices agent.TokenPrices, usage agent.Usage) float64 {
	var readTokens, writeTokens, hourWriteTokens int
	if usage.Cache != nil {
		readTokens = usage.Cache.ReadTokens
		writeTokens = usage.Cache.WriteTokens
		hourWriteTokens = min(usage.Cache.HourWriteTokens, writeTokens)
	}

	freshTokens := max(usage.InputTokens-readTokens-writeTokens, 0)

	dollars := float64(freshTokens)*prices.Input +
		float64(readTokens)*prices.CacheRead +
		float64(writeTokens-hourWriteTokens)*prices.CacheWrite +
		float64(hourWriteTokens)*prices.Input*hourCacheWriteMultiplier +
		float64(usage.OutputTokens)*prices.Output

	return dollars / agent.TokensPerPricedUnit
}
