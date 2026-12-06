package menu

import (
	"io"
	"os"

	"crdx.org/oh/internal/app/ansi"
	"crdx.org/oh/internal/app/interaction"
	"crdx.org/oh/internal/app/tty"
)

type AlternateScreen struct {
	output       io.Writer
	restore      func()
	stopWatching func()
}

func NewAlternateScreen(output io.Writer) *AlternateScreen {
	return &AlternateScreen{output: output}
}

func (self *AlternateScreen) Output() io.Writer {
	return self.output
}

func (self *AlternateScreen) Choose(rows List, terminal *os.File) (int, error) {
	if rows.Len() == 0 {
		return 0, ErrCancelled
	}

	restore, err := tty.Raw(terminal, self.output)
	if err != nil {
		return 0, err
	}

	defer restore()

	keys, stopReading := interaction.Keypresses(terminal)
	defer stopReading()

	return choose(rows, keys, measuring(terminal), nil, self)
}

func (self *AlternateScreen) LeaveSequence() string {
	if self.restore == nil {
		return ""
	}
	return ansi.LeaveAltScreen + ansi.HideCursor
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
		self.restore = func() { write(self.output, ansi.Frame(ansi.LeaveAltScreen+ansi.ShowCursor)) }
		if tty.Is(self.output) {
			self.stopWatching = tty.RestoreOnSignal(self.restore)
		}
		frame = enterScreen + frame
	}
	write(self.output, ansi.Frame(frame))
}
