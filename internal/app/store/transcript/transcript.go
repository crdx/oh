package transcript

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"crdx.org/oh/internal/app/eventkind"
	"crdx.org/oh/internal/app/interrupt"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/tool"
)

const FileName = "chat.md"

const (
	formattedBytePrecision = 3
	maximumLogSubject      = 80

	partSeparator = " · "
	logSeparator  = ", "

	patience    = 5 * time.Second
	noTimeAtAll = "0s"

	containmentCanary = "2e49acc8-627d-4ba6-b7b6-50f24a4aeb2b"
)

var markdownSafetyParser = goldmark.New().Parser()

type Meta struct {
	Name, Model, Effort, Provider, Workspace string
	StartedAt                                time.Time
	Prices                                   *agent.TokenPrices
}

type Recorder struct {
	file          *os.File
	startedAt     time.Time
	prices        *agent.TokenPrices
	pendingCalls  []*toolCallEntry
	pendingCallAt time.Time
	heldSections  []string
	callByID      map[string]*toolCallEntry
}

type toolCallEntry struct {
	id           string
	name         string
	subject      string
	hasResult    bool
	outcome      string
	measurements string
}

func Open(path string, meta Meta) (*Recorder, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // the parent store supplies the fixed bundle path
	if err != nil {
		return nil, err
	}
	recorder := &Recorder{file: file, startedAt: meta.StartedAt, prices: meta.Prices}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if info.Size() == 0 {
		effortLine := ""
		if meta.Effort != "" {
			effortLine = fmt.Sprintf("- **Effort:** `%s`\n", meta.Effort)
		}
		_, err = fmt.Fprintf(
			file,
			"# Conversation\n\n- **Session:** `%s`\n- **Started:** `%s`\n- **Model:** `%s`\n%s- **Provider:** `%s`\n- **Workspace:** `%s`\n- **Tool detail:** `jq 'select(.event.id == \"<id>\")' session.jsonl`, for the `[id]` of any call\n",
			meta.Name, meta.StartedAt.UTC().Format(time.RFC3339Nano), meta.Model, effortLine, meta.Provider, meta.Workspace,
		)
		if err != nil {
			_ = file.Close()
			return nil, err
		}
	}
	return recorder, nil
}

func (self *Recorder) Event(at time.Time, event agent.Event) error {
	if self.file == nil {
		return os.ErrClosed
	}
	spec := eventkind.Of(event.Kind)
	if spec.IsUntranscribed {
		return nil
	}
	if spec.IsUntranscribedUnlessSaid {
		if _, isSaid := eventkind.RecordedNotice(event); !isSaid {
			return nil
		}
	}
	switch event.Kind { //nolint:exhaustive // Only these kinds are recorded other than as a section.
	case agent.ToolCallRequestEvent:
		self.bufferToolCall(at, event)
		return nil
	case agent.ToolCallResultEvent:
		self.bufferToolResult(at, event)
		return nil
	case agent.CacheRebuildEvent:
		if !agent.IsCacheRebuildWorthNoticing(event, self.prices) {
			return nil
		}
	}

	isHeld := self.isHeldSection(event)
	if !isHeld {
		if err := self.flushToolCalls(); err != nil {
			return err
		}
	}

	var output document
	output.paragraph("## " + joinParts(append(heading(event), self.offset(at))...))

	switch event.Kind { //nolint:exhaustive // The table gives every other kind's notice.
	case agent.UserMessageEvent, agent.ModelMessageEvent:
		if event.Text != "" {
			output.markdown(event.Text)
		}
	case agent.FailureEvent:
		output.fence(agent.FailureText(event))
	case subagentrecord.Started:
		output.markdown(event.Text)
		output.paragraph("Transcript: `" + path.Join(session.ChildrenDirectoryName, event.Subagent, FileName) + "`")
	case subagentrecord.Sent, subagentrecord.Received:
		output.markdown(event.Text)
	case subagentrecord.Finished:
		if event.Text != "" {
			output.markdown(event.Text)
		}
		if failure := subagentrecord.FailureOf(event); failure != "" {
			output.fence(failure)
		}
	case agent.SilentTurnEvent:
		output.fence(agent.SilentTurnNotice)
	case agent.CacheRebuildEvent:
		output.fence(agent.CacheRebuildNotice(event, self.cacheRebuildCost(event)))
	case agent.PrefixRewriteEvent:
		output.fence(agent.PrefixRewriteNotice + event.Text)
	case agent.InterruptionEvent:
		output.paragraph(interrupt.Notice(event))
	case agent.RetryingEvent:
		output.fence(agent.FailureText(event))
		if event.Arguments != "" {
			output.fence(event.Arguments)
		}
	default:
		if notice, isSaid := eventkind.RecordedNotice(event); isSaid {
			output.fence(notice)
		}
	}

	return self.write(output.String(), isHeld)
}

