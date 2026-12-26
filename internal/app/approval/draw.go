package approval

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/bashlayout"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	detailGutter         = "❯"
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

func (self *Control) RenderRows(columns int) []string {
	if self.request == nil {
		return nil
	}
	return self.draw(columns).joinRows()
}

func (self *Control) Show(screen *output.Screen, rows []string, lastRow int) {
	picture := self.draw(screen.GetColumns())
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

func (self *Control) draw(columns int) drawing {
	prompt := self.request.Prompt
	picture := drawing{
		label:   drawLabel(prompt.Label, columns),
		intent:  drawIntent(prompt.Intent, columns),
		body:    drawDetail(prompt.Detail, prompt.Language, columns),
		choices: self.drawChoices(columns),
	}
	if len(picture.body) > 0 && len(prompt.Fields) > 0 {
		picture.body = append(picture.body, "")
	}
	for index := range prompt.Fields {
		field := &prompt.Fields[index]
		label := style.Subtle
		if field.IsEditable {
			label = style.Subject
		}
		var editor *edit.Input
		if field == self.getField() {
			editor = self.GetEditor()
			label = style.Caret
		}
		rows, caretRow := drawField(label, field.Name, field.Value, editor, columns)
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
	return width.Wrap(intent, columns)
}

func drawDetail(detail string, language string, columns int) []string {
	if detail == "" {
		return nil
	}

	mark, markStyle := call.GetToolMark(language)
	if mark == "" {
		mark, markStyle = detailGutter, style.Subject
	}
	if language == shellLanguage {
		detail = markdown.HighlightURLs(strings.Join(bashlayout.LayOutLines(detail, columns-style.MeasureWidth(mark)-1), "\n"))
	}
	return call.RenderGutterRows(markStyle(mark), strings.Split(detail, "\n"), max(columns, 1))
}

func drawField(labelStyle style.Style, name string, value string, editor *edit.Input, columns int) ([]string, int) {
	label := width.Elide(strutil.Flatten(name), max(columns/2, 1)) + ":"
	indent := style.MeasureWidth(label) + 1
	room := max(columns-indent, 1)

	var lines []string
	caretRow := 0
	if editor == nil {
		for line := range strings.SplitSeq(edit.MakeDrawable(value), "\n") {
			lines = append(lines, width.Wrap(line, room)...)
		}
	} else {
		var caretColumn int
		lines, caretRow, caretColumn = editor.LayOut(room)
		lines[caretRow] = withCaret(lines[caretRow], caretColumn)
	}

	rows := make([]string, 0, len(lines))
	lead := labelStyle(label) + " "
	for _, line := range lines {
		rows = append(rows, lead+line)
		lead = strings.Repeat(" ", indent)
	}
	return rows, caretRow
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
	for _, choice := range self.request.Prompt.listChoices() {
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
	return width.Elide(labels[self.cursor], max(columns-style.MeasureWidth(choiceNavigationHint), 1)) +
		width.Elide(style.Subtle(choiceNavigationHint), max(columns-1, 0))
}
