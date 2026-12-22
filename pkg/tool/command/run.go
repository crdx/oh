package command

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/protocol"
)

func execute(ctx context.Context, call execution) (string, error) {
	process, err := launch(ctx, call)
	if err != nil {
		return "", err
	}

	columns, lines := call.Sketch.size()
	hello := protocol.Hello{Arguments: typedArguments(call.Arguments), Width: columns, Height: lines}
	outcomes := make(chan protocol.Outcome, 1)
	interrupt := make(chan error, 1)
	go func() {
		_ = protocol.SendHello(process.stdin, hello)
		outcome := protocol.Follow(process.stdout, call.Sketch.drawFor(call.Name))
		if outcome.Violation != nil {
			interrupt <- tool.CommandFailed(outcome.Violation.Error())
		}
		outcomes <- outcome
	}()
	result := process.Wait(ctx, interrupt)
	var outcome protocol.Outcome
	select {
	case outcome = <-outcomes:
	case <-time.After(strayOutputGrace):
		_ = process.stdout.Close()
		outcome = <-outcomes
	}
	_ = process.stdout.Close()

	switch {
	case ctx.Err() != nil:
		return result.Report()
	case outcome.Violation != nil:
		return status(result.Output, outcome.Violation.Error()), tool.CommandFailed(outcome.Violation.Error())
	case result.Interruption != nil:
		return result.Report()
	case outcome.IsFinished && outcome.Failure != "":
		return status(strings.TrimRight(outcome.Text, "\n"), outcome.Failure), tool.CommandFailed(outcome.Failure)
	case outcome.IsFinished:
		if exit, isExit := errors.AsType[*exec.ExitError](result.Exit); isExit {
			if _, wasSignalled := describeExit(exit); wasSignalled {
				return result.Report()
			}
			note := fmt.Sprintf(exitedLate, exit.ExitCode())
			return status(result.Output, note), tool.CommandFailed(note)
		}
		return strings.TrimRight(outcome.Text, "\n"), nil
	case result.Exit != nil:
		return result.Report()
	default:
		return status(result.Output, noFinish), tool.CommandFailed(noFinish)
	}
}

func typedArguments(arguments tool.Arguments) map[string]any {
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
