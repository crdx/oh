package harness

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"crdx.org/oh/internal/app/access"
	"crdx.org/oh/internal/app/bar"
	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/conditions"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/cycle"
	"crdx.org/oh/internal/app/dispatch"
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/editor"
	"crdx.org/oh/internal/app/environment"
	"crdx.org/oh/internal/app/experimental"
	"crdx.org/oh/internal/app/feedback"
	"crdx.org/oh/internal/app/input"
	"crdx.org/oh/internal/app/interaction"
	"crdx.org/oh/internal/app/interrupt"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/app/metrics"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/painter"
	"crdx.org/oh/internal/app/paste"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/internal/app/pictures"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/record"
	"crdx.org/oh/internal/app/schedule"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/sessions"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/stash"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/app/terminal"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/trigger"
	"crdx.org/oh/internal/app/turn"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool/middleware/truncate"
	"crdx.org/oh/pkg/toolbox/title"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/tty"
)

const (
	configReloadConfirmationDuration = 10 * time.Second
	redrawFeedbackDuration           = 2 * time.Second
	focusLossGrace                   = 5 * time.Second
	queuedNoticeDelay                = 100 * time.Millisecond
)

type SessionLogger = record.Session

type pendingMessage struct {
	state    agent.Event
	doesWake bool
}

type pendingNotices struct {
	items    []pendingMessage
	renderer *painter.PendingMessages
	block    *output.BlockHandle
}

func (self *pendingNotices) add(state agent.Event) {
	self.items = append(self.items, pendingMessage{state: state})
}

func (self *pendingNotices) takeBack(index int) {
	self.items = slices.Delete(self.items, index, index+1)
}

func (self *pendingNotices) hasStoppedWorkAfter(index int, whichCaps caps.Set) bool {
	for _, item := range self.items[index+1:] {
		if item.state.Kind != caps.TaskStop {
			continue
		}

		if withdrawnCaps, err := caps.GrantedBy(item.state); err == nil && withdrawnCaps.Has(whichCaps) {
			return true
		}
	}

	return false
}

func (self *pendingNotices) drawnNotices(drawing painter.NoticeDrawing, shows func(agent.Kind) bool) []painter.Notice {
	var notices []painter.Notice
	for _, item := range self.items {
		if !shows(item.state.Kind) {
			continue
		}
		if itemNotices, areSaid := painter.DrawnNotices(item.state, drawing); areSaid {
			notices = append(notices, itemNotices...)
		}
	}
	return notices
}

func (self *pendingNotices) modelNotes() []agent.Note {
	var notes []agent.Note
	for _, item := range self.items {
		itemNotices, areSaid := painter.HarnessNotices(item.state)
		if item.state.Kind == environment.Change {
			itemNotices, areSaid = environment.ModelNotice(item.state)
		}
		if areSaid {
			notes = append(notes, agent.Note{
				Kind: painter.HarnessNoteKind(item.state.Kind),
				Text: strings.Join(itemNotices, noticeSeparator),
			})
		}
	}
	return notes
}

func (self *pendingNotices) accessNotices() []string {
	var notices []string
	for _, item := range self.items {
		kind := item.state.Kind
		isAccessChange := kind == caps.ModeChange || kind == caps.TaskStop ||
			kind == toolset.AvailabilityChange || kind == environment.Change ||
			kind == pathgrant.Change || kind == portgrant.ForwardChange
		if !isAccessChange {
			continue
		}

		if itemNotices, areSaid := painter.HarnessNotices(item.state); areSaid {
			notices = append(notices, itemNotices...)
		}
	}
	return notices
}

type displayState struct {
	bar                bar.Config
	streamingMode      output.StreamingMode
	reasoningRendering output.ReasoningRendering
	theme              style.Theme
	pictures           pictures.Display
	modelName          string
	tariff             painter.Tariff
}

type runMode struct {
	isPrinting  bool
	isPlain     bool
	isYolo      bool
	isSimulated bool
}

type terminationState struct {
	signals        <-chan os.Signal
	receivedSignal os.Signal
}

type questionState struct {
	broker       *question.Broker
	request      *question.Request
	cursor       int
	scroll       int
	isHandingOff bool
	isAnnounced  bool
	announceAt   time.Time
	withdraw     func()
}

type App struct {
	agent                *agent.Agent
	recordedEvents       []agent.Event
	introductions        *painter.Introductions
	describer            *call.Describer
	openingEvents        []agent.Event
	screen               *output.Screen
	recorder             *record.Recorder
	configObserver       *config.Observer
	currency             currencyState
	inputLine            *edit.Input
	editorConfig         *editor.Config
	mode                 *caps.Mode
	conditions           *conditions.State
	environment          *environment.State
	pathGrants           *pathgrant.Grants
	forwards             *portgrant.Forwards
	tasks                *tasks.Manager
	tasksDoWake          bool
	tasksHasRecorded     bool
	tasksRecordedListing string
	sessionDirectory     string
	children             childState
	settledNotes         []agent.Note
	settledCaps          caps.Set
	pendingNotices       pendingNotices
	feedback             feedback.State
	dialog               *dialog
	terminal             terminal.Terminal
	metrics              metrics.Tracker
	toolOutputLimit      *truncate.Limit
	saveOverflow         truncate.Saver
	experimental         *experimental.Toggles
	permissions          *permission.Live
	onFailure            func(failure error)
	onPendingWake        func()
	hasAnnouncedWake     bool
	onQuestion           func(question question.Question) func()
	savePastedImage      func(mediaType string, data []byte) (string, error)
	watchStalls          func(work string) func()
	pasteExchange        paste.Exchange
	workspace            *work.Space
	nudge                string
	speedDial            speedDial
	draftStash           *stash.Store
	display              displayState
	views                painter.Views
	runMode              runMode
	commands             slash.Registry
	completer            *trigger.Completer
	question             questionState
	isDiscardingPaste    bool
	transition           cycle.Transition
	queuedTurn           turn.Queue
	wasQueueShown        bool
	queueRevealAt        time.Time
	currentTurn          Turn
	undo                 undoState
	startedAt            time.Time
	quietSince           time.Time
	resyncThreshold      time.Duration
	keyboard             *os.File
	termination          terminationState
	hostCommand          hostCommandState
	externalEdit         externalEditState
	keypresses           *interaction.Keyboard
	restoreTTY           func()
	now                  func() time.Time
}

type Turn struct {
	*turn.Stream

	painter     *painter.Picasso
	heldNotices []agent.Event
}

type TurnEvent = turn.Event

const historyLimit = 1000

func (self *App) openHistory(path string) *edit.History {
	history := edit.NewHistory(path, historyLimit)
	history.ShareWhen(func() bool {
		return self.experimental.IsEnabled(experimental.SharedHistory)
	})
	return history
}

func (self *App) begin(message string, presentOpening func()) cycle.Transition {
	self.initialiseAccess()

	history := self.openHistory(location.GetHistoryPath())
	inputLine := edit.NewInput(history)
	self.inputLine = inputLine

	if self.runMode.isPrinting {
		presentOpening()
		self.print(history, message)
		return self.transition
	}

	if err := self.claimTTY(); err != nil {
		presentOpening()
		self.plainly(history, message)
		return self.transition
	}

	restoreTitle := self.terminal.Begin(self.mode.Current())
	restoreCursor := self.screen.BeginEditing()
	closeQuestions := func() {}
	if self.question.broker != nil {
		closeQuestions = self.question.broker.Open()
	}
	defer closeQuestions()

	restoreTerminal := func() {
		if self.isTransitionRequested() {
			self.screen.ReportProgress(false)
			restoreCursor()
			restoreTitle()
			self.takeBackTTY()
			return
		}
		restoreTerminalState(
			self.screen,
			self.recorder.IsPersisted(),
			restoreCursor,
			restoreTitle,
			self.takeBackTTY,
		)
	}

	defer restoreTerminal()
	stopListening := tty.RestoreOnSignal(restoreTerminal)
	defer stopListening()
	defer self.dropPendingInput()

	self.show(inputLine)
	if len(self.pendingNotices.items) > 0 {
		self.refreshPendingMessages()
	}
	presentOpening()
	self.screen.ObserveCursorRow(tty.CursorRow(self.getKeyboard(), os.Stdout))

	self.keypresses = interaction.NewKeyboard(self.getKeyboard())
	defer func() { self.keypresses = nil }()
	defer self.keypresses.Release()

	self.acceptInitialInput(inputLine, history, message)
	if self.isTransitionRequested() {
		return self.transition
	}

	interaction.Run(self.keypresses, self.nextRefresh, interaction.Handler{
		GetTurnEvents: func() <-chan turn.Event { return self.currentTurn.Events() },
		OnKey:         func(keypress key.Key) bool { return self.handleKeypressAndShowInput(inputLine, history, keypress) },
		OnTurn:        self.takeTurn,
		OnTurnFinished: func() bool {
			self.finish()
			return !self.isTransitionRequested()
		},
		OnResize:          self.redraw,
		OnBeat:            self.screen.RefreshProgress,
		Changes:           self.configObserver.Changes(),
		OnChange:          self.reloadConfig,
		TaskChanges:       self.taskChanges(),
		TaskActivity:      self.taskActivity(),
		OnTasksChanged:    self.tasksChanged,
		OnTaskActivity:    self.taskActivityChanged,
		SubagentEvents:    self.subagentEvents(),
		SubagentActivity:  self.subagentActivity(),
		OnSubagentEvent:   self.subagentEvent,
		ForwardChanges:    self.forwardChanges(),
		OnForwardChange:   self.holdForwardChange,
		QuestionChanges:   self.questionChanges(),
		OnQuestionChange:  self.onQuestionChange,
		TriggerChanges:    self.triggerChanges(),
		OnTriggerChange:   self.receiveTriggerChange,
		HostCommands:      self.hostCommandOutcomes(),
		OnHostCommand:     self.hostCommandEnded,
		EditorOutcomes:    self.editorOutcomes(),
		OnEditorEnded:     self.editorEnded,
		CurrencyRefreshes: self.currencyRefreshes(),
		OnCurrencyRefresh: self.currencyRefreshed,
		OnDraw:            func() { self.drawAfterEvent(inputLine) },
		Present:           self.screen.Sync,
		Watch:             self.watchStalls,
	})
	self.endHostCommand()
	self.endEditing()

	return self.transition
}

func (self *App) claimTTY() error {
	restore, err := tty.Raw(self.getKeyboard(), os.Stdout)
	if err != nil {
		return err
	}
	self.restoreTTY = restore
	self.screen.WriteEscape(key.Enable)
	return nil
}

func (self *App) takeBackTTY() {
	if self.restoreTTY != nil {
		_, _ = io.WriteString(os.Stdout, key.Disable)
		self.restoreTTY()
		self.restoreTTY = nil
	}
}

