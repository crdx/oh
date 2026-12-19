package harness

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/internal/util/pathutil"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/ui/questionbox"
	"crdx.org/oh/pkg/ui/style"
)

const shellLanguage = "bash"

func (self *App) questionRows(columns int) []string {
	request := self.question.request
	if request == nil {
		return nil
	}

	prompt := request.Question
	prompt.Fields = slices.Clone(prompt.Fields)
	for index := range prompt.Fields {
		prompt.Fields[index].Value = request.Value(index)
	}
	view := questionbox.View{Cursor: self.question.cursor, Focus: self.question.focus, Caret: self.question.caret}

	if self.screen == nil {
		return questionbox.Render(prompt, view, columns, questionDecoration(false, link.Roots{}))
	}

	return questionbox.Render(prompt, view, columns, questionDecoration(self.screen.IsTerminal(), self.screen.LinkRoots()))
}

func questionDecoration(shouldRenderHyperlinks bool, pathRoots link.Roots) questionbox.Decoration {
	return questionbox.Decoration{
		Detail: highlightDetail,
		Value: func(value string) string {
			return renderFieldValue(value, shouldRenderHyperlinks, pathRoots)
		},
	}
}

func highlightDetail(language string, detail string) string {
	switch language {
	case "":
		return detail
	case shellLanguage:
		return markdown.HighlightURLs(detail)
	default:
		return markdown.Highlight(detail, detail, language, false)
	}
}

func renderFieldValue(value string, shouldRenderHyperlinks bool, pathRoots link.Roots) string {
	if relative, isBeneath := pathutil.RelativeTo(pathRoots.Scratch, value); pathRoots.Scratch != "" && isBeneath {
		value = style.ScratchAlias(link.ScratchAlias) + style.Subtle("/"+filepath.ToSlash(relative))
		if shouldRenderHyperlinks {
			return link.Render(value, pathRoots)
		}
		return value
	}
	if shouldRenderHyperlinks {
		return link.Render(value, pathRoots.WithoutScratch())
	}
	return value
}

func questionHead(prompt question.Question, countdown question.Countdown) string {
	if countdown.TimeLeft <= 0 {
		return ""
	}

	lapse := cmp.Or(prompt.Lapse, tr.CountdownLapse)
	timeLeft := util.CompactDuration((countdown.TimeLeft + time.Second - 1).Truncate(time.Second))
	if countdown.IsPaused {
		return style.Subtle(fmt.Sprintf(tr.PausedCountdown, lapse, timeLeft))
	}

	return style.Subtle(fmt.Sprintf(tr.Countdown, lapse, timeLeft))
}
