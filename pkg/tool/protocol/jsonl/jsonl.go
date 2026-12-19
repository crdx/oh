package jsonl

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

type Protocol struct{}

func (Protocol) Run(ctx context.Context, call protocol.Call) (string, error) {
	process, err := protocol.Launch(ctx, call, true)
	if err != nil {
		return "", err
	}
	host := Host{Form: call.Form, IsApproved: call.IsApproved, Pause: process.Pause}
	conversation, err := host.Begin(process.Stdin, Values(call.Arguments))
	if err != nil {
		return process.Wait(ctx, nil).Report()
	}

	outcomes := make(chan Outcome, 1)
	interrupt := make(chan error, 1)
	go func() {
		outcome := conversation.Follow(ctx, process.Stdout)
		if outcome.Refusal != nil {
			interrupt <- outcome.Refusal
		} else if outcome.Violation != nil {
			interrupt <- tool.CommandFailed(outcome.Violation.Error())
		}
		outcomes <- outcome
	}()
	result := process.Wait(ctx, interrupt)
	var outcome Outcome
	select {
	case outcome = <-outcomes:
	case <-time.After(protocol.StrayOutputGrace):
		_ = process.Stdout.Close()
		outcome = <-outcomes
	}
	_ = process.Stdout.Close()

	switch {
	case ctx.Err() != nil:
		return result.Report()
	case outcome.Refusal != nil:
		return "", outcome.Refusal
	case outcome.Violation != nil:
		return protocol.Status(result.Output, outcome.Violation.Error()), tool.CommandFailed(outcome.Violation.Error())
	case result.Interruption != nil:
		return result.Report()
	case outcome.IsFinished && outcome.Failure != "":
		return protocol.Status(strings.TrimRight(outcome.Text, "\n"), outcome.Failure), tool.CommandFailed(outcome.Failure)
	case outcome.IsFinished:
		if exit, isExit := errors.AsType[*exec.ExitError](result.Exit); isExit {
			note := fmt.Sprintf(ExitedLate, exit.ExitCode())
			return protocol.Status(result.Output, note), tool.CommandFailed(note)
		}
		return strings.TrimRight(outcome.Text, "\n"), nil
	case result.Exit != nil:
		return result.Report()
	default:
		return protocol.Status(result.Output, NoFinish), tool.CommandFailed(NoFinish)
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
