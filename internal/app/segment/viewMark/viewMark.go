package viewMark

import (
	"crdx.org/oh/internal/app/segment"
)

const mark = "💬"

type state struct {
	isViewCycled func() bool
}

func New(isViewCycled func() bool) segment.Factory {
	if isViewCycled == nil {
		isViewCycled = func() bool { return false }
	}
	return func(segment.Options) (segment.Segment, error) {
		return state{isViewCycled: isViewCycled}, nil
	}
}

func (self state) Render(segment.Context) string {
	if !self.isViewCycled() {
		return ""
	}

	return mark
}
