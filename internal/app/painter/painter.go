package painter

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/money"
	"crdx.org/oh/internal/toolresult"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/subagent"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/conditions"
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/environment"
	"crdx.org/oh/internal/app/experimental"
	"crdx.org/oh/internal/app/hostcommand"
	"crdx.org/oh/internal/app/interrupt"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/app/metrics"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/pictures"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/startup"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/turn"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	retryArgumentsCells = 120
	retryWaitShownAbove = 5 * time.Second
)

type Picasso struct {
	screen            *output.Screen
	toolBlock         *dynamic.Block
	rows              map[string]int
	labels            map[string]call.Label
	introductions     *Introductions
	describer         *call.Describer
	answer            liveText
	answerRenderer    markdown.IncrementalRenderer
	reasoning         liveText
	reasoningRenderer markdown.IncrementalRenderer
	reasoningPlain    plainThought
	reasoningReflow   paragraphReflow
	reasoningStyles   rowMemory
	previousKind      agent.Kind

	isStale               bool
	isRunning             bool
	isTimingHeld          bool
	drawnEvents           int
	blockOpenedAt         int
	streamingMode         output.StreamingMode
	reasoningRendering    output.ReasoningRendering
	resultLinkSessionName string
	forkModelName         string
	tariff                Tariff
	toggles               *experimental.Toggles
	views                 *Views

	workspace     *work.Space
	pictures      pictures.Display
	pictureDrawer markdown.PictureDrawer

	heldPictures []heldPicture
}

type Tariff struct {
	Prices   *agent.TokenPrices
	Currency money.Currency
}

func (self Tariff) cacheRebuildCost(event agent.Event) string {
	dollars, isPriced := agent.CacheRebuildCost(event, self.Prices)
	if !isPriced {
		return ""
	}

	return self.Currency.Format(dollars)
}

type heldPicture struct {
	index   int
	picture dynamic.Picture
}

func New(
	screen *output.Screen,
	isRunning bool,
	getTool func(string) (tool.Tool, bool),
	workspace *work.Space,
	streamingMode output.StreamingMode,
) *Picasso {
	self := &Picasso{
		introductions: NewIntroductions(),
		describer:     call.NewDescriber(getTool, workspace),
		screen:        screen,
		isRunning:     isRunning,
		workspace:     workspace,
		streamingMode: streamingMode,
	}

	self.answer.streamingMode = streamingMode
	self.reasoning.streamingMode = streamingMode

	return self
}

func (self *Picasso) RememberIntroductionsIn(introductions *Introductions) {
	self.introductions = introductions
}

func (self *Picasso) DescribeCallsWith(describer *call.Describer) {
	self.describer = describer
}

func (self *Picasso) RenderReasoningAs(rendering output.ReasoningRendering) {
	self.reasoningRendering = rendering
}

func (self *Picasso) DrawPicturesFrom(display pictures.Display) {
	self.pictures = display
	self.pictureDrawer = pictures.NewDrawer(display, self.workspace.GetDir(), self.screen.PictureCache())
}

func (self *Picasso) LinkToolResults(sessionName string) {
	self.resultLinkSessionName = sessionName
}

func (self *Picasso) SuggestForkingWith(modelName string) {
	self.forkModelName = modelName
}

func (self *Picasso) PriceCacheRebuildsAt(tariff Tariff) {
	self.tariff = tariff
}

func (self *Picasso) ReadTogglesFrom(toggles *experimental.Toggles) {
	self.toggles = toggles
}

func (self *Picasso) ShowViewsFrom(views *Views) {
	self.views = views
}

func (self *Picasso) DrawDelta(delta agent.Delta) bool {
	return self.drawDeltaWithAnswerRendererReset(delta, true)
}

func (self *Picasso) DrawEvent(event agent.Event) {
	if isConversationEvent(event) {
		self.drawConversationEvent(event)
	}
}

func isConversationEvent(event agent.Event) bool {
	return event.Kind != metrics.RequestCompressionRejected
}

func (self *Picasso) ProvisionalDelta() agent.Delta {
	if self.reasoning.Len() > 0 {
		return agent.Delta{Kind: agent.ModelReasoningEvent, Text: self.reasoning.String()}
	}

	return agent.Delta{Kind: agent.ModelMessageEvent, Text: self.answer.String()}
}

