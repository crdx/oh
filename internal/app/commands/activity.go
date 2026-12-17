package commands

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/ui/explorer"
	"crdx.org/oh/pkg/ui/style"
)

type activity struct {
	key      string
	label    string
	state    string
	outcome  dynamic.RowState
	isLive   bool
	isHeld   bool
	isTimed  bool
	duration time.Duration
	endedAt  time.Time
}

func activityItems(activities []activity) []explorer.Item {
	var liveActivities, endedActivities []activity
	for _, subject := range activities {
		if subject.isLive {
			liveActivities = append(liveActivities, subject)
		} else {
			endedActivities = append(endedActivities, subject)
		}
	}
	slices.SortStableFunc(endedActivities, func(first activity, second activity) int {
		return second.endedAt.Compare(first.endedAt)
	})
	items := make([]explorer.Item, 0, len(activities))
	for _, subject := range liveActivities {
		items = append(items, subject.item(tr.RunningHeading))
	}
	for _, subject := range endedActivities {
		items = append(items, subject.item(tr.FinishedHeading))
	}
	return items
}

func initialActivityItem(items []explorer.Item) string {
	initialItem := ""
	for _, item := range items {
		if item.Heading == tr.RunningHeading || initialItem == "" {
			initialItem = item.Key
		}
	}
	return initialItem
}

func (self activity) item(heading string) explorer.Item {
	return explorer.Item{
		Key:     self.key,
		Heading: heading,
		Label:   self.label,
		Mark:    dynamic.Glyph(self.outcome),
		Status:  self.status(),
	}
}

func (self activity) status() string {
	if self.isLive && !self.isTimed {
		return self.styleLabel("")
	}
	return self.styleLabel(activityTime(self.duration, self.isTimed))
}

func (self activity) styleLabel(label string) string {
	label = activityLabel(label, self.state)
	if label == "" {
		return ""
	}
	switch {
	case self.isHeld:
		return style.Warning(label)
	case self.isLive:
		return style.Normal(label)
	}
	return style.Dim(label)
}

func (self activity) frameStatus(lead string, details ...string) string {
	if style.Plain(lead) == tr.UnknownDuration && slices.ContainsFunc(details, func(detail string) bool { return detail != "" }) {
		lead = ""
	}
	var status strings.Builder
	for _, part := range append([]string{lead}, details...) {
		if part == "" {
			continue
		}
		if status.Len() > 0 {
			status.WriteString(" ")
			status.WriteString(style.Subtle(tr.SegmentSeparator))
			status.WriteString(" ")
		}
		status.WriteString(part)
	}
	mark := dynamic.Glyph(self.outcome)
	if mark == "" || status.Len() == 0 {
		return mark + status.String()
	}
	return mark + " " + status.String()
}

func activityDetail(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return style.Dim(text)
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
	if label == tr.UnknownDuration || label == "" {
		return state
	}
	return fmt.Sprintf(tr.ActivityWithState, label, state)
}
