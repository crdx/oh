package metrics

import "crdx.org/oh/pkg/agent"

type Meter struct {
	prices       *agent.TokenPrices
	isFast       bool
	promptTokens int
	spend        float64
}

func NewMeter(prices *agent.TokenPrices, isFast bool) Meter {
	return Meter{prices: prices, isFast: isFast}
}

func (self *Meter) SetFast(isFast bool) {
	self.isFast = isFast
}

func (self *Meter) Charge(usage agent.Usage) {
	if usage.InputTokens > 0 {
		self.promptTokens = usage.InputTokens
	}
	if self.prices == nil {
		return
	}

	self.spend += calculateSpend(self.prices.ForRequest(self.promptTokens, self.isFast), usage)
}

func (self *Meter) GetSpend() (float64, bool) {
	if self.prices == nil {
		return 0, false
	}

	return self.spend, true
}

func (self *Meter) reset() {
	self.promptTokens = 0
	self.spend = 0
}
