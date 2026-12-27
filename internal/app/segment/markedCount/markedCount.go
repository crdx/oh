package markedCount

import (
	"strconv"

	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/pkg/ui/style"
)

type state struct {
	mark     string
	getCount func() int
}

func New(mark string, getCount func() int) segment.Factory {
	if getCount == nil {
		getCount = func() int { return 0 }
	}
	return func(segment.Options) (segment.Segment, error) {
		return state{mark: mark, getCount: getCount}, nil
	}
}

func (self state) Render(segment.Context) string {
	count := self.getCount()
	if count == 0 {
		return ""
	}

	return self.mark + " " + style.Info(strconv.Itoa(count))
}
