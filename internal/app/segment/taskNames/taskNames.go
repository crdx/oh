package taskNames

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/schedule"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/segment/fit"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/style"
)

const (
	beat             = time.Second
	finishedTaskLife = 10 * time.Second
	maximumTaskNames = 3
)

const (
	liveMark   = "●"
	emptyMark  = "○"
	failedMark = "✗"
)

var _ segment.Refresher = state{}

type state struct {
	getTasks  func(endedSince time.Time) []tasks.Snapshot
	getRoutes func() []portgrant.Route
	now       func() time.Time
}

type taskMark struct {
	icon  string
	label string
}

func New(
	getTasks func(endedSince time.Time) []tasks.Snapshot,
	getRoutes func() []portgrant.Route,
	now func() time.Time,
) segment.Factory {
	return func(segment.Options) (segment.Segment, error) {
		return state{getTasks: getTasks, getRoutes: getRoutes, now: now}, nil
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
	marks := self.buildMarks()

	return fit.ShowDetailsAtMost(len(marks), maximumTaskNames, func(namedCount int) []string {
		parts := make([]string, 0, len(marks))
		for i, mark := range marks {
			if i < namedCount {
				parts = append(parts, mark.label)
			} else {
				parts = append(parts, mark.icon)
			}
		}

		return []string{strings.Join(parts, " ")}
	})
}

func (self state) GetNextRefresh(segment.Phase) time.Time {
	now := self.now()

	var due []time.Time

	associatedWork := self.collectAssociatedWork()
	for _, item := range self.getWork(now) {
		if associatedWork[item.ID] {
			continue
		}
		if item.State.IsLive() {
			due = append(due, now.Add(beat))
			flashEndsAt := item.ActivityAt.Add(tasks.ActivityFlash)
			if !item.ActivityAt.IsZero() && flashEndsAt.After(now) {
				due = append(due, flashEndsAt)
			}
			continue
		}

		if isShownAt(item, now) {
			due = append(due, item.EndedAt.Add(finishedTaskLife))
		}
	}

	return schedule.FindSoonest(due...)
}

func (self state) buildMarks() []taskMark {
	var marks []taskMark

	now := self.now()
	listing := self.getWork(now)
	slices.SortStableFunc(listing, func(left tasks.Snapshot, right tasks.Snapshot) int {
		return cmp.Compare(rankTaskState(left.State), rankTaskState(right.State))
	})

	associatedWork := self.collectAssociatedWork()
	for _, item := range listing {
		if associatedWork[item.ID] || !isShownAt(item, now) {
			continue
		}

		if mark := describe(item, now); mark.label != "" {
			marks = append(marks, mark)
		}
	}

	return marks
}

func (self state) getWork(now time.Time) []tasks.Snapshot {
	if self.getTasks == nil {
		return nil
	}

	return self.getTasks(now.Add(-finishedTaskLife))
}

func (self state) collectAssociatedWork() map[string]bool {
	associatedWork := make(map[string]bool)
	for _, route := range self.getRoutes() {
		if route.TaskName != "" {
			associatedWork[route.TaskName] = true
		}
	}

	return associatedWork
}

func isShownAt(item tasks.Snapshot, now time.Time) bool {
	if item.State.IsLive() {
		return true
	}

	return !item.EndedAt.IsZero() && now.Sub(item.EndedAt) < finishedTaskLife
}

func rankTaskState(state tasks.State) int {
	switch state {
	case tasks.Running:
		return 0
	case tasks.Queued:
		return 1
	case tasks.Stopping:
		return 2
	case tasks.Failed, tasks.TimedOut:
		return 3
	case tasks.Done, tasks.Stopped:
		return 4
	default:
		return 5
	}
}

func describe(item tasks.Snapshot, now time.Time) taskMark {
	var mark string
	switch item.State {
	case tasks.Queued, tasks.Running, tasks.Stopping:
		mark = liveMark
	case tasks.Failed, tasks.TimedOut:
		mark = failedMark
	case tasks.Done, tasks.Stopped:
		mark = emptyMark
	default:
		return taskMark{}
	}

	icon := RenderState(item.State, mark)
	if item.State.IsLive() && !item.ActivityAt.IsZero() && now.Before(item.ActivityAt.Add(tasks.ActivityFlash)) {
		icon = style.Accent(mark)
	}
	label := RenderState(item.State, mark+" "+item.ID)
	if item.State.IsLive() {
		label = icon + " " + RenderState(item.State, item.ID)
	}
	return taskMark{icon: icon, label: label}
}

func RenderState(state tasks.State, text string) string {
	switch state {
	case tasks.Queued, tasks.Running:
		return style.Info(text)
	case tasks.Stopping:
		return style.Change(text)
	case tasks.Failed, tasks.TimedOut:
		return style.Failure(text)
	case tasks.Done, tasks.Stopped:
		return style.Dim(text)
	}

	return style.Dim(text)
}