func (self *toolCallEntry) line() string {
	line := self.name
	if self.subject != "" {
		line += ": " + self.subject
	}
	brackets := joinWith(logSeparator, self.outcome, self.measurements, self.id)
	if brackets != "" {
		line += " [" + brackets + "]"
	}

	return line
}

func heading(event agent.Event) []string {
	name := eventkind.Of(event.Kind).Title
	if event.Name != "" && event.Kind == agent.RetryingEvent {
		name += " — " + event.Name
	}

	return append([]string{name}, eventkind.Summary(event)...)
}

func callName(event agent.Event) string {
	var arguments struct {
		Action string `json:"action"`
	}
	if json.Unmarshal([]byte(event.Arguments), &arguments) != nil || arguments.Action == "" {
		return event.Name
	}

	return event.Name + " " + arguments.Action
}

func logSubject(subject string) string {
	subject = strings.Join(strings.Fields(subject), " ")
	runes := []rune(subject)
	if len(runes) > maximumLogSubject {
		return string(runes[:maximumLogSubject]) + "…"
	}

	return subject
}

func compactStatus(event agent.Event) string {
	status := string(event.Status)
	if event.Status == agent.SuccessStatus {
		status = "ok"
	}
	if event.Took >= patience {
		status = strings.TrimSpace(status + " in " + util.CompactDuration(event.Took))
	}

	return status
}

func measurements(metrics *tool.ToolCallMetrics) string {
	if metrics == nil {
		return ""
	}

	var parts []string
	if metrics.Lines > 0 {
		parts = append(parts, plural(metrics.Lines, "line"))
	}
	if metrics.Bytes > 0 {
		size := util.FormatBytes(metrics.Bytes, formattedBytePrecision)
		if metrics.TotalBytes > metrics.Bytes {
			size += " of " + util.FormatBytes(metrics.TotalBytes, formattedBytePrecision)
		}
		parts = append(parts, size)
	}
	if metrics.AddedLines > 0 || metrics.RemovedLines > 0 {
		parts = append(parts, fmt.Sprintf("+%d −%d", metrics.AddedLines, metrics.RemovedLines))
	}
	if metrics.EstimatedTokens > 0 {
		parts = append(parts, util.FormatEstimatedTokens(metrics.EstimatedTokens))
	}
	if cpuTime := util.CompactDuration(metrics.CPUTime); metrics.CPUTime > 0 && cpuTime != noTimeAtAll {
		parts = append(parts, cpuTime+" CPU")
	}
	if metrics.PeakMemory > 0 {
		parts = append(parts, util.FormatBytes(metrics.PeakMemory, formattedBytePrecision)+" peak")
	}
	if metrics.IsTruncated {
		parts = append(parts, "truncated")
	}

	return strings.Join(parts, logSeparator)
}

func joinParts(parts ...string) string {
	return joinWith(partSeparator, parts...)
}

func joinWith(separator string, parts ...string) string {
	var present []string
	for _, part := range parts {
		if part != "" {
			present = append(present, part)
		}
	}

	return strings.Join(present, separator)
}

func plural(count int64, noun string) string {
	if count == 1 {
		return "1 " + noun
	}

	return fmt.Sprintf("%d %ss", count, noun)
}

func (self *Recorder) Close() error {
	if self.file == nil {
		return nil
	}
	flushError := self.flushToolCalls()
	closeError := self.file.Close()
	self.file = nil
	return errors.Join(flushError, closeError)
}

