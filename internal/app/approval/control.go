package approval

import (
	"slices"
	"time"

	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/schedule"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/ui/key"
)

const FocusLossGrace = 5 * time.Second

type Control struct {
	Broker   *Broker
	Announce func(prompt Prompt) func()

	request      *Request
	cursor       Choice
	editor       *fieldEditor
	scroll       int
	isHandingOff bool
	isAnnounced  bool
	announceAt   time.Time
	withdraw     func()
}

func (self *Control) Open() func() {
	if self.Broker == nil {
		return func() {}
	}
	return self.Broker.Open()
}

func (self *Control) GetChanges() <-chan struct{} {
	if self.Broker == nil {
		return nil
	}
	return self.Broker.GetChanges()
}

func (self *Control) IsStanding() bool {
	return self.request != nil
}

func (self *Control) GetLabel() string {
	return self.request.Prompt.Label
}

func (self *Control) GetEditor() *edit.Input {
	if self.editor == nil {
		return nil
	}
	return self.editor.Input
}

func (self *Control) Refresh(isFocused bool) bool {
	view := self.Broker.buildPresentation()
	if view.state == handingOff {
		if self.request != nil && !self.isHandingOff {
			self.withdrawAnnouncement()
			self.isHandingOff = true
		}
		return false
	}
	if view.request == self.request {
		return false
	}

	self.withdrawAnnouncement()
	self.isHandingOff = false
	self.leaveField()
	self.request = view.request
	self.cursor = Allow
	self.scroll = 0
	if self.request != nil && !isFocused {
		self.announce()
	}
	return true
}

func (self *Control) Press(keypress key.Key) {
	switch {
	case self.isHandingOff:
	case self.editor != nil:
		self.edit(keypress)
	case keypress.IsCancel():
		self.request.Choose(Deny)
	case keypress.Code == key.Enter:
		self.request.Choose(self.cursor)
	case keypress.Code == key.Up:
		self.scroll++
	case keypress.Code == key.Down:
		self.scroll = max(self.scroll-1, 0)
	case isTab(keypress) && self.canEdit():
		self.moveField(keypress)
	case keypress.Code == key.Left:
		self.moveCursor(-1)
	case keypress.Code == key.Right || isTab(keypress):
		self.moveCursor(1)
	}
}

func (self *Control) GetNextRefresh(at time.Time) time.Time {
	if self.getCountdown(at).TimeLeft <= 0 {
		return self.announceAt
	}
	return schedule.FindSoonest(schedule.CalculateNextTick(at, time.Second), self.announceAt)
}

func (self *Control) ObserveFocus(isFocused bool, at time.Time) {
	if self.request == nil || self.isHandingOff || self.isAnnounced {
		return
	}

	self.announceAt = time.Time{}
	if !isFocused {
		self.announceAt = at.Add(FocusLossGrace)
	}
}

func (self *Control) AnnounceUnseen(at time.Time) {
	if self.request != nil && !self.announceAt.IsZero() && !at.Before(self.announceAt) {
		self.announce()
	}
}

func (self *Control) moveCursor(step int) {
	count := len(self.request.Prompt.listChoices())
	self.cursor = Choice((int(self.cursor) + step + count) % count)
}

func (self *Control) canEdit() bool {
	return slices.ContainsFunc(self.request.Prompt.Fields, func(field protocol.Field) bool { return field.IsEditable })
}

func (self *Control) edit(keypress key.Key) {
	isPasting := self.editor.IsPasting()
	switch {
	case !isPasting && keypress.IsCancel():
		self.leaveField()
	case !isPasting && (isTab(keypress) || keypress.Code == key.Enter && keypress.Mod == 0):
		self.moveField(keypress)
	default:
		self.editor.Apply(keypress, false)
	}
}

func (self *Control) moveField(keypress key.Key) {
	stops := []*protocol.Field{nil}
	for index := range self.request.Prompt.Fields {
		if field := &self.request.Prompt.Fields[index]; field.IsEditable {
			stops = append(stops, field)
		}
	}
	step := 1
	if keypress.Mod.Has(key.Shift) {
		step = len(stops) - 1
	}
	next := stops[(slices.Index(stops, self.getField())+step)%len(stops)]
	self.leaveField()
	if next != nil {
		self.editor = openField(next)
	}
}

func (self *Control) getField() *protocol.Field {
	if self.editor == nil {
		return nil
	}
	return self.editor.field
}

func (self *Control) leaveField() {
	if self.editor != nil {
		self.editor.save()
		self.editor = nil
	}
}

func (self *Control) getCountdown(at time.Time) Countdown {
	if self.request == nil {
		return Countdown{}
	}
	countdown, _ := self.request.GetCountdown(at)
	return countdown
}

func (self *Control) announce() {
	self.isAnnounced = true
	self.announceAt = time.Time{}
	if self.Announce != nil {
		self.withdraw = self.Announce(self.request.Prompt)
	}
}

func (self *Control) withdrawAnnouncement() {
	self.isAnnounced = false
	self.announceAt = time.Time{}
	if self.withdraw != nil {
		self.withdraw()
		self.withdraw = nil
	}
}

func isTab(keypress key.Key) bool {
	return keypress.Code == key.Rune && keypress.Value == '\t'
}