func RenderRetry(event agent.Event) string {
	parts := agent.FailurePartsOf(event)
	parts.Mine = strutil.Flatten(strutil.FirstLine(parts.Mine))
	parts.Remote = strutil.Flatten(strutil.FirstLine(parts.Remote))
	notice := parts.After(fmt.Sprintf(tr.RetryError, event.Attempt))

	if event.Arguments != "" {
		notice += ": " + width.Elide(strutil.Flatten(event.Arguments), retryArgumentsCells)
	}

	if event.Took > retryWaitShownAbove {
		notice += " " + fmt.Sprintf(tr.RetryWait, util.CompactDuration(event.Took))
	}

	return notice
}

func renderSubmittedMessage(
	message submittedMessage,
	columns int,
	shouldRenderHyperlinks bool,
	roots link.Roots,
) string {
	content := submittedContentRows(message, columns, shouldRenderHyperlinks, roots)

	return strings.Join(frameSubmitted(content, "", columns, message.background()), "\n")
}

func submittedContentRows(
	message submittedMessage,
	columns int,
	shouldRenderHyperlinks bool,
	roots link.Roots,
) []string {
	marker := message.marker()
	contentColumns := columns
	if contentColumns > 2 {
		contentColumns -= 2
	} else if contentColumns > 1 {
		contentColumns--
	}

	markerWidth := width.Of(marker)
	if markerWidth > 0 && contentColumns > markerWidth {
		contentColumns -= markerWidth
	}

	text := strutil.StripControl(message.text)
	render := func(text string, columns int) []string {
		if shouldRenderHyperlinks {
			return markdown.RenderWithHyperlinksUnder(text, columns, roots)
		}
		return markdown.Render(text, columns)
	}
	var content []string
	if message.toolName == "" {
		content = render(text, contentColumns)
	} else {
		header, output, hasOutput := strings.Cut(text, "\n\n")
		rows := render(header, unwrappedPreviewColumns)
		toolName := strutil.StripControl(message.toolName)
		for _, row := range rows {
			row = strings.Replace(row, "("+style.Code(toolName)+")", "("+style.Warning(toolName)+")", 1)
			content = append(content, width.Wrap(row, contentColumns)...)
		}
		if hasOutput {
			content = append(content, "")
			content = append(content, render(output, contentColumns)...)
		}
	}
	if message.kind == userSubmission && strings.TrimSpace(text) != "" && !slices.ContainsFunc(content, func(row string) bool {
		return strings.TrimSpace(style.Plain(row)) != ""
	}) {
		content = width.Wrap(text, contentColumns)
	}
	content = withIntent(content, strutil.StripControl(message.intent), contentColumns)
	if shouldRenderHyperlinks {
		linkNotice(content, message.link)
	}
	for i, row := range content {
		prefix := " "
		switch {
		case marker == "":
		case i == 0:
			prefix += marker
		default:
			prefix += strings.Repeat(" ", markerWidth)
		}
		content[i] = prefix + row
	}

	return content
}

func withIntent(rows []string, intent string, columns int) []string {
	if intent == "" || len(rows) == 0 {
		return rows
	}
	end := slices.IndexFunc(rows, func(row string) bool { return style.Plain(row) == "" })
	if end < 0 {
		end = len(rows)
	}
	paragraph := strings.Join(rows[:end], " ") + " " + style.Reasoning("("+intent+")")
	return slices.Concat(width.Wrap(paragraph, columns), rows[end:])
}

func linkNotice(rows []string, noticeLink NoticeLink) {
	if noticeLink.URL == "" {
		return
	}
	text := strutil.StripControl(noticeLink.Text)
	if text == "" {
		return
	}
	if noticeLink.IsCode {
		text = style.Code(text)
	}
	for index, row := range rows {
		if strings.Contains(row, text) {
			rows[index] = strings.Replace(row, text, link.RenderURL(text, noticeLink.URL), 1)
			return
		}
	}
}

func frameSubmitted(content []string, foot string, columns int, background style.Style) []string {
	rows := append([]string{""}, content...)
	rows = append(rows, foot)

	for i, row := range rows {
		if room := columns - style.Width(row); room > 0 {
			row += strings.Repeat(" ", room)
		}

		rows[i] = background(row)
	}

	return rows
}

func NoticeStyle(severity agent.Status) style.Style {
	switch severity {
	case agent.InfoStatus:
		return style.Info
	case agent.SuccessStatus:
		return style.Success
	case agent.ErrorStatus:
		return style.Failure
	case agent.CancelledStatus:
		return style.CancelledCall
	case agent.WarningStatus, "":
		return style.StoppedTurn
	default:
		return style.Normal
	}
}

