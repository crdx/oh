package harness

import (
	"os"
	"strings"

	"crdx.org/oh/internal/app/cli"
	"crdx.org/oh/internal/app/location"
)

func terminalResumeCommand(input *cli.Input, name string) ([]string, bool) {
	if !location.IsDefault() {
		return nil, false
	}

	program, isFound := resumeProgram(os.Args[0], os.Executable)
	if !isFound {
		return nil, false
	}

	return append([]string{program}, input.ResumeArguments(name)...), true
}

func resumeProgram(startedAs string, findExecutable func() (string, error)) (string, bool) {
	if startedAs != "" && !strings.Contains(startedAs, "/") {
		return startedAs, true
	}

	executable, err := findExecutable()
	return executable, err == nil
}
