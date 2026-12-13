package scene

import (
	"context"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/sim"
	"crdx.org/oh/pkg/agent"
)

func TestUsageWindowsResetRelativeToEachFetch(t *testing.T) {
	encoded, err := encodeUsage([]UsageWindow{
		{Window: sim.Duration{Duration: 5 * time.Hour}, Percent: 31, ResetsIn: sim.Duration{Duration: 2 * time.Hour}},
		{Window: sim.Duration{Duration: 168 * time.Hour}, Percent: 44, ResetsIn: sim.Duration{Duration: time.Hour}, Scope: "opus", Limited: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(UsageVariable, encoded)

	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	reporter, err := ReadUsage(func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if !reporter.IsAvailable() {
		t.Fatal("the scene's usage is not available")
	}

	got, err := reporter.UsageWindows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []agent.UsageWindow{
		{Duration: 5 * time.Hour, Percent: 31, ResetsAt: now.Add(2 * time.Hour)},
		{Duration: 168 * time.Hour, Percent: 44, ResetsAt: now.Add(time.Hour), Scope: "opus", IsLimited: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d windows, want %d", len(got), len(want))
	}
	for at := range want {
		if got[at] != want[at] {
			t.Errorf("window %d is %+v, want %+v", at+1, got[at], want[at])
		}
	}
}

func TestASceneWithoutUsageReportsNone(t *testing.T) {
	t.Setenv(UsageVariable, "")

	reporter, err := ReadUsage(time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if reporter.IsAvailable() {
		t.Error("a scene without usage has usage available")
	}
}

func TestAnImpossibleUsageWindowIsRefused(t *testing.T) {
	hours := func(count int) sim.Duration { return sim.Duration{Duration: time.Duration(count) * time.Hour} }

	for name, test := range map[string]struct {
		window UsageWindow
		want   string
	}{
		"no window":       {UsageWindow{Percent: 1, ResetsIn: hours(1)}, "above zero"},
		"over 100":        {UsageWindow{Window: hours(5), Percent: 101, ResetsIn: hours(1)}, "0 to 100"},
		"below zero":      {UsageWindow{Window: hours(5), Percent: -1, ResetsIn: hours(1)}, "0 to 100"},
		"no reset":        {UsageWindow{Window: hours(5), Percent: 1}, "within its window"},
		"past the window": {UsageWindow{Window: hours(5), Percent: 1, ResetsIn: hours(6)}, "within its window"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := encodeUsage([]UsageWindow{test.window})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got %v, want an error saying %q", err, test.want)
			}
		})
	}
}