func getState(status agent.Status, isSuccessMarked bool) dynamic.RowState {
	switch status {
	case agent.ErrorStatus:
		return dynamic.Failed
	case agent.CancelledStatus:
		return dynamic.Cancelled
	case agent.InfoStatus, agent.SuccessStatus, agent.WarningStatus:
	}

	if isSuccessMarked {
		return dynamic.Succeeded
	}

	return dynamic.Done
}

func renderReasoningWith(
	renderer *markdown.IncrementalRenderer,
	plain *plainThought,
	reflow *paragraphReflow,
	styles *rowMemory,
	thought string,
	columns int,
	rendering output.ReasoningRendering,
	isSettled bool,
	shouldRenderHyperlinks bool,
	pathRoots link.Roots,
) []string {
	thought, canLoseHeading := withoutReasoningHeading(thought)
	if rendering == output.ReasoningPlain {
		settledText, tail := plain.Text(thought, isSettled)
		text := joinedThought(settledText, tail)
		if text == "" {
			reflow.Reset()
			return nil
		}
		stableLength := len(text)
		if !isSettled {
			stableLength = len(joinedThought(settledText, tail[:plain.StableTail(tail)]))
		}
		settledLength := len(settledText)
		if !isSettled && canLoseHeading {
			settledLength = 0
			stableLength = 0
		}
		return reflow.Wrap(text, settledLength, stableLength, columns)
	}

	options := markdown.Options{Columns: columns}
	if shouldRenderHyperlinks {
		options.ShouldRenderHyperlinks = true
		options.LinkRoot = pathRoots
	}
	renderedRows := width.Texts(renderer.RenderWith(thought, options))

	if rendering == output.ReasoningMarkdown {
		return styles.Render(renderedRows, style.Reasoning.Over)
	}

	return renderedRows
}

func joinedThought(settledText string, tail string) string {
	tailText := strings.Join(strings.Fields(tail), " ")
	if tailText == "" {
		return settledText
	}
	if settledText == "" {
		return tailText
	}

	return settledText + " " + tailText
}

func (self *Picasso) Stale() bool { return self.isStale }

func (self *Picasso) IsProseArriving() bool {
	return self.answer.Len() > 0 || self.reasoning.Len() > 0
}

func (self *Picasso) CountUndrawnEvent() {
	self.drawnEvents++
}

func (self *Picasso) LiveEventCount() int {
	if self.toolBlock == nil {
		return 0
	}

	return self.drawnEvents - self.blockOpenedAt
}

func (self *Picasso) ContinueAfter(events []agent.Event) {
	self.previousKind = ""
	for _, event := range slices.Backward(events) {
		if isConversationEvent(event) && self.visibilityOf(event) == drawnEvent {
			self.previousKind = event.Kind
			return
		}
	}
}

func (self *Picasso) Redraw(liveEvents []agent.Event) {
	self.isStale = false

	if self.toolBlock != nil {
		if self.shows(agent.ToolCallRequestEvent) {
			self.screen.OpenTool(self.toolBlock)
		}

		for _, event := range liveEvents {
			if isDrawnBesideAnOpenBlock(event) && self.visibilityOf(event) == drawnEvent {
				self.drawNotices(event, self.drawSubmittedPanel)
			}
		}
	}

	delta := self.ProvisionalDelta()
	if delta.Text == "" {
		return
	}

	if delta.Kind == agent.ModelReasoningEvent {
		self.resetReasoning()
	} else {
		self.answer.Reset()
	}

	self.drawDeltaWithAnswerRendererReset(delta, false)
}

func isDrawnBesideAnOpenBlock(event agent.Event) bool {
	switch event.Kind { //nolint:exhaustive // Only these notices arrive while a call is in flight.
	case portgrant.ForwardChange, hostcommand.Ran, taskrecord.RunEnded, subagentrecord.ReportsDelivered:
		return true
	default:
		return false
	}
}

func (self *Picasso) HoldTiming() {
	self.isTimingHeld = true

	if self.toolBlock != nil {
		self.toolBlock.HoldTiming()
	}
}

func (self *Picasso) ResumeTiming() {
	self.isTimingHeld = false

	if self.toolBlock != nil {
		self.toolBlock.ResumeTiming()
	}
}

func (self *Picasso) Close(state dynamic.RowState) {
	self.discardProvisionalReasoning()
	self.settleAnswer()

	if self.toolBlock != nil {
		self.attachPicturesAbove(math.MaxInt)
		self.toolBlock.Close(state)
		self.toolBlock = nil
		self.rows = nil
		self.labels = nil

		self.screen.Seal()
	}
}

