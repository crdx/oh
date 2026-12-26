package command

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"crdx.org/oh/internal/waiting"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/protocol"
)

func execute(ctx context.Context, call execution) (string, error) {
	ctx = waiting.EnsureTracked(ctx)
	process, err := launch(ctx, call)
	if err != nil {
		return "", err
	}

	columns, lines := call.Sketch.getSize()
	hello := protocol.Hello{Arguments: convertArguments(call.Arguments), Width: columns, Height: lines}
	host := protocol.Host{Draw: call.Sketch.drawFor(call.Name)}
	promptContext, withdrawPrompt := context.WithCancel(ctx)
	defer withdrawPrompt()
	approvals := &approver{ask: call.Approve}
	if call.Approve != nil {
		host.Approve = func(request protocol.Approval) (map[string]string, error) {
			return approvals.approve(promptContext, request)
		}
	}
	outcomes := make(chan protocol.Outcome, 1)
	interrupt := make(chan error, 1)
	go func() {
		_ = protocol.SendHello(process.stdin, hello)
		outcome := protocol.Follow(process.stdout, process.stdin, host)
		switch {
		case outcome.Violation != nil:
			interrupt <- tool.BuildCommandFailure(outcome.Violation.Error())
		case outcome.Refusal != nil:
			interrupt <- &tool.ExplanationError{
				Outcome: stoppedOutcome,
				Cause:   cmp.Or(tool.ReasonOf(outcome.Refusal), outcome.Refusal.Error()),
			}
		}
		outcomes <- outcome
	}()
	result := process.Wait(ctx, interrupt)
	withdrawPrompt()
	var outcome protocol.Outcome
	select {
	case outcome = <-outcomes:
	case <-time.After(strayOutputGrace):
		_ = process.stdout.Close()
		outcome = <-outcomes
	}
	_ = process.stdout.Close()

	text, err := conclude(ctx, result, outcome)
	return approvals.report(text), err
}

func conclude(ctx context.Context, result conclusion, outcome protocol.Outcome) (string, error) {
	switch {
	case ctx.Err() != nil:
		return result.Report()
	case outcome.Violation != nil:
		return formatStatus(result.Output, outcome.Violation.Error()), tool.BuildCommandFailure(outcome.Violation.Error())
	case result.Interruption != nil:
		return result.Report()
	case outcome.IsFinished && outcome.Failure != "":
		return formatStatus(strings.TrimRight(outcome.Text, "\n"), outcome.Failure), tool.BuildCommandFailure(outcome.Failure)
	case outcome.IsFinished:
		if exit, isExit := errors.AsType[*exec.ExitError](result.Exit); isExit {
			if _, wasSignalled := describeExit(exit); wasSignalled {
				return result.Report()
			}
			note := fmt.Sprintf(exitedLate, exit.ExitCode())
			return formatStatus(result.Output, note), tool.BuildCommandFailure(note)
		}
		return strings.TrimRight(outcome.Text, "\n"), nil
	case result.Exit != nil:
		return result.Report()
	default:
		return formatStatus(result.Output, noFinish), tool.BuildCommandFailure(noFinish)
	}
}

func convertArguments(arguments tool.Arguments) map[string]any {
	values := map[string]any{}
	for _, parameter := range arguments.GetSchema() {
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
