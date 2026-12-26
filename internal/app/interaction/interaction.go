package interaction

import (
	"bufio"
	"os"
	"os/signal"
	"syscall"
	"time"

	"crdx.org/oh/internal/app/editor"
	"crdx.org/oh/internal/app/hostcommand"
	"crdx.org/oh/internal/app/turn"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/tty"
)

const (
	heartRate = 15 * time.Second
	soonest   = time.Millisecond
)

type Handler struct {
	GetTurnEvents     func() <-chan turn.Event
	OnKey             func(key.Key) bool
	OnTurn            func(turn.Event) bool
	OnTurnEnd         func() bool
	OnResize          func()
	OnBeat            func()
	Changes           <-chan error
	OnChange          func(error) bool
	TaskChanges       <-chan struct{}
	TaskActivity      <-chan struct{}
	OnTaskChange      func()
	SubagentEvents    <-chan agent.Event
	SubagentActivity  <-chan struct{}
	OnSubagentEvent   func(agent.Event)
	ForwardChanges    <-chan agent.Event
	OnForwardChange   func(agent.Event)
	ApprovalChanges   <-chan struct{}
	OnApprovalChange  func()
	TriggerChanges    <-chan struct{}
	OnTriggerChange   func()
	HostCommands      <-chan hostcommand.Outcome
	OnHostCommandEnd  func(hostcommand.Outcome)
	EditorOutcomes    <-chan editor.Outcome
	OnEditorEnd       func(editor.Outcome)
	ContextWindows    <-chan int
	OnContextWindow   func(int)
	CurrencyRefreshes <-chan money.Refresh
	OnCurrencyRefresh func(money.Refresh)
	OverlayUpdates    <-chan struct{}
	OnDraw            func()
	Present           func(func())
	Watch             func(work string) func()
}

func Run(keyboard *Keyboard, getNextRefresh func(time.Time) time.Time, handler Handler) {
	resizeSignals := WatchResizes()
	defer signal.Stop(resizeSignals)

	refresh := newRefreshTimer(watchSchedule(getNextRefresh, handler.Watch))
	defer refresh.stop()

	beater := time.NewTicker(heartRate)
	defer beater.Stop()

	defer keyboard.Release()

	run(keyboard.GetKeys(), resizeSignals, refresh.timer.C, refresh.schedule, beater.C, watchHandler(handler))
}

func run(keys <-chan key.Key, resizeSignals <-chan os.Signal, refreshes <-chan time.Time, schedule func(), beats <-chan time.Time, handler Handler) {
	handler = handler.withDefaults()
	changes := handler.Changes
	subagentEvents := handler.SubagentEvents
	forwardChanges := handler.ForwardChanges
	resizes := NewResizeBatch()
	defer resizes.Stop()
	approvalChanges := handler.ApprovalChanges
	triggerChanges := handler.TriggerChanges
	frames := newFrameGate(turnFrame)
	defer frames.stop()
	for {
		schedule()

		var change func() loopStep
		select {
		case keypress, isOpen := <-keys:
			if !isOpen {
				return
			}
			change = buildKeyStep(handler, keypress)
		case event, isRunning := <-handler.GetTurnEvents():
			change = func() loopStep { return takeTurnEvent(handler, frames, event, isRunning) }
		case <-resizeSignals:
			if !resizes.Signal(resizeSignals) {
				continue
			}
			change = drawAfter(handler.OnResize)
		case <-resizes.GetReadySignal():
			if !resizes.Finish(resizeSignals) {
				continue
			}
			change = drawAfter(handler.OnResize)
		case <-beats:
			change = func() loopStep {
				handler.OnBeat()
				return chooseBeatStep(refreshes)
			}
		case <-refreshes:
			change = drawNow
		case <-frames.getDue():
			change = drawNow
		case <-handler.TaskChanges:
			change = drawAfter(handler.OnTaskChange)
		case <-handler.TaskActivity:
			change = drawNow
		case <-handler.SubagentActivity:
			change = drawNow
		case event, isOpen := <-subagentEvents:
			if !isOpen {
				subagentEvents = nil
				continue
			}
			change = drawAfter(func() { handler.OnSubagentEvent(event) })
		case event, isOpen := <-forwardChanges:
			if !isOpen {
				forwardChanges = nil
				continue
			}
			change = drawAfter(func() { handler.OnForwardChange(event) })
		case _, isOpen := <-approvalChanges:
			if !isOpen {
				approvalChanges = nil
				continue
			}
			change = drawAfter(handler.OnApprovalChange)
		case _, isOpen := <-triggerChanges:
			if !isOpen {
				triggerChanges = nil
				continue
			}
			change = drawAfter(handler.OnTriggerChange)
		case outcome := <-handler.HostCommands:
			change = drawAfter(func() { handler.OnHostCommandEnd(outcome) })
		case outcome := <-handler.EditorOutcomes:
			change = drawAfter(func() { handler.OnEditorEnd(outcome) })
		case tokens := <-handler.ContextWindows:
			change = drawAfter(func() { handler.OnContextWindow(tokens) })
		case refresh := <-handler.CurrencyRefreshes:
			change = drawAfter(func() { handler.OnCurrencyRefresh(refresh) })
		case <-handler.OverlayUpdates:
			change = drawNow
		case failure, isOpen := <-changes:
			if !isOpen {
				changes = nil
				continue
			}
			change = buildChangeStep(handler, failure)
		}

		if !presentEvent(handler, change, frames) {
			return
		}
	}
}

