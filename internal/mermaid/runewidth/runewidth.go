package runewidth

import "crdx.org/oh/pkg/ui/width"

func StringWidth(text string) int {
	return width.Of(text)
}

func Cells(text string) []string {
	return width.Cells(text)
}
