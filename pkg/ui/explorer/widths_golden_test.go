package explorer

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

func TestGoldenAListAtEveryWidth(t *testing.T) {
	items := []Item{
		{Key: "a", Heading: "Running in the background", Label: style.Subject("alpha") + " checks every golden", Status: "✓ 12s", Mark: "•"},
		{Key: "b", Heading: "Running in the background", Label: "bravo waits for alpha", Status: "4m 2s"},
		{Key: "c", Heading: "Finished", Label: "charlie has no status at all", Mark: "•"},
	}
	draw := func(items ...Item) string {
		self := newFixture(t, "a", items...)
		self.press(key.Escape)
		return golden.DrawAtEveryWidth(60, func(columns int) []string { return self.view.Draw(columns, 7) })
	}
	golden.Assert(t, "widths.ansi", strings.Join([]string{
		"=== items ===\n", draw(items...),
		"=== nothing to list ===\n", draw(),
	}, ""))
}
