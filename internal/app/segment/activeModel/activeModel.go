package activeModel

import (
	"slices"
	"strings"

	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/segment/fastMode"
	"crdx.org/oh/internal/app/segment/fit"
	"crdx.org/oh/pkg/ui/style"
)

const (
	filledSquare      = "▪"
	emptySquare       = "▫"
	unsupportedSquare = "·"
)

type Settings struct {
	Name         string
	Effort       string
	EffortLevels []string
	IsFast       bool
	IsSimulated  bool
}

type state struct {
	settings Settings
}

func New(settings Settings) segment.Factory {
	return func(segment.Options) (segment.Segment, error) {
		return state{settings: settings}, nil
	}
}

func RenderLabel(settings Settings) string {
	return state{settings: settings}.BuildLadder(segment.Context{})[0]
}

func (self state) Render(context segment.Context) string {
	return self.BuildLadder(context)[0]
}

func (self state) BuildLadder(segment.Context) []string {
	spelledName := self.renderBadge(model.BuildDisplayName(self.settings.Name), " ")
	shortName := self.renderBadge(model.BuildShortName(self.settings.Name), "")

	squares := renderThinkingSquares(self.settings.Effort, self.settings.EffortLevels)
	if squares == "" {
		return fit.BuildLadder(spelledName, shortName, "")
	}

	thinking := " " + styleThinkingSquares(squares)

	return fit.BuildLadder(spelledName+thinking, shortName+thinking, shortName, "")
}

func (self state) renderBadge(name []string, gap string) string {
	badge := self.paint(name[0])
	if len(name) > 1 {
		badge += gap + style.Subtle(name[1])
	}
	if self.settings.IsFast {
		badge = fastMode.GetMark(true) + " " + badge
	}

	return badge
}

func (self state) paint(name string) string {
	if self.settings.IsSimulated {
		return style.Simulation(name)
	}

	return style.Normal(name)
}

func renderThinkingSquares(effort string, effortLevels []string) string {
	ladder := model.EffortOrder[1:]

	if !slices.ContainsFunc(ladder, func(level string) bool { return slices.Contains(effortLevels, level) }) {
		return ""
	}

	var squares strings.Builder

	for _, level := range ladder {
		switch {
		case !slices.Contains(effortLevels, level):
			squares.WriteString(unsupportedSquare)
		case level == effort:
			squares.WriteString(filledSquare)
		default:
			squares.WriteString(emptySquare)
		}
	}

	return squares.String()
}

func styleThinkingSquares(squares string) string {
	var renderedText strings.Builder
	var subtle strings.Builder

	flushSubtle := func() {
		if subtle.Len() > 0 {
			renderedText.WriteString(style.Subtle(subtle.String()))
			subtle.Reset()
		}
	}

	for _, square := range squares {
		if string(square) == filledSquare {
			flushSubtle()
			renderedText.WriteString(style.ChosenRow(string(square)))
		} else {
			subtle.WriteRune(square)
		}
	}
	flushSubtle()

	return renderedText.String()
}
