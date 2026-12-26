package usage

import (
	"cmp"
	"slices"
	"time"

	"crdx.org/oh/pkg/agent"
)

const SchemaVersion = 1

const (
	StatusOK          = "ok"
	StatusUnavailable = "unavailable"
	StatusFailed      = "failed"
)

const (
	SeverityNormal  = "normal"
	SeverityWarning = "warning"
	SeverityError   = "error"
)

const (
	FreshnessFresh   = "fresh"
	FreshnessDue     = "due"
	FreshnessStale   = "stale"
	FreshnessWaiting = "waiting"
)

const (
	StateActive  = "active"
	StateIdle    = "idle"
	StateStale   = "stale"
	StateUnknown = "unknown"
	StateLimited = "limited"
)

const (
	freshBuffer = time.Minute
	staleFactor = 6
)

const unavailableMessage = "no usage data available"

type Report struct {
	SchemaVersion int        `json:"schema_version"`
	Providers     []Snapshot `json:"providers"`
}

type Provider struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type Snapshot struct {
	Provider            Provider `json:"provider"`
	Status              string   `json:"status"`
	Message             string   `json:"message,omitempty"`
	MeasuredAt          string   `json:"measured_at,omitempty"`
	AgeSeconds          *int     `json:"age_seconds"`
	RefreshAfterSeconds int      `json:"refresh_after_seconds"`
	FreshWithinSeconds  int      `json:"fresh_within_seconds"`
	StaleAfterSeconds   int      `json:"stale_after_seconds"`
	IsSelfRefreshing    bool     `json:"is_self_refreshing"`
	Freshness           string   `json:"freshness"`
	Limits              []Limit  `json:"limits"`
}

type Limit struct {
	ID               string  `json:"id"`
	Label            string  `json:"label"`
	ShortLabel       string  `json:"short_label"`
	Scope            string  `json:"scope,omitempty"`
	WindowSeconds    int     `json:"window_seconds"`
	UsedPercent      int     `json:"used_percent"`
	ExpectedPercent  *int    `json:"expected_percent"`
	PaceDelta        *int    `json:"pace_delta"`
	ResetsAt         *string `json:"resets_at"`
	RemainingSeconds *int    `json:"remaining_seconds"`
	IsActive         bool    `json:"is_active"`
	IsLimited        bool    `json:"is_limited,omitempty"`
	State            string  `json:"state"`
	Severity         string  `json:"severity"`
}

func (self Snapshot) ParseMeasuredTime() (time.Time, bool) {
	if self.MeasuredAt == "" {
		return time.Time{}, false
	}

	measuredAt, err := time.Parse(time.RFC3339, self.MeasuredAt)
	if err != nil {
		return time.Time{}, false
	}

	return measuredAt, true
}

func (self Limit) ParseResetTime() (time.Time, bool) {
	if self.ResetsAt == nil {
		return time.Time{}, false
	}

	resetsAt, err := time.Parse(time.RFC3339, *self.ResetsAt)
	if err != nil {
		return time.Time{}, false
	}

	return resetsAt, true
}

func (self Snapshot) ResolveFreshness(age time.Duration) string {
	return ClassifyFreshness(
		age,
		time.Duration(self.FreshWithinSeconds)*time.Second,
		time.Duration(self.StaleAfterSeconds)*time.Second,
		self.IsSelfRefreshing,
	)
}

func ClassifyFreshness(
	age time.Duration, freshWithin time.Duration, staleAfter time.Duration, isSelfRefreshing bool,
) string {
	switch {
	case freshWithin <= 0 || age <= freshWithin:
		return FreshnessFresh
	case age <= staleAfter:
		return FreshnessDue
	case isSelfRefreshing:
		return FreshnessStale
	default:
		return FreshnessWaiting
	}
}

func CalculateFreshWindow(refreshAfter time.Duration) time.Duration {
	return refreshAfter + freshBuffer
}

func CalculateStaleWindow(refreshAfter time.Duration) time.Duration {
	return staleFactor * refreshAfter
}

func (self Limit) ResolveState(now time.Time) string {
	if resetsAt, hasReset := self.ParseResetTime(); hasReset && !resetsAt.After(now) {
		return StateStale
	}

	switch {
	case self.IsLimited:
		return StateLimited
	case !self.IsActive && self.UsedPercent == 0:
		return StateIdle
	case !self.IsActive:
		return StateUnknown
	default:
		return StateActive
	}
}

