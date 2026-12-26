package width

import (
	"iter"
	"strings"
	"unicode/utf8"

	"crdx.org/oh/pkg/ui/escape"
	"github.com/rivo/uniseg"
)

const (
	textPresentation  = '\ufe0e'
	emojiPresentation = '\ufe0f'
	keycapCells       = 2
)

func SplitGraphemes(text string) iter.Seq2[string, int] {
	return func(yield func(string, int) bool) {
		for one := range splitGraphemes(text) {
			if !yield(one.text, one.cells) {
				return
			}
		}
	}
}

type grapheme struct {
	at    int
	text  string
	cells int
}

func splitGraphemes(text string) iter.Seq[grapheme] {
	return func(yield func(grapheme) bool) {
		state := -1

		for at := 0; at < len(text); {
			if isLoneASCII(text, at) {
				if !yield(grapheme{at: at, text: text[at : at+1], cells: 1}) {
					return
				}

				at++
				state = -1

				continue
			}

			cluster, rest, measuredWidth, newState := uniseg.FirstGraphemeClusterInString(text[at:], state)
			if !yield(grapheme{at: at, text: cluster, cells: measureGraphemeWidth(cluster, measuredWidth)}) {
				return
			}

			at = len(text) - len(rest)
			state = newState
		}
	}
}

func isLoneASCII(text string, at int) bool {
	if text[at] < ' ' || text[at] > '~' {
		return false
	}

	return at+1 == len(text) || text[at+1] < utf8.RuneSelf
}

func Of(text string) int {
	if plain, isPlain := measurePlainWidth(text); isPlain {
		return plain
	}

	cells := 0

	for at := 0; at < len(text); {
		if text[at] == '\x1b' {
			sequence := escape.GetSequence(text, at)
			cells += sequence.Cells
			at = sequence.End
			continue
		}

		end := at + 1
		for end < len(text) && text[end] != '\x1b' {
			end++
		}

		if plain, isPlain := measurePlainWidth(text[at:end]); isPlain {
			cells += plain
		} else {
			for _, graphemeCells := range SplitGraphemes(text[at:end]) {
				cells += graphemeCells
			}
		}

		at = end
	}

	return cells
}

func Cut(text string, cells int) (string, int) {
	if plain, isPlain := measurePlainWidth(text); isPlain && plain <= cells {
		return text, plain
	}

	takenCells := 0
	var keptText strings.Builder

	for at := 0; at < len(text); {
		if text[at] == '\x1b' {
			sequence := escape.GetSequence(text, at)
			if takenCells+sequence.Cells > cells {
				return keptText.String(), takenCells
			}
			keptText.WriteString(text[at:sequence.End])
			takenCells += sequence.Cells
			at = sequence.End
			continue
		}

		end := at + 1
		for end < len(text) && text[end] != '\x1b' {
			end++
		}

		for one := range splitGraphemes(text[at:end]) {
			if takenCells+one.cells > cells {
				return keptText.String(), takenCells
			}
			keptText.WriteString(one.text)
			takenCells += one.cells
		}
		at = end
	}

	return keptText.String(), takenCells
}

func SplitCells(text string) []string {
	var cells []string

	for one := range splitGraphemes(text) {
		if one.cells == 0 {
			continue
		}
		cells = append(cells, one.text)
		for range one.cells - 1 {
			cells = append(cells, "")
		}
	}

	return cells
}

func measurePlainWidth(text string) (int, bool) {
	for at := range len(text) {
		if text[at] < ' ' || text[at] > '~' {
			return 0, false
		}
	}

	return len(text), true
}

func measureGraphemeWidth(grapheme string, measuredWidth int) int {
	first, firstSize := utf8.DecodeRuneInString(grapheme)
	if firstSize == len(grapheme) {
		return measuredWidth
	}

	base := grapheme[:firstSize]

	if next, nextSize := utf8.DecodeRuneInString(grapheme[firstSize:]); isPresentation(next) {
		if next == emojiPresentation && isKeycapBase(first) {
			return keycapCells
		}

		base = grapheme[:firstSize+nextSize]
	}

	return uniseg.StringWidth(base)
}

func isPresentation(value rune) bool {
	return value == textPresentation || value == emojiPresentation
}

func isKeycapBase(value rune) bool {
	return value >= '0' && value <= '9' || value == '#' || value == '*'
}
