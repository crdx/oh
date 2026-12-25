package command

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/protocol"
)

const (
	approvedVariable      = "OH_APPROVED"
	approvalRequestStatus = 75
)

type noInput struct{}

func (noInput) Write(data []byte) (int, error) { return len(data), nil }

func (noInput) Close() error { return nil }

type argvAttempt struct {
	text                string
	err                 error
	request             string
	isApprovalRequested bool
}

func runArgv(
	ctx context.Context,
	declaration Declaration,
	executable string,
	arguments tool.Arguments,
	options Options,
	timeLimit time.Duration,
	isApproved bool,
) (string, error) {
	line := argv(executable, declaration.Command, arguments)

	attempt := attemptArgv(ctx, declaration, line, options, timeLimit, isApproved)
	if !attempt.isApprovalRequested || isApproved || options.Approve == nil {
		return attempt.text, attempt.err
	}

	question, text, _ := strings.Cut(attempt.request, "\n")
	request := protocol.Approval{Question: question, Text: text}
	if _, err := options.Approve(ctx, declaration.Name, request, declaration.ApprovalTimeout); err != nil {
		return "", stop.NotRunFrom(ctx, err)
	}
	if output := tool.LiveOutput(ctx); output != nil {
		output.Reset()
	}

	attempt = attemptArgv(ctx, declaration, line, options, timeLimit, true)
	return attempt.text, attempt.err
}

func attemptArgv(
	ctx context.Context,
	declaration Declaration,
	line []string,
	options Options,
	timeLimit time.Duration,
	isApproved bool,
) argvAttempt {
	if ctx.Err() != nil {
		return argvAttempt{err: stop.NotRun(ctx)}
	}
	if declaration.Group != "" && (options.IsGroupAllowed == nil || !options.IsGroupAllowed(declaration.Group)) {
		return argvAttempt{err: groupWithheld(declaration)}
	}

	process, err := launch(ctx, execution{
		Line:        line,
		Directory:   options.Workspace,
		Environment: argvEnvironment(environment(os.Environ(), declaration.Name, options), isApproved),
		TimeLimit:   timeLimit,
		IsArgv:      true,
	})
	if err != nil {
		return argvAttempt{err: err}
	}

	result := process.Wait(ctx, nil)
	attempt := argvAttempt{request: result.Output}
	attempt.text, attempt.err = result.Report()
	if exit, isExit := errors.AsType[*exec.ExitError](result.Exit); isExit && result.Interruption == nil {
		attempt.isApprovalRequested = exit.ExitCode() == approvalRequestStatus
	}
	return attempt
}

func argv(executable string, command []string, arguments tool.Arguments) []string {
	line := make([]string, 0, len(command)+2*len(arguments.Schema()))
	line = append(line, executable)
	line = append(line, command[1:]...)

	for _, parameter := range arguments.Schema() {
		if !arguments.IsPresent(parameter.Name) {
			continue
		}

		option := "--" + strings.ReplaceAll(parameter.Name, "_", "-")

		switch parameter.Type {
		case tool.TypeBoolean:
			if arguments.GetBoolean(parameter.Name) {
				line = append(line, option)
			}
		case tool.TypeArray:
			for _, item := range arguments.GetStrings(parameter.Name) {
				line = append(line, option, item)
			}
		case tool.TypeString, tool.TypeInteger, tool.TypeObject:
			line = append(line, option, arguments.GetText(parameter.Name))
		}
	}

	return line
}

func argvEnvironment(environment []string, isApproved bool) []string {
	result := slices.DeleteFunc(environment, func(entry string) bool {
		return strings.HasPrefix(entry, approvedVariable+"=")
	})
	if isApproved {
		result = append(result, approvedVariable+"=1")
	}
	return result
}
