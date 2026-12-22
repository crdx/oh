package painter

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/bashlayout"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	detailGutter         = "❯"
	optionGap            = " "
	optionNavigationHint = " ←/→"
	lapseFallback        = "auto-cancels"
	shellLanguage        = "bash"
)

func RenderQuestion(question question.Question, cursor int, columns int) []string {
	rows := renderQuestionHead(question, columns)

	if details := renderQuestionDetail(question, columns); len(details) > 0 {
		rows = append(rows, "")
		rows = append(rows, details...)
	}

	return append(rows, "", renderOptions(question, cursor, columns))
}

func QuestionPinnedRows(question question.Question, columns int) int {
	headRows := len(renderQuestionHead(question, columns))
	if question.Detail == "" {
		return headRows
	}

	return headRows + 1
}

func QuestionYieldingRows(question question.Question, columns int) (int, int) {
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

func QuestionHead(question question.Question, countdown question.Countdown) string {
	return renderCountdown(question.Lapse, countdown)
}

func renderQuestionLabel(label string, columns int) []string {
	labelStyle := NoticeStyle(agent.WarningStatus)
	rows := width.Wrap(label, columns)

	for index, row := range rows {
		rows[index] = labelStyle.Over(row)
	}

	return rows
}

func renderQuestionDetail(question question.Question, columns int) []string {
	if question.Detail == "" {
		return nil
	}

	mark, markStyle := detailMark(question.Language)
	if question.Language == shellLanguage {
		question.Detail = strings.Join(bashlayout.Lines(question.Detail, columns-style.Width(mark)-1), "\n")
	}
	return call.GutterRows(markStyle(mark), strings.Split(highlightedDetail(question), "\n"), max(columns, 1))
}

func highlightedDetail(question question.Question) string {
	switch question.Language {
	case "":
		return question.Detail
	case shellLanguage:
		return markdown.HighlightURLs(question.Detail)
	default:
		return markdown.Highlight(question.Detail, question.Detail, question.Language, false)
	}
}

func detailMark(language string) (string, style.Style) {
	if mark, markStyle := call.ToolMark(language); mark != "" {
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

func renderCountdown(lapse string, countdown question.Countdown) string {
	if countdown.TimeLeft <= 0 {
		return ""
	}

	if lapse == "" {
		lapse = lapseFallback
	}

	timeLeft := util.CompactDuration((countdown.TimeLeft + time.Second - 1).Truncate(time.Second))
	if countdown.IsPaused {
		return style.Subtle(fmt.Sprintf(tr.PausedCountdown, lapse, timeLeft))
	}

	return style.Subtle(fmt.Sprintf(tr.Countdown, lapse, timeLeft))
}
