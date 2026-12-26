package painter

import (
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/pkg/ui/fit"
	"crdx.org/oh/pkg/ui/style"
)

const (
	shortestRowIntent = 12
	shortestRowDetail = 4
)

type settledLabel struct {
	name   string
	detail string
	intent string
}

func (self settledLabel) ListParts(int) []fit.Part {
	return []fit.Part{
		{Text: style.Reasoning(self.intent), Least: shortestRowIntent, Yields: dynamic.AsideYield},
		{Text: style.Code(self.name), Least: 1, Yields: dynamic.CallYield, IsEssential: true},
		{Text: style.Qualifier(self.detail), Least: shortestRowDetail, Yields: dynamic.DetailYield},
	}
}
