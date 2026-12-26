package painter

import (
	"fmt"
	"strings"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

type DraftPurpose int

const (
	EditingTheDraft DraftPurpose = iota
	WritingAReply
)

func (self DraftPurpose) FormatFailureMessage(reason string) string {
	if self == WritingAReply {
		return fmt.Sprintf(tr.ReplyDropped, reason)
	}
	return fmt.Sprintf(tr.DraftKept, reason)
}

func (self DraftPurpose) getLead() string {
	if self == WritingAReply {
		return tr.WritingReplyLead
	}
	return tr.EditingDraftLead
}

func (self DraftPurpose) formatHint() string {
	if self == WritingAReply {
		return fmt.Sprintf(tr.DropReplyHint, "esc")
	}
	return fmt.Sprintf(tr.KeepDraftHint, "esc")
}

func RenderDraftEditing(editorName string, purpose DraftPurpose, columns int) []string {
	line := style.Change(purpose.getLead()) + style.Subject(editorName)
	hint := purpose.formatHint()
	if columns <= 0 {
		return []string{line}
	}

	gap := columns - style.MeasureWidth(line) - width.Of(hint)
	if gap < 1 {
		return []string{width.Elide(line, columns)}
	}

	return []string{line + strings.Repeat(" ", gap) + style.Subtle(hint)}
}
