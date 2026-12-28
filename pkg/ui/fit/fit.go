package fit

import (
	"slices"
	"strings"

	"crdx.org/oh/pkg/ui/width"
)

type Part struct {
	Text        string
	Shorter     []string
	Least       int
	Yields      int
	IsEssential bool
	Fills       bool
}

func Line(columns int, gap string, parts ...Part) string {
	texts := Share(columns, width.Of(gap), parts...)
	texts = slices.DeleteFunc(texts, func(text string) bool { return width.Of(text) == 0 })
	return strings.TrimRight(strings.Join(texts, gap), " ")
}

func Ends(columns int, gap string, left string, right string) string {
	return Line(columns, gap, Part{Text: left, Least: 1, IsEssential: true, Fills: true}, Part{Text: right, Yields: 1})
}

func Pad(columns int, text string) string {
	text = Cut(columns, text)
	return text + strings.Repeat(" ", max(columns-width.Of(text), 0))
}

func Cut(columns int, text string) string {
	if columns <= 0 {
		return text
	}
	return width.Elide(text, columns)
}

func CutStart(columns int, text string) string {
	return width.ElideStart(text, columns)
}
