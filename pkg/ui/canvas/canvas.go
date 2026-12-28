package canvas

import (
	"slices"
	"time"

	"crdx.org/oh/pkg/ui/fit"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/width"
)

const RightPadding = 1

type Content struct {
	title    string
	progress string
	rows     []string
}

func New(title string, rows []string) Content {
	return Content{title: title, rows: slices.Clone(rows)}
}

func (self Content) WithProgress(progress string) Content {
	self.progress = progress
	return self
}

func (self Content) GetTitle() string { return self.title }

func (self Content) GetProgress() string { return self.progress }

func (Content) GetStatus() string { return "" }

func (self Content) Draw(columns int, lines int) []string {
	rows := slices.Clone(self.rows)
	if len(rows) > lines {
		rows = append(rows[:lines-1], width.VerticalEllipsis)
	}
	for index, row := range rows {
		rows[index] = fit.Cut(max(1, columns-RightPadding), row)
	}
	return rows
}

func (Content) Apply(key.Key) bool { return false }

func (Content) Refresh(time.Time) {}

func (Content) IsLive() bool { return false }
