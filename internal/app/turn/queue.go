package turn

type Kind int

const (
	None Kind = iota
	Replacement
	AccessChange
	AccessNotice
	Continue
)

type PendingEntry struct {
	Message      string
	Replacement  bool
	AccessChange bool
	AccessNotice bool
	Continue     bool
}

type Queue struct {
	pendingEntry PendingEntry
}

func (self *Queue) Replace(message string) {
	self.pendingEntry.Message = message
	self.pendingEntry.Replacement = true
}

func (self *Queue) MarkAccessChange() {
	self.pendingEntry.AccessChange = true
}

func (self *Queue) MarkSilentTurn() {
	self.pendingEntry.Continue = true
}

func (self *Queue) Clear() {
	self.pendingEntry = PendingEntry{}
}

func (self *Queue) Drop() {
	self.pendingEntry = PendingEntry{AccessNotice: self.pendingEntry.AccessChange || self.pendingEntry.AccessNotice}
}

func (self *Queue) IsEmpty() bool {
	return !self.pendingEntry.Replacement && !self.pendingEntry.AccessChange &&
		!self.pendingEntry.AccessNotice && !self.pendingEntry.Continue
}

func (self *Queue) Peek() PendingEntry {
	return self.pendingEntry
}

func (self *Queue) Take() (Kind, string) {
	pendingEntry := self.pendingEntry
	self.Clear()

	switch {
	case pendingEntry.Replacement:
		return Replacement, pendingEntry.Message
	case pendingEntry.AccessChange:
		return AccessChange, ""
	case pendingEntry.AccessNotice:
		return AccessNotice, ""
	case pendingEntry.Continue:
		return Continue, ContinueMessage
	default:
		return None, ""
	}
}
