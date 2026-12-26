package document

import "crdx.org/oh/pkg/ui/overlay"

func (self *View) Frame(columns int, lines int) string {
	return overlay.New(self).RenderFrame(columns, lines)
}
