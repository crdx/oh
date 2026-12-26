package interaction

import (
	"time"

	"crdx.org/oh/internal/app/editor"
	"crdx.org/oh/internal/app/hostcommand"
	"crdx.org/oh/internal/app/turn"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/key"
)

func watchHandler(handler Handler) Handler {
	watch := handler.Watch
	if watch == nil {
		return handler
	}

	if onKey := handler.OnKey; onKey != nil {
		handler.OnKey = func(keypress key.Key) bool { defer watch("keypress")(); return onKey(keypress) }
	}
	if onTurn := handler.OnTurn; onTurn != nil {
		handler.OnTurn = func(event turn.Event) bool { defer watch("turn event")(); return onTurn(event) }
	}
	if onTurnEnd := handler.OnTurnEnd; onTurnEnd != nil {
		handler.OnTurnEnd = func() bool { defer watch("turn finished")(); return onTurnEnd() }
	}
	if onResize := handler.OnResize; onResize != nil {
		handler.OnResize = func() { defer watch("resize")(); onResize() }
	}
	if onBeat := handler.OnBeat; onBeat != nil {
		handler.OnBeat = func() { defer watch("beat")(); onBeat() }
	}
	if onDraw := handler.OnDraw; onDraw != nil {
		handler.OnDraw = func() { defer watch("draw")(); onDraw() }
	}
	if onPortChange := handler.OnForwardChange; onPortChange != nil {
		handler.OnForwardChange = func(event agent.Event) { defer watch("port change")(); onPortChange(event) }
	}
	if onApprovalChange := handler.OnApprovalChange; onApprovalChange != nil {
		handler.OnApprovalChange = func() { defer watch("approval change")(); onApprovalChange() }
	}
	if onTriggerChange := handler.OnTriggerChange; onTriggerChange != nil {
		handler.OnTriggerChange = func() { defer watch("trigger change")(); onTriggerChange() }
	}
	if onHostCommandEnd := handler.OnHostCommandEnd; onHostCommandEnd != nil {
		handler.OnHostCommandEnd = func(outcome hostcommand.Outcome) { defer watch("host command")(); onHostCommandEnd(outcome) }
	}
	if onEditorEnd := handler.OnEditorEnd; onEditorEnd != nil {
		handler.OnEditorEnd = func(outcome editor.Outcome) { defer watch("editor ended")(); onEditorEnd(outcome) }
	}
	if onChange := handler.OnChange; onChange != nil {
		handler.OnChange = func(failure error) bool { defer watch("config change")(); return onChange(failure) }
	}

	return handler
}

func watchSchedule(getNextRefresh func(time.Time) time.Time, watch func(string) func()) func(time.Time) time.Time {
	if watch == nil {
		return getNextRefresh
	}

	return func(at time.Time) time.Time {
		defer watch("schedule")()
		return getNextRefresh(at)
	}
}
