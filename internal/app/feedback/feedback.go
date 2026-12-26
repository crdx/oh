package feedback

import (
	"fmt"
	"strings"
	"time"

	"crdx.org/oh/internal/app/painter"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

type Source int

const (
	System Source = iota
	Command
	Config
	Confirmation
	UnknownSettings
)

func (self Source) CanBeDismissed() bool {
	switch self {
	case Command, Confirmation, UnknownSettings:
		return true
	case System, Config:
		return false
	default:
		return false
	}
}

type Message struct {
	Text               string
	Status             agent.Status
	HasOwnStyle        bool
	IsListing          bool
	ContinuationIndent int
	DismissAfter       time.Duration
}

type State struct {
	source    Source
	message   Message
	expiresAt time.Time
}

func (self *State) Show(source Source, message Message, now time.Time) {
	*self = State{source: source, message: message}
	if message.DismissAfter > 0 {
		self.expiresAt = now.Add(message.DismissAfter)
	}
}

func (self *State) Clear(source Source) {
	if self.message.Text != "" && self.source == source {
		*self = State{}
	}
}

func (self *State) CanBeDismissed() bool {
	return !self.IsEmpty() && self.source.CanBeDismissed()
}

func (self *State) Dismiss() bool {
	if !self.CanBeDismissed() {
		return false
	}

	*self = State{}

	return true
}

func (self *State) ClearExpired(at time.Time) {
	if !self.expiresAt.IsZero() && !at.Before(self.expiresAt) {
		*self = State{}
	}
}

func (self *State) GetNextRefresh(at time.Time) time.Time {
	if self.expiresAt.IsZero() || !at.Before(self.expiresAt) {
		return time.Time{}
	}

	return self.expiresAt.Add(-time.Duration(self.countSecondsLeft(at)-1) * time.Second)
}

func (self *State) GetMessage() Message {
	return self.message
}

func (self *State) IsEmpty() bool {
	return self.message.Text == ""
}

func (self *State) Render(columns int, now time.Time) []string {
	if self.IsEmpty() {
		return nil
	}

	text := self.message.Text
	if countdown := self.formatCountdown(now); countdown != "" {
		text += " " + countdown
	}

	if self.message.IsListing {
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			if !self.message.HasOwnStyle {
				line = painter.ChooseNoticeStyle(self.message.Status).Over(line)
			}
			if columns > 0 {
				line = width.Elide(line, columns)
			}
			lines[i] = line
		}

		return lines
	}

	if !self.message.HasOwnStyle {
		text = painter.ChooseNoticeStyle(self.message.Status).Over(text)
	}
	return width.WrapIndented(text, columns, self.message.ContinuationIndent)
}

func (self *State) formatCountdown(now time.Time) string {
	if self.expiresAt.IsZero() {
		return ""
	}

	if !now.Before(self.expiresAt) {
		return ""
	}

	return style.Subtle(fmt.Sprintf(tr.DismissCountdown, self.countSecondsLeft(now)))
}

func (self *State) countSecondsLeft(at time.Time) int {
	return int((self.expiresAt.Sub(at) + time.Second - 1) / time.Second)
}
