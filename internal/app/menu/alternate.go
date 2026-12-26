package menu

import (
	"io"
	"os"

	"crdx.org/oh/internal/app/interaction"
	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/tty"
)

const (
	enterScreen = ansi.EnterAltScreen + ansi.HideCursor + key.Enable
	leaveScreen = key.Disable + ansi.LeaveAltScreen
)

type AlternateScreen struct {
	output       io.Writer
	restore      func()
	stopWatching func()
}

func NewAlternateScreen(output io.Writer) *AlternateScreen {
	return &AlternateScreen{output: output}
}

func (self *AlternateScreen) GetOutput() io.Writer {
	return self.output
}

func (self *AlternateScreen) Choose(rows List, terminal *os.File) (int, error) {
	if rows.Len() == 0 {
		return 0, ErrCancelled
	}

	restore, err := tty.EnterRaw(terminal, self.output)
	if err != nil {
		return 0, err
	}

	defer restore()

	keys, stopReading := interaction.ReadKeypresses(terminal)
	defer stopReading()

	return choose(rows, keys, buildMeasurer(terminal), nil, self)
}

func (self *AlternateScreen) LeaveSequence() string {
	if self.restore == nil {
		return ""
	}
	return leaveScreen + ansi.HideCursor
}

func (self *AlternateScreen) Release() {
	if self.stopWatching != nil {
		self.stopWatching()
	}
	self.restore = nil
	self.stopWatching = nil
}

func (self *AlternateScreen) Close() {
	if self.restore != nil {
		self.restore()
	}
	self.Release()
}

func (self *AlternateScreen) draw(frame string) {
	if self.restore == nil {
		self.restore = func() { write(self.output, ansi.Frame(leaveScreen+ansi.ShowCursor)) }
		if tty.Is(self.output) {
			self.stopWatching = tty.RestoreOnSignal(self.restore)
		}
		frame = enterScreen + frame
	}
	write(self.output, ansi.Frame(frame))
}