func (self *Picasso) End() {
	self.screen.End()
}

func (self *Picasso) Stop() {
	if self.toolBlock != nil {
		self.toolBlock.Stop()
		self.toolBlock = nil
		self.rows = nil
		self.labels = nil

		self.screen.Seal()
	}
}

func (self *Picasso) shows(kind agent.Kind) bool {
	return self.views.Shows(kind)
}

var submittedNoticeKinds = []agent.Kind{
	caps.ModeChange,
	caps.TaskStop,
	subagentrecord.AccessWithdrawnStop,
	taskrecord.EndedWithSession,
	conditions.Change,
	environment.Change,
	toolset.AvailabilityChange,
	pathgrant.Change,
	turn.HarnessPoke,
	turn.TimePassage,
}

var childFactKinds = []agent.Kind{
	subagentrecord.Started,
	subagentrecord.Sent,
	subagentrecord.Received,
	subagentrecord.Finished,
}

func IntroduceSubagent(introductions *Introductions, event agent.Event) {
	if origin, isDecoded := subagentrecord.DecodeOrigin(event); isDecoded && introductions != nil {
		introductions.Introduce(subagent.Mention(event.Subagent), origin.Intent)
		introductions.introduceAlias(subagent.Mention(event.Subagent), origin.Alias)
		if origin.Alias != "" {
			introductions.Introduce(subagent.Mention(origin.Alias), origin.Intent)
		}
	}
}

func isChildEvent(event agent.Event) bool {
	return slices.Contains(childFactKinds, event.Kind)
}

func (self *Picasso) drawConversationEvent(event agent.Event) {
	self.drawnEvents++
	IntroduceSubagent(self.introductions, event)
	switch self.visibilityOf(event) {
	case skippedEvent:
		return
	case hiddenEvent:
		self.followHidden(event)
		return
	case drawnEvent:
	}

	if !isJoinableNotice(event) {
		self.screen.SealOpenPanel()
	}

	switch {
	case event.Kind == agent.ModelReasoningEvent && self.previousKind == agent.ModelReasoningEvent && self.reasoning.Len() == 0:
		self.screen.End()
	case event.Kind == agent.ModelMessageEvent && self.previousKind == agent.ModelMessageEvent && self.answer.Len() == 0:
		self.screen.Blank()
	}
	self.previousKind = event.Kind

	self.settleBeforeEvent(event.Kind)
	if self.closesCalls(event) {
		self.Close(dynamic.Cancelled)
	}

	switch event.Kind {
	case agent.UserMessageEvent:
		self.discardProvisionalReasoning()
		self.answer.Reset()
		self.drawSubmitted(submittedMessage{text: event.Text, kind: userSubmission})

	case agent.ModelReasoningEvent:
		self.answer.Reset()
		self.resetReasoning()
		self.reasoning.Write(event.Text)
		self.drawReasoning(true)
		self.screen.Seal()
		self.resetReasoning()

	case agent.ModelMessageEvent:
		self.discardProvisionalReasoning()
		self.answer.Reset()
		self.answer.Write(event.Text)
		renderedAnswer := markdown.RenderWith(self.answer.Text(), self.answerOptions())
		if !self.screen.DrawLinkedAnswer(renderedAnswer) {
			self.isStale = true
		}
		self.screen.Seal()
		self.answer.Reset()

	case agent.ToolCallRequestEvent:
		self.addCall(event)

	case agent.ToolCallResultEvent:
		self.mark(event)

	case agent.StartupEvent:
		self.drawStartup(event)

	case agent.SilentTurnEvent:
		self.screen.Line(style.StoppedTurn(agent.SilentTurnNotice))

	case agent.PrefixRewriteEvent:
		self.screen.Line(style.Failure(agent.PrefixRewriteNotice + event.Text))

	case agent.CacheRebuildEvent:
		self.screen.Line(style.Change(agent.CacheRebuildNotice(event, self.tariff.cacheRebuildCost(event))))

	case portgrant.ForwardChange, hostcommand.Ran, taskrecord.RunEnded, subagentrecord.ReportsDelivered:
		self.drawNotices(event, self.drawSubmittedPanel)

	case agent.RetryingEvent:
		self.screen.Line(style.StoppedTurn(RenderRetry(event)))

	case agent.FailureEvent:
		self.screen.Line(style.Failure.Lines(RenderFailure(event)))
		if notice, isSaid := RenderContextExceeded(event, self.forkModelName); isSaid {
			self.screen.Line(style.StoppedTurn(notice))
		}

	case agent.InterruptionEvent:
		if interrupt.IsAnnounced(event) {
			self.screen.Line(style.StoppedTurn(interrupt.Notice(event)))
		}

	case agent.StateChangeEvent:

	default:
		if slices.Contains(submittedNoticeKinds, event.Kind) {
			self.drawNotices(event, self.drawSubmitted)
		}
	}
}

