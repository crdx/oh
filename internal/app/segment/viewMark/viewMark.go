package viewMark

import (
	"crdx.org/oh/internal/app/segment"
)

const fallbackMark = "💬"

type state struct {
	getViewIcon func() (string, bool)
}

func New(getViewIcon func() (string, bool)) segment.Factory {
	if getViewIcon == nil {
		getViewIcon = func() (string, bool) { return "", false }
	}
	return func(segment.Options) (segment.Segment, error) {
		return state{getViewIcon: getViewIcon}, nil
	}
}

func (self state) Render(segment.Context) string {
	icon, isViewCycled := self.getViewIcon()
	switch {
	case !isViewCycled:
		return ""
	case icon == "":
		return fallbackMark
	default:
		return icon
	}
}
