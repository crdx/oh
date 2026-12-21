package protocol

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"crdx.org/oh/pkg/tool"
)

func Run(ctx context.Context, call Call) (string, error) {
	process, err := launch(ctx, call)
	if err != nil {
		return "", err
	}

	outcomes := make(chan Outcome, 1)
	interrupt := make(chan error, 1)
	go func() {
		_ = SendHello(process.stdin, Values(call.Arguments))
		outcome := Follow(process.stdout)
		if outcome.Violation != nil {
			interrupt <- tool.CommandFailed(outcome.Violation.Error())
		}
		outcomes <- outcome
	}()
	result := process.Wait(ctx, interrupt)
	var outcome Outcome
	select {
	case outcome = <-outcomes:
	case <-time.After(StrayOutputGrace):
		_ = process.stdout.Close()
		outcome = <-outcomes
	}
	_ = process.stdout.Close()

	switch {
	case ctx.Err() != nil:
		return result.Report()
	case outcome.Violation != nil:
		return Status(result.Output, outcome.Violation.Error()), tool.CommandFailed(outcome.Violation.Error())
	case result.Interruption != nil:
		return result.Report()
	case outcome.IsFinished && outcome.Failure != "":
		return Status(strings.TrimRight(outcome.Text, "\n"), outcome.Failure), tool.CommandFailed(outcome.Failure)
	case outcome.IsFinished:
		if exit, isExit := errors.AsType[*exec.ExitError](result.Exit); isExit {
			note := fmt.Sprintf(ExitedLate, exit.ExitCode())
			return Status(result.Output, note), tool.CommandFailed(note)
		}
		return strings.TrimRight(outcome.Text, "\n"), nil
	case result.Exit != nil:
		return result.Report()
	default:
		return Status(result.Output, NoFinish), tool.CommandFailed(NoFinish)
	}
}

func Values(arguments tool.Arguments) map[string]any {
	values := map[string]any{}
	for _, parameter := range arguments.Schema() {
		if !arguments.IsPresent(parameter.Name) {
			continue
		}
		switch parameter.Type {
		case tool.TypeBoolean:
			values[parameter.Name] = arguments.GetBoolean(parameter.Name)
		case tool.TypeInteger:
			values[parameter.Name] = arguments.GetInteger(parameter.Name)
		case tool.TypeArray:
			values[parameter.Name] = arguments.GetStrings(parameter.Name)
		case tool.TypeString, tool.TypeObject:
			values[parameter.Name] = arguments.GetText(parameter.Name)
		}
	}
	return values
}