func (self *Picasso) visibilityOf(event agent.Event) eventVisibility {
	switch {
	case isChildEvent(event) || isRecordOnlyTaskFact(event) || self.isTooCheapToNotice(event):
		return skippedEvent
	case !self.shows(event.Kind):
		return hiddenEvent
	default:
		return drawnEvent
	}
}

func (self *Picasso) followHidden(event agent.Event) {
	self.settleBeforeEvent(event.Kind)
	if self.closesCalls(event) {
		self.Close(dynamic.Cancelled)
	}

	switch event.Kind { //nolint:exhaustive // Only hidden kinds arrive here.
	case agent.UserMessageEvent:
		self.screen.SealOpenPanel()

	case agent.ModelReasoningEvent:
		self.answer.Reset()
		self.resetReasoning()

	case agent.ModelMessageEvent:
		self.discardProvisionalReasoning()
		self.answer.Reset()

	case agent.ToolCallRequestEvent:
		self.addCall(event)

	case agent.ToolCallResultEvent:
		self.mark(event)
	}
}

func (self *Picasso) closesCalls(event agent.Event) bool {
	switch {
	case event.Kind == agent.UserMessageEvent, event.Kind == agent.RetryingEvent, event.Kind == agent.FailureEvent:
		return true
	case event.Kind == agent.InterruptionEvent:
		return interrupt.IsAnnounced(event)
	case slices.Contains(submittedNoticeKinds, event.Kind):
		_, areSaid := DrawnNotices(event, self.noticeDrawing())
		return areSaid
	default:
		return false
	}
}

func (self *Picasso) addCall(event agent.Event) {
	if self.toolBlock == nil {
		self.toolBlock = dynamic.NewBlock(self.refreshCalls)
		self.blockOpenedAt = self.drawnEvents - 1
		if self.isTimingHeld {
			self.toolBlock.HoldTiming()
		}
		if self.shows(agent.ToolCallRequestEvent) {
			self.screen.OpenTool(self.toolBlock)
		}
		self.rows = map[string]int{}
		self.labels = map[string]call.Label{}
	}

	roots := self.linkRoots()
	label := self.describer.LabelFor(event).WithHostPathAliases(roots)
	self.introductions.note(label)
	label.Aside = self.introductions.recall(label.Mentions)
	if self.screen.IsTerminal() {
		label.PathRoots = roots
	}
	self.rows[event.ID] = self.toolBlock.Add(label, label.TimeLimit)
	self.labels[event.ID] = label
}

func (self *Picasso) refreshCalls() {
	if self.shows(agent.ToolCallRequestEvent) {
		self.screen.Refresh()
	}
}

func (self *Picasso) settleBeforeEvent(kind agent.Kind) {
	if kind == agent.ModelReasoningEvent || kind == agent.ModelMessageEvent {
		return
	}
	self.discardProvisionalReasoning()
	self.settleAnswer()
	self.answer.Reset()
}

func isRecordOnlyTaskFact(event agent.Event) bool {
	return event.Kind == taskrecord.Finished || event.Kind == taskrecord.Listing
}

type DrawingToggleSet struct {
	hasCacheMissNotices bool
	taskOutputLines     int
}

func DrawingToggles(toggles *experimental.Toggles) DrawingToggleSet {
	return DrawingToggleSet{
		hasCacheMissNotices: toggles.IsEnabled(experimental.CacheMissNotices),
		taskOutputLines:     toggles.GetWholeNumber(experimental.TaskOutputLines, everyTaskOutputLine),
	}
}

func (self *Picasso) isTooCheapToNotice(event agent.Event) bool {
	return event.Kind == agent.CacheRebuildEvent &&
		(!self.toggles.IsEnabled(experimental.CacheMissNotices) ||
			!agent.IsCacheRebuildWorthNoticing(event, self.tariff.Prices))
}

func (self *Picasso) noticeDrawing() NoticeDrawing {
	return NoticeDrawing{
		Introductions: self.introductions,
		Toggles:       self.toggles,
		SessionName:   self.resultLinkSessionName,
	}
}

