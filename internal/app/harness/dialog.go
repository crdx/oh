package harness

import (
	"time"

	"crdx.org/oh/pkg/ui/overlay"
)

type dialog struct {
	*overlay.Dialog

	origin string
}

func (self *dialog) isFrom(origin string) bool {
	return self != nil && self.origin == origin
}

func (self *App) nextDialogRefresh() time.Time {
	if self.dialog == nil {
		return time.Time{}
	}
	return self.dialog.NextRefresh()
}
