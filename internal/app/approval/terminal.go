package approval

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"time"

	"crdx.org/oh/internal/app/interaction"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/tty"
)

func AskOnTerminal(ctx context.Context, terminal *os.File, writer io.Writer, prompt Prompt) (bool, error) {
	restore, err := tty.Raw(terminal, writer)
	if err != nil {
		return false, err
	}
	defer restore()

	screen := output.New(writer)
	screen.WriteEscape(key.Enable)
	defer screen.WriteEscape(key.Disable)
	defer screen.Release(false)

	keys, stopReading := interaction.Keypresses(terminal)
	defer stopReading()
	resizes := interaction.Resizes()
	defer signal.Stop(resizes)

	err = answerFrom(ctx, keys, resizes, screen, prompt)
	if _, isRefused := errors.AsType[*tool.ExplanationError](err); isRefused {
		return false, nil
	}
	return err == nil, err
}

func answerFrom(ctx context.Context, keys <-chan key.Key, resizes <-chan os.Signal, screen *output.Screen, prompt Prompt) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	control := &Control{Broker: NewBroker()}
	defer control.Open()()

	answers := make(chan error, 1)
	go func() { answers <- control.Broker.Ask(ctx, permission.Setting{}, prompt) }()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-answers:
			return err
		case keypress, isOpen := <-keys:
			if !isOpen {
				return io.ErrUnexpectedEOF
			}
			if control.IsStanding() {
				control.Press(keypress)
			}
		case <-control.Changes():
			control.Refresh(true)
		case <-resizes:
		case <-ticker.C:
		}
		if control.IsStanding() {
			rows := append([]string{control.Heading(time.Now())}, control.Rows(screen.Columns())...)
			control.Show(screen, rows, len(rows)-1)
		}
	}
}