func (self *Picasso) drawNotices(event agent.Event, draw func(submittedMessage)) {
	notices, areSaid := DrawnNotices(event, self.noticeDrawing())
	if !areSaid {
		return
	}

	for _, notice := range notices {
		draw(submittedMessage{text: notice.Text, kind: sentHarnessSubmission, mark: notice.Mark, intent: notice.Intent, toolName: notice.ToolName, link: notice.Link})
	}
}

func isJoinableNotice(event agent.Event) bool {
	switch event.Kind {
	case caps.ModeChange, caps.TaskStop, subagentrecord.AccessWithdrawnStop, portgrant.ForwardChange,
		taskrecord.RunEnded, taskrecord.EndedWithSession, conditions.Change, environment.Change, toolset.AvailabilityChange,
		pathgrant.Change, turn.HarnessPoke, turn.TimePassage,
		hostcommand.Ran, subagentrecord.ReportsDelivered:
		return true
	case agent.StartupEvent, agent.UserMessageEvent, agent.SilentTurnEvent, agent.PrefixRewriteEvent,
		agent.CacheRebuildEvent, agent.ModelReasoningEvent, agent.ModelMessageEvent, agent.ToolCallRequestEvent,
		agent.ToolCallResultEvent, agent.StateChangeEvent, taskrecord.Listing, taskrecord.Finished, agent.InterruptionEvent,
		agent.RetryingEvent, agent.FailureEvent:
		return false
	}

	return false
}

func (self *Picasso) drawSubmitted(message submittedMessage) {
	if message.kind == sentHarnessSubmission {
		self.drawSubmittedPanel(message)
		return
	}

	self.drawSubmittedLine(message)
	self.screen.End()
}

func (self *Picasso) drawSubmittedPanel(message submittedMessage) {
	block, frame := self.submittedPanel(message)
	self.screen.Panel(block, frame)
}

func (self *Picasso) submittedPanel(message submittedMessage) (output.Block, output.Frame) {
	return submittedRows{
			render:     func(columns int) []string { return self.submittedContent(message, columns) },
			isLoose:    isLooseNotice(message.text),
			background: message.background(),
		},
		func(content []string, columns int) []string {
			return frameSubmitted(content, "", columns, message.background())
		}
}

type submittedRows struct {
	render     func(columns int) []string
	isLoose    bool
	background style.Style
}

func (self submittedRows) FrameHiddenNotice(text string, columns int) string {
	if room := columns - style.Width(text); room > 0 {
		text += strings.Repeat(" ", room)
	}

	return self.background.Over(text)
}

func (self submittedRows) IsLoose() bool {
	return self.isLoose
}

func isLooseNotice(text string) bool {
	return strings.Contains(strings.TrimSpace(text), "\n")
}

func (self submittedRows) Rows(columns int) []string {
	if columns <= 0 {
		return self.render(columns)
	}

	var rows []string
	for _, row := range self.render(columns) {
		rows = append(rows, width.Wrap(row, columns)...)
	}

	return rows
}

func (self *Picasso) submittedContent(message submittedMessage, columns int) []string {
	if !self.screen.IsTerminal() {
		return submittedContentRows(message, columns, false, link.Roots{})
	}

	return submittedContentRows(message, columns, true, self.linkRoots().WithoutScratch())
}

func (self *Picasso) drawSubmittedLine(message submittedMessage) {
	if message.kind == userSubmission {
		self.screen.MarkedPanelLine(self.renderSubmitted(message))
		return
	}

	self.screen.PanelLine(self.renderSubmitted(message))
}

func (self *Picasso) renderSubmitted(message submittedMessage) string {
	if !self.screen.IsTerminal() {
		return renderSubmittedMessage(message, self.screen.Columns(), false, link.Roots{})
	}

	return renderSubmittedMessage(message, self.screen.Columns(), true, self.linkRoots().WithoutScratch())
}