func (self *App) drawAfterEvent(inputLine *edit.Input) {
	self.deliverChildCompletions()
	self.announceUnseenQuestion(self.getNow())
	self.showStorageWarnings()
	self.show(inputLine)
}

func (self *App) acceptInitialInput(inputLine *edit.Input, history *edit.History, message string) {
	if message == "" {
		return
	}

	history.Add(message)
	if self.handleCommand(message) == dispatch.Proceed {
		if dispatch.LiteralSlash(message) {
			message = strings.TrimSpace(message)
		}
		self.start(message)
		return
	}

	self.show(inputLine)
}

func restoreTerminalState(screen *output.Screen, isPersisted bool, restorers ...func()) {
	screen.Release(isPersisted)
	for _, restore := range restorers {
		restore()
	}
}

func (self *App) handleKeypressAndShowInput(inputLine *edit.Input, history *edit.History, keypress key.Key) bool {
	if self.terminal.ObserveFocus(keypress.Code) {
		self.observeQuestionFocus(self.getNow())
		return true
	}

	return inputLine.Dispatch(keypress, func() bool { return self.dispatchKeypress(inputLine, history, keypress) })
}

func (self *App) dispatchKeypress(inputLine *edit.Input, history *edit.History, keypress key.Key) bool {
	if isViewKey(keypress) {
		self.cycleView()
		return true
	}

	if self.discardPastedKey(inputLine, keypress) {
		return true
	}

	if self.handleDialogShortcut(inputLine, keypress) {
		self.screen.Sync(func() { self.show(inputLine) })
		return true
	}

	if self.dialog != nil {
		if isRedrawKey(keypress) {
			self.redraw()
			return true
		}
		self.screen.Sync(func() {
			if self.dialog.Apply(keypress) {
				self.dialog = nil
				self.screen.CloseModal()
			}
			self.show(inputLine)
		})
		return true
	}

	if isRedrawKey(keypress) && !inputLine.IsPasting() {
		self.feedback.Dismiss()
		isRedrawTimingEnabled := self.experimental.IsEnabled(experimental.RedrawTimingFeedback)
		var startedAt time.Time
		if isRedrawTimingEnabled {
			startedAt = self.getNow()
		}
		self.redraw()
		if isRedrawTimingEnabled && self.feedback.IsEmpty() && !self.isAwaitingAnswer() {
			self.showFeedback(feedback.Command, feedback.Message{
				Text:         fmt.Sprintf(tr.RedrawTime, redrawElapsed(self.getNow().Sub(startedAt))),
				Status:       agent.InfoStatus,
				DismissAfter: redrawFeedbackDuration,
			})
			self.show(inputLine)
		}
		return true
	}

	if self.isAwaitingAnswer() && !inputLine.IsPasting() {
		self.screen.Sync(func() {
			self.answerQuestion(keypress)
			self.show(inputLine)
		})
		return true
	}

	if self.isEditorAwaited() {
		self.screen.Sync(func() {
			self.applyWhileEditing(keypress)
			self.show(inputLine)
		})
		return true
	}

	if keypress.Code == key.Clipboard {
		if self.receivePaste(inputLine, keypress.Clipboard) {
			self.screen.Sync(func() { self.show(inputLine) })
		}

		return true
	}

	shouldContinue := true
	self.screen.Sync(func() {
		shouldContinue = self.apply(inputLine, history, keypress)
		if shouldContinue {
			self.show(inputLine)
		}
	})
	return shouldContinue
}

func (self *App) discardPastedKey(inputLine *edit.Input, keypress key.Key) bool {
	switch {
	case self.isDiscardingPaste:
		self.isDiscardingPaste = keypress.Code != key.PasteEnd
		return true
	case keypress.Code == key.PasteStart && (self.dialog != nil || self.isAwaitingAnswer()) && !inputLine.IsPasting():
		self.isDiscardingPaste = true
		return true
	default:
		return false
	}
}

func (self *App) answerQuestion(keypress key.Key) {
	if self.question.isHandingOff {
		return
	}

	request := self.question.request
	options := len(request.Question.Options)

	switch {
	case keypress.IsCancel():
		request.Cancel()
	case keypress.Code == key.Enter:
		request.Choose(self.question.cursor)
	case keypress.Code == key.Up:
		self.question.scroll++
		return
	case keypress.Code == key.Down:
		self.question.scroll = max(self.question.scroll-1, 0)
		return
	case keypress.Code == key.Left:
		self.question.cursor = (self.question.cursor + options - 1) % max(options, 1)
		return
	case keypress.Code == key.Right:
		self.question.cursor = (self.question.cursor + 1) % max(options, 1)
		return
	case keypress.Code == key.Rune && keypress.Value == '\t':
		self.question.cursor = (self.question.cursor + 1) % max(options, 1)
		return
	case keypress.Code == key.Rune && !keypress.Mod.Has(key.Ctrl) && !keypress.Mod.Has(key.Alt):
		index := request.Question.IndexForKey(unicode.ToLower(keypress.Value))
		if index < 0 {
			return
		}
		request.Choose(index)
	default:
		return
	}

	self.onQuestionChange()
}

func (self *App) apply(inputLine *edit.Input, history *edit.History, keypress key.Key) bool {
	if keypress.Code == key.FocusIn || keypress.Code == key.FocusOut {
		return true
	}

	if !inputLine.IsPasting() && keypress.IsStop() && self.feedback.Dismiss() {
		return true
	}

	if self.applyUndo(inputLine, keypress) {
		return true
	}

	previousText := inputLine.Text()
	if self.speedDial.Apply(inputLine, keypress) || self.applyToCompleter(inputLine, keypress) {
		if inputLine.Text() != previousText {
			self.feedback.Dismiss()
		}
		return true
	}

	action := inputLine.Apply(keypress, self.currentTurn.Running() || self.isHostCommandUnderway())
	if inputLine.Text() != previousText {
		self.speedDial.stop()
		self.feedback.Dismiss()
		self.completeTyped(inputLine, keypress)
	}
	switch action {
	case edit.AcceptInput, edit.AlternateAcceptInput:
		self.acceptKeypress(inputLine, history, action)

	case edit.ContinueTurn:
		self.continueOrFlush(inputLine, history)

	case edit.CancelTurn:
		if self.stopHostCommand() {
			break
		}
		self.cancelTurn(stopKeyCause(keypress))

	case edit.QuitSession:
		return false

	case edit.ToggleWrite:
		self.toggleCap(caps.Write)

	case edit.ToggleShell:
		self.toggleCap(caps.Shell)

	case edit.ToggleSubagents:
		self.toggleCap(caps.Subagents)

	case edit.ToggleNetwork:
		self.toggleCap(caps.Network)

	case edit.ToggleGit:
		self.toggleCap(caps.Git)

	case edit.ToggleLookup:
		self.toggleCap(caps.Lookup)

	case edit.ToggleToolGroup:
		self.toggleToolGroup(inputLine.ToolGroup())

	case edit.EditDraft:
		self.editDraft()

	case edit.ReplyToAnswer:
		self.replyToLastAnswer()

	case edit.StashInput:
		self.stashDraft(inputLine)

	case edit.PopStash:
		self.popStash(inputLine, true)

	case edit.DrawInput:
	}

	return !self.isTransitionRequested() || self.currentTurn.Running()
}

func (self *App) stashDraft(inputLine *edit.Input) {
	if inputLine.Text() == "" {
		self.popStash(inputLine, false)
		return
	}

	if _, err := self.getDraftStash().Push(inputLine.Text()); err != nil {
		self.showFeedback(feedback.Command, feedback.Message{
			Text:   fmt.Sprintf(tr.StashFailure, err.Error()),
			Status: agent.ErrorStatus,
		})
		return
	}

	self.clearDraftState()
	inputLine.Reset()
}

func (self *App) popStash(inputLine *edit.Input, doesReportEmpty bool) {
	restoredDraft, _, isFound, err := self.getDraftStash().Exchange(inputLine.Text())
	if err != nil {
		self.showFeedback(feedback.Command, feedback.Message{
			Text:   fmt.Sprintf(tr.StashRestoreFailure, err.Error()),
			Status: agent.ErrorStatus,
		})
		return
	}
	if !isFound {
		if doesReportEmpty {
			self.showFeedback(feedback.Command, feedback.Message{
				Text:   tr.StashEmpty,
				Status: agent.InfoStatus,
			})
		}
		return
	}

	self.clearDraftState()
	inputLine.SetText(restoredDraft)
}

func (self *App) clearDraftState() {
	self.feedback.Dismiss()
	self.speedDial.stop()
	if self.completer != nil {
		self.completer.Close()
	}
}

func (self *App) getDraftStash() *stash.Store {
	if self.draftStash == nil {
		self.draftStash = stash.NewMemory()
	}
	return self.draftStash
}

func (self *App) stashCount() int {
	if self.draftStash == nil {
		return 0
	}
	return self.draftStash.Count()
}

func (self *App) receivePaste(inputLine *edit.Input, report *key.ClipboardReport) bool {
	result := self.pasteExchange.Receive(report)

	switch result.Kind {
	case paste.Requested:
		self.screen.WriteEscape(result.Sequence)

	case paste.Text:
		self.feedback.Dismiss()
		inputLine.InsertPasted(result.Text)

		return true

	case paste.Image:
		return self.pasteImage(inputLine, result)

	case paste.Failed:
		self.showPasteFailure(result.Message)

		return true

	case paste.Ignored:
	}

	return false
}

func (self *App) pasteImage(inputLine *edit.Input, result paste.Result) bool {
	if self.savePastedImage == nil {
		return false
	}

	path, err := self.savePastedImage(result.MediaType, result.Data)
	if err != nil {
		self.showPasteFailure(err.Error())

		return true
	}

	self.feedback.Dismiss()
	inputLine.Insert(path)
	if !isWhitespaceAtCursor(inputLine) {
		inputLine.Insert(" ")
	}

	return true
}

func isWhitespaceAtCursor(inputLine *edit.Input) bool {
	runes := inputLine.Runes()
	cursor := inputLine.Cursor()

	return cursor < len(runes) && unicode.IsSpace(runes[cursor])
}

func (self *App) showPasteFailure(message string) {
	self.showFeedback(feedback.Command, feedback.Message{
		Text:   fmt.Sprintf(tr.PasteFailure, message),
		Status: agent.ErrorStatus,
	})
}

func (self *App) isTransitionRequested() bool {
	return self.transition.Kind != cycle.Quit
}

func (self *App) requestTransition(transition cycle.Transition) error {
	self.transition = transition
	if self.currentTurn.Running() {
		self.interruptTurn(interrupt.SessionClose)
	}
	return nil
}

