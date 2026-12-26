package scene

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"crdx.org/oh/internal/sim"
	"crdx.org/oh/pkg/agent"
)

const UsageVariable = "OH_SCENE_USAGE"

type UsageWindow struct {
	Window   sim.Duration `toml:"window"`
	Percent  float64      `toml:"percent"`
	ResetsIn sim.Duration `toml:"resets_in"`
	Scope    string       `toml:"scope"`
	Limited  bool         `toml:"limited"`
}

type usageWindowState struct {
	Window   time.Duration `json:"window"`
	Percent  float64       `json:"percent"`
	ResetsIn time.Duration `json:"resets_in"`
	Scope    string        `json:"scope,omitempty"`
	Limited  bool          `json:"limited,omitempty"`
}

type usageReporter struct {
	windows []usageWindowState
	now     func() time.Time
}

func ReadUsage(now func() time.Time) (agent.UsageReporter, error) {
	reporter := usageReporter{now: now}

	usageJSON := os.Getenv(UsageVariable)
	if usageJSON == "" {
		return reporter, nil
	}

	if err := json.Unmarshal([]byte(usageJSON), &reporter.windows); err != nil {
		return nil, fmt.Errorf("%s: %w", UsageVariable, err)
	}

	return reporter, nil
}

func (self usageReporter) IsAvailable() bool {
	return len(self.windows) > 0
}

func (self usageReporter) ReportUsageWindows(context.Context) ([]agent.UsageWindow, error) {
	now := self.now()
	windows := make([]agent.UsageWindow, 0, len(self.windows))
	for _, window := range self.windows {
		windows = append(windows, agent.UsageWindow{
			Duration:  window.Window,
			Percent:   window.Percent,
			ResetsAt:  now.Add(window.ResetsIn),
			Scope:     window.Scope,
			IsLimited: window.Limited,
		})
	}

	return windows, nil
}

func encodeUsage(windows []UsageWindow) (string, error) {
	states := make([]usageWindowState, 0, len(windows))
	for at, window := range windows {
		switch {
		case window.Window.Duration <= 0:
			return "", fmt.Errorf("usage window %d needs a window above zero", at+1)
		case window.Percent < 0 || window.Percent > 100:
			return "", fmt.Errorf("usage window %d has percent %v, which is not from 0 to 100", at+1, window.Percent)
		case window.ResetsIn.Duration <= 0 || window.ResetsIn.Duration > window.Window.Duration:
			return "", fmt.Errorf("usage window %d resets in %s, which is not within its window of %s", at+1, window.ResetsIn.Duration, window.Window.Duration)
		}
		states = append(states, usageWindowState{
			Window:   window.Window.Duration,
			Percent:  window.Percent,
			ResetsIn: window.ResetsIn.Duration,
			Scope:    window.Scope,
			Limited:  window.Limited,
		})
	}

	usageJSON, err := json.Marshal(states)
	if err != nil {
		return "", err
	}

	return string(usageJSON), nil
}