func buildKeyStep(handler Handler, keypress key.Key) func() loopStep {
	return func() loopStep {
		if !handler.OnKey(keypress) {
			return stopLoop
		}
		return drawFrame
	}
}

func buildChangeStep(handler Handler, failure error) func() loopStep {
	return func() loopStep {
		if !handler.OnChange(failure) {
			return skipDraw
		}
		return drawFrame
	}
}

func presentEvent(handler Handler, change func() loopStep, frames *frameGate) bool {
	var step loopStep
	handler.Present(func() {
		step = change()
		if step == drawFrame {
			handler.OnDraw()
		}
	})
	if step == drawFrame {
		frames.markDrawn(time.Now())
	}
	return step != stopLoop
}

func drawNow() loopStep {
	return drawFrame
}

func drawAfter(change func()) func() loopStep {
	return func() loopStep {
		if change != nil {
			change()
		}
		return drawFrame
	}
}

type loopStep int

const (
	drawFrame loopStep = iota
	skipDraw
	stopLoop
)

func takeTurnEvent(handler Handler, frames *frameGate, event turn.Event, isRunning bool) loopStep {
	if !isRunning {
		if handler.OnTurnEnd() {
			return drawFrame
		}
		return stopLoop
	}
	if !handler.OnTurn(event) {
		return skipDraw
	}
	if frames.shouldWait(time.Now()) {
		return skipDraw
	}
	return drawFrame
}

func chooseBeatStep(refreshes <-chan time.Time) loopStep {
	select {
	case <-refreshes:
		return drawFrame
	default:
		return skipDraw
	}
}

func (self Handler) withDefaults() Handler {
	if self.Present == nil {
		self.Present = func(draw func()) { draw() }
	}
	if self.OnChange == nil {
		self.OnChange = func(error) bool { return true }
	}
	return self
}

type refreshTimer struct {
	getNextRefresh func(time.Time) time.Time
	timer          *time.Timer
	firesAt        time.Time
	firedAt        time.Time
}

func newRefreshTimer(getNextRefresh func(time.Time) time.Time) *refreshTimer {
	timer := time.NewTimer(time.Hour)
	timer.Stop()

	return &refreshTimer{getNextRefresh: getNextRefresh, timer: timer}
}

func (self *refreshTimer) schedule() {
	at := time.Now()

	dueAt := self.getNextRefresh(at)
	if dueAt.IsZero() {
		self.stop()
		return
	}

	if !self.firesAt.IsZero() && !self.firesAt.After(at) {
		self.firedAt = self.firesAt
	}

	delay := max(chooseLatest(dueAt, self.firedAt.Add(refreshFloor)).Sub(at), soonest)
	self.firesAt = at.Add(delay)
	self.timer.Reset(delay)
}

func chooseLatest(first time.Time, second time.Time) time.Time {
	if first.After(second) {
		return first
	}

	return second
}

func (self *refreshTimer) stop() {
	self.firesAt = time.Time{}
	self.timer.Stop()
}

func ReadKeypresses(terminal *os.File) (<-chan key.Key, func()) {
	reader := tty.NewReader(terminal)
	keys := make(chan key.Key)
	finishedChannel := make(chan struct{})

	go func() {
		defer close(finishedChannel)
		defer close(keys)

		decoder := key.NewTerminalDecoder(bufio.NewReader(reader), terminal)
		for {
			keypress, err := decoder.ReadNext()
			if err != nil {
				return
			}

			select {
			case keys <- keypress:
			case <-reader.GetStopSignal():
				return
			}
		}
	}()

	return keys, func() {
		reader.Stop()
		<-finishedChannel
		reader.Close()
	}
}

func WatchResizes() chan os.Signal {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGWINCH)
	return signals
}
