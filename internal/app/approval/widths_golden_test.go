package approval

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/ui/key"
)

func TestGoldenAnApprovalAtEveryWidth(t *testing.T) {
	draw := func(control *Control) string {
		return golden.DrawAtEveryWidth(60, func(columns int) []string { return control.RenderRows(columns, link.Roots{}) })
	}
	request := postRequest()
	request.Fields[0].Name = "destination channel 界"
	fields := standing(ForTool("post", "", request))

	navigated := standing(ForTool("post", "", postRequest()))
	navigated.Press(key.Key{Code: key.Right})

	golden.Assert(t, "widths.ansi", strings.Join([]string{
		"=== fields ===\n", draw(fields),
		"=== a later choice ===\n", draw(navigated),
	}, ""))
}
