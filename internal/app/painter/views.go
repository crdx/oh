package painter

import (
	"slices"
	"sync/atomic"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/hostcommand"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/pkg/agent"
)

type Views struct {
	cycle atomic.Pointer[viewCycle]
}

type viewCycle struct {
	views     output.Views
	current   int
	defaultAt int
}

func ShowingOnly(view output.View) *Views {
	views := &Views{}
	views.cycle.Store(&viewCycle{views: output.Views{view}})
	return views
}

func (self *Views) Replace(cycleViews output.Views) bool {
	before, hadOne := self.Current()
	views := slices.Clone(cycleViews)
	if len(views) == 0 {
		views = output.Views{output.FullView(output.FullViewName)}
	}
	defaultAt := max(slices.IndexFunc(views, output.View.IsDefault), 0)
	at := defaultAt
	if hadOne {
		if index := slices.IndexFunc(views, func(view output.View) bool { return view.Name == before.Name }); index >= 0 {
			at = index
		}
	}

	self.cycle.Store(&viewCycle{views: views, current: at, defaultAt: defaultAt})

	after, hasOne := self.Current()
	return hadOne != hasOne || !before.ShowsTheSameAs(after)
}

func (self *Views) Cycle() bool {
	cycle := self.cycle.Load()
	if cycle == nil {
		return false
	}

	next := *cycle
	next.current = (cycle.current + 1) % len(cycle.views)
	self.cycle.Store(&next)
	return !cycle.views[cycle.current].ShowsTheSameAs(next.views[next.current])
}

func (self *Views) Current() (output.View, bool) {
	if self == nil {
		return output.View{}, false
	}

	cycle := self.cycle.Load()
	if cycle == nil {
		return output.View{}, false
	}

	return cycle.views[cycle.current], true
}

func (self *Views) IsDefault() bool {
	cycle := self.cycle.Load()
	return cycle == nil || cycle.current == cycle.defaultAt
}

func (self *Views) IsRestricted() bool {
	view, hasOne := self.Current()
	return hasOne && !view.ShowsEverything()
}

func (self *Views) Shows(kind agent.Kind) bool {
	view, hasOne := self.Current()
	if !hasOne {
		return true
	}

	part, isOptional := partOf(kind)
	return !isOptional || view.Shows(part)
}

func partOf(kind agent.Kind) (output.ViewPart, bool) {
	switch kind { //nolint:exhaustive // Every other kind is a notice.
	case agent.StartupEvent:
		return 0, false
	case agent.UserMessageEvent:
		return output.UserPart, true
	case agent.ModelMessageEvent:
		return output.AnswerPart, true
	case agent.ModelReasoningEvent:
		return output.ReasoningPart, true
	case agent.ToolCallRequestEvent, agent.ToolCallResultEvent:
		return output.ToolPart, true
	case taskrecord.RunEnded, taskrecord.EndedWithSession, caps.TaskStop:
		return output.TaskPart, true
	case subagentrecord.ReportsDelivered, subagentrecord.AccessWithdrawnStop:
		return output.SubagentPart, true
	case hostcommand.Ran:
		return output.CommandPart, true
	case agent.FailureEvent, agent.InterruptionEvent, agent.SilentTurnEvent:
		return output.FailurePart, true
	default:
		return output.NoticePart, true
	}
}

type eventVisibility uint8

const (
	skippedEvent eventVisibility = iota
	hiddenEvent
	drawnEvent
)
