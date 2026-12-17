package modal

import "crdx.org/oh/pkg/ui/overlay"

func (self *Dialog) Frame(columns int, lines int) string {
	return overlay.New(self).Frame(columns, lines)
}
