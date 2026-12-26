package scrollbar

import "crdx.org/oh/pkg/ui/style"

const (
	thumbCell = "█"
	trackCell = "░"
)

func MeasureThumb(span int, visible int, offset int, last int) (int, int) {
	size := max(1, span*visible/(last+visible))
	start := 0
	if last > 0 && span > size {
		start = offset * (span - size) / last
	}
	return start, size
}

func RenderCell(isThumb bool) string {
	if isThumb {
		return style.Accent(thumbCell)
	}
	return style.Subtle(trackCell)
}
