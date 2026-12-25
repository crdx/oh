package tool_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/tool"
	"crdx.org/oh/tool/tooltest"
)

type deployArgs struct {
	Name   string   `json:"name"`
	Count  int      `json:"count"`
	IsDry  bool     `json:"dry_run"`
	Tags   []string `json:"tag"`
	Absent *string  `json:"absent"`
}

func TestACallCarriesItsArguments(t *testing.T) {
	var args deployArgs
	result := tooltest.Run(t.Context(), func(_ context.Context, call tool.Call[deployArgs]) (string, error) {
		args = call.Args
		return "done", nil
	}, map[string]any{"name": "live", "count": 3, "dry_run": true, "tag": []string{"a", "b"}})
	if result.Failure != nil || !result.IsFinished || result.Text != "done" || result.Outcome.Failure != "" {
		t.Fatalf("got %+v", result)
	}
	if args.Name != "live" || args.Count != 3 || !args.IsDry || !reflect.DeepEqual(args.Tags, []string{"a", "b"}) || args.Absent != nil {
		t.Errorf("got arguments %+v", args)
	}
}

func TestArgumentsThatDoNotDecodeFailTheCallBeforeTheHandler(t *testing.T) {
	isHandled := false
	result := tooltest.Run(t.Context(), func(context.Context, tool.Call[deployArgs]) (string, error) {
		isHandled = true
		return "", nil
	}, map[string]any{"count": "three"})
	if isHandled || !result.IsFinished || !strings.Contains(result.Outcome.Failure, "count") {
		t.Errorf("got %+v, handled %t", result, isHandled)
	}
}

func TestAFailureFinishesWithItsError(t *testing.T) {
	result := tooltest.Run(t.Context(), func(context.Context, tool.Call[struct{}]) (string, error) {
		return "checked", errors.New("patch does not apply")
	}, nil)
	if !result.IsFinished || result.Text != "checked" || result.Outcome.Failure != "patch does not apply" {
		t.Errorf("got %+v", result)
	}
}

func TestAClosedInputCancelsTheCall(t *testing.T) {
	input := strings.NewReader(`{"type":"hello","arguments":{}}` + "\n")
	var output strings.Builder
	err := tool.Serve(t.Context(), input, &output, func(ctx context.Context, _ tool.Call[struct{}]) (string, error) {
		select {
		case <-ctx.Done():
			return "", errors.New("stopped")
		case <-time.After(5 * time.Second):
			return "not stopped", nil
		}
	})
	if err != nil || !strings.Contains(output.String(), `"error":"stopped"`) {
		t.Errorf("got %q, %v", output.String(), err)
	}
}

func TestTheFirstMessageMustBeAHello(t *testing.T) {
	handler := func(context.Context, tool.Call[struct{}]) (string, error) { return "", nil }
	for input, want := range map[string]string{
		"":                          "nothing sent",
		`{"type":"goodbye"}` + "\n": `first message must be a hello, not "goodbye"`,
		"text\n":                    "unreadable message: text",
	} {
		err := tool.Serve(t.Context(), strings.NewReader(input), &strings.Builder{}, handler)
		if err == nil || err.Error() != want {
			t.Errorf("Serve(%q) = %v, want %q", input, err, want)
		}
	}
}

func TestAnApprovalReturnsTheValuesTheUserApproved(t *testing.T) {
	var asked []tool.Approval
	request := tool.Approval{
		Question: "Post it?",
		Text:     "To everyone",
		Fields:   []tool.Field{{Name: "message", Value: "hello", IsEditable: true}},
	}
	result := tooltest.RunWith(t.Context(), func(_ context.Context, call tool.Call[struct{}]) (string, error) {
		values, err := call.Approve(request)
		if err != nil {
			return "", err
		}
		if _, err := call.Approve(tool.Approval{Question: "Sure?"}); err != nil {
			return "", err
		}
		return "posted " + values["message"], nil
	}, nil, protocol.Host{Approve: func(request protocol.Approval) (map[string]string, error) {
		asked = append(asked, request)
		return map[string]string{"message": "goodbye"}, nil
	}})
	if result.Failure != nil || result.Text != "posted goodbye" || result.Outcome.Failure != "" {
		t.Errorf("got %+v", result)
	}
	if want := []tool.Approval{request, {Question: "Sure?"}}; !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %+v, want %+v", asked, want)
	}
}

func TestARefusedApprovalCancelsTheCall(t *testing.T) {
	refusal := errors.New("user denied it")
	var failure error
	result := tooltest.RunWith(t.Context(), func(ctx context.Context, call tool.Call[struct{}]) (string, error) {
		_, failure = call.Approve(tool.Approval{Question: "Post it?"})
		return "", ctx.Err()
	}, nil, protocol.Host{Approve: func(protocol.Approval) (map[string]string, error) { return nil, refusal }})
	if !errors.Is(failure, context.Canceled) || !errors.Is(result.Refusal, refusal) || result.IsFinished {
		t.Errorf("got %+v after %v", result, failure)
	}
}

func TestConcurrentApprovalsEachGetTheirOwnValues(t *testing.T) {
	result := tooltest.RunWith(t.Context(), func(_ context.Context, call tool.Call[struct{}]) (string, error) {
		var group sync.WaitGroup
		for _, name := range []string{"a", "b", "c"} {
			group.Go(func() {
				values, err := call.Approve(tool.Approval{Question: name, Fields: []tool.Field{{Name: name, Value: name}}})
				if err != nil || values[name] != name {
					t.Errorf("got %v, %v for %s", values, err, name)
				}
			})
		}
		group.Wait()
		return "", nil
	}, nil, protocol.Host{Approve: func(request protocol.Approval) (map[string]string, error) {
		return map[string]string{request.Fields[0].Name: request.Fields[0].Value}, nil
	}})
	if result.Failure != nil {
		t.Error(result.Failure)
	}
}
