package approval

import (
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/pkg/tool/protocol"
)

type fieldEditor struct {
	*edit.Input

	field       *protocol.Field
	initialText string
}

func openField(field *protocol.Field) *fieldEditor {
	input := edit.NewInput(nil)
	input.SetText(field.Value)
	return &fieldEditor{Input: input, field: field, initialText: input.GetText()}
}

func (self *fieldEditor) save() {
	if text := self.GetText(); text != self.initialText {
		self.field.Value = text
	}
}