func (self *App) handleCommand(message string) dispatch.Result {
	self.feedback.Clear(feedback.Command)
	command, _, _ := strings.Cut(strings.TrimSpace(message), " ")
	result, failure := dispatch.Handle(self.commands, dispatch.Actions{
		EmitEvent:  self.emitCommandEvent,
		SendPrompt: self.sendCommandPrompt,
		ShowDialog: func(content overlay.Content) { self.openDialog(content, command) },
		ShowFeedback: func(text string, status agent.Status) {
			self.showFeedback(feedback.Command, feedback.Message{Text: text, Status: status})
		},
		ShowIndentedFeedback: func(text string, status agent.Status, continuationIndent int) {
			self.showFeedback(feedback.Command, feedback.Message{
				Text: text, Status: status, ContinuationIndent: continuationIndent,
			})
		},
		ShowListingFeedback: func(text string, status agent.Status) {
			self.showFeedback(feedback.Command, feedback.Message{Text: text, Status: status, IsListing: true})
		},
		ShowPlainFeedback: func(text string) {
			self.showFeedback(feedback.Command, feedback.Message{Text: text, HasOwnStyle: true})
		},
		ShowPlainIndentedFeedback: func(text string, continuationIndent int) {
			self.showFeedback(feedback.Command, feedback.Message{
				Text: text, HasOwnStyle: true, ContinuationIndent: continuationIndent,
			})
		},
		ShowPlainListingFeedback: func(text string) {
			self.showFeedback(feedback.Command, feedback.Message{Text: text, HasOwnStyle: true, IsListing: true})
		},
	}, message)
	if failure != "" {
		self.showFeedback(feedback.Command, feedback.Message{Text: failure, Status: agent.ErrorStatus})
	}
	return result
}

func (self *App) emitCommandEvent(event agent.Event) {
	switch event.Kind {
	case portgrant.ForwardChange:
		self.queueAccessChange(event)
	case pathgrant.Change:
		self.queuePathGrantChange(event)
		self.finishAccessChange()
	case agent.StartupEvent, agent.UserMessageEvent, agent.SilentTurnEvent, agent.PrefixRewriteEvent,
		agent.CacheRebuildEvent, agent.ModelReasoningEvent, agent.ModelMessageEvent,
		agent.ToolCallRequestEvent, agent.ToolCallResultEvent, agent.StateChangeEvent,
		agent.InterruptionEvent, agent.RetryingEvent, agent.FailureEvent:
		self.notify(event)
	default:
		self.notify(event)
	}
}

func (self *App) queueAccessChange(event agent.Event) {
	self.pendingNotices.add(event)
	self.finishAccessChange()
}

func (self *App) finishAccessChange() {
	if self.currentTurn.Running() {
		self.queuedTurn.MarkAccessChange()
		self.interruptTurn(interrupt.AccessChange)
		return
	}
	self.refreshPendingMessages()
}

func (self *App) holdNotice(event agent.Event, doesWake bool) bool {
	notices, areSaid := painter.HarnessNotices(event)
	if !areSaid {
		return false
	}

	if self.currentTurn.Note(agent.Note{Kind: painter.HarnessNoteKind(event.Kind), Text: strings.Join(notices, noticeSeparator)}) {
		self.notify(event)
		return false
	}

	self.pendingNotices.items = append(self.pendingNotices.items, pendingMessage{state: event, doesWake: doesWake})
	if !self.currentTurn.Running() {
		self.refreshPendingMessages()
	}

	return true
}

func (self *App) wake() {
	if self.currentTurn.Running() {
		return
	}
	if self.currentTurn.Cancelled() {
		if !self.hasAnnouncedWake && !self.terminal.IsFocused() && self.onPendingWake != nil {
			self.hasAnnouncedWake = true
			self.onPendingWake()
		}
		return
	}
	self.startTurn()
}

func (self *App) queuePathGrantChange(event agent.Event) {
	if index, isPending := self.pendingPathGrantChange(event.Name); isPending {
		self.takeBackPathGrantChange(index, event.Name)

		if self.pathGrants.IsTold(event.Name) {
			return
		}
	}

	if _, isShown := pathgrant.Notice(event); !isShown {
		return
	}
	self.pendingNotices.add(event)
}

func (self *App) pendingPathGrantChange(path string) (int, bool) {
	for index, item := range self.pendingNotices.items {
		if item.state.Kind == pathgrant.Change && item.state.Name == path {
			return index, true
		}
	}

	return 0, false
}

func (self *App) takeBackPathGrantChange(index int, path string) {
	self.pendingNotices.takeBack(index)

	grants := self.pathGrants.GetCurrent()
	for other := range self.pendingNotices.items {
		item := &self.pendingNotices.items[other]
		if item.state.Kind != pathgrant.Change {
			continue
		}
		item.state = pathgrant.WithGrantOf(item.state, path, grants)
	}
}

func (self *App) sendCommandPrompt(message string) {
	self.submitMessage(message)
}

func (self *App) submitMessage(message string) {
	if self.currentTurn.Interject(message) {
		if self.currentTurn.Cancelled() {
			self.queuedTurn.Replace("")
		}
		return
	}
	if queuedMessage, hasQueued := self.currentTurn.TakeInterjections(); hasQueued {
		if message != "" {
			queuedMessage += agent.InterjectionSeparator + message
		}
		message = queuedMessage
	}
	self.start(message)
}

func (self *App) acceptKeypress(inputLine *edit.Input, history *edit.History, action edit.Action) {
	wasRunning := self.currentTurn.Running()
	wasSubmitted := self.acceptInput(inputLine, history)
	if !wasRunning || !wasSubmitted || self.currentTurn.Cancelled() {
		return
	}

	shouldInterrupt := self.experimental.IsEnabled(experimental.EnterInterrupts)
	if action == edit.AlternateAcceptInput {
		shouldInterrupt = !shouldInterrupt
	}
	if shouldInterrupt {
		self.interruptTurn(interrupt.Replacement)
	}
}

func (self *App) acceptInput(inputLine *edit.Input, history *edit.History) bool {
	rawMessage := inputLine.Text()
	message := strings.TrimSpace(rawMessage)
	switch self.handleCommand(rawMessage) {
	case dispatch.Handled:
		history.Add(message)
		inputLine.Reset()
		return false
	case dispatch.PromptSent:
		history.Add(message)
		inputLine.Reset()
		return true
	case dispatch.Proceed:
		self.submitInput(inputLine, history, message)
		return true
	case dispatch.Rejected:
	}
	return false
}

func (self *App) submitInput(inputLine *edit.Input, history *edit.History, message string) {
	if rawMessage := inputLine.Text(); dispatch.LiteralSlash(rawMessage) {
		history.Add(rawMessage)
	} else {
		history.Add(message)
	}
	inputLine.Reset()

	if message == "" {
		return
	}

	self.submitMessage(message)
}

func (self *App) sendInput(inputLine *edit.Input, history *edit.History, message string) {
	history.Add(message)
	inputLine.Reset()

	if message == "" {
		return
	}

	self.start(message)
}

func (self *App) continueOrFlush(inputLine *edit.Input, history *edit.History) {
	if self.currentTurn.HasInterjections() {
		if self.currentTurn.Running() {
			self.interruptTurn(interrupt.Replacement)
		} else if message, hasQueued := self.currentTurn.TakeInterjections(); hasQueued {
			self.start(message)
		}
		return
	}

	if self.currentTurn.Running() {
		return
	}

	if self.hasUntoldPendingNotices() {
		self.startTurn()
		return
	}

	self.sendInput(inputLine, history, self.nudge)
}

func (self *App) hasUntoldPendingNotices() bool {
	return len(self.pendingNotices.items) > 0
}

func (self *App) toggleCap(whichCaps caps.Set) {
	if self.mode.IsUnconfined() && caps.Unconfined().Has(whichCaps) {
		return
	}

	self.mode.Toggle(whichCaps)
	self.terminal.SetMode(self.mode.Current())

	isWithdrawn := !self.mode.Current().Has(whichCaps)
	self.queueModeChange(whichCaps.Flag(), whichCaps)

	if isWithdrawn {
		self.stopTasksLosingAccess(whichCaps)
		self.stopChildrenLosing(whichCaps)
	}

	self.interruptForAccessChange()
}

func (self *App) unconfine() {
	grantedCaps := self.mode.Unconfine()
	for _, flag := range grantedCaps.Flags() {
		self.queueModeChange(string(flag), 0)
	}
}

func (self *App) toggleToolGroup(flag string) {
	if !self.mode.ToggleGroup(flag) {
		return
	}

	self.queueModeChange(flag, 0)
	if !self.mode.Allows(flag) {
		self.stopTasksInGroup(flag)
	}
	self.interruptForAccessChange()
}

func (self *App) interruptForAccessChange() {
	if self.currentTurn.Running() {
		self.queuedTurn.MarkAccessChange()
		self.interruptTurn(interrupt.AccessChange)
	}
}

func (self *App) queueModeChange(flag string, stoppedWorkCaps caps.Set) {
	if i, isPending := self.pendingModeChange(flag, stoppedWorkCaps); isPending {
		self.takeBackModeChange(i, flag)
	} else {
		self.showModeChange(flag)
	}
}

func (self *App) pendingModeChange(flag string, stoppedWorkCaps caps.Set) (int, bool) {
	for index, item := range slices.Backward(self.pendingNotices.items) {
		if item.state.Kind != caps.ModeChange || item.state.Name != flag {
			continue
		}

		isTakebackPreventedByStoppedWork := stoppedWorkCaps != 0 &&
			self.pendingNotices.hasStoppedWorkAfter(index, stoppedWorkCaps)
		return index, !isTakebackPreventedByStoppedWork
	}

	return 0, false
}

func (self *App) showModeChange(flag string) {
	self.pendingNotices.add(self.mode.Event(flag))

	if !self.currentTurn.Running() {
		self.refreshPendingMessages()
	}
}

func (self *App) takeBackModeChange(index int, flag string) {
	self.pendingNotices.takeBack(index)

	for other := index; other < len(self.pendingNotices.items); other++ {
		item := &self.pendingNotices.items[other]
		if item.state.Kind != caps.ModeChange {
			continue
		}
		item.state = caps.ModeWithoutFlag(item.state, flag)
	}

	if self.currentTurn.Running() {
		self.redraw()
		return
	}

	self.refreshPendingMessages()
}

func (self *App) refreshPendingMessages() {
	messages := self.pendingNotices.drawnNotices(self.noticeDrawing(), self.views.Shows)
	if len(messages) == 0 && (len(self.pendingNotices.items) == 0 || self.views.IsRestricted()) {
		handle := self.pendingNotices.block
		self.pendingNotices.renderer = nil
		self.pendingNotices.block = nil

		if handle != nil && !self.screen.DiscardBlock(handle) {
			self.redraw()
		}
		return
	}

	if self.pendingNotices.renderer == nil {
		self.pendingNotices.renderer = painter.NewPendingMessages(
			messages,
			self.screen.IsTerminal(),
			self.screen.LinkRoots().WithoutScratch(),
		)
		self.pendingNotices.block = self.screen.OpenPanel(self.pendingNotices.renderer)
		return
	}

	self.pendingNotices.renderer.Replace(messages)
	if !self.screen.RefreshBlock(self.pendingNotices.block) {
		self.pendingNotices.renderer = nil
		self.pendingNotices.block = nil
		self.redraw()
	}
}

