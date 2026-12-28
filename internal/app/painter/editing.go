package painter

import (
	"fmt"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/ui/fit"
	"crdx.org/oh/pkg/ui/style"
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
	return []string{fit.Ends(columns, " ", line, style.Subtle(purpose.formatHint()))}
}
