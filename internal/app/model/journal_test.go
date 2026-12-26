package model

import (
	"testing"

	"crdx.org/oh/pkg/agent"
)

func TestFastModeStateRoundTrips(t *testing.T) {
	for _, isFast := range []bool{false, true} {
		readBack, isFound := FindLastRecordedFastMode([]agent.Event{BuildFastModeEvent(isFast)})
		if !isFound || readBack != isFast {
			t.Errorf("got fast=%t found=%t, want fast=%t", readBack, isFound, isFast)
		}
	}
}

func TestTheLastDecodableFastModeStateWins(t *testing.T) {
	events := []agent.Event{
		BuildFastModeEvent(false),
		{Kind: agent.StateChangeEvent, Name: "another-state", State: []byte(`true`)},
		BuildFastModeEvent(true),
		{Kind: agent.StateChangeEvent, Name: FastModeStateKey, State: []byte(`broken`)},
	}

	isFast, isFound := FindLastRecordedFastMode(events)
	if !isFound || !isFast {
		t.Errorf("got fast=%t found=%t", isFast, isFound)
	}
}

func TestAnUnrecordedFastModeIsStandard(t *testing.T) {
	isFast, isFound := FindLastRecordedFastMode(nil)
	if isFound || isFast {
		t.Errorf("got fast=%t found=%t", isFast, isFound)
	}
}
