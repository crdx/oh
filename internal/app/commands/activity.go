package commands

import (
	"fmt"
	"time"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/ui/style"
)

func activityTime(duration time.Duration, isTimed bool) string {
	if !isTimed {
		return tr.UnknownDuration
	}
	return util.CompactDuration(duration.Round(time.Second))
}

func activityLabel(label string, state string) string {
	if style.IsColourEnabled() {
		return label
	}
	if label == tr.UnknownDuration {
		return state
	}
	return fmt.Sprintf(tr.ActivityWithState, label, state)
}
