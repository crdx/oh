package hostcommand

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
)

const Ran agent.Kind = "host_command_ran"

const (
	DefaultTimeLimit = 10 * time.Minute
	waitDelay        = time.Second

	stopPrecision = 100 * time.Millisecond

	shellLanguage      = "bash"
	commandPrompt      = "$ "
	continuationPrompt = "> "
)

type Result struct {
	Command         string        `json:"command"`
	Output          string        `json:"output,omitempty"`
	ExitCode        int           `json:"exit_code,omitempty"`
	StoppedAfter    time.Duration `json:"stopped_after,omitempty"`
	IsStoppedByUser bool          `json:"stopped_by_user,omitempty"`
}

type Outcome struct {
	Result  Result
	Failure error
}

var (
	signalGroup  = syscall.Kill
	abandonDelay = 2 * waitDelay
)

func Run(stopContext context.Context, directory string, command string, timeLimit time.Duration, output *Output) (Result, error) {
	startedAt := time.Now()
	runContext, cancel := context.WithTimeout(stopContext, timeLimit)
	defer cancel()

	//nolint:gosec // the person at the keyboard typed this command themselves
	shell := exec.CommandContext(runContext, "bash", "-c", command)
	shell.Dir = directory
	shell.Stdin = nil
	shell.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	shell.WaitDelay = waitDelay
	shell.Stdout = output
	shell.Stderr = output

	err := runBesideTerminal(runContext, shell, output)
	result := Result{Command: command, Output: output.FormatSettled()}

	switch {
	case stopContext.Err() != nil:
		result.StoppedAfter = time.Since(startedAt).Round(stopPrecision)
		result.IsStoppedByUser = true

		return result, nil
	case errors.Is(runContext.Err(), context.DeadlineExceeded):
		result.StoppedAfter = timeLimit

		return result, nil
	}

	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		result.ExitCode = exit.ExitCode()
	case err != nil:
		return Result{}, err
	}

	return result, nil
}

func runBesideTerminal(runContext context.Context, shell *exec.Cmd, output *Output) error {
	shell.Cancel = func() error {
		return signalGroup(-shell.Process.Pid, syscall.SIGKILL)
	}

	commandTerminal, err := openTerminal()
	if err != nil {
		if err := shell.Start(); err != nil {
			return err
		}

		return await(runContext, shell)
	}
	defer commandTerminal.close()

	shell.ExtraFiles = []*os.File{commandTerminal.device}
	shell.SysProcAttr.Setctty = true
	shell.SysProcAttr.Ctty = terminalDescriptor
	shell.Cancel = func() error {
		err := signalGroup(-shell.Process.Pid, syscall.SIGKILL)
		commandTerminal.hangUp()

		return err
	}
	commandTerminal.copyTo(output)

	if err := shell.Start(); err != nil {
		return err
	}
	commandTerminal.releaseDevice()

	return await(runContext, shell)
}

func await(runContext context.Context, shell *exec.Cmd) error {
	shellExit := make(chan error, 1)
	go func() { shellExit <- shell.Wait() }()

	select {
	case err := <-shellExit:
		return err
	case <-runContext.Done():
	}

	select {
	case err := <-shellExit:
		return err
	case <-time.After(abandonDelay):
		return runContext.Err()
	}
}

func BuildRanEvent(result Result) agent.Event {
	encodedResult, err := json.Marshal(result)
	if err != nil {
		return agent.Event{}
	}

	return agent.Event{Kind: Ran, Name: result.Command, State: encodedResult}
}

func IsStoppedByUser(event agent.Event) bool {
	result, isRead := read(event)

	return isRead && result.IsStoppedByUser
}

func read(event agent.Event) (Result, bool) {
	var result Result
	if err := json.Unmarshal(event.State, &result); err != nil || result.Command == "" {
		return Result{}, false
	}

	return result, true
}

func FormatNotice(event agent.Event) (string, bool) {
	result, isRead := read(event)
	if !isRead {
		return "", false
	}

	output := strings.TrimRight(result.Output, "\n")
	hasOutput := strings.TrimSpace(output) != ""
	paragraphs := []string{formatLede(result, hasOutput), markdown.FormatCodeBlock(shellLanguage, addPrompts(result.Command))}

	if hasOutput {
		paragraphs = append(paragraphs, formatOutputHeading(result), markdown.FormatCodeBlock("", output))
	}

	return strings.Join(append(paragraphs, formatStatusNote(result)), "\n\n"), true
}

func formatLede(result Result, hasOutput bool) string {
	switch {
	case result.IsStoppedByUser && hasOutput:
		return "The user started the following command on the host, then interrupted it before it finished:"
	case result.IsStoppedByUser:
		return "The user started the following command on the host, then interrupted it before it finished or printed anything:"
	case result.StoppedAfter > 0 && hasOutput:
		return "The user started the following command on the host, which was killed at its time limit before it finished:"
	case result.StoppedAfter > 0:
		return "The user started the following command on the host, which was killed at its time limit before it finished or printed anything:"
	case hasOutput:
		return "The user ran the following command on the host:"
	}

	return "The user ran the following command on the host, producing no output:"
}

func formatOutputHeading(result Result) string {
	if result.StoppedAfter > 0 || result.IsStoppedByUser {
		return "Output up to the point it was killed, which may be incomplete:"
	}

	return "Output:"
}

func addPrompts(command string) string {
	lines := strutil.SplitLines(strings.TrimRight(command, "\n"))
	for i := range lines {
		if i == 0 {
			lines[i] = commandPrompt + lines[i]
			continue
		}
		lines[i] = continuationPrompt + lines[i]
	}

	return strings.Join(lines, "\n")
}

func formatStatusNote(result Result) string {
	if result.IsStoppedByUser {
		return "Interrupted by the user after " + util.FormatCompactDuration(result.StoppedAfter)
	}

	if result.StoppedAfter > 0 {
		return "Killed at its time limit of " + util.FormatCompactDuration(result.StoppedAfter)
	}

	return "Exit code: " + strconv.Itoa(result.ExitCode)
}
