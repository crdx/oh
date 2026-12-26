package umwelt

import (
	"strings"

	"crdx.org/oh/internal/app/output"
)

func stageOpening(screen *output.Screen, leaveAlternate string, shouldReset bool) func() {
	present := screen.Hold()
	if leaveAlternate != "" {
		screen.WriteEscape(leaveAlternate)
	}
	if shouldReset {
		screen.Reset()
	}
	return present
}

func presentPreparationNotices(screen *output.Screen, notices string) {
	if notices == "" {
		return
	}

	screen.DrawLine(strings.TrimRight(notices, "\r\n"))
	if strings.HasSuffix(notices, "\n\n") {
		screen.RequestBlank()
	}
}
