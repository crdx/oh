package painter

import (
	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/pkg/ui/width"
)

const (
	shortestRowIntent    = 12
	shortestRowQualifier = 4
)

type settledLabel struct {
	call.Label
}

func (self settledLabel) MeasureLeadWidth() int { return 0 }

func (self settledLabel) MakeLean() dynamic.Label { return self }

func (self settledLabel) MeasureWidth() int {
	identity := self.Label
	identity.ModelIntent = ""

	return identity.MeasureWidth()
}

func (self settledLabel) Elide(room int) dynamic.Label {
	intentRoom := room - self.MeasureWidth() - 1
	switch {
	case intentRoom >= width.Of(self.ModelIntent):
	case intentRoom < shortestRowIntent:
		self.ModelIntent = ""
	default:
		self.ModelIntent = width.Elide(self.ModelIntent, intentRoom)
	}
	if self.ModelIntent != "" {
		room -= width.Of(self.ModelIntent) + 1
	}

	self.Name = width.Elide(self.Name, room)
	room -= width.Of(self.Name) + 1

	if room < min(width.Of(self.Qualifier), shortestRowQualifier) {
		room = 0
	}
	self.Qualifier = width.Elide(self.Qualifier, room)

	return self
}
