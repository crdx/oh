package questionbox

import (
	"slices"
	"strings"
	"unicode"

	"crdx.org/oh/pkg/bashlayout"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/gutter"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	detailGutter         = "❯"
	optionGap            = " "
	optionNavigationHint = " ←/→"
	shellLanguage        = "bash"
)

type View struct {
	Cursor int
	Focus  int
	Caret  int
}

type Decoration struct {
	Detail func(language string, detail string) string
	Value  func(value string) string
}

func Render(question question.Question, view View, columns int, decoration Decoration) []string {
	rows := renderQuestionHead(question, columns)
	details := renderQuestionDetail(question, columns, decoration)
	details = append(details, renderQuestionFields(question.Fields, view, columns, decoration)...)

	if len(details) > 0 {
		rows = append(rows, "")
		rows = append(rows, details...)
	}

	options := renderOptions(question, view.Cursor, columns)
	if hint := formHint(question, view); hint != "" && style.Width(options)+style.Width(hint) <= columns {
		options += hint
	}
	return append(rows, "", options)
}

func formHint(prompt question.Question, view View) string {
	if view.Focus >= 0 && view.Focus < len(prompt.Fields) && prompt.Fields[view.Focus].Kind == question.FieldEditor {
		return style.Subtle(editorHint)
	}
	if view.Focus < 0 && slices.ContainsFunc(prompt.Fields, question.Field.IsEditable) {
		return style.Subtle(fieldsHint)
	}
	return ""
}

func PinnedRows(question question.Question, columns int) int {
	headRows := len(renderQuestionHead(question, columns))
	if question.Detail == "" && len(question.Fields) == 0 {
		return headRows
	}

	return headRows + 1
}

func YieldingRows(question question.Question, columns int) (int, int) {
	return len(renderQuestionLabel(question.Label, columns)), len(renderQuestionIntent(question.Intent, columns))
}

func renderQuestionHead(question question.Question, columns int) []string {
	rows := renderQuestionLabel(question.Label, columns)
	rows = append(rows, renderQuestionIntent(question.Intent, columns)...)
	return rows
}

func renderQuestionIntent(intent string, columns int) []string {
	intent = strings.Join(strings.Fields(strutil.StripControl(intent)), " ")
	if intent == "" {
		return nil
	}

	return width.Wrap(intent, columns)
}

func renderQuestionLabel(label string, columns int) []string {
	labelStyle := style.StoppedTurn
	rows := width.Wrap(label, columns)

	for index, row := range rows {
		rows[index] = labelStyle.Over(row)
	}

	return rows
}

func renderQuestionDetail(question question.Question, columns int, decoration Decoration) []string {
	if question.Detail == "" {
		return nil
	}

	mark, markStyle := detailMark(question.Language)
	if question.Language == shellLanguage {
		question.Detail = strings.Join(bashlayout.Lines(question.Detail, columns-style.Width(mark)-1), "\n")
	}
	detail := question.Detail
	if decoration.Detail != nil {
		detail = decoration.Detail(question.Language, detail)
	}
	return gutter.Rows(markStyle(mark), strings.Split(detail, "\n"), max(columns, 1))
}

func renderQuestionFields(
	fields []question.Field,
	view View,
	columns int,
	decoration Decoration,
) []string {
	var rows []string

	for index, field := range fields {
		if index > 0 && (strings.Contains(fields[index-1].Value, "\n") || field.Name == "" && fields[index-1].Name != "") {
			for len(rows) > 0 && style.Plain(rows[len(rows)-1]) == "" {
				rows = rows[:len(rows)-1]
			}
			rows = append(rows, "")
		}
		isFocused := index == view.Focus
		switch {
		case field.Kind == question.FieldInput:
			rows = append(rows, renderInputField(field, isFocused, view.Caret, columns)...)
			continue
		case field.Kind == question.FieldEditor:
			rows = append(rows, renderEditorField(field, isFocused, columns)...)
			continue
		case field.Name == "":
			rows = append(rows, gutter.Rows(style.Subject(detailGutter), strings.Split(strutil.StripControl(field.Value), "\n"), max(columns, 1))...)
			continue
		}

		value := strutil.StripControl(field.Value)
		if decoration.Value != nil {
			value = decoration.Value(value)
		}
		if field.IsSubject {
			value = style.Info.Over(value)
		}

		name := strutil.StripControl(field.Name)
		prefix := style.Subject(name+":") + " "
		indent := min(style.Width(prefix), max(columns-1, 0))
		rows = append(rows, width.WrapIndented(prefix+value, columns, indent)...)
	}

	return rows
}

func renderFieldName(name string, isFocused bool) string {
	name = strutil.StripControl(name) + ":"
	if isFocused {
		return style.Caret(style.Subject(name)) + " "
	}
	return style.Subject(name) + " "
}

func renderInputField(field question.Field, isFocused bool, caret int, columns int) []string {
	prefix := renderFieldName(field.Name, isFocused)
	value := []rune(strutil.Flatten(field.Value))
	text := string(value)
	if isFocused {
		caret = min(max(caret, 0), len(value))
		under := " "
		rest := ""
		if caret < len(value) {
			under = string(value[caret])
			rest = string(value[caret+1:])
		}
		text = string(value[:caret]) + style.Caret(under) + rest
	}
	indent := min(style.Width(prefix), max(columns-1, 0))
	return width.WrapIndented(prefix+text, columns, indent)
}

func renderEditorField(field question.Field, isFocused bool, columns int) []string {
	rows := []string{strings.TrimSuffix(renderFieldName(field.Name, isFocused), " ")}
	lines := strings.Split(strutil.StripControl(field.Value), "\n")
	if field.Value == "" {
		lines = []string{style.Subtle(emptyEditor)}
	}
	return append(rows, gutter.Rows(style.Subject(detailGutter), lines, max(columns, 1))...)
}

func detailMark(language string) (string, style.Style) {
	if mark, markStyle, _ := style.ToolCallAppearance(language, "", false); mark != "" {
		return mark, markStyle
	}

	return detailGutter, style.Subject
}

func renderOptions(question question.Question, cursor int, columns int) string {
	labels := make([]string, 0, len(question.Options))

	for index, option := range question.Options {
		labels = append(labels, renderOption(option, index == cursor))
	}

	options := strings.Join(labels, optionGap)
	if style.Width(options) > columns && cursor >= 0 && cursor < len(labels) {
		hint := optionNavigationHint
		return width.Elide(labels[cursor], max(columns-style.Width(hint), 1)) + width.Elide(style.Subtle(hint), max(columns-1, 0))
	}
	return width.Elide(options, columns)
}

func renderOption(option question.Option, isChosen bool) string {
	label := labelledOption(option)

	if isChosen {
		return style.ChosenRow("[" + label + "]")
	}

	return style.Subtle(" " + label + " ")
}

func labelledOption(option question.Option) string {
	if option.Key == 0 || isKeyLeading(option) {
		return option.Label
	}

	return string(option.Key) + " " + option.Label
}

func isKeyLeading(option question.Option) bool {
	letters := []rune(option.Label)

	return len(letters) > 0 && unicode.ToLower(letters[0]) == unicode.ToLower(option.Key)
}
