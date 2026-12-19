package harness

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/editor"
	"crdx.org/oh/internal/app/feedback"
	"crdx.org/oh/internal/app/painter"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/ui/key"
)

func (self approval) confirmForm(
	ctx context.Context,
	broker *question.Broker,
	form protocol.Form,
	timeout time.Duration,
) (map[string]string, error) {
	prompt := self.question("")
	if title := strutil.Flatten(form.Title); title != "" {
		prompt.Label = title
	}
	var names []string
	for _, field := range form.Fields {
		kind := question.FieldText
		switch field.Kind {
		case protocol.FieldInput:
			kind = question.FieldInput
		case protocol.FieldEditor:
			kind = question.FieldEditor
		}
		value := strings.Trim(strutil.PrintableLines(field.Value), " \n")
		if kind == question.FieldInput {
			value = strutil.Flatten(field.Value)
		}
		if kind == question.FieldText && field.Name == "" && field.Label == "" && value == "" {
			continue
		}
		prompt.Fields = append(prompt.Fields, question.Field{
			Name:      cmp.Or(field.Label, field.Name),
			Value:     value,
			IsSubject: field.IsSubject,
			Kind:      kind,
		})
		names = append(names, field.Name)
	}

	index, values, err := broker.AskForValues(ctx, prompt, timeout)
	if err := self.refusal(index, err, timeout); err != nil {
		return nil, err
	}
	result := map[string]string{}
	for position, field := range prompt.Fields {
		if field.IsEditable() && names[position] != "" {
			result[names[position]] = values[position]
		}
	}
	return result, nil
}

func (self *App) answerForm(keypress key.Key) bool {
	request := self.question.request
	fields := request.Question.Fields
	if !slices.ContainsFunc(fields, question.Field.IsEditable) {
		return false
	}
	if self.isEditorAwaited() {
		self.applyWhileEditing(keypress)
		return true
	}

	if keypress.Code == key.Rune && keypress.Value == '\t' && !keypress.Mod.Has(key.Ctrl) {
		self.moveFormFocus(fields)
		return true
	}
	focus := self.question.focus
	if focus < 0 || focus >= len(fields) {
		return false
	}
	if keypress.Code == key.Rune && keypress.Mod == key.Ctrl && keypress.Value == 'g' {
		self.editField(focus)
		return true
	}
	if keypress.IsCancel() || keypress.Code == key.Enter || keypress.Code == key.Up || keypress.Code == key.Down {
		return false
	}
	if fields[focus].Kind == question.FieldInput {
		self.editInput(request, focus, keypress)
	}
	return true
}

func (self *App) moveFormFocus(fields []question.Field) {
	var stops []int
	for index, field := range fields {
		if field.IsEditable() {
			stops = append(stops, index)
		}
	}
	stops = append(stops, -1)
	next := stops[(slices.Index(stops, self.question.focus)+1)%len(stops)]
	self.question.focus = next
	if next >= 0 {
		self.question.caret = len([]rune(self.question.request.Value(next)))
	}
}

func (self *App) editInput(request *question.Request, index int, keypress key.Key) {
	value := []rune(request.Value(index))
	caret := min(max(self.question.caret, 0), len(value))
	code := keypress.Code
	switch {
	case code == key.Left:
		caret = max(caret-1, 0)
	case code == key.Right:
		caret = min(caret+1, len(value))
	case code == key.Home:
		caret = 0
	case code == key.End:
		caret = len(value)
	case code == key.Backspace && caret > 0:
		value = slices.Delete(value, caret-1, caret)
		caret--
	case code == key.Delete && caret < len(value):
		value = slices.Delete(value, caret, caret+1)
	case code == key.Rune && !keypress.Mod.Has(key.Ctrl) && !keypress.Mod.Has(key.Alt) && keypress.Value != '\n' && keypress.Value != '\r':
		value = slices.Insert(value, caret, keypress.Value)
		caret++
	default:
		return
	}
	request.SetValue(index, string(value))
	self.question.caret = caret
}

func (self *App) editField(index int) {
	request := self.question.request
	text := request.Value(index)
	self.externalEdit.field = index
	self.externalEdit.fieldRequest = request
	if err := self.openDraft(text, editor.PositionIn([]rune(text), len([]rune(text))), painter.EditingAField); err != nil {
		self.externalEdit.fieldRequest = nil
		self.showFeedback(feedback.Command, feedback.Message{
			Text:   fmt.Sprintf(tr.FieldEditFailure, err.Error()),
			Status: agent.ErrorStatus,
		})
	}
}

func (self *App) takeField(draft string, request *question.Request, index int) {
	if request == nil || request != self.question.request {
		return
	}
	if request.Question.Fields[index].Kind == question.FieldInput {
		draft = strings.Join(strings.Fields(draft), " ")
		self.question.caret = len([]rune(draft))
	}
	request.SetValue(index, draft)
}