func buildSnapshot(
	source Source, outcome result, refreshAfter time.Duration, now time.Time,
) Snapshot {
	snapshot := Snapshot{
		Provider:            Provider{ID: source.Provider, Label: source.Label},
		Status:              StatusOK,
		RefreshAfterSeconds: int(refreshAfter.Seconds()),
		FreshWithinSeconds:  int((refreshAfter + freshBuffer).Seconds()),
		StaleAfterSeconds:   int((staleFactor * refreshAfter).Seconds()),
		IsSelfRefreshing:    source.IsSelfRefreshing,
		Freshness:           FreshnessFresh,
		Limits:              []Limit{},
	}

	if !outcome.measuredAt.IsZero() {
		age := max(0, now.Sub(outcome.measuredAt))
		ageSeconds := int(age.Seconds())

		snapshot.MeasuredAt = outcome.measuredAt.UTC().Format(time.RFC3339)
		snapshot.AgeSeconds = &ageSeconds
		snapshot.Freshness = snapshot.ResolveFreshness(age)
	}

	snapshot.Limits = buildLimits(outcome.windows, outcome.measuredAt, now)

	switch {
	case outcome.failure != "":
		snapshot.Status = StatusFailed
		snapshot.Message = outcome.failure
	case len(snapshot.Limits) == 0:
		snapshot.Status = StatusUnavailable
		snapshot.Message = unavailableMessage
	}

	return snapshot
}

func buildLimits(windows []agent.UsageWindow, measuredAt time.Time, now time.Time) []Limit {
	windows = slices.Clone(windows)

	slices.SortStableFunc(windows, func(left agent.UsageWindow, right agent.UsageWindow) int {
		return cmp.Or(
			cmp.Compare(rankScope(left), rankScope(right)),
			cmp.Compare(left.Scope, right.Scope),
			cmp.Compare(left.Duration, right.Duration),
		)
	})

	limits := make([]Limit, 0, len(windows))
	for _, window := range windows {
		if isUnspentScope(window) {
			continue
		}

		limits = append(limits, buildLimit(window, measuredAt, now))
	}

	return limits
}

func buildLimit(window agent.UsageWindow, measuredAt time.Time, now time.Time) Limit {
	limit := Limit{
		ID:            formatLimitID(window),
		Label:         FormatWindowLabel(window),
		ShortLabel:    formatShortLabel(window),
		Scope:         window.Scope,
		WindowSeconds: int(window.Duration.Seconds()),
		UsedPercent:   int(window.Percent + 0.5),
		IsActive:      !window.ResetsAt.IsZero(),
		State:         StateActive,
		Severity:      SeverityNormal,
	}

	if limit.IsActive {
		resetsAt := window.ResetsAt.UTC().Format(time.RFC3339)
		limit.ResetsAt = &resetsAt

		remainingSeconds := max(0, int(window.ResetsAt.Sub(now).Seconds()))
		limit.RemainingSeconds = &remainingSeconds

		expectedPercent := CalculateExpectedPercent(window, measuredAt)
		paceDelta := limit.UsedPercent - expectedPercent

		limit.ExpectedPercent = &expectedPercent
		limit.PaceDelta = &paceDelta
		limit.Severity = getSeverity(ClassifyPace(limit.UsedPercent, expectedPercent))
	}

	limit.IsLimited = window.IsLimited
	limit.State = limit.ResolveState(now)
	if limit.State == StateLimited {
		limit.Severity = SeverityError
	}

	return limit
}

func formatLimitID(window agent.UsageWindow) string {
	if window.Scope == "" {
		return FormatDurationLabel(window.Duration)
	}

	return "scope/" + window.Scope + "/" + FormatDurationLabel(window.Duration)
}

func formatShortLabel(window agent.UsageWindow) string {
	if window.Scope == "" {
		return FormatShortWindowLabel(window.Duration)
	}

	return FormatScopeLabel(window.Scope) + " " + FormatShortWindowLabel(window.Duration)
}

func isUnspentScope(window agent.UsageWindow) bool {
	return window.Scope != "" && window.Percent < 1
}

func rankScope(window agent.UsageWindow) int {
	if window.Scope == "" {
		return 0
	}

	return 1
}
