package flow

import (
	"strings"

	"crdx.org/oh/pkg/ui/width"
)

func Join(parts []string, separator string) string {
	return strings.Join(nonEmpty(parts), separator)
}

func Rows(parts []string, separator string, columns int) []string {
	parts = nonEmpty(parts)
	if columns <= 0 {
		if len(parts) == 0 {
			return nil
		}
		return []string{strings.Join(parts, separator)}
	}
	var rows []string
	current := ""
	for _, part := range parts {
		if current != "" {
			if extendedRow := current + separator + part; width.Of(extendedRow) <= columns {
				current = extendedRow
				continue
			}
			rows = append(rows, current)
		}
		partRows := width.Wrap(part, columns)
		if len(partRows) == 1 {
			current = partRows[0]
			continue
		}
		rows = append(rows, partRows...)
		current = ""
	}
	if current != "" {
		rows = append(rows, current)
	}
	return rows
}

func nonEmpty(parts []string) []string {
	var result []string
	for _, part := range parts {
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}
