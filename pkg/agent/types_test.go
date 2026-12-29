package agent_test

import (
	"math"
	"testing"

	"crdx.org/oh/pkg/agent"
)

func TestAnEstimatedRequestCostsTheSameWorkloadAtEveryModelPrice(t *testing.T) {
	for name, test := range map[string]struct {
		prices agent.TokenPrices
		isFast bool
		want   float64
	}{
		"all four prices": {
			prices: agent.TokenPrices{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75},
			want:   (947*3 + 167530*0.3 + 2667*3.75 + 467*15) / 1000000,
		},
		"automatic cache writes use input": {
			prices: agent.TokenPrices{Input: 1.25, Output: 10, CacheRead: 0.125},
			want:   (947*1.25 + 167530*0.125 + 2667*1.25 + 467*10) / 1000000,
		},
		"no cache rates use ordinary input": {
			prices: agent.TokenPrices{Input: 3, Output: 15},
			want:   (171144*3 + 467*15) / 1000000.0,
		},
		"a cache write rate without a read rate": {
			prices: agent.TokenPrices{Input: 3, Output: 15, CacheWrite: 3.75},
			want:   (168477*3 + 2667*3.75 + 467*15) / 1000000,
		},
		"a prompt past the limit": {
			prices: agent.TokenPrices{
				Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75,
				LongPrompt: agent.LongPromptRates{AboveTokens: 100_000, Input: 6, Output: 22.5, CacheRead: 0.6, CacheWrite: 7.5},
			},
			want: (947*6 + 167530*0.6 + 2667*7.5 + 467*22.5) / 1000000,
		},
		"fast mode": {
			prices: agent.TokenPrices{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75, FastMultiplier: 2},
			isFast: true,
			want:   2 * (947*3 + 167530*0.3 + 2667*3.75 + 467*15) / 1000000,
		},
		"a fast price that is not used": {
			prices: agent.TokenPrices{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75, FastMultiplier: 2},
			want:   (947*3 + 167530*0.3 + 2667*3.75 + 467*15) / 1000000,
		},
		"fast mode with no known price": {
			prices: agent.TokenPrices{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75},
			isFast: true,
			want:   (947*3 + 167530*0.3 + 2667*3.75 + 467*15) / 1000000,
		},
		"nothing quoted": {want: 0},
	} {
		t.Run(name, func(t *testing.T) {
			if got := test.prices.EstimateRequestCost(test.isFast); math.Abs(got-test.want) > 1e-12 {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestCachePricingCanReverseTheOrderOfTwoModels(t *testing.T) {
	cheapInput := agent.TokenPrices{Input: 1, Output: 10, CacheRead: 0.5}
	cheapCache := agent.TokenPrices{Input: 2, Output: 10, CacheRead: 0.1}
	if cheapCache.EstimateRequestCost(false) >= cheapInput.EstimateRequestCost(false) {
		t.Error("the model with dearer fresh input should be cheaper for the cache-heavy workload")
	}

	dearWrites := cheapCache
	dearWrites.CacheWrite = 100
	if dearWrites.EstimateRequestCost(false) <= cheapInput.EstimateRequestCost(false) {
		t.Error("dearer cache writes should count against the estimate")
	}
}

func TestTheRatesOfARequestFollowItsPromptAndItsSpeed(t *testing.T) {
	standard := agent.TokenRates{Input: 2, Output: 10, CacheRead: 0.1, CacheWrite: 2.5}
	long := agent.TokenRates{Input: 4, Output: 15, CacheRead: 0.2, CacheWrite: 5}
	prices := agent.TokenPrices{
		TokenRates:     standard,
		LongPrompt:     agent.LongPromptRates{TokenRates: long, AboveTokens: 272_000},
		FastMultiplier: 2,
	}

	for name, test := range map[string]struct {
		promptTokens int
		isFast       bool
		want         agent.TokenRates
	}{
		"a short prompt":          {promptTokens: 1000, want: standard},
		"a prompt at the limit":   {promptTokens: 272_000, want: standard},
		"a prompt past the limit": {promptTokens: 272_001, want: long},
		"a fast short prompt":     {promptTokens: 1000, isFast: true, want: agent.TokenRates{Input: 4, Output: 20, CacheRead: 0.2, CacheWrite: 5}},
		"a fast long prompt":      {promptTokens: 272_001, isFast: true, want: agent.TokenRates{Input: 8, Output: 30, CacheRead: 0.4, CacheWrite: 10}},
	} {
		if got := prices.ForRequest(test.promptTokens, test.isFast); got != test.want {
			t.Errorf("%s: got %+v, want %+v", name, got, test.want)
		}
	}
}
