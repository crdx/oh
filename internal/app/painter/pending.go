package painter

import (
	"fmt"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/eventkind"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/toolresult"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	unsentMark              = "⏳"
	harnessMark             = "🤖"
	taskMark                = "⚙️"
	unwrappedPreviewColumns = 1 << 16
)

var sendHint = fmt.Sprintf(tr.SendHint, "double-enter")

type submissionKind uint8

const (
	userSubmission submissionKind = iota
	pendingHarnessSubmission
	sentHarnessSubmission
)

type submittedMessage struct {
	text     string
	kind     submissionKind
	mark     string
	intent   string
	toolName string
	link     NoticeLink
}

func (self submittedMessage) marker() string {
	switch self.kind {
	case pendingHarnessSubmission:
		return unsentMark + " "
	case sentHarnessSubmission:
		if self.mark != "" {
			return self.mark + " "
		}
		return harnessMark + " "
	case userSubmission:
		return ""
	}

	return ""
}

func (self submittedMessage) background() style.Style {
	if self.kind == userSubmission {
		return style.User
	}

	return style.Harness
}

type Queue struct {
	Rows      []string
	Hint      string
	IsSending bool
}

func RenderQueue(
	messages []string,
	notices []string,
	canBeSentNow bool,
	columns int,
	shouldRenderHyperlinks bool,
	roots link.Roots,
) Queue {
	if len(messages)+len(notices) == 0 {
		return Queue{}
	}

	rows := make([]string, 0, len(notices)+len(messages))
	for _, notice := range notices {
		summary := summariseQueuedMessage(notice, shouldRenderHyperlinks, roots)
		rows = append(rows, style.Subtle.Over(width.Elide(unsentMark+" "+summary, columns)))
	}
	for _, message := range messages {
		summary := summariseQueuedMessage(message, shouldRenderHyperlinks, roots)
		rows = append(rows, width.Elide(unsentMark+" "+summary, columns))
	}

	hint := sendHint
	if !canBeSentNow {
		hint = tr.SendingHint
	}

	return Queue{Rows: rows, Hint: hint, IsSending: !canBeSentNow}
}

func summariseQueuedMessage(message string, shouldRenderHyperlinks bool, roots link.Roots) string {
	firstLine := strutil.FirstLine(message)

	var renderedLines []string
	if shouldRenderHyperlinks {
		renderedLines = markdown.RenderWithHyperlinksUnder(strutil.StripControl(firstLine), unwrappedPreviewColumns, roots)
	} else {
		renderedLines = markdown.Render(strutil.StripControl(firstLine), unwrappedPreviewColumns)
	}

	summary := firstLine
	if len(renderedLines) > 0 {
		summary = renderedLines[0]
	}

	if strings.Contains(strings.TrimSpace(message), "\n") {
		summary += width.Ellipsis
	}

	return summary
}

func renderHintRow(hint string, columns int) string {
	room := columns - width.Of(hint) - 1
	if room < 1 {
		return ""
	}

	return strings.Repeat(" ", room) + style.Subtle(hint)
}

type PendingMessages struct {
	messages               []Notice
	pathRoots              link.Roots
	kind                   submissionKind
	shouldRenderHyperlinks bool
}

func NewPendingMessages(messages []Notice, shouldRenderHyperlinks bool, pathRoots link.Roots) *PendingMessages {
	return &PendingMessages{
		messages:               slices.Clone(messages),
		pathRoots:              pathRoots,
		kind:                   pendingHarnessSubmission,
		shouldRenderHyperlinks: shouldRenderHyperlinks,
	}
}

func (self *PendingMessages) Replace(messages []Notice) {
	self.messages = slices.Clone(messages)
}

func (self *PendingMessages) MarkSent() {
	self.kind = sentHarnessSubmission
}

func (self *PendingMessages) KeepsBottomPadding() bool {
	return true
}

func (self *PendingMessages) Rows(columns int) []string {
	if len(self.messages) == 0 {
		return nil
	}

	parts := make([]output.StackPart, 0, len(self.messages))
	for _, message := range self.messages {
		parts = append(parts, output.StackPart{
			Rows: submittedContentRows(
				submittedMessage{text: message.Text, kind: self.kind, mark: message.Mark, intent: message.Intent, toolName: message.ToolName, link: message.Link},
				columns,
				self.shouldRenderHyperlinks,
				self.pathRoots,
			),
			IsLoose: isLooseNotice(message.Text),
		})
	}

	content := output.Stack(parts)

	return frameSubmitted(content, self.sendHintRow(columns), columns, style.Harness)
}

func (self *PendingMessages) sendHintRow(columns int) string {
	if self.kind != pendingHarnessSubmission {
		return ""
	}

	return renderHintRow(sendHint, columns)
}

type Notice struct {
	Text     string
	Mark     string
	Intent   string
	ToolName string
	Link     NoticeLink
}

type NoticeLink struct {
	Text   string
	URL    string
	IsCode bool
}

type NoticeDrawing struct {
	Introductions *Introductions
	SessionName   string
}

func DrawnNotices(event agent.Event, drawing NoticeDrawing) ([]Notice, bool) {
	if reports, isReported := subagentrecord.ReportsOf(event); isReported {
		notices := make([]Notice, len(reports))
		for index, report := range reports {
			notice := Notice{Text: report.Notice(drawing.Introductions.SubagentAlias(report.Name)), Mark: session.Emoji(report.Name)}
			if drawing.SessionName != "" {
				animal, _ := session.Animal(report.Name)
				notice.Link = NoticeLink{
					Text: animal,
					URL: toolresult.SubagentURL(toolresult.SubagentReference{
						SessionName:  drawing.SessionName,
						SubagentName: report.Name,
					}),
				}
			}
			notices[index] = notice
		}
		return notices, true
	}
	if event.Kind == subagentrecord.AccessWithdrawnStop {
		if notice, isSaid := subagentrecord.AccessWithdrawnStopNoticeTitled(event, drawing.Introductions.SubagentTitle); isSaid {
			return []Notice{{Text: notice}}, true
		}
		return nil, false
	}
	if completion, isEnded := taskrecord.CompletionOf(event); isEnded {
		notice := Notice{
			Text:     completion.Heading(),
			Mark:     taskMark,
			Intent:   completion.Intent(),
			ToolName: completion.Snapshot.ToolName,
		}
		if completion.Snapshot.HasGeneratedToolName() {
			notice.ToolName = ""
		}
		if drawing.SessionName != "" {
			notice.Link = NoticeLink{
				Text:   completion.Snapshot.ID,
				URL:    toolresult.TaskURL(completion.Reference(drawing.SessionName)),
				IsCode: true,
			}
		}
		return []Notice{notice}, true
	}
	texts, areSaid := eventkind.Notices(event)
	notices := make([]Notice, len(texts))
	for index, text := range texts {
		notices[index] = Notice{Text: text}
	}
	return notices, areSaid
}
