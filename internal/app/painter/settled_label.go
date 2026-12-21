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

func (self settledLabel) LeadWidth() int { return 0 }

func (self settledLabel) Width() int {
	identity := self.Label
	identity.Intent = ""

	return identity.Width()
}

func (self settledLabel) Elide(room int) dynamic.Label {
	intentRoom := room - self.Width() - 1
	switch {
	case intentRoom >= width.Of(self.Intent):
	case intentRoom < shortestRowIntent:
		self.Intent = ""
	default:
		self.Intent = width.Elide(self.Intent, intentRoom)
	}
	if self.Intent != "" {
		room -= width.Of(self.Intent) + 1
	}

	self.Name = width.Elide(self.Name, room)
	room -= width.Of(self.Name) + 1

	if room < min(width.Of(self.Qualifier), shortestRowQualifier) {
		room = 0
	}
	self.Qualifier = width.Elide(self.Qualifier, room)

	return self
}