func (self *App) initialiseAccess() {
	if self.settledCaps != 0 {
		return
	}
	self.settledCaps = self.mode.Current()
	self.recordModeEvent(self.mode.Event(""))
	for _, event := range self.openingEvents {
		self.storeEvent(event)
	}
	self.openingEvents = nil
}

func (self *App) settleAccess() {
	if self.settledCaps == 0 {
		self.initialiseAccess()
	}

	self.settlePendingInput()
	self.settledCaps = self.mode.Current()
}

func (self *App) settlePendingInput() {
	self.settledNotes = append(self.settledNotes, self.pendingNotices.modelNotes()...)
	self.markAccessTold()

	wasShown := self.pendingNotices.block != nil
	for _, item := range self.pendingNotices.items {
		if item.state.Kind == "" {
			continue
		}
		self.metrics.Record(item.state)
		self.recordedEvents = append(self.recordedEvents, item.state)
		self.storeEvent(item.state)
		if !wasShown {
			self.noticePainter().DrawEvent(item.state)
		}
	}

	if self.pendingNotices.block != nil {
		self.pendingNotices.renderer.MarkSent()
		self.screen.RefreshBlock(self.pendingNotices.block)
		self.screen.SealBlock(self.pendingNotices.block)
	}
	self.pendingNotices = pendingNotices{}
}

func (self *App) dropPendingInput() {
	if self.pendingNotices.block != nil {
		self.screen.DiscardBlock(self.pendingNotices.block)
	}
	self.pendingNotices = pendingNotices{}
}

func (self *App) recordModeEvent(event agent.Event) {
	self.storeEvent(event)
}

func isViewKey(keypress key.Key) bool {
	return keypress.Code == key.Rune && keypress.Value == ',' && keypress.Mod == key.Ctrl
}

func (self *App) cycleView() {
	self.views.Cycle()
	self.redraw()
}

func (self *App) isViewCycled() bool {
	return !self.views.IsDefault()
}

func isRedrawKey(keypress key.Key) bool {
	return keypress.Code == key.Rune && keypress.Value == 'l' && keypress.Mod == key.Ctrl
}

func redrawElapsed(elapsedTime time.Duration) string {
	if elapsedTime < time.Second {
		return fmt.Sprintf("%dms", elapsedTime.Round(time.Millisecond).Milliseconds())
	}

	return util.CompactDuration(elapsedTime)
}

func stopKeyCause(keypress key.Key) interrupt.Cause {
	if keypress.Code == key.Escape {
		return interrupt.Escape
	}

	return interrupt.ControlD
}

func (self *App) holdsStoppedQueue() bool {
	return self.currentTurn.Cancelled() && self.interruptionCause() == interrupt.ControlZ && !self.queuedTurn.Peek().Replacement
}

func (self *App) keepsStoppedQueue() bool {
	cause := self.interruptionCause()

	return self.holdsStoppedQueue() || self.currentTurn.Cancelled() && (cause == interrupt.Escape || cause == interrupt.ControlD)
}

func (self *App) cancelTurn(cause interrupt.Cause) {
	if self.currentTurn.Cancelled() {
		self.queuedTurn.Drop()
	}

	self.interruptTurn(cause)
}

func (self *App) interruptTurn(cause interrupt.Cause) {
	self.currentTurn.Interrupt(interrupt.Because(cause))
}

func (self *App) show(inputLine *edit.Input) {
	if inputLine.IsPasting() {
		return
	}

	now := self.getNow()
	self.feedback.ClearExpired(now)
	if self.dialog != nil {
		self.dialog.Refresh(now)
		self.screen.Sync(func() {
			self.showInput(inputLine)
			self.screen.ShowModal(self.dialog.Overlay(self.screen.ModalSize()))
		})
		return
	}
	self.showInput(inputLine)
}

func (self *App) showInput(inputLine *edit.Input) {
	self.syncCompleter(inputLine)

	columns := self.screen.Columns()
	frame := inputLine.Frame(columns)
	tabWidth := input.FeedbackContentWidth(columns)
	self.updateQueueReveal()
	queue := self.queue(tabWidth)
	topWidth := columns
	if !self.feedback.IsEmpty() || len(queue.Rows) > 0 {
		topWidth = input.FeedbackRuleWidth(columns)
	}

	var overrides segment.Layout
	if self.isAwaitingAnswer() {
		overrides = segment.Layout{
			segment.TopCenter: {segment.Instance{
				Segment: segment.Text(painter.QuestionHead(
					self.question.request.Question,
					self.answerCountdown(self.getNow()),
				)),
				Priority: segment.Important,
			}},
		}
	} else if hint := self.undoHint(columns); hint != "" {
		overrides = segment.Layout{
			segment.TopCenter: {segment.Instance{
				Segment:  segment.Text(style.Change(hint)),
				Priority: segment.Important,
			}},
		}
	}

	block := input.Block{
		Top: self.renderRuler(
			frame, topWidth,
			segment.TopLeft, segment.TopCenter, segment.TopRight, overrides,
		),
		Input: frame,
		Bottom: self.renderRuler(
			frame, columns,
			segment.BottomLeft, segment.BottomCenter, segment.BottomRight, nil,
		),
		Activity:       append(self.hostCommandRows(columns), self.editingRows(columns)...),
		QueuedMessages: queue.Rows,
		QueueHint:      queue.Hint,
		IsQueueSending: queue.IsSending,
		Feedback:       self.feedback.Render(tabWidth, self.getNow()),
		Question:       self.questionRows(columns),
		Rule:           self.ruleStyle(),
	}
	block.Dropdown = self.dropdownRows(block, columns)

	rows, cursorRow, cursorColumn := block.Rows(columns)

	if self.isAwaitingAnswer() {
		firstQuestionRow := cursorRow - (len(block.Question) - 1)
		question := self.question.request.Question
		yieldingOffset, yieldingRows := painter.QuestionYieldingRows(question, columns)
		pins := output.Pins{
			Head:          firstQuestionRow + painter.QuestionPinnedRows(question, columns),
			Tail:          len(rows) - cursorRow + 1,
			YieldingStart: firstQuestionRow + yieldingOffset,
			YieldingRows:  yieldingRows,
		}
		self.question.scroll = self.screen.InertFooter(rows, cursorRow, pins, self.question.scroll)
		return
	}

	if self.isDraftEditedElsewhere() {
		self.screen.InertFooter(rows, cursorRow, output.Pins{}, 0)
		return
	}

	self.screen.Footer(rows, cursorRow, cursorColumn)
}

func (self *App) isAwaitingAnswer() bool {
	return self.question.request != nil
}

func (self *App) questionRows(columns int) []string {
	request := self.question.request
	if request == nil {
		return nil
	}

	question := self.question.request.Question

	if self.screen == nil {
		return painter.RenderQuestion(question, self.question.cursor, columns, false, link.Roots{})
	}

	return painter.RenderQuestion(
		question,
		self.question.cursor,
		columns,
		self.screen.IsTerminal(),
		self.screen.LinkRoots(),
	)
}

func (self *App) answerCountdown(at time.Time) question.Countdown {
	request := self.question.request
	if request == nil {
		return question.Countdown{}
	}

	countdown, _ := request.Countdown(at)
	return countdown
}

func (self *App) ruleStyle() style.Style {
	switch {
	case self.isAwaitingAnswer():
		return style.Change
	case self.runMode.isYolo && !self.runMode.isSimulated:
		return style.Hazard
	default:
		return style.Rule
	}
}

func (self *App) updateQueueReveal() {
	if !self.currentTurn.HasInterjections() {
		self.queueRevealAt = time.Time{}
		self.wasQueueShown = false
		return
	}
	at := self.getNow()
	switch {
	case self.wasQueueShown, !self.isSendingQueue():
		self.wasQueueShown = true
		self.queueRevealAt = time.Time{}
	case self.queueRevealAt.IsZero():
		self.queueRevealAt = at.Add(queuedNoticeDelay)
	case !at.Before(self.queueRevealAt):
		self.wasQueueShown = true
		self.queueRevealAt = time.Time{}
	}
}

func (self *App) isSendingQueue() bool {
	return self.currentTurn.Running() && self.currentTurn.Cancelled() && !self.keepsStoppedQueue()
}

func (self *App) queue(columns int) painter.Queue {
	var notices []string
	if self.currentTurn.Running() {
		notices = self.pendingNotices.accessNotices()
	}

	messages := self.currentTurn.GetInterjections()
	isSending := self.isSendingQueue()
	if isSending && !self.queueRevealAt.IsZero() && self.getNow().Before(self.queueRevealAt) {
		messages = nil
	}

	return painter.RenderQueue(
		messages,
		notices,
		!isSending,
		columns,
		self.screen.IsTerminal(),
		self.screen.LinkRoots().WithoutScratch(),
	)
}

func (self *App) openDialog(content overlay.Content, origin string) {
	self.dialog = &dialog{Dialog: overlay.New(content), origin: origin}
}

func (self *App) showFeedback(source feedback.Source, message feedback.Message) {
	if self.runMode.isPlain {
		text := message.Text
		if !message.HasOwnStyle {
			text = painter.NoticeStyle(message.Status)(text)
		}
		self.screen.Line(text)
		return
	}

	self.feedback.Show(source, message, self.getNow())
}

func (self *App) renderRuler(
	frame edit.Frame,
	width int,
	left segment.Position,
	center segment.Position,
	right segment.Position,
	overrides segment.Layout,
) input.Ruler {
	return self.display.bar.RenderRuler(
		[3]segment.Position{left, center, right}, getBarContext(frame), width, overrides,
	)
}

func getBarContext(frame edit.Frame) segment.Context {
	return segment.Context{
		HiddenLinesAbove: frame.HiddenLinesAbove,
		HiddenLinesBelow: frame.HiddenLinesBelow,
	}
}

func (self *App) getBarSources() bar.Sources {
	return bar.Sources{
		IsTurnRunning:      self.isTurnRunning,
		IsSessionPersisted: self.isSessionPersisted,
		GetContextUsage:    self.contextUsage,
		GetCacheUsage:      self.cacheUsage,
		GetSessionSpend:    self.sessionSpend,
		GetGrantedCaps:     self.grantedCaps,
		GetGroupStatus:     self.mode.Groups,
		GetPathGrants:      self.getPathGrants,
		GetForwardedRoutes: self.getForwardsRoutes,
		GetApprovals:       self.getApprovals,
		IsPrefixPending:    self.isPrefixPending,
		GetTurnTiming:      self.turnTiming,
		GetTurnCount:       self.turnCount,
		GetRecentTasks:     self.getRecentTasks,
		GetTaskState:       self.getTaskState,
		GetSubagents:       self.getSubagents,
		GetStashCount:      self.stashCount,
		IsViewCycled:       self.isViewCycled,
	}
}

