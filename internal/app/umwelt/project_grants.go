package umwelt

import (
	"context"
	"os"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/app/menu"
	"crdx.org/oh/internal/app/projectgrant"
	"crdx.org/oh/internal/app/startup"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/ui/tty"
)

type grantQuestion struct {
	keyboard *os.File
	screen   *menu.AlternateScreen
	timing   *startup.Timing
}

func (self grantQuestion) ask(ctx context.Context, prompt approval.Prompt) (bool, error) {
	self.screen.Close()

	var isApproved bool
	var err error
	self.timing.Wait(func() { isApproved, err = approval.AskOnTerminal(ctx, self.keyboard, os.Stdout, prompt) })
	return isApproved, err
}

func approveProject(
	ctx context.Context,
	settings config.Config,
	workspace *work.Space,
	isPrinting bool,
	question grantQuestion,
) (config.Config, error) {
	request, err := projectgrant.Review(projectgrant.Options{
		StorePath: location.GetProjectGrantsPath(),
		Workspace: workspace,
		Request:   settings.GetProjectRequest(),
		Warnings:  os.Stderr,
		CanAsk:    !isPrinting && tty.Is(question.keyboard) && tty.Is(os.Stdout),
		Ask:       func(prompt approval.Prompt) (bool, error) { return question.ask(ctx, prompt) },
	})
	if err != nil {
		return settings, err
	}
	return settings.WithApproval(request), nil
}
