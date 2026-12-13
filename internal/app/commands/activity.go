package commands

import (
	"fmt"
	"time"

	"crdx.org/oh/internal/app/modal"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/internal/util/strutil"
)

type activityList struct {
	runningSection  modal.Section
	finishedSection modal.Section
}

func (self *activityList) add(isLive bool, name string, status string, detail ...string) {
	section := &self.finishedSection
	if isLive {
		section = &self.runningSection
	}
	section.Add(append([]string{style.Subject(strutil.Flatten(name)), status}, detail...)...)
}

func (self *activityList) dialog(title string, empty string) modal.Content {
	self.runningSection.Heading = tr.RunningHeading
	self.finishedSection.Heading = tr.FinishedHeading
	return modal.Listing(title, empty, self.runningSection, self.finishedSection)
}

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
