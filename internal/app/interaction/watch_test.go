package interaction

import (
	"slices"
	"testing"
	"time"

	"crdx.org/oh/internal/app/turn"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/key"
)

func TestEveryPieceOfWorkIsWatchedFromItsStartToItsEnd(t *testing.T) {
	var watchedWork []string
	watch := func(work string) func() {
		watchedWork = append(watchedWork, "begin "+work)
		return func() { watchedWork = append(watchedWork, "end "+work) }
	}

	handler := watchHandler(Handler{
		OnKey:  func(key.Key) bool { watchedWork = append(watchedWork, "handle keypress"); return true },
		OnDraw: func() { watchedWork = append(watchedWork, "handle draw") },
		Watch:  watch,
	})
	handler.OnKey(key.Key{Code: key.Enter})
	handler.OnDraw()
	watchSchedule(func(at time.Time) time.Time { return at }, watch)(time.Time{})

	want := []string{
		"begin keypress", "handle keypress", "end keypress",
		"begin draw", "handle draw", "end draw",
		"begin schedule", "end schedule",
	}
	if !slices.Equal(watchedWork, want) {
		t.Errorf("got %q, want %q", watchedWork, want)
	}
}

func TestEveryHandlerIsWatchedUnderItsOwnName(t *testing.T) {
	var watchedWork []string
	handler := watchHandler(Handler{
		OnKey:            func(key.Key) bool { return true },
		OnTurn:           func(turn.Event) bool { return true },
		OnTurnEnd:        func() bool { return true },
		OnResize:         func() {},
		OnBeat:           func() {},
		OnDraw:           func() {},
		OnForwardChange:  func(agent.Event) {},
		OnApprovalChange: func() {},
		OnTriggerChange:  func() {},
		OnChange:         func(error) bool { return true },
		Watch: func(work string) func() {
			watchedWork = append(watchedWork, work)
			return func() {}
		},
	})

	handler.OnKey(key.Key{})
	handler.OnTurn(turn.Event{})
	handler.OnTurnEnd()
	handler.OnResize()
	handler.OnBeat()
	handler.OnDraw()
	handler.OnForwardChange(agent.Event{})
	handler.OnApprovalChange()
	handler.OnTriggerChange()
	handler.OnChange(nil)

	want := []string{
		"keypress", "turn event", "turn finished", "resize", "beat", "draw",
		"port change", "approval change", "trigger change", "config change",
	}
	if !slices.Equal(watchedWork, want) {
		t.Errorf("got %q, want %q", watchedWork, want)
	}
}

func TestNothingIsWatchedWithoutAWatcher(t *testing.T) {
	onDraw := func() {}
	handler := watchHandler(Handler{OnDraw: onDraw})

	if handler.OnKey != nil || handler.OnBeat != nil {
		t.Error("expected missing work to stay missing")
	}
}
