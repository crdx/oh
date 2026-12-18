package modal

import (
	"slices"
	"time"

	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

func ShowLive(show func(overlay.Content), load func() (Content, error)) error {
	dialog, err := newLive(load)
	if err != nil {
		return err
	}
	show(dialog)
	return nil
}

func Live(load func() (Content, error)) *Dialog {
	content, err := load()
	if err != nil {
		content = Content{Body: Text(style.Error(err))}
	}
	content.load = load
	return New(content)
}

func newLive(load func() (Content, error)) (*Dialog, error) {
	content, err := load()
	if err != nil {
		return nil, err
	}
	content.load = load
	return New(content), nil
}

func (self *Dialog) IsLive() bool {
	return self.content.load != nil
}

func (self *Dialog) Refresh(time.Time) {
	if self.IsLive() {
		self.reload()
	}
}

func (self *Dialog) reload() {
	previous := self.content
	content, err := previous.load()
	if err != nil {
		failure := Content{Title: previous.Title, Body: Text(style.Error(err))}
		if previous.Status != "" {
			failure = Content{Title: previous.Title, Status: style.Failure(strutil.Flatten(err.Error()))}
		}
		if self.loadFailure == nil || self.failure != err.Error() {
			self.loadFailure = New(failure)
			self.failure = err.Error()
		}
		return
	}
	self.loadFailure = nil
	content.load = previous.load
	if self.page == len(previous.Previous) && self.offset == self.lastOffset() {
		self.page = len(content.Previous)
	} else {
		self.page = min(max(0, self.page+previous.firstPage()-content.firstPage()), len(content.Previous))
	}
	self.content = content
	if self.columns > 0 {
		self.pin(self.pageContent())
		self.replaceRows(self.frameRows(self.pageContent()))
	}
}

func (self Content) firstPage() int {
	if !self.hasPreviousPages() {
		return 1
	}
	return self.Previous[0].Number
}

func (self *Dialog) replaceRows(rows []string) {
	if slices.Equal(self.rows, rows) {
		return
	}
	if self.offset == self.lastOffset() && (self.offset > 0 || self.content.StartAtBottom) {
		self.offset = len(rows) - self.height
	} else if self.offset > 0 {
		visible := self.rows[self.offset:min(self.offset+self.height, len(self.rows))]
		self.offset = anchoredOffset(visible, rows, self.offset)
	}
	self.rows = rows
	self.clamp()
}

func anchoredOffset(visible []string, rows []string, fallback int) int {
	const missing = -1
	positions := make(map[string]int, len(visible))
	for _, row := range visible {
		if row != "" {
			positions[row] = missing
		}
	}
	for index, row := range rows {
		if position, isWanted := positions[row]; isWanted {
			if position == missing {
				positions[row] = index
			} else {
				delete(positions, row)
			}
		}
	}
	for index, row := range visible {
		if position, isFound := positions[row]; isFound && position >= 0 {
			return position - index
		}
	}
	return fallback
}
