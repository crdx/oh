package modal

import (
	"slices"
	"time"

	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/util/strutil"
)

const refreshInterval = time.Second

func ShowLive(show func(Content), load func() (Content, error)) error {
	content, err := load()
	if err != nil {
		return err
	}
	content.load = load
	show(content)
	return nil
}

func (self *Dialog) NextRefresh() time.Time {
	if self == nil {
		return time.Time{}
	}
	return self.refreshAt
}

func (self *Dialog) Refresh(now time.Time) {
	if self.content.load == nil || now.Before(self.refreshAt) {
		return
	}
	isFirstFrame := self.refreshAt.IsZero()
	self.refreshAt = now.Add(refreshInterval)
	if isFirstFrame {
		return
	}

	previous := self.content
	content, err := previous.load()
	if err != nil {
		failure := Content{Title: previous.Title, Text: style.Error(err)}
		if previous.Status != "" {
			failure.Status = style.Failure(strutil.Flatten(err.Error()))
			failure.Text = ""
		}
		if self.loadFailure == nil || self.loadFailure.content.Text != failure.Text || self.loadFailure.content.Status != failure.Status {
			self.loadFailure = New(failure)
		}
		return
	}
	self.loadFailure = nil
	content.load = previous.load
	oldPage := self.pageContent()
	if self.page == len(previous.Previous) && self.offset == self.lastOffset() {
		self.page = len(content.Previous)
	} else {
		self.page = min(max(0, self.page+previous.firstPage()-content.firstPage()), len(content.Previous))
	}
	self.content = content
	page := self.pageContent()
	if self.columns > 0 && (content.hasPreviousPages() != previous.hasPreviousPages() ||
		page.RenderRows != nil || oldPage.RenderRows != nil || page.Text != oldPage.Text ||
		page.Status != oldPage.Status && (self.needsFooter(page.Status) || self.needsFooter(oldPage.Status)) ||
		!slices.EqualFunc(page.Sections, oldPage.Sections, sameSection)) {
		self.replaceRows(self.frameRows(page))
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
