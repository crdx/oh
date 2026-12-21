package painter

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/toolresult"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/subagent"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/eventkind"
	"crdx.org/oh/internal/app/interrupt"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/app/metrics"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/pictures"
	"crdx.org/oh/internal/app/startup"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/app/tr"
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
	mentioningRows    map[int]call.Label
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
	views                 *Views

	workspace     *work.Space
	pictures      pictures.Display
	pictureDrawer markdown.PictureDrawer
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
	content := render(text, contentColumns)
	if message.row != nil {
		content = message.row.Rows(contentColumns)
	}
	if message.kind == userSubmission && strings.TrimSpace(text) != "" && !slices.ContainsFunc(content, func(row string) bool {
		return strings.TrimSpace(style.Plain(row)) != ""
	}) {
		content = width.Wrap(text, contentColumns)
	}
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

func linkNotice(rows []string, noticeLink NoticeLink) {
	if noticeLink.URL == "" {
		return
	}
	text := strutil.StripControl(noticeLink.Text)
	if text == "" {
		return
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
				self.drawKind(event)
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
	return eventkind.Of(event.Kind).IsDrawnBesideOpenCalls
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
		self.toolBlock.Close(state)
		self.toolBlock = nil
		self.rows = nil
		self.labels = nil
		self.mentioningRows = nil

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
		self.mentioningRows = nil

		self.screen.Seal()
	}
}

