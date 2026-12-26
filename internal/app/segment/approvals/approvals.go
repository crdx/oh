package approvals

import (
	"strconv"
	"time"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/schedule"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/segment/fit"
	"crdx.org/oh/pkg/ui/style"
)

const (
	minutesInHour = 60
	minuteMark    = "m"
	hourMark      = "h"
)

var _ segment.Refresher = state{}

type state struct {
	getApprovals func() []approval.Approval
	now          func() time.Time
}

type lifetime struct {
	text      string
	changesAt time.Time
}

func New(getApprovals func() []approval.Approval, now func() time.Time) segment.Factory {
	return func(options segment.Options) (segment.Segment, error) {
		if err := options.Read(&struct{}{}); err != nil {
			return nil, err
		}
		return state{getApprovals: getApprovals, now: now}, nil
	}
}

func (self state) Render(context segment.Context) string {
	ladder := self.BuildLadder(context)
	if len(ladder) == 0 {
		return ""
	}

	return ladder[0]
}

func (self state) BuildLadder(segment.Context) []string {
	now := self.now()

	var parts []string
	for _, memory := range self.listActiveApprovals(now) {
		part := style.Normal(memory.Key)
		if !memory.ExpiresAt.IsZero() {
			part += " " + style.Dim(lifetimeOf(memory.ExpiresAt, now).text)
		}
		parts = append(parts, part)
	}

	return fit.ShowParts(parts)
}

func (self state) GetNextRefresh(segment.Phase) time.Time {
	now := self.now()

	var due []time.Time
	for _, memory := range self.listActiveApprovals(now) {
		if !memory.ExpiresAt.IsZero() {
			due = append(due, lifetimeOf(memory.ExpiresAt, now).changesAt)
		}
	}

	return schedule.FindSoonest(due...)
}

func (self state) listActiveApprovals(now time.Time) []approval.Approval {
	if self.getApprovals == nil {
		return nil
	}

	var approvals []approval.Approval
	for _, memory := range self.getApprovals() {
		if memory.ExpiresAt.IsZero() || now.Before(memory.ExpiresAt) {
			approvals = append(approvals, memory)
		}
	}

	return approvals
}

func lifetimeOf(expiresAt time.Time, now time.Time) lifetime {
	remainingTime := expiresAt.Sub(now)
	minutes := ceilingOf(remainingTime, time.Minute)
	if minutes < minutesInHour {
		return lifetime{
			text:      strconv.Itoa(minutes) + minuteMark,
			changesAt: expiresAt.Add(-time.Duration(minutes-1) * time.Minute),
		}
	}

	hours := ceilingOf(remainingTime, time.Hour)
	changingTime := max(time.Duration(hours-1)*time.Hour, (minutesInHour-1)*time.Minute)
	return lifetime{
		text:      strconv.Itoa(hours) + hourMark,
		changesAt: expiresAt.Add(-changingTime),
	}
}

func ceilingOf(duration time.Duration, unit time.Duration) int {
	return int((duration + unit - 1) / unit)
}
