package dropdown_test

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/app/dropdown"
	"crdx.org/oh/internal/golden"
)

func TestGoldenADropdownAtEveryWidth(t *testing.T) {
	options := []dropdown.Option{
		{Label: "internal/app/call/call.go", Detail: "edited just now"},
		{Label: "README.md", Detail: "edited 3d ago"},
		{Label: "docs/日本語.md"},
	}
	draw := func(options []dropdown.Option, elision dropdown.Elision) string {
		menu := openMenu(options, len(options)*8)
		menu.SetElision(elision)
		menu.Apply(down)
		return golden.DrawAtEveryWidth(50, func(columns int) []string { return menu.RenderRows(columns, 4) })
	}
	golden.Assert(t, "widths.ansi", strings.Join([]string{
		"=== cut at the end ===\n", draw(options, dropdown.ElideEnd),
		"=== cut at the start ===\n", draw(options, dropdown.ElideStart),
		"=== nothing to choose ===\n", draw(nil, dropdown.ElideEnd),
	}, ""))
}
