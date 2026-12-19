package jsonltest

import (
	"context"
	"errors"
	"io"
	"maps"
	"sync"

	"crdx.org/oh/pkg/tool/protocol/jsonl"
)

type Answer func(form jsonl.Form) (map[string]string, error)

type Call struct {
	Arguments  map[string]any
	IsApproved bool
	Answer     Answer
}

type Result struct {
	jsonl.Outcome

	Forms   []jsonl.Form
	Failure error
}

func Approve(form jsonl.Form) (map[string]string, error) { return form.Values(), nil }

func Refuse(reason string) Answer {
	return func(jsonl.Form) (map[string]string, error) { return nil, errors.New(reason) }
}

func Edit(changes map[string]string) Answer {
	return func(form jsonl.Form) (map[string]string, error) {
		values := form.Values()
		maps.Copy(values, changes)
		return values, nil
	}
}

func Run(ctx context.Context, handler jsonl.Handler, call Call) Result {
	toTool, fromHost := io.Pipe()
	toHost, fromTool := io.Pipe()

	var result Result
	host := jsonl.Host{IsApproved: call.IsApproved}
	if call.Answer != nil {
		host.Form = func(_ context.Context, form jsonl.Form) (map[string]string, error) {
			result.Forms = append(result.Forms, form)
			return call.Answer(form)
		}
	}

	var group sync.WaitGroup
	group.Go(func() {
		defer func() { _ = fromHost.Close() }()
		conversation, err := host.Begin(fromHost, call.Arguments)
		if err != nil {
			return
		}
		result.Outcome = conversation.Follow(ctx, toHost)
		if result.Refusal != nil || result.Violation != nil {
			_ = fromHost.Close()
			_, _ = io.Copy(io.Discard, toHost)
		}
	})

	result.Failure = jsonl.Serve(ctx, toTool, fromTool, handler)
	_ = fromTool.Close()
	group.Wait()
	return result
}
