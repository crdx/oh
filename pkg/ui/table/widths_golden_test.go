package table

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/ui/style"
)

func TestGoldenATableAtEveryWidth(t *testing.T) {
	draw := func(columns ...Column) string {
		subject := New(columns...)
		return golden.DrawAtEveryWidth(70, func(columns int) []string {
			return []string{
				subject.RenderHeader(columns),
				subject.RenderRow([]string{"chewy-sardine", "why does the spinner stutter when a tool runs", "Sonnet 5", "12", "just now"}, columns),
				subject.RenderRow([]string{"thick-poodle-of-the-north", "日本語です", "—", "4", "37m ago"}, columns),
			}
		})
	}
	agent := Column{Title: "Agent", Width: 15}
	title := Column{Title: "Title", Width: 12, IsFlex: true}
	model := Column{Title: "Model", Width: 10, Rank: 2, Style: style.Subtle}
	messages := Column{Title: "Messages", Width: 8, Align: Right, Rank: 1}
	last := Column{Title: "Last", Width: 9, Align: Right}
	fixedTitle := Column{Title: "Title", Width: 20}

	golden.Assert(t, "widths.ansi", strings.Join([]string{
		"=== a flexible column in the middle ===\n", draw(agent, title, model, messages, last),
		"=== no flexible column ===\n", draw(agent, fixedTitle, model, messages, last),
	}, ""))
}
