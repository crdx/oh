package document

import (
	"slices"
	"time"

	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

func ShowLive(show func(overlay.Content), load func() (Content, error)) error {
	view, err := newLive(load)
	if err != nil {
		return err
	}
	show(view)
	return nil
}

func LoadLive(load func() (Content, error)) *View {
	content, err := load()
	if err != nil {
		content = Content{Body: BuildText(style.FormatError(err))}
	}
	content.load = load
	return New(content)
}

func newLive(load func() (Content, error)) (*View, error) {
	content, err := load()
	if err != nil {
		return nil, err
	}
	content.load = load
	return New(content), nil
}

func (self *View) IsLive() bool {
	return self.content.load != nil
}

func (self *View) Refresh(time.Time) {
	if self.IsLive() {
		self.reload()
	}
}

func (self *View) reload() {
	previous := self.content
	content, err := previous.load()
	if err != nil {
		failure := Content{Title: previous.Title, Body: BuildText(style.FormatError(err))}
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
	self.content = content
	if self.columns > 0 {
		self.pin(self.content)
		self.replaceRows(self.frameRows(self.content))
	}
}

func (self *View) replaceRows(rows []string) {
	if slices.Equal(self.rows, rows) {
		return
	}
	if self.offset == self.getLastOffset() && (self.offset > 0 || self.content.StartAtBottom) {
		self.offset = len(rows) - self.height
	} else if self.offset > 0 {
		visible := self.rows[self.offset:min(self.offset+self.height, len(self.rows))]
		self.offset = findAnchoredOffset(visible, rows, self.offset)
	}
	self.rows = rows
	self.clamp()
}

func findAnchoredOffset(visible []string, rows []string, fallback int) int {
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