func (self *Picasso) drawDeltaWithAnswerRendererReset(delta agent.Delta, shouldResetAnswerRenderer bool) bool {
	switch delta.Kind { //nolint:exhaustive // Only model prose event kinds can be deltas.
	case agent.ModelReasoningEvent:
		if !self.shows(agent.ModelReasoningEvent) {
			self.reasoning.Write(delta.Text)
			return false
		}
		if self.reasoning.Len() == 0 && self.previousKind == agent.ModelReasoningEvent {
			self.screen.End()
		}
		self.reasoning.Write(delta.Text)
		if self.reasoning.IsDue() {
			self.drawReasoning(false)
		}

	case agent.ModelMessageEvent:
		isThoughtDiscarded := self.reasoning.Len() > 0 && self.shows(agent.ModelReasoningEvent)
		self.discardProvisionalReasoning()
		if !self.shows(agent.ModelMessageEvent) {
			self.answer.Write(delta.Text)
			return isThoughtDiscarded
		}
		if self.answer.Len() == 0 {
			if shouldResetAnswerRenderer {
				self.answerRenderer.Reset()
			}
			if self.previousKind == agent.ModelMessageEvent {
				self.screen.Blank()
			}
		}
		self.answer.Write(delta.Text)
		if self.answer.IsDue() {
			self.drawAnswer(false)
		}
	}

	return true
}

func (self *Picasso) settleAnswer() {
	if self.answer.IsOwed() && self.shows(agent.ModelMessageEvent) {
		self.drawAnswer(true)
	}
}

func (self *Picasso) drawReasoning(isSettled bool) {
	thought, isRowArriving := self.withoutArrivingTableRow(
		&self.reasoningRenderer,
		self.reasoning.Text(),
		isSettled,
	)
	shouldRenderHyperlinks := self.screen.IsTerminal()
	rows := renderReasoningWith(
		&self.reasoningRenderer,
		&self.reasoningPlain,
		&self.reasoningReflow,
		&self.reasoningStyles,
		thought,
		self.screen.Columns(),
		self.reasoningRendering,
		isSettled,
		shouldRenderHyperlinks,
		self.linkRoots(),
	)

	isTailHidden := !isSettled && self.streamingMode == output.StreamingModeLine
	if isTailHidden {
		rows = rows[:self.reasoning.RowCountWithoutLast(len(rows))]
	}

	self.reasoning.MarkRowsDrawn(len(rows), isTailHidden || isRowArriving)
	_, canLoseHeading := withoutReasoningHeading(thought)
	settledRows := len(rows)
	switch {
	case isSettled:
	case canLoseHeading:
		settledRows = 0
	case self.reasoningRendering == output.ReasoningPlain:
		settledRows = min(settledRows, self.reasoningReflow.StableRows())
	default:
		settledRows = min(settledRows, self.reasoningRenderer.SettledRows())
	}
	if !self.screen.DrawArrivingReasoning(rows, settledRows) {
		self.isStale = true
	}
}

func (self *Picasso) drawAnswer(isSettled bool) {
	answerText, isRowArriving := self.withoutArrivingTableRow(
		&self.answerRenderer,
		self.answer.Text(),
		isSettled,
	)

	rows := self.answerRenderer.RenderWith(answerText, self.answerOptions())

	isTailHeldBack := !isRowArriving && self.isTailHeldBack(isSettled)
	if isTailHeldBack {
		rows = rows[:self.answer.RowCountWithoutLast(len(rows))]
	}

	self.answer.MarkRowsDrawn(len(rows), isTailHeldBack || isRowArriving)
	settledRows := len(rows)
	if !isSettled {
		settledRows = min(settledRows, self.answerRenderer.SettledRows())
	}
	if !self.screen.DrawArrivingAnswer(rows, settledRows) {
		self.isStale = true
	}
}

func (self *Picasso) linkRoots() link.Roots {
	roots := self.screen.LinkRoots()
	if roots.Workspace == "" {
		roots.Workspace = self.workspace.GetDir()
	}

	return roots
}

func (self *Picasso) answerOptions() markdown.Options {
	options := markdown.Options{
		Columns:            self.screen.Columns(),
		Pictures:           self.pictureDrawer,
		ShouldSoftWrapCode: true,
	}

	if self.screen.IsTerminal() {
		options.ShouldRenderHyperlinks = true
		options.LinkRoot = self.linkRoots()
	}

	return options
}

func (self *Picasso) isTailHeldBack(isSettled bool) bool {
	if isSettled || self.streamingMode != output.StreamingModeLine {
		return false
	}

	return !strings.HasSuffix(self.answer.String(), "\n")
}

func (self *Picasso) withoutArrivingTableRow(
	renderer *markdown.IncrementalRenderer,
	text string,
	isSettled bool,
) (string, bool) {
	if isSettled || self.streamingMode != output.StreamingModeLine {
		return text, false
	}

	settledEnd := strings.LastIndex(text, "\n") + 1
	arrivingRow := text[settledEnd:]

	if !strings.Contains(arrivingRow, "|") || !renderer.EndsWithTable(text[:settledEnd]) {
		return text, false
	}

	return text[:settledEnd], true
}

