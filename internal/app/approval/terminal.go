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
	"crdx.org/oh/pkg/tool"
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

	choice, err := answerFrom(ctx, keys, resizes, screen, prompt)
	if _, isRefused := errors.AsType[*tool.ExplanationError](err); isRefused {
		return Deny, nil
	}
	return choice, err
}

func answerFrom(ctx context.Context, keys <-chan key.Key, resizes <-chan os.Signal, screen *output.Screen, prompt Prompt) (Choice, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	control := &Control{Broker: NewBroker()}
	defer control.Open()()
	screen.ReportStatus(output.BuildBlockedStatus(prompt.Label))

	type answer struct {
		choice Choice
		err    error
	}
	answers := make(chan answer, 1)
	go func() {
		choice, err := control.Broker.AskForChoice(ctx, prompt)
		answers <- answer{choice: choice, err: err}
	}()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case answer := <-answers:
			return answer.choice, answer.err
		case keypress, isOpen := <-keys:
			if !isOpen {
				return Deny, io.ErrUnexpectedEOF
			}
			if control.IsStanding() {
				control.Press(keypress)
			}
		case <-control.GetChanges():
			control.Refresh(true)
		case <-resizes:
		case <-ticker.C:
		}
		if control.IsStanding() {
			rows := append([]string{control.FormatHeading(time.Now())}, control.RenderRows(screen.GetColumns())...)
			control.Show(screen, rows, len(rows)-1)
		}
	}
}
