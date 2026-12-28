package golden

import (
	"fmt"
	"strings"

	"crdx.org/oh/pkg/strutil"
)

func DrawAtEveryWidth(widest int, draw func(columns int) []string) string {
	var drawings [][]string
	tallest := 0
	for columns := widest; columns > 0; columns-- {
		rows := draw(columns)
		drawings = append(drawings, rows)
		tallest = max(tallest, len(rows))
	}

	var output strings.Builder
	for index := range tallest {
		fmt.Fprintf(&output, "── row %d\n", index+1)
		previous := ""
		for at, rows := range drawings {
			row := "(not drawn)"
			if index < len(rows) {
				row = strutil.ShowEscapes(rows[index])
			}
			if at == 0 || row != previous {
				fmt.Fprintf(&output, "%3d %s\n", widest-at, row)
			}
			previous = row
		}
	}
	return output.String()
}
