package subagentrecord

import (
	"reflect"
	"testing"

	"crdx.org/oh/pkg/agent"
)

func TestUsageAddsUpWithItsCacheOnceAnyIsReported(t *testing.T) {
	var total agent.Usage

	AddUsage(&total, agent.Usage{InputTokens: 100, OutputTokens: 10})
	if want := (agent.Usage{InputTokens: 100, OutputTokens: 10}); !reflect.DeepEqual(total, want) {
		t.Errorf("got %+v, want %+v", total, want)
	}

	for range 2 {
		AddUsage(&total, agent.Usage{
			InputTokens:  1_000,
			OutputTokens: 20,
			Cache:        &agent.CacheUsage{ReadTokens: 500, WriteTokens: 400, HourWriteTokens: 300},
		})
	}
	want := agent.Usage{
		InputTokens:  2_100,
		OutputTokens: 50,
		Cache:        &agent.CacheUsage{ReadTokens: 1_000, WriteTokens: 800, HourWriteTokens: 600},
	}
	if !reflect.DeepEqual(total, want) {
		t.Errorf("got %+v with cache %+v, want %+v with cache %+v", total, total.Cache, want, want.Cache)
	}
}
