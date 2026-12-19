package harness

import (
	"slices"

	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/ui/key"
)

func (self *App) answerField(keypress key.Key) bool {
	request := self.question.request
	fields := request.Question.Fields
	if !slices.ContainsFunc(fields, func(field question.Field) bool { return field.IsEditable }) {
		return false
	}
	if keypress.Code == key.Rune && keypress.Value == '\t' && !keypress.Mod.Has(key.Ctrl) {
		step := 1
		if keypress.Mod.Has(key.Shift) {
			step = -1
		}
		self.moveFieldFocus(fields, step)
		return true
	}
	editor := self.question.editor
	if editor == nil {
		return false
	}
	if keypress.Code == key.Enter && keypress.Mod == 0 {
		self.moveFieldFocus(fields, 1)
		return true
	}
	editor.Apply(keypress, false)
	request.SetValue(self.question.focus, editor.Text())
	return true
}

func (self *App) moveFieldFocus(fields []question.Field, step int) {
	stops := []int{-1}
	for index, field := range fields {
		if field.IsEditable {
			stops = append(stops, index)
		}
	}
	next := stops[(slices.Index(stops, self.question.focus)+step+len(stops))%len(stops)]
	self.question.focus = next
	self.question.editor = nil
	if next >= 0 {
		self.question.editor = edit.NewInput(nil)
		self.question.editor.SetText(self.question.request.Value(next))
	}
}
