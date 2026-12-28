package approval

import (
	"context"
	"io"
	"os"
	"os/signal"

	"crdx.org/oh/internal/app/interaction"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/tty"
)

func AskOnTerminal(ctx context.Context, terminal *os.File, writer io.Writer, prompt Prompt) (Choice, error) {
	restoreMode, err := tty.EnterRaw(terminal, writer)
	if err != nil {
		return Deny, err
	}

	screen := output.New(writer)
	screen.WriteEscape(key.Enable)

	restoreTerminal := func() {
		screen.Release(false)
		screen.WriteEscape(key.Disable)
		restoreMode()
	}
	defer restoreTerminal()
	stopListening := tty.RestoreOnSignal(restoreTerminal)
	defer stopListening()

	keys, stopReading := interaction.ReadKeypresses(terminal)
	defer stopReading()
	resizes := interaction.WatchResizes()
	defer signal.Stop(resizes)

	return answerFrom(ctx, keys, resizes, screen, prompt)
}

func answerFrom(ctx context.Context, keys <-chan key.Key, resizes <-chan os.Signal, screen *output.Screen, prompt Prompt) (Choice, error) {
	request := newRequest(ctx, prompt, 0, nil)
	request.finish = func() {}
	control := &Control{request: request, cursor: Allow}
	screen.ReportStatus(output.BuildBlockedStatus(prompt.Label))

	for {
		rows := control.RenderRows(screen.GetColumns(), screen.GetLinkRoots())
		control.Show(screen, rows, len(rows)-1)
		select {
		case choice := <-request.answer:
			return choice, nil
		case <-ctx.Done():
			return Deny, ctx.Err()
		case keypress, isOpen := <-keys:
			if !isOpen {
				return Deny, io.ErrUnexpectedEOF
			}
			control.Press(keypress)
		case <-resizes:
		}
	}
}
