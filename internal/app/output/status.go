package output

import (
	"cmp"
	"encoding/base64"

	"crdx.org/oh/pkg/ui/width"
)

const (
	progressIndeterminate = "\x1b]9;4;3\x1b\\"
	progressClear         = "\x1b]9;4;0\x1b\\"
	messageColumns        = 160
)

type Status struct {
	report string
	isBusy bool
}

var (
	IdleStatus    = Status{report: "state=idle:app=oh"}
	WorkingStatus = Status{report: "state=working:app=oh", isBusy: true}
	DoneStatus    = Status{report: "state=done:app=oh"}
	ErrorStatus   = Status{report: "state=error:app=oh"}
)

func BuildBlockedStatus(question string) Status {
	message := base64.StdEncoding.EncodeToString([]byte(width.Elide(question, messageColumns)))

	return Status{report: "state=blocked:kind=permission:app=oh:msg=" + message, isBusy: true}
}

func (self *Screen) ReportStatus(status Status) {
	if !self.canRepaint {
		return
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.setStatus(status)
}

func (self *Screen) RefreshProgress() {
	if !self.canRepaint {
		return
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()

	if self.status.isBusy {
		self.emitRaw(progressIndeterminate)
	}
}

func (self *Screen) setStatus(status Status) {
	if self.status == status {
		return
	}

	if status.isBusy && !self.status.isBusy {
		self.emitRaw(progressIndeterminate)
	} else if !status.isBusy && self.status.isBusy {
		self.emitRaw(progressClear)
	}

	self.emitRaw("\x1b]7501;" + cmp.Or(status.report, "state=clear") + "\x1b\\")
	self.status = status
}
