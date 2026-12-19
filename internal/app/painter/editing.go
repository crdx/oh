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
	EditingAField
)

func (self DraftPurpose) FailureMessage(reason string) string {
	if self == WritingAReply {
		return fmt.Sprintf(tr.ReplyDropped, reason)
	}
	if self == EditingAField {
		return fmt.Sprintf(tr.FieldKept, reason)
	}
	return fmt.Sprintf(tr.DraftKept, reason)
}

func (self DraftPurpose) lead() string {
	if self == WritingAReply {
		return tr.WritingReplyLead
	}
	if self == EditingAField {
		return tr.EditingFieldLead
	}
	return tr.EditingDraftLead
}

func (self DraftPurpose) hint() string {
	if self == WritingAReply {
		return fmt.Sprintf(tr.DropReplyHint, "esc")
	}
	if self == EditingAField {
		return fmt.Sprintf(tr.KeepFieldHint, "esc")
	}
	return fmt.Sprintf(tr.KeepDraftHint, "esc")
}

func RenderDraftEditing(editorName string, purpose DraftPurpose, columns int) []string {
	line := style.Change(purpose.lead()) + style.Subject(editorName)
	hint := purpose.hint()
	if columns <= 0 {
		return []string{line}
	}

	gap := columns - style.Width(line) - width.Of(hint)
	if gap < 1 {
		return []string{width.Elide(line, columns)}
	}

	return []string{line + strings.Repeat(" ", gap) + style.Subtle(hint)}
}