func (self *App) isSessionPersisted() bool {
	return self.recorder != nil && self.recorder.IsPersisted()
}

func (self *App) questionChanges() <-chan struct{} {
	if self.question.broker == nil {
		return nil
	}

	return self.question.broker.Changes()
}

func (self *App) onQuestionChange() {
	view := self.question.broker.View()
	if view.State == question.Handoff {
		if self.question.request != nil && !self.question.isHandingOff {
			self.withdrawQuestionAnnouncement()
			self.question.isHandingOff = true
		}
		return
	}

	request := view.Request
	if request == self.question.request {
		return
	}
	self.withdrawQuestionAnnouncement()
	self.question.isHandingOff = false
	self.question.request = request
	if request == nil {
		if self.currentTurn.painter != nil {
			self.currentTurn.painter.ResumeTiming()
		}
		return
	}

	self.question.cursor = request.Question.DefaultIndex()
	self.question.scroll = 0

	if self.currentTurn.painter != nil {
		self.currentTurn.painter.HoldTiming()
	}

	if !self.terminal.IsFocused() {
		self.announceQuestion()
	}
}

func (self *App) announceQuestion() {
	self.question.isAnnounced = true
	self.question.announceAt = time.Time{}

	if self.onQuestion != nil {
		self.question.withdraw = self.onQuestion(self.question.request.Question)
	}
}

func (self *App) observeQuestionFocus(at time.Time) {
	if self.question.request == nil || self.question.isHandingOff || self.question.isAnnounced {
		return
	}

	if self.terminal.IsFocused() {
		self.question.announceAt = time.Time{}
	} else {
		self.question.announceAt = at.Add(focusLossGrace)
	}
}

func (self *App) announceUnseenQuestion(at time.Time) {
	if self.question.request == nil || self.question.announceAt.IsZero() || at.Before(self.question.announceAt) {
		return
	}

	self.announceQuestion()
}

func (self *App) nextQuestionAnnouncement() time.Time {
	return self.question.announceAt
}

func (self *App) withdrawQuestionAnnouncement() {
	self.question.isAnnounced = false
	self.question.announceAt = time.Time{}
	if self.question.withdraw != nil {
		self.question.withdraw()
		self.question.withdraw = nil
	}
}

func (self *App) forwardChanges() <-chan agent.Event {
	if self.forwards == nil {
		return nil
	}

	return self.forwards.Changes()
}

func (self *App) holdForwardChange(event agent.Event) {
	self.holdNotice(event, false)
}

func (self *App) drainForwardChanges() {
	if self.forwards == nil {
		return
	}

	for {
		select {
		case event := <-self.forwards.Changes():
			self.holdNotice(event, false)
		default:
			return
		}
	}
}

func (self *App) describeTaskCall(snapshot tasks.Snapshot) string {
	event := agent.Event{Name: snapshot.ToolName}
	if snapshot.Invocation != nil {
		event.Arguments = snapshot.Invocation.Arguments
	}
	return call.LabelFor(event, self.agent.Tool, self.workspace).Render()
}

func (self *App) getRecentTasks(endedSince time.Time) []tasks.Snapshot {
	if self.tasks == nil {
		return nil
	}
	return self.tasks.ListRecent(endedSince)
}

func (self *App) getTaskState(name string) tasks.State {
	if self.tasks == nil {
		return ""
	}
	return self.tasks.StateOf(name)
}

func (self *App) hasLiveTasks() bool {
	return self.tasks != nil && self.tasks.HasLive()
}

func (self *App) taskChanges() <-chan struct{} {
	if self.tasks == nil {
		return nil
	}
	return self.tasks.Changes()
}

func (self *App) taskActivity() <-chan struct{} {
	if self.tasks == nil {
		return nil
	}
	return self.tasks.Activity()
}

func (self *App) tasksChanged() {
	if self.tasks == nil {
		return
	}
	for _, conclusion := range self.tasks.Drain() {
		self.taskEnded(conclusion)
	}
	self.recordTaskListing()
	self.recordCurrentTaskResults()
	self.forgetRemovedTaskNotices()
}

func (self *App) taskActivityChanged() {
	self.recordCurrentTaskResults()
}

func (self *App) forgetRemovedTaskNotices() {
	pendingCount := len(self.pendingNotices.items)
	self.pendingNotices.items = slices.DeleteFunc(self.pendingNotices.items, func(item pendingMessage) bool {
		if item.state.Kind != taskrecord.RunEnded {
			return false
		}
		_, err := self.tasks.Status(item.state.Name)
		return err != nil
	})
	if len(self.pendingNotices.items) != pendingCount {
		self.refreshPendingMessages()
	}
}

func (self *App) taskEnded(conclusion tasks.Conclusion) {
	conclusion.Snapshot = self.boundedSnapshot(conclusion.Snapshot)
	if err := self.recordTaskFact(conclusion); err != nil {
		self.notifyFailure(err.Error())
	}
	if conclusion.IsSilent {
		return
	}
	if self.holdNotice(taskrecord.EndedEvent(conclusion), self.tasksDoWake) && self.tasksDoWake {
		self.wake()
	}
}

func (self *App) recordTaskFact(conclusion tasks.Conclusion) error {
	var failures []error
	if len(conclusion.Result.State) > 0 {
		if subject, isKnown := self.agent.Tool(conclusion.Snapshot.ToolName); isKnown && subject.StateKey() != "" {
			stateChange := agent.Event{
				Kind:  agent.StateChangeEvent,
				Name:  subject.StateKey(),
				ID:    conclusion.Snapshot.ID,
				State: conclusion.Result.State,
			}
			if err := self.agent.RestoreState([]agent.Event{stateChange}); err != nil {
				failures = append(failures, fmt.Errorf("the task state could not be restored: %w", err))
			} else {
				failures = append(failures, self.recordUndrawnFact(stateChange))
			}
		}
	}
	failures = append(failures, self.recordUndrawnFact(taskrecord.FinishedEvent(conclusion)))
	return errors.Join(failures...)
}

func (self *App) recordUndrawnFact(event agent.Event) error {
	self.recordedEvents = append(self.recordedEvents, event)
	if self.currentTurn.Running() && self.currentTurn.painter != nil {
		self.currentTurn.painter.CountUndrawnEvent()
	}
	return self.recorder.Event(event)
}

func (self *App) endTasks() error {
	if self.tasks == nil {
		return nil
	}
	self.tasks.Close()
	var failures []error
	for _, conclusion := range self.tasks.Drain() {
		conclusion.Snapshot = self.boundedSnapshot(conclusion.Snapshot)
		failures = append(failures, self.recordTaskFact(conclusion))
	}
	snapshots := self.tasks.Checkpoint()
	failures = append(failures, self.recordTaskSnapshots(snapshots))
	failures = append(failures, self.writeCurrentTaskResults(snapshots))
	return errors.Join(failures...)
}

func (self *App) withinToolOutputLimit(output string) string {
	if self.toolOutputLimit == nil {
		return output
	}

	return truncate.Output(output, self.toolOutputLimit, self.saveOverflow)
}

func (self *App) stopTasksHoldingPath(path string) {
	if self.tasks == nil {
		return
	}

	holds := shell.StoppedByPath(path)
	for _, id := range self.tasks.StopWhere(func(_ string, policy any) bool {
		access, isTask := policy.(taskAccess)
		return isTask && (access.ToolName == "grep" && taskSearchAffected(access.SearchPath, path) ||
			access.ToolName == "bash" && holds(access.Policy))
	}, caps.TaskStopReason(caps.TaskStoppedForPathEvent("", path))) {
		self.showStoppedWork(caps.TaskStoppedForPathEvent(id, path))
	}
}

func taskSearchAffected(searchPath string, revokedPath string) bool {
	if searchPath == "" {
		return true
	}
	revokedPath, err := filepath.EvalSymlinks(revokedPath)
	if err != nil {
		return true
	}
	withinSearch, searchErr := filepath.Rel(searchPath, revokedPath)
	withinRevoked, revokeErr := filepath.Rel(revokedPath, searchPath)
	return searchErr != nil || revokeErr != nil || filepath.IsLocal(withinSearch) || filepath.IsLocal(withinRevoked)
}

func (self *App) stopTasksLosingAccess(withdrawnCaps caps.Set) {
	if self.tasks == nil {
		return
	}

	holds, doesStop := shell.StoppedBy(withdrawnCaps, self.workspace.GetDir())
	for _, id := range self.tasks.StopWhere(func(_ string, policy any) bool {
		access, isTask := policy.(taskAccess)
		return isTask && taskAccessLost(access, withdrawnCaps, holds, doesStop)
	}, caps.TaskStopReason(caps.TaskStopEvent("", withdrawnCaps))) {
		self.showStoppedWork(caps.TaskStopEvent(id, withdrawnCaps))
	}
}

func taskAccessLost(access taskAccess, withdrawnCaps caps.Set, holds func(sandbox.Policy) bool, doesStop bool) bool {
	switch access.ToolName {
	case "bash":
		return doesStop && holds(access.Policy) || withdrawnCaps.Has(caps.Network) && access.IsHostNetwork
	case "grep":
		return withdrawnCaps.Has(caps.Read)
	case "lookup":
		return withdrawnCaps.Has(caps.Lookup)
	}
	return false
}

func (self *App) stopTasksInGroup(group string) {
	if self.tasks == nil {
		return
	}
	for _, id := range self.tasks.StopWhere(func(_ string, policy any) bool {
		access, isTask := policy.(taskAccess)
		return isTask && access.Group == group
	}, caps.TaskStopReason(caps.TaskStoppedForGroupEvent("", group))) {
		self.showStoppedWork(caps.TaskStoppedForGroupEvent(id, group))
	}
}

func (self *App) showStoppedWork(event agent.Event) {
	self.pendingNotices.add(event)

	if !self.currentTurn.Running() {
		self.refreshPendingMessages()
	}
}

func (self *App) isTurnRunning() bool {
	return self.currentTurn.Running()
}

func (self *App) nextBarRefresh(at time.Time) time.Time {
	return self.display.bar.NextRefresh(segment.Phase{At: at, IsRunning: self.isTurnRunning()})
}

func (self *App) nextRefresh(at time.Time) time.Time {
	return schedule.Soonest(
		self.nextBarRefresh(at),
		self.feedback.NextRefresh(at),
		self.nextDialogRefresh(),
		self.nextAnswerRefresh(at),
		self.nextQuestionAnnouncement(),
		self.nextHostCommandRefresh(at),
		self.nextChildDelivery(at),
		self.nextQueueReveal(at),
	)
}

