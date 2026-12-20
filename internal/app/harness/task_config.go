package harness

import (
	"time"

	"crdx.org/oh/internal/app/experimental"
	"crdx.org/oh/internal/app/interrupt"
	"crdx.org/oh/pkg/tasks"
)

func configureTaskManager(manager *tasks.Manager, toggles *experimental.Toggles) {
	foregroundLimit := time.Duration(toggles.GetWholeNumber(experimental.BackgroundAfterSeconds, 0)) * time.Second
	if foregroundLimit <= 0 {
		foregroundLimit = tasks.ForegroundLimit
	}
	manager.SetForegroundLimit(foregroundLimit)
	manager.SetDetachesOnStop(detachesOnStop)
}

func detachesOnStop(cause error) bool {
	stopCause, isInterruption := interrupt.CauseOf(cause)
	return isInterruption && stopCause == interrupt.Replacement
}
