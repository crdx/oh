package document

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/ui/style"
)

func TestGoldenADocumentAtEveryWidth(t *testing.T) {
	unwrapped := func(text string) Body {
		return func(int) []string { return strings.Split(text, "\n") }
	}
	view := New(Content{
		Title: "A document",
		Head:  unwrapped(style.Subject("a pinned head that is never wrapped")),
		Body:  unwrapped(strings.Repeat("a row that is never wrapped 界\n", 9) + style.Subtle("last")),
	})
	golden.Assert(t, "widths.ansi", golden.DrawAtEveryWidth(44, func(columns int) []string { return view.Draw(columns, 8) }))
}
