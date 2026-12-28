package umwelt

import (
	"context"
	"os"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/cli"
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

func (self grantQuestion) ask(ctx context.Context, prompt approval.Prompt) (approval.Choice, error) {
	self.screen.Close()

	var choice approval.Choice
	var err error
	self.timing.Wait(func() { choice, err = approval.AskOnTerminal(ctx, self.keyboard, os.Stdout, prompt) })
	return choice, err
}

func approveProject(
	ctx context.Context,
	settings config.Config,
	workspace *work.Space,
	inputArgs *cli.Input,
	question grantQuestion,
) (config.Config, error) {
	request := settings.GetProjectRequest()
	if inputArgs.Caps != "" {
		request.Caps = ""
	}

	approvedRequest, err := projectgrant.Review(projectgrant.Options{
		StorePath: location.GetProjectGrantsPath(),
		Workspace: workspace,
		Request:   request,
		Warnings:  os.Stderr,
		CanAsk:    !inputArgs.IsPrinting && tty.Is(question.keyboard) && tty.Is(os.Stdout),
		Ask:       func(prompt approval.Prompt) (approval.Choice, error) { return question.ask(ctx, prompt) },
	})
	if err != nil {
		return settings, err
	}
	return settings.WithApproval(approvedRequest), nil
}