func (self *Recorder) isHeldSection(event agent.Event) bool {
	return eventkind.Of(event.Kind).IsSubagentFact && len(self.callByID) > 0
}

func (self *Recorder) write(section string, isHeld bool) error {
	if isHeld {
		self.heldSections = append(self.heldSections, section)
		return nil
	}
	_, err := self.file.WriteString(section)
	return err
}

func (self *Recorder) bufferToolCall(at time.Time, event agent.Event) {
	self.markPendingCallRun(at)
	entry := &toolCallEntry{id: event.ID, name: callName(event), subject: logSubject(event.Subject)}
	self.pendingCalls = append(self.pendingCalls, entry)
	if event.ID == "" {
		return
	}
	if self.callByID == nil {
		self.callByID = map[string]*toolCallEntry{}
	}
	self.callByID[event.ID] = entry
}

func (self *Recorder) bufferToolResult(at time.Time, event agent.Event) {
	entry := self.callByID[event.ID]
	if entry == nil {
		self.markPendingCallRun(at)
		entry = &toolCallEntry{id: event.ID, name: event.Name}
		self.pendingCalls = append(self.pendingCalls, entry)
	}
	entry.hasResult = true
	entry.outcome = compactStatus(event)
	entry.measurements = measurements(event.Metrics)
	delete(self.callByID, event.ID)
}

func (self *Recorder) markPendingCallRun(at time.Time) {
	if len(self.pendingCalls) == 0 {
		self.pendingCallAt = at
	}
}

func (self *Recorder) flushToolCalls() error {
	entries := self.pendingCalls
	at := self.pendingCallAt
	self.pendingCalls = nil
	self.callByID = nil
	if len(entries) == 0 {
		return nil
	}

	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		lines = append(lines, entry.line())
	}

	var output document
	output.paragraph("## " + joinParts("Tool calls", self.offset(at)))
	output.fence(strings.Join(lines, "\n"))
	heldSection := strings.Join(self.heldSections, "")
	self.heldSections = nil
	_, err := self.file.WriteString(output.String() + heldSection)
	return err
}

func (self *Recorder) offset(at time.Time) string {
	if self.startedAt.IsZero() {
		return ""
	}

	return "+" + util.CompactDuration(at.Sub(self.startedAt))
}

func (self *Recorder) cacheRebuildCost(event agent.Event) string {
	dollars, isPriced := agent.CacheRebuildCost(event, self.prices)
	if !isPriced {
		return ""
	}

	return money.Dollar().Format(dollars)
}

type document struct {
	text strings.Builder
}

func (self *document) String() string {
	return "\n" + self.text.String()
}

func (self *document) paragraph(text string) {
	self.openBlock()
	self.text.WriteString(strings.TrimRight(text, "\n"))
	self.text.WriteString("\n")
}

func (self *document) openBlock() {
	if self.text.Len() > 0 {
		self.text.WriteString("\n")
	}
}

func (self *document) fence(value string) {
	longest := 0
	for _, run := range strings.FieldsFunc(value, func(character rune) bool { return character != '`' }) {
		if len(run) > longest {
			longest = len(run)
		}
	}
	length := max(3, longest+1)
	fence := strings.Repeat("`", length)
	self.openBlock()
	fmt.Fprintf(&self.text, "%s\n%s\n%s\n", fence, strings.TrimRight(value, "\n"), fence)
}

func (self *document) markdown(value string) {
	if couldSwallowWhatFollows(value) {
		self.fence(value)
		return
	}
	self.paragraph(value)
}

func couldSwallowWhatFollows(value string) bool {
	probe := []byte(value + "\n\n" + containmentCanary + "\n")

	var isSurvived bool
	_ = ast.Walk(markdownSafetyParser.Parse(text.NewReader(probe)), func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if textNode, isText := node.(*ast.Text); entering && isText && string(textNode.Segment.Value(probe)) == containmentCanary {
			isSurvived = true
		}
		return ast.WalkContinue, nil
	})

	return !isSurvived
}
