package commands

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/explorer"
	"crdx.org/oh/pkg/ui/flow"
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

func buildActivityItems(activities []activity) []explorer.Item {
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
		items = append(items, subject.buildItem(tr.RunningHeading))
	}
	for _, subject := range endedActivities {
		items = append(items, subject.buildItem(tr.FinishedHeading))
	}
	return items
}

func chooseInitialActivityItem(items []explorer.Item) string {
	initialItem := ""
	for _, item := range items {
		if item.Heading == tr.RunningHeading || initialItem == "" {
			initialItem = item.Key
		}
	}
	return initialItem
}

func (self activity) buildItem(heading string) explorer.Item {
	return explorer.Item{
		Key:     self.key,
		Heading: heading,
		Label:   self.label,
		Mark:    self.formatEndMark(),
		Status:  self.formatStatus(),
	}
}

func (self activity) formatEndMark() string {
	if self.outcome != dynamic.Failed {
		return ""
	}
	return dynamic.GetGlyph(self.outcome)
}

func (self activity) formatStatus() string {
	return self.styleLabel(formatActivityTime(self.duration, self.isTimed))
}

func (self activity) styleLabel(label string) string {
	label = formatActivityLabel(label, self.state)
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

func (self activity) formatFrameStatus(lead string, details ...string) string {
	return flow.Join(self.listFrameParts(lead, details...), getFrameSeparator())
}

func (self activity) renderFrameRows(intent string, lead string, details ...string) document.Body {
	parts := self.listFrameParts(lead, details...)
	return func(columns int) []string {
		return call.RenderRowsUnderIntent(intent, flow.WrapRows(parts, getFrameSeparator(), columns), columns)
	}
}

func (self activity) listFrameParts(lead string, details ...string) []string {
	parts := append([]string{lead}, details...)
	index := max(slices.IndexFunc(parts, func(part string) bool { return part != "" }), 0)
	parts[index] = strutil.JoinNonEmpty(self.formatEndMark(), parts[index])
	return parts
}

func getFrameSeparator() string {
	return " " + style.Subtle(tr.SegmentSeparator) + " "
}

func formatActivityDetail(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return style.Dim(text)
}

func formatActivityTime(duration time.Duration, isTimed bool) string {
	if !isTimed {
		return ""
	}
	return util.FormatCompactDuration(duration.Round(time.Second))
}

func formatActivityLabel(label string, state string) string {
	if style.IsColourEnabled() {
		return label
	}
	if label == "" {
		return state
	}
	return fmt.Sprintf(tr.ActivityWithState, label, state)
}