func (self *Picasso) discardProvisionalReasoning() {
	if self.reasoning.Len() == 0 {
		return
	}

	if self.shows(agent.ModelReasoningEvent) && !self.screen.DiscardLive() {
		self.isStale = true
	}
	self.resetReasoning()
}

func (self *Picasso) resetReasoning() {
	self.reasoning.Reset()
	self.reasoningRenderer.Reset()
	self.reasoningPlain.Reset()
	self.reasoningReflow.Reset()
	self.reasoningStyles.Reset()
}

func (self *Picasso) mark(event agent.Event) {
	if self.toolBlock == nil {
		return
	}

	index, isKnown := self.rows[event.ID]
	if !isKnown {
		return
	}

	delete(self.rows, event.ID)
	label := self.labels[event.ID]
	delete(self.labels, event.ID)
	if self.resultLinkSessionName != "" {
		label.ResultURI = toolresult.URL(self.resultLinkSessionName, event.ID)
	}

	self.toolBlock.FinaliseRowWithLabel(
		index,
		label,
		getState(event.Status, label.MarksSuccess),
		event.Took,
		call.Summary(event, label.ShowOutput),
		call.ResultMeasurements(event, label.ReportsStatus),
	)

	self.holdPicture(index, event)
	self.attachSettledPictures()

	if len(self.rows) == 0 {
		self.Close(dynamic.Done)
	}
}

func (self *Picasso) attachSettledPictures() {
	self.attachPicturesAbove(self.firstRunningRow())
}

func (self *Picasso) firstRunningRow() int {
	firstRow := math.MaxInt

	for _, index := range self.rows {
		firstRow = min(firstRow, index)
	}

	return firstRow
}

func (self *Picasso) attachPicturesAbove(firstRunningRow int) {
	if self.toolBlock == nil {
		return
	}

	var picturesAbove []heldPicture
	var picturesBelow []heldPicture

	for _, entry := range self.heldPictures {
		if entry.index < firstRunningRow {
			picturesAbove = append(picturesAbove, entry)
		} else {
			picturesBelow = append(picturesBelow, entry)
		}
	}

	if len(picturesAbove) == 0 {
		return
	}

	self.heldPictures = picturesBelow

	slices.SortFunc(picturesAbove, func(one heldPicture, other heldPicture) int {
		return one.index - other.index
	})

	self.screen.Sync(func() {
		for _, entry := range picturesAbove {
			self.toolBlock.AttachPicture(entry.index, entry.picture)
		}
	})
}

func (self *Picasso) holdPicture(index int, event agent.Event) {
	if !self.pictures.ShowsReadImagePreviews || event.Picture == nil || self.pictures.SessionDirectory == "" || !self.screen.IsTerminal() {
		return
	}

	drawing, isStored := pictures.Prepare(self.pictures.SessionDirectory, event.Picture)
	if !isStored {
		return
	}

	picture := dynamic.Picture{
		Path:       drawing.Path,
		Width:      drawing.Width,
		Height:     drawing.Height,
		CellWidth:  self.pictures.CellWidth,
		CellHeight: self.pictures.CellHeight,
		IsLocal:    self.pictures.IsLocal,
		Cache:      self.screen.PictureCache(),
	}

	if !self.pictures.IsLocal {
		data, isRead := pictures.Read(drawing.Path)
		if !isRead {
			return
		}
		picture.Data = data
	}

	self.heldPictures = append(self.heldPictures, heldPicture{index: index, picture: picture})
}

func (self *Picasso) drawStartup(event agent.Event) {
	banner := startup.RenderEvent(event, self.screen.Columns(), self.screen.IsTextSizingSupported())
	if startup.IsBannerSized(banner) {
		self.screen.TopPad()
	}
	self.screen.Line(banner)
}

func RenderFailure(event agent.Event) string {
	parts := agent.FailurePartsOf(event)
	parts.Mine = strutil.CapitaliseSentence(strutil.PrintableLines(parts.Mine))
	parts.Remote = strutil.PrintableLines(parts.Remote)

	return parts.Text()
}

const forkCommand = "/fork -m"

func RenderContextExceeded(event agent.Event, modelName string) (string, bool) {
	if event.Failure == nil || !event.Failure.IsContextExceeded() {
		return "", false
	}

	if modelName == "" {
		return tr.ContextFull, true
	}

	return fmt.Sprintf(tr.ContextFullHint, forkCommand+" "+modelName), true
}
