package ctl

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/ctl/analyse"
	"crdx.org/oh/internal/app/ctl/check"
	"crdx.org/oh/internal/app/ctl/complete"
	"crdx.org/oh/internal/app/ctl/gc"
	"crdx.org/oh/internal/app/ctl/migrate"
	"crdx.org/oh/internal/app/ctl/models"
	"crdx.org/oh/internal/app/ctl/regenerate"
	"crdx.org/oh/internal/app/ctl/render"
	"crdx.org/oh/internal/app/ctl/sessions"
	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/style"
)

const Flag = "--ctl"

type command struct {
	name  string
	usage string
	run   func() error
}

func listCommands(drawJournal render.DrawJournal) []command {
	return []command{
		{name: "sessions", usage: sessions.Usage, run: sessions.Run},
		{name: "check", usage: check.Usage, run: requireCurrentData(check.Run)},
		{name: "analyse", usage: analyse.Usage, run: requireCurrentData(analyse.Run)},
		{name: "regenerate", usage: regenerate.Usage, run: requireCurrentData(regenerate.Run)},
		{name: "migrate", usage: migrate.Usage, run: migrate.Run},
		{name: "gc", usage: gc.Usage, run: requireCurrentData(gc.Run)},
		{name: "models", usage: models.Usage, run: requireCurrentData(models.Run)},
		{name: "render", usage: render.Usage, run: func() error { return render.Run(drawJournal) }},
	}
}

func requireCurrentData(run func() error) func() error {
	return func() error {
		if err := location.RequireCurrentDataLayout(); err != nil {
			return err
		}
		return run()
	}
}

func buildUsage(commands []command) string {
	var invocations, summaries strings.Builder
	for _, command := range commands {
		heading, rest, _ := strings.Cut(command.usage, "\n\nUsage:\n")
		ownInvocations, _, _ := strings.Cut(rest, "\n\n")
		_, summary, _ := strings.Cut(heading, " — ")
		fmt.Fprintln(&invocations, strings.ReplaceAll(ownInvocations, "$0", "oh"))
		fmt.Fprintf(&summaries, "    %-12s  %s\n", command.name, strutil.Capitalise(summary))
	}

	return "oh --ctl — oh control\n\nUsage:\n" + invocations.String() + "\nCommands:\n" + summaries.String()
}

func Run(arguments []string, drawJournal render.DrawJournal) int {
	originalArguments := os.Args
	os.Args = append([]string{"oh", Flag}, arguments...)
	defer func() { os.Args = originalArguments }()

	commands := listCommands(drawJournal)
	usages := make(map[string]string, len(commands))
	for _, command := range commands {
		usages[command.name] = command.usage
	}
	if complete.Write(os.Stdout, arguments, usages) {
		return 0
	}

	style.Init(os.Stdout)

	index := slices.IndexFunc(commands, func(command command) bool {
		return len(arguments) > 0 && command.name == arguments[0]
	})
	if index < 0 {
		fmt.Print(buildUsage(commands))
		return 2
	}

	if err := commands[index].run(); err != nil {
		fmt.Fprintln(os.Stderr, style.FormatError(err))
		return 1
	}

	return 0
}