func (self *App) nextQueueReveal(at time.Time) time.Time {
	if self.currentTurn.Cancelled() && at.Before(self.queueRevealAt) && self.currentTurn.HasInterjections() {
		return self.queueRevealAt
	}

	return time.Time{}
}

func (self *App) nextAnswerRefresh(at time.Time) time.Time {
	if self.answerCountdown(at).TimeLeft <= 0 {
		return time.Time{}
	}

	return schedule.NextTick(at, time.Second)
}

func (self *App) reloadConfig(watchFailure error) bool {
	result := self.configObserver.Reload(watchFailure, self.display.bar.GetRegistry())
	switch result.Status {
	case config.ReloadUnchanged:
		return false
	case config.ReloadRecovered:
		self.feedback.Clear(feedback.Config)
		return true
	case config.ReloadFailed:
		self.showFeedback(feedback.Config, feedback.Message{
			Text:   fmt.Sprintf(tr.ReloadFailure, result.Failure.Error()),
			Status: agent.ErrorStatus,
		})
		return true
	case config.ReloadApplied:
		if err := self.commands.ReplaceCommandSet(result.LiveConfig.SnippetCommandSet); err != nil {
			self.showFeedback(feedback.Config, feedback.Message{
				Text:   fmt.Sprintf(tr.SnippetReloadFailure, err.Error()),
				Status: agent.ErrorStatus,
			})
			return true
		}
		isThemeChanged := !self.display.theme.Equal(result.LiveConfig.Theme)
		if isThemeChanged {
			style.ApplyTheme(result.LiveConfig.Theme)
			self.display.theme = result.LiveConfig.Theme
		}
		isViewChanged := self.views.Replace(result.LiveConfig.Views)
		if isThemeChanged || isViewChanged {
			defer self.redraw()
		}
		self.nudge = result.LiveConfig.Nudge
		self.speedDial.Configure(result.LiveConfig.SpeedDial)
		self.editorConfig.ReplaceCommand(result.LiveConfig.EditorCommand)
		self.display.streamingMode = result.LiveConfig.StreamingMode
		self.display.reasoningRendering = result.LiveConfig.ReasoningRendering
		self.screen.SetGrouping(result.LiveConfig.Grouping)
		self.toolOutputLimit.Replace(result.LiveConfig.ToolOutputBytes)
		self.experimental.Replace(result.LiveConfig.Experimental)
		self.resyncThreshold = result.LiveConfig.ResyncThreshold
		if self.tasks != nil {
			configureTaskManager(self.tasks, self.experimental)
		}
		if self.permissions != nil {
			self.permissions.Replace(result.LiveConfig.Permissions)
		}
		self.display.bar.ReplaceLayout(result.LiveConfig.SegmentLayout)
		self.feedback.Clear(feedback.Config)
		self.followCurrency(result.LiveConfig.Currency)
		self.children.reconfigure(result.LiveConfig)
		if len(result.LiveConfig.UnknownSettings) > 0 {
			self.notifyUnknownSettings(result.LiveConfig.UnknownSettings)
			return true
		}
		if self.feedback.Message().Status != agent.ErrorStatus {
			self.showFeedback(feedback.Confirmation, feedback.Message{
				Text:         reloadConfirmation(result.Changes, self.children.reachOf),
				Status:       agent.SuccessStatus,
				DismissAfter: configReloadConfirmationDuration,
			})
		}
	}
	return true
}

func reloadConfirmation(changes []config.SourceChange, reachOf func(string) config.Reach) string {
	rows := make([]string, 0, len(changes)+1)
	rows = append(rows, tr.ReloadConfirmation)

	for _, change := range changes {
		switch {
		case change.IsRemoved && len(change.Settings) > 0:
			rows = append(rows, fmt.Sprintf(tr.RemovedSourceDropping, change.Path, strings.Join(change.Settings, ", ")))
		case change.IsRemoved:
			rows = append(rows, fmt.Sprintf(tr.RemovedSource, change.Path))
		case len(change.Settings) == 0:
			rows = append(rows, fmt.Sprintf(tr.UnchangedSource, change.Path))
		default:
			rows = append(rows, change.Path+": "+strings.Join(change.Settings, ", "))
		}
	}

	return strings.Join(append(rows, reachRows(changes, reachOf)...), "\n")
}

var reachDescriptions = map[config.Reach]string{
	config.ReachNextRun:     tr.NextRunReach,
	config.ReachNextSession: tr.NextSessionReach,
}

func reachRows(changes []config.SourceChange, reachOf func(string) config.Reach) []string {
	settingsByReach := map[config.Reach][]string{}
	isRecorded := map[string]bool{}

	for _, change := range changes {
		for _, setting := range change.Settings {
			reach := reachOf(setting)
			if reach == config.ReachLive || isRecorded[setting] {
				continue
			}
			isRecorded[setting] = true
			settingsByReach[reach] = append(settingsByReach[reach], setting)
		}
	}

	rows := make([]string, 0, len(settingsByReach))

	for _, reach := range []config.Reach{config.ReachNextRun, config.ReachNextSession} {
		settings := settingsByReach[reach]
		if len(settings) == 0 {
			continue
		}

		rows = append(rows, reachDescriptions[reach]+": "+strings.Join(settings, ", "))
	}

	return rows
}

func (self *App) notifyUnknownSettings(reports []string) {
	if len(reports) == 0 {
		return
	}

	self.showFeedback(feedback.UnknownSettings, feedback.Message{
		Text:   tr.UnknownSettings + "\n" + strings.Join(reports, "\n"),
		Status: agent.WarningStatus,
	})
}

func (self *App) turnSummary() session.TurnSummary {
	inputTokens, _ := self.metrics.ContextUsage()
	timing, _ := self.currentTurn.Timing()

	return session.TurnSummary{Took: timing.ModelTurn, InputTokens: inputTokens}
}

func (self *App) turnTiming() turn.Timing {
	if timing, isKnown := self.currentTurn.Timing(); isKnown {
		return timing
	}

	if self.startedAt.IsZero() {
		return turn.Timing{}
	}
	return turn.Timing{UserTurn: time.Since(self.startedAt)}
}

func (self *App) turnCount() int {
	return self.metrics.TurnCount()
}

func (self *App) cacheUsage() (int, int) {
	return self.metrics.CacheUsage()
}

func (self *App) contextUsage() (int, int) {
	return self.metrics.ContextUsage()
}

func (self *App) sessionSpend() (float64, bool) {
	parentSpend, isPriced := self.metrics.Spend()
	childSpend, isChildPriced := self.childSpend()
	return parentSpend + childSpend, isPriced && isChildPriced
}

func (self *App) grantedCaps() caps.Set {
	return self.mode.Current()
}

func (self *App) getPathGrants() []pathgrant.Grant {
	if self.pathGrants == nil {
		return nil
	}
	return self.pathGrants.GetCurrent()
}

func (self *App) getApprovals() []question.RememberedAnswer {
	if self.question.broker == nil {
		return nil
	}
	return self.question.broker.RememberedAnswers()
}

func (self *App) getForwardsRoutes() []portgrant.Route {
	if self.forwards == nil {
		return nil
	}
	return self.forwards.GetRoutes()
}

func (self *App) isPrefixPending() bool {
	return self.inputLine != nil && self.inputLine.IsPrefixPending()
}

func (self *App) getKeyboard() *os.File {
	if self.keyboard == nil {
		return os.Stdin
	}

	return self.keyboard
}

func (self *App) getNow() time.Time {
	if self.now == nil {
		return time.Now()
	}

	return self.now()
}

func (self *App) print(history *edit.History, message string) {
	self.runMode.isPlain = true
	defer func() { self.runMode.isPlain = false }()
	defer self.screen.End()

	terminationSignals := make(chan os.Signal, 1)
	signal.Notify(terminationSignals, os.Interrupt)
	self.termination.signals = terminationSignals
	defer func() {
		signal.Stop(terminationSignals)
		self.termination.signals = nil
	}()

	self.acceptPlainInput(history, message)
}

func (self *App) plainly(history *edit.History, initialMessage string) {
	self.runMode.isPlain = true
	defer func() { self.runMode.isPlain = false }()

	if keyboard := self.getKeyboard(); tty.Is(keyboard) {
		self.acceptTypedLines(history, initialMessage, keyboard)
		return
	}

	self.acceptPlainInput(history, initialMessage)
}

func (self *App) acceptTypedLines(history *edit.History, initialMessage string, source io.Reader) {
	self.acceptPlainInput(history, initialMessage)
	if self.isTransitionRequested() {
		return
	}

	reader := bufio.NewScanner(source)

	for reader.Scan() {
		message := reader.Text()
		if !dispatch.LiteralSlash(message) {
			message = strings.TrimSpace(message)
		}
		self.acceptPlainInput(history, message)
		if self.isTransitionRequested() {
			return
		}
	}

	if err := reader.Err(); err != nil {
		fmt.Fprintln(os.Stderr, style.Error(fmt.Errorf("could not read input: %w", err)))
	}
}

func (self *App) acceptPlainInput(history *edit.History, message string) {
	if message == "" {
		return
	}
	if self.handleCommand(message) == dispatch.Proceed {
		if dispatch.LiteralSlash(message) {
			history.Add(message)
			self.start(strings.TrimSpace(message))
			self.waitForCurrentTurn()
		} else {
			self.ask(history, message)
		}
		return
	}

	history.Add(message)
	self.awaitHostCommand()
	if self.currentTurn.Running() {
		self.waitForCurrentTurn()
	}
}

func (self *App) ask(history *edit.History, message string) {
	history.Add(message)
	self.start(message)
	self.waitForCurrentTurn()
}

func (self *App) waitForCurrentTurn() {
	for self.currentTurn.Running() {
		turnEvents := self.currentTurn.Events()
		isTurnEventsOpen := true
		for isTurnEventsOpen {
			select {
			case event, isOpen := <-turnEvents:
				isTurnEventsOpen = isOpen
				if isOpen {
					self.takeTurn(event)
				}
			case receivedSignal := <-self.termination.signals:
				self.termination.receivedSignal = receivedSignal
				self.interruptTurn(interrupt.SignalInterrupt)
			}
		}
		self.finish()
	}
}

func (self *App) getLastMessage() (string, bool) {
	for _, event := range slices.Backward(self.recordedEvents) {
		if event.Kind == agent.ModelMessageEvent {
			return event.Text, true
		}
	}
	return "", false
}

