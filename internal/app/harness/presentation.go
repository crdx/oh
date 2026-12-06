package harness

import "crdx.org/oh/internal/app/output"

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