func (self *Picasso) shows(kind agent.Kind) bool {
	return self.views.Shows(kind)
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

func isSubmittedNotice(event agent.Event) bool {
	spec := eventkind.Of(event.Kind)
	return spec.IsNotice() && !spec.IsDrawnBesideOpenCalls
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

	self.drawKind(event)
}

func (self *Picasso) drawKind(event agent.Event) {
	switch event.Kind { //nolint:exhaustive // The table says how every other kind is drawn.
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

	case taskrecord.RunEnded:
		if completion, isEnded := taskrecord.CompletionOf(event); isEnded {
			self.screen.ToolRow(taskRow(completion, self.resultLinkSessionName))
		}

	case subagentrecord.ReportsDelivered:
		reports, _ := subagentrecord.ReportsOf(event)
		for _, report := range reports {
			self.screen.ToolRow(subagentRow(report, self.introductions, self.resultLinkSessionName))
		}

	default:
		switch {
		case isDrawnBesideAnOpenBlock(event):
			self.drawNotices(event, self.drawSubmittedPanel)
		case isSubmittedNotice(event):
			self.drawNotices(event, self.drawSubmitted)
		}
	}
}

func (self *Picasso) visibilityOf(event agent.Event) eventVisibility {
	switch {
	case isUndrawn(event):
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
	case isSubmittedNotice(event):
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
		self.mentioningRows = map[int]call.Label{}
	}

	roots := self.linkRoots()
	label := self.describer.LabelFor(event).WithHostPathAliases(roots)
	if self.screen.IsTerminal() {
		label.PathRoots = roots
	}
	index := self.toolBlock.Add(self.reminded(label), label.TimeLimit)
	self.rows[event.ID] = index
	self.labels[event.ID] = self.reminded(label)
	if len(label.Mentions) > 0 {
		self.mentioningRows[index] = label
	}
}

func (self *Picasso) reminded(label call.Label) call.Label {
	if recalledIntents := self.introductions.recall(label.Mentions); label.IntentLeads && label.Intent == "" {
		label.Intent = recalledIntents
	} else {
		label.Aside = recalledIntents
	}

	return label
}

func (self *Picasso) introduce(taskName string, intent string, startIndex int) {
	if taskName == "" || intent == "" {
		return
	}

	self.introductions.Introduce(taskName, intent)
	for index, label := range self.mentioningRows {
		if index > startIndex && slices.Contains(label.Mentions, taskName) {
			self.toolBlock.Relabel(index, self.reminded(label))
		}
	}
	for id, index := range self.rows {
		if label, isMentioning := self.mentioningRows[index]; isMentioning && index > startIndex {
			self.labels[id] = self.reminded(label)
		}
	}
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

func isUndrawn(event agent.Event) bool {
	spec := eventkind.Of(event.Kind)
	return spec.IsSubagentFact || spec.IsRecordOnly
}

func (self *Picasso) noticeDrawing() NoticeDrawing {
	return NoticeDrawing{
		Introductions: self.introductions,
		SessionName:   self.resultLinkSessionName,
	}
}

func taskRow(completion taskrecord.Completion, sessionName string) dynamic.FinishedRow {
	snapshot := completion.Snapshot
	label := call.Label{Name: snapshot.ID, NameStyle: style.Code, Intent: completion.Intent(), IntentLeads: true}
	if toolName := strutil.Flatten(snapshot.ToolName); toolName != "" && !snapshot.HasGeneratedToolName() {
		label.Qualifier = "(" + toolName + ")"
	}
	if snapshot.Run > 1 {
		label.Qualifier = strings.TrimSpace(fmt.Sprintf("%s run %d", label.Qualifier, snapshot.Run))
	}
	if sessionName != "" {
		label.ResultURI = toolresult.TaskURL(completion.Reference(sessionName))
	}

	outcome := completion.Outcome()
	state := dynamic.Cancelled
	switch snapshot.State {
	case tasks.Done:
		state = dynamic.Succeeded
	case tasks.Failed:
		state = dynamic.Failed
	case tasks.Queued, tasks.Running, tasks.Stopping, tasks.TimedOut, tasks.Stopped:
		outcome = append([]string{snapshot.State.Spoken()}, outcome...)
	}
	took, _ := completion.Took()

	return dynamic.FinishedRow{Label: settledLabel{Label: label}, State: state, TimeTaken: took, Summary: strings.Join(outcome, "; ")}
}

func subagentRow(report subagentrecord.Report, introductions *Introductions, sessionName string) dynamic.FinishedRow {
	animal, _ := session.Animal(report.Name)
	label := call.Label{
		Name:        animal,
		NameStyle:   style.Code,
		Qualifier:   session.Emoji(report.Name),
		Intent:      introductions.SubagentIntent(report.Name),
		IntentLeads: true,
	}
	if alias := strutil.Flatten(introductions.SubagentAlias(report.Name)); alias != "" {
		label.Qualifier = strutil.JoinNonEmpty(label.Qualifier, "("+alias+")")
	}
	if sessionName != "" {
		label.ResultURI = toolresult.SubagentURL(toolresult.SubagentReference{SessionName: sessionName, SubagentName: report.Name})
	}

	finishedRow := dynamic.FinishedRow{Label: settledLabel{Label: label}, TimeTaken: report.TimeTaken}
	switch {
	case report.IsMessage():
		finishedRow.State = dynamic.Done
		finishedRow.Summary = tr.SubagentInterjected
	case report.State == subagentrecord.Done:
		finishedRow.State = dynamic.Succeeded
	case report.State == subagentrecord.Failed:
		finishedRow.State = dynamic.Failed
		finishedRow.Summary = report.Failure
	default:
		finishedRow.State = dynamic.Cancelled
		finishedRow.Summary = strings.Join(slices.DeleteFunc([]string{string(report.State), report.Failure}, func(part string) bool {
			return strings.TrimSpace(part) == ""
		}), "; ")
	}

	return finishedRow
}

func (self *Picasso) drawNotices(event agent.Event, draw func(submittedMessage)) {
	notices, areSaid := DrawnNotices(event, self.noticeDrawing())
	if !areSaid {
		return
	}

	for _, notice := range notices {
		draw(submittedMessage{text: notice.Text, kind: sentBotSubmission, mark: notice.Mark, link: notice.Link})
	}
}

func isJoinableNotice(event agent.Event) bool {
	return eventkind.Of(event.Kind).IsNotice()
}

func (self *Picasso) drawSubmitted(message submittedMessage) {
	if message.kind == sentBotSubmission {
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
	if mentioningLabel, isMentioning := self.mentioningRows[index]; isMentioning {
		mentioningLabel.ResultURI = label.ResultURI
		self.mentioningRows[index] = mentioningLabel
	}
	self.introduce(event.Task, label.Intent, index)

	self.toolBlock.FinaliseRowWithLabel(
		index,
		label,
		getState(event.Status, label.MarksSuccess),
		event.Took,
		call.Summary(event, label.ShowOutput),
		call.ResultMeasurements(event, label.ReportsStatus),
	)

	if len(self.rows) == 0 {
		self.Close(dynamic.Done)
	}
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