func (self *App) restore(storedSession *store.Session) {
	self.settledCaps, _ = caps.LastRecordedMode(storedSession.Events)

	if err := self.agent.RestoreState(storedSession.Events); err != nil {
		self.notifyFailure(fmt.Sprintf(tr.StateRestoreFailure, err.Error()))
		return
	}
	if err := self.agent.Load(storedSession.Items); err != nil {
		self.notifyFailure(fmt.Sprintf(tr.ConversationRestoreFailure, err.Error()))
		return
	}

	self.recorder.Resume(len(storedSession.Items))
	if storedSession.HasAbandonedTurn {
		self.agent.AddNotes([]agent.Note{{Kind: agent.InterruptionNote, Text: interruptedSessionNote}})
	}
	self.recordedEvents = append(self.recordedEvents, storedSession.Events...)
	if storedSession.TurnCompletions > 0 {
		self.quietSince = storedSession.TouchedAt
	}

	for _, event := range storedSession.Events {
		self.takeSessionTitle(event)
	}

	self.agent.RestoreCache(storedSession.CacheReading)
	self.metrics.Restore(storedSession.Events, storedSession.Turns)
	self.restoreTasks(storedSession.Events)
	self.restoreChildren(storedSession.Events)

	self.screen.Sync(func() { self.replayFromTop(len(self.recordedEvents)) })
}

func (self *App) newPainter(isRunning bool) *painter.Picasso {
	picasso := painter.New(self.screen, isRunning, self.agent.Tool, self.workspace, self.display.streamingMode)
	if self.introductions == nil {
		self.introductions = painter.NewIntroductions()
	}
	picasso.RememberIntroductionsIn(self.introductions)
	if self.describer == nil {
		self.describer = call.NewDescriber(self.agent.Tool, self.workspace)
	}
	picasso.DescribeCallsWith(self.describer)
	picasso.RenderReasoningAs(self.display.reasoningRendering)
	picasso.LinkToolResults(self.resultLinkSessionName())
	if self.display.pictures.SessionDirectory != "" {
		picasso.DrawPicturesFrom(self.display.pictures)
	}
	picasso.SuggestForkingWith(self.display.modelName)
	picasso.PriceCacheRebuildsAt(self.display.tariff)
	picasso.ReadTogglesFrom(self.experimental)
	picasso.ShowViewsFrom(&self.views)
	return picasso
}

func (self *App) resultLinkSessionName() string {
	if !self.screen.IsTerminal() || self.recorder == nil {
		return ""
	}
	return self.recorder.Name()
}

func (self *App) noticeDrawing() painter.NoticeDrawing {
	return painter.NoticeDrawing{
		Introductions: self.introductions,
		Toggles:       self.experimental,
		SessionName:   self.resultLinkSessionName(),
	}
}

func (self *App) replay() {
	self.replayHistory(len(self.recordedEvents))
}

func (self *App) replayHistory(count int) *painter.Picasso {
	var historyPainter *painter.Picasso
	link.Remembering(func() { historyPainter = self.drawHistory(count) })
	return historyPainter
}

func (self *App) drawHistory(count int) *painter.Picasso {
	var picasso *painter.Picasso
	self.screen.Sync(func() {
		if self.introductions != nil {
			self.introductions.Forget()
		}
		picasso = self.newPainter(self.currentTurn.Running())

		for _, event := range self.recordedEvents[:count] {
			picasso.DrawEvent(event)
		}

		if self.currentTurn.Running() {
			if self.currentTurn.painter == nil {
				self.currentTurn.painter = picasso
			}
			return
		}

		picasso.Close(dynamic.Cancelled)

		self.screen.End()
		self.refreshPendingMessages()
	})
	return picasso
}

func (self *App) redraw() {
	var livePainter *painter.Picasso
	liveEvents := 0
	if self.currentTurn.Running() && self.currentTurn.painter != nil {
		livePainter = self.currentTurn.painter
		liveEvents = livePainter.LiveEventCount()
	}

	history := len(self.recordedEvents) - liveEvents

	link.Remembering(func() { self.redrawWith(livePainter, history) })
}

func (self *App) redrawWith(livePainter *painter.Picasso, history int) {
	self.screen.Sync(func() {
		self.pendingNotices.renderer = nil
		self.pendingNotices.block = nil
		historyPainter := self.replayFromTop(history)
		if livePainter != nil {
			livePainter.Redraw(historyPainter.LastDrawnKind(), self.recordedEvents[history:])
		}
		if self.inputLine != nil {
			self.show(self.inputLine)
		}
	})
}

func (self *App) replayFromTop(history int) *painter.Picasso {
	self.screen.Reset()
	return self.replayHistory(history)
}

func (self *App) startTurn() {
	self.start("")
}

func (self *App) start(message string) {
	self.clearUndoFailure()
	self.hasAnnouncedWake = false
	self.queueReadyChildCompletions()
	userTurnElapsed := self.turnTiming().UserTurn
	wereNoticesPending := self.hasUntoldPendingNotices()
	self.notePassage()
	self.settleAccess()
	self.checkpointTurn(message, wereNoticesPending)
	self.metrics.BeginTurn()

	self.agent.AddNotes(self.prelude())

	self.currentTurn = Turn{
		painter: self.newPainter(true),
		Stream: turn.Start(self.agent, message, turn.Timing{
			UserTurn: userTurnElapsed,
		}, self.titleReminder()),
	}

	self.screen.ReportProgress(true)
}

func (self *App) notePassage() {
	if self.quietSince.IsZero() || self.resyncThreshold == 0 {
		return
	}

	elapsedTime := util.WallClock(self.getNow()).Sub(self.quietSince)
	if elapsedTime < self.resyncThreshold {
		return
	}

	if event, isRecorded := turn.PassageEvent(elapsedTime); isRecorded {
		self.pendingNotices.add(event)
		if self.pendingNotices.block != nil {
			self.refreshPendingMessages()
		}
	}
}

func (self *App) takeSessionTitle(event agent.Event) {
	if sessionTitle, isTitle := agent.TitleFromEvent(event); isTitle {
		self.terminal.SetSessionTitle(sessionTitle)
	}
}

func (self *App) prelude() []agent.Note {
	notes := self.takeSettledNotes()
	notes = append(notes, agent.Note{Kind: agent.TitleNote, Text: self.titleNote()})

	return slices.DeleteFunc(notes, func(note agent.Note) bool { return note.Text == "" })
}

func (self *App) untoldNotes() []agent.Note {
	notes := []agent.Note{{Kind: agent.InterruptionNote, Text: self.interruptionNote()}}
	if untold, isNoted := self.currentTurn.TakeNotes(); isNoted {
		notes = append(notes, untold...)
	}

	return slices.DeleteFunc(notes, func(note agent.Note) bool { return note.Text == "" })
}

func (self *App) accessTellers() access.Group {
	tellers := []access.Teller{self.mode}
	if self.conditions != nil {
		tellers = append(tellers, self.conditions)
	}
	if self.environment != nil {
		tellers = append(tellers, self.environment)
	}
	if self.pathGrants != nil {
		tellers = append(tellers, self.pathGrants)
	}
	if self.forwards != nil {
		tellers = append(tellers, self.forwards)
	}
	return access.NewGroup(tellers...)
}

func (self *App) markAccessTold() {
	self.accessTellers().Inject()
}

func (self *App) titleNote() string {
	if !self.isUntitled() || !self.hasAnswered() {
		return ""
	}

	return untitledSessionNote
}

func (self *App) titleReminder() agent.Reminder {
	if !self.isUntitled() || self.hasAnswered() {
		return agent.Reminder{}
	}

	return agent.Reminder{
		Note: agent.Note{Kind: agent.TitleNote, Text: untitledSessionNote},
		Until: func(event agent.Event) bool {
			return event.Kind == agent.ToolCallRequestEvent && event.Name == title.Name
		},
	}
}

const (
	untitledSessionNote    = "The session is still untitled. Use the " + title.Name + " tool to set a title."
	interruptedSessionNote = "The previous oh process ended unexpectedly. " +
		"Its visible events were preserved, but its unfinished turn's provider state was discarded. " +
		"Read this session's chat.md before continuing."
)

func (self *App) isUntitled() bool {
	if !self.agent.IsToolEnabled(title.Name) {
		return false
	}

	return !slices.ContainsFunc(self.recordedEvents, func(event agent.Event) bool {
		_, isTitled := agent.TitleFromEvent(event)
		return isTitled
	})
}

func (self *App) hasAnswered() bool {
	return slices.ContainsFunc(self.recordedEvents, func(event agent.Event) bool {
		return event.Kind == agent.ModelMessageEvent
	})
}

const noticeSeparator = "\n\n"

func (self *App) takeSettledNotes() []agent.Note {
	notes := self.settledNotes
	self.settledNotes = nil

	return notes
}

func (self *App) recordTaskListing() {
	if self.tasks == nil {
		return
	}
	if err := self.recordTaskSnapshots(self.tasks.Checkpoint()); err != nil {
		self.notifyFailure(err.Error())
	}
}

func (self *App) boundedSnapshot(snapshot tasks.Snapshot) tasks.Snapshot {
	snapshot.Output = self.withinToolOutputLimit(snapshot.Output)
	if self.toolOutputLimit != nil {
		for index := range snapshot.Previous {
			snapshot.Previous[index].Output = truncate.Output(snapshot.Previous[index].Output, self.toolOutputLimit, nil)
		}
	}
	return snapshot
}

func (self *App) recordCurrentTaskResults() {
	if self.tasks == nil {
		return
	}
	if err := self.writeCurrentTaskResults(self.tasks.Checkpoint()); err != nil {
		self.notifyFailure(err.Error())
	}
}

func (self *App) writeCurrentTaskResults(snapshots []tasks.Snapshot) error {
	if self.sessionDirectory == "" {
		return nil
	}
	if self.toolOutputLimit != nil {
		for index := range snapshots {
			snapshots[index].Output = truncate.Output(snapshots[index].Output, self.toolOutputLimit, nil)
			for previous := range snapshots[index].Previous {
				snapshots[index].Previous[previous].Output = truncate.Output(snapshots[index].Previous[previous].Output, self.toolOutputLimit, nil)
			}
		}
	}
	return taskrecord.WriteCurrent(self.sessionDirectory, snapshots)
}

func (self *App) recordTaskSnapshots(listing []tasks.Snapshot) error {
	if len(listing) == 0 && !self.tasksHasRecorded {
		return nil
	}
	if self.toolOutputLimit != nil {
		for index := range listing {
			listing[index].Output = truncate.Output(listing[index].Output, self.toolOutputLimit, nil)
			for previous := range listing[index].Previous {
				listing[index].Previous[previous].Output = truncate.Output(listing[index].Previous[previous].Output, self.toolOutputLimit, nil)
			}
		}
	}
	event := taskrecord.ListingEvent(listing)
	if string(event.State) == self.tasksRecordedListing {
		return nil
	}
	self.tasksRecordedListing = string(event.State)
	self.tasksHasRecorded = true
	return self.recordUndrawnFact(event)
}

