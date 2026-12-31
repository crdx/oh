package approval

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/ui/fit"
	"crdx.org/oh/pkg/ui/markdown"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	choiceGap            = " "
	choiceNavigationHint = " ←/→"
)

type drawing struct {
	label    []string
	intent   []string
	body     []string
	caretRow int
	choices  string
}

func (self drawing) joinRows() []string {
	rows := slices.Concat(self.label, self.intent)
	if len(self.body) > 0 {
		rows = append(rows, "")
		rows = append(rows, self.body...)
	}
	return append(rows, "", self.choices)
}

func (self drawing) countPinnedRows() int {
	rows := len(self.label) + len(self.intent)
	if len(self.body) > 0 {
		rows++
	}
	return rows
}

func (self *Control) FormatHeading(at time.Time) string {
	countdown := self.getCountdown(at)
	if countdown.TimeLeft <= 0 {
		return ""
	}

	text := tr.Countdown
	if countdown.IsPaused {
		text = tr.PausedCountdown
	}
	timeLeft := util.FormatCompactDuration((countdown.TimeLeft + time.Second - 1).Truncate(time.Second))
	return style.Subtle(fmt.Sprintf(text, timeLeft))
}

func (self *Control) RenderRows(columns int, roots link.Roots) []string {
	if self.request == nil {
		return nil
	}
	return self.draw(columns, roots).joinRows()
}

func (self *Control) Show(screen *output.Screen, rows []string, lastRow int) {
	picture := self.draw(screen.GetColumns(), screen.GetLinkRoots())
	firstRow := lastRow - (len(picture.joinRows()) - 1)
	if self.editor != nil {
		self.scroll = max(len(picture.body)-2-picture.caretRow, 0)
	}
	self.scroll = screen.DrawInertFooter(rows, lastRow, output.Pins{
		Head:          firstRow + picture.countPinnedRows(),
		Tail:          len(rows) - lastRow + 1,
		YieldingStart: firstRow + len(picture.label),
		YieldingRows:  len(picture.intent),
	}, self.scroll)
}

func (self *Control) draw(columns int, roots link.Roots) drawing {
	roots = roots.WithoutScratch()
	prompt := self.request.Prompt
	picture := drawing{
		label:   drawLabel(prompt.Label, columns),
		intent:  drawIntent(prompt.Intent, columns),
		body:    prompt.kind.draw(prompt.Detail, columns, roots),
		choices: self.drawChoices(columns),
	}
	if len(picture.body) > 0 && len(prompt.Fields) > 0 {
		picture.body = append(picture.body, "")
	}
	for index := range prompt.Fields {
		field := &prompt.Fields[index]
		if index > 0 && (isBlock(*field) || isBlock(prompt.Fields[index-1])) {
			picture.body = append(picture.body, "")
		}
		label := style.Subtle
		if field.IsEditable {
			label = style.Subject
		}
		var editor *edit.Input
		if field == self.getField() {
			editor = self.GetEditor()
			label = style.Caret
		}
		rows, caretRow := drawField(label, *field, editor, columns, roots)
		if editor != nil {
			picture.caretRow = len(picture.body) + caretRow
		}
		picture.body = append(picture.body, rows...)
	}
	return picture
}

func drawLabel(label string, columns int) []string {
	rows := width.Wrap(label, columns)
	for index, row := range rows {
		rows[index] = style.StoppedTurn.Over(row)
	}
	return rows
}

func drawIntent(intent string, columns int) []string {
	if intent = strutil.Flatten(intent); intent == "" {
		return nil
	}
	return width.Wrap(style.Reasoning(intent), columns)
}

func isBlock(field protocol.Field) bool {
	return field.IsDocument || hasSeveralLines(field.Value)
}

func hasSeveralLines(value string) bool {
	return strings.Contains(strings.TrimRight(edit.MakeDrawable(value), "\n"), "\n")
}

func drawField(labelStyle style.Style, field protocol.Field, editor *edit.Input, columns int, roots link.Roots) ([]string, int) {
	if field.IsDocument {
		return drawValue(field, editor, max(columns, 1), roots)
	}

	label := fit.Cut(max(columns/2, 1), strutil.Flatten(field.Name)) + ":"
	if hasSeveralLines(field.Value) {
		heading := []string{labelStyle(label), ""}
		lines, caretRow := drawValue(field, editor, max(columns, 1), roots)
		return slices.Concat(heading, lines), len(heading) + caretRow
	}

	indent := style.MeasureWidth(label) + 1
	lines, caretRow := drawValue(field, editor, max(columns-indent, 1), roots)
	rows := make([]string, 0, len(lines))
	lead := labelStyle(label) + " "
	for _, line := range lines {
		rows = append(rows, lead+line)
		lead = strings.Repeat(" ", indent)
	}
	return rows, caretRow
}

func drawValue(field protocol.Field, editor *edit.Input, room int, roots link.Roots) ([]string, int) {
	if editor != nil {
		lines, caretRow, caretColumn := editor.LayOut(room)
		lines[caretRow] = withCaret(lines[caretRow], caretColumn)
		return lines, caretRow
	}

	value := edit.MakeDrawable(field.Value)
	if field.IsDocument {
		return markdown.RenderWithLinks(value, room, roots), 0
	}

	var lines []string
	for _, line := range renderLinkedLines(value, roots) {
		lines = append(lines, width.Wrap(line, room)...)
	}
	return lines, 0
}

func withCaret(row string, column int) string {
	characters := []rune(row)
	offset := 0
	for index, character := range characters {
		if offset >= column {
			return string(characters[:index]) + style.Caret(string(character)) + string(characters[index+1:])
		}
		offset += width.Of(string(character))
	}
	return row + style.Caret(" ")
}

func (self *Control) drawChoices(columns int) string {
	var labels []string
	options := self.request.Prompt.listChoices()
	for _, choice := range options {
		if choice == self.cursor && self.editor == nil {
			labels = append(labels, style.ChosenRow("["+choice.String()+"]"))
		} else {
			labels = append(labels, style.Subtle(" "+choice.String()+" "))
		}
	}

	choices := strings.Join(labels, choiceGap)
	if style.MeasureWidth(choices) <= columns {
		return choices
	}
	return fit.Line(
		columns,
		"",
		fit.Part{Text: labels[slices.Index(options, self.cursor)], Least: 1, Yields: 1, IsEssential: true},
		fit.Part{Text: style.Subtle(choiceNavigationHint), Least: 1},
	)
}