func (self *App) restoreTasks(events []agent.Event) {
	snapshots, wasRecorded := taskrecord.LastRecorded(events)
	if !wasRecorded {
		for _, notice := range taskrecord.PendingNotices(events) {
			self.pendingNotices.add(notice)
		}
		return
	}
	self.tasksHasRecorded = true
	self.tasksRecordedListing = string(taskrecord.ListingEvent(snapshots).State)
	if taskNames := self.rememberTasks(events); len(taskNames) > 0 {
		self.pendingNotices.add(taskrecord.EndedWithSessionEvent(taskNames))
	}
	for _, notice := range taskrecord.PendingNotices(events) {
		self.pendingNotices.add(notice)
	}
	self.recordCurrentTaskResults()
}

func (self *App) rememberTasks(events []agent.Event) []string {
	snapshots, wasRecorded := taskrecord.LastRecorded(events)
	if !wasRecorded {
		return nil
	}
	return self.rememberSnapshots(snapshots, events)
}

func (self *App) rememberCarriedTasks(events []agent.Event, stoppedNames []string) []string {
	snapshots, wasRecorded := taskrecord.LastRecorded(events)
	if !wasRecorded {
		return nil
	}
	carriedSnapshots := slices.DeleteFunc(snapshots, func(snapshot tasks.Snapshot) bool {
		return !snapshot.State.IsLive() && !slices.Contains(stoppedNames, snapshot.ID)
	})
	return self.rememberSnapshots(carriedSnapshots, events)
}

func (self *App) rememberSnapshots(snapshots []tasks.Snapshot, events []agent.Event) []string {
	var taskNames []string
	if self.tasks != nil {
		taskNames = self.tasks.Restore(snapshots)
		self.tasks.Reserve(taskrecord.RecordedIDs(events))
		snapshots = self.tasks.List()
	} else {
		for index := range snapshots {
			if snapshots[index].State.IsLive() {
				taskNames = append(taskNames, snapshots[index].ID)
				snapshots[index].State = tasks.Stopped
				snapshots[index].IsRespawning = false
				snapshots[index].Failure = "the task did not carry over into this session"
			}
		}
	}
	if err := self.recordTaskSnapshots(snapshots); err != nil {
		self.notifyFailure(err.Error())
	}
	return taskNames
}

func (self *App) carryOver(forkSource *sessions.ForkSource) {
	events := forkSource.GetEvents()

	recordedGrants, _ := pathgrant.LastRecorded(events)
	for _, grant := range recordedGrants {
		event, err := self.pathGrants.GrantRecorded(grant)
		if pathError, isPathError := errors.AsType[*fs.PathError](err); isPathError {
			err = pathError.Err
		}
		if err != nil {
			self.notifyFailure(fmt.Sprintf(tr.PathGrantCarryFailure, grant.Path, err))
			continue
		}
		self.queuePathGrantChange(event)
	}

	recordedRoutes, _ := portgrant.LastRecordedForwards(events)
	for _, route := range recordedRoutes {
		event, err := self.forwards.ForwardRoute(route)
		if err != nil {
			self.notifyFailure(fmt.Sprintf(tr.PortForwardFailure, route.Port, err))
			continue
		}
		self.pendingNotices.add(event)
	}

	self.carryTasks(events, forkSource.GetName())
	if err := forkSource.CopyStash(self.getDraftStash()); err != nil {
		self.notifyFailure(fmt.Sprintf(tr.StashCarryFailure, err))
	}
}

func (self *App) carryTasks(events []agent.Event, sourceName string) {
	var stoppedNames []string
	var notices []agent.Event
	for _, notice := range taskrecord.PendingNotices(events) {
		var names []string
		if notice.Kind == taskrecord.EndedWithSession && json.Unmarshal(notice.State, &names) == nil {
			stoppedNames = append(stoppedNames, names...)
			continue
		}
		notices = append(notices, notice)
	}
	taskNames := self.rememberCarriedTasks(events, stoppedNames)
	taskNames = append(taskNames, stoppedNames...)
	for _, notice := range notices {
		self.pendingNotices.add(notice)
	}
	if len(taskNames) > 0 {
		slices.Sort(taskNames)
		event := taskrecord.EndedWithSessionEvent(slices.Compact(taskNames))
		event.Name = sourceName
		self.pendingNotices.add(event)
	}
}

func (self *App) interruptionNote() string {
	if !self.currentTurn.Cancelled() {
		return ""
	}

	note := "Turn stopped"
	if reason := self.interruptionReason(); reason != "" {
		note += " because " + reason
	}

	return note + "."
}

func (self *App) interruptionReason() string {
	if reason := self.currentTurn.Reason(); reason != nil {
		return reason.Error()
	}

	return ""
}

func (self *App) interruptionCause() interrupt.Cause {
	cause, _ := interrupt.CauseOf(self.currentTurn.Reason())

	return cause
}

func (self *App) takeTurn(turnEvent TurnEvent) {
	self.drainForwardChanges()

	if !self.currentTurn.Observe(turnEvent) {
		return
	}

	if turnEvent.Update.Delta != nil {
		self.currentTurn.painter.DrawDelta(*turnEvent.Update.Delta)
		if self.currentTurn.painter.Stale() {
			self.redraw()
		}
		return
	}

	if turnEvent.Update.Event != nil {
		self.recordEvent(*turnEvent.Update.Event)
	}
}

func (self *App) recordEvent(event agent.Event) {
	self.metrics.Record(event)
	self.takeSessionTitle(event)

	if event.Kind == agent.SilentTurnEvent && self.wasCutShort() && !self.wasPoked() {
		self.queuedTurn.MarkSilentTurn()
	}

	self.recordedEvents = append(self.recordedEvents, event)
	self.currentTurn.painter.DrawEvent(event)

	if self.currentTurn.painter.Stale() {
		self.redraw()
	}

	self.storeEvent(event)

	if !self.currentTurn.painter.IsProseArriving() {
		self.releaseHeldNotices()
	}
}

func (self *App) storeEvent(event agent.Event) {
	if err := self.recorder.Event(event); err != nil {
		self.notifyFailure(fmt.Sprintf(tr.ConversationStoreFailure, err.Error()))
	}
	self.showStorageWarnings()
}

func (self *App) notifyFailure(text string) {
	self.showFeedback(feedback.System, feedback.Message{Text: text, Status: agent.ErrorStatus})
}

func (self *App) notify(event agent.Event) {
	if self.currentTurn.Running() && self.currentTurn.painter.IsProseArriving() {
		self.currentTurn.heldNotices = append(self.currentTurn.heldNotices, event)
		return
	}

	self.recordNotice(event)
}

func (self *App) releaseHeldNotices() {
	notices := self.currentTurn.heldNotices
	self.currentTurn.heldNotices = nil

	for _, event := range notices {
		self.recordNotice(event)
	}
}

func (self *App) recordNotice(event agent.Event) {
	self.recordedEvents = append(self.recordedEvents, event)

	picasso := self.noticePainter()
	picasso.DrawEvent(event)
	if picasso.Stale() {
		self.redraw()
	}

	_ = self.recorder.Event(event)
}

func (self *App) noticePainter() *painter.Picasso {
	if self.currentTurn.Running() {
		return self.currentTurn.painter
	}

	return self.newPainter(false)
}

func (self *App) wasCutShort() bool {
	for _, event := range slices.Backward(self.recordedEvents) {
		if event.Subagent == "" {
			return event.Kind == agent.ModelReasoningEvent
		}
	}
	return false
}

func (self *App) wasPoked() bool {
	for _, event := range slices.Backward(self.recordedEvents) {
		if event.Kind == turn.HarnessPoke {
			return true
		}
		if event.Kind == agent.UserMessageEvent {
			return false
		}
	}

	return false
}

func (self *App) finish() {
	if self.undo.isPending {
		release := self.screen.Hold()
		defer release()
	}

	self.drainForwardChanges()
	self.currentTurn.MarkFinished(time.Now())
	self.quietSince = util.WallClock(self.getNow())
	self.screen.ReportProgress(self.children.isBusy())

	var turnError error
	if self.currentTurn.Cancelled() {
		self.recordEvent(interrupt.Event(self.interruptionCause()))
	} else if turnError = self.currentTurn.Error(); turnError != nil {
		self.recordEvent(agent.Event{Kind: agent.FailureEvent, Failure: agent.FailureFrom(turnError)})
	}
	self.releaseHeldNotices()

	self.agent.AddNotes(self.untoldNotes())

	self.recordTaskListing()

	if self.storeProviderState() {
		if err := self.recorder.CompleteTurn(self.turnSummary()); err != nil {
			self.notifyFailure(fmt.Sprintf(tr.TurnStoreFailure, err.Error()))
		}
	}
	self.showStorageWarnings()
	self.currentTurn.painter.Close(dynamic.Cancelled)
	if self.currentTurn.painter.Stale() {
		self.redraw()
	}
	self.screen.End()
	self.feedback.Clear(feedback.Command)

	self.currentTurn.Finish()

	if self.undo.isPending && self.inputLine != nil {
		if !self.takeBackTurn(self.inputLine) {
			self.refreshPendingMessages()
		}
		return
	}

	if turnError != nil && self.onFailure != nil {
		self.onFailure(turnError)
	}

	if self.isTransitionRequested() {
		return
	}

	if self.holdsStoppedQueue() {
		self.refreshPendingMessages()
		return
	}

	if !self.keepsStoppedQueue() {
		if message, isQueued := self.currentTurn.TakeInterjections(); isQueued {
			self.queuedTurn.Replace(message)
		}
	}

	queuedKind, message := self.queuedTurn.Take()
	switch queuedKind {
	case turn.Replacement:
		self.refreshPendingMessages()
		self.start(message)
	case turn.AccessChange:
		if self.hasUntoldPendingNotices() {
			self.startTurn()
		}
	case turn.AccessNotice:
		self.refreshPendingMessages()
	case turn.Poke:
		self.refreshPendingMessages()
		self.notify(turn.PokeEvent())
		self.agent.AddNotes([]agent.Note{{Kind: agent.PokeNote, Text: message}})
		self.startTurn()
	case turn.None:
		self.deliverChildCompletions()
	}
	if slices.ContainsFunc(self.pendingNotices.items, func(item pendingMessage) bool { return item.doesWake }) {
		self.wake()
	}
	if !self.currentTurn.Running() && len(self.pendingNotices.items) > 0 {
		self.refreshPendingMessages()
	}
}

func (self *App) storeProviderState() bool {
	items, err := self.agent.Dump()
	if err != nil {
		self.notifyFailure(fmt.Sprintf(tr.ConversationStateFailure, err.Error()))
		return false
	}

	if err := self.recorder.StoreItems(items); err != nil {
		self.notifyFailure(err.Error())
		return false
	}

	return true
}

func (self *App) showStorageWarnings() {
	if self.recorder == nil {
		return
	}

	warnings := self.recorder.TakeWarnings()
	if len(warnings) == 0 {
		return
	}

	messages := make([]string, len(warnings))
	for i, warning := range warnings {
		messages[i] = warning.Error()
	}
	self.notifyFailure(strings.Join(messages, "\n"))
}
