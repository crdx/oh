package command_test

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/waiting"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/command"
	"crdx.org/oh/pkg/tool/protocol"
)

const (
	postApproval = `{"type":"approval","question":"Post it?","fields":[{"name":"channel","value":"general"},{"name":"message","value":"hello","editable":true}]}`
	askToPost    = `read -r hello; echo working >&2; echo '` + postApproval + `'; read -r reply; `
)

type approve func(ctx context.Context, name string, intent string, request protocol.Approval, timeout time.Duration) (map[string]string, error)

func postingTool(t *testing.T, body string, timeLimit time.Duration, approve approve) tool.Tool {
	t.Helper()

	subject, err := command.New(command.Declaration{
		Name:            "post",
		Description:     "post a message",
		Command:         []string{writeScript(t, body)},
		TimeLimit:       timeLimit,
		ApprovalTimeout: time.Minute,
	}, command.Options{Approve: approve})
	if err != nil {
		t.Fatal(err)
	}
	return subject
}

func answering(request protocol.Approval, edits map[string]string) map[string]string {
	values := map[string]string{}
	for _, field := range request.Fields {
		values[field.Name] = field.Value
	}
	maps.Copy(values, edits)
	return values
}

func TestARunningToolCanAskForApproval(t *testing.T) {
	var asked protocol.Approval
	subject := postingTool(t, askToPost+`goodbye posted`, 0,
		func(_ context.Context, name string, _ string, request protocol.Approval, timeout time.Duration) (map[string]string, error) {
			if name != "post" || timeout != time.Minute {
				t.Errorf("asked for %q within %s", name, timeout)
			}
			asked = request
			return answering(request, nil), nil
		},
	)
	if output, err := call(t, subject, `{}`); err != nil || output != "posted" {
		t.Errorf("got %q, %v", output, err)
	}
	want := protocol.Approval{Question: "Post it?", Fields: []protocol.Field{
		{Name: "channel", Value: "general"},
		{Name: "message", Value: "hello", IsEditable: true},
	}}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %+v, want %+v", asked, want)
	}
}

func TestAToolIsSentEditedValuesAndTheModelIsToldOfThem(t *testing.T) {
	approve := func(_ context.Context, _ string, _ string, request protocol.Approval, _ time.Duration) (map[string]string, error) {
		return answering(request, map[string]string{"message": "goodbye"}), nil
	}
	const note = "The user edited message before approving. It is now:\ngoodbye"
	replies := filepath.Join(t.TempDir(), "replies")
	for ending, want := range map[string]string{
		`goodbye posted`: note + "\n\nposted",
		`goodbye ""`:     note,
		`exit 3`:         note + "\n\nexit(3):\nworking",
	} {
		subject := postingTool(t, askToPost+`echo "$reply" > `+replies+`; `+ending, 0, approve)
		output, _ := call(t, subject, `{}`)
		if output != want {
			t.Errorf("got %q after %q, want %q", output, ending, want)
		}
		reply, err := os.ReadFile(replies) //nolint:gosec // the test's own file
		if err != nil || strings.TrimSpace(string(reply)) != `{"type":"approval","values":{"channel":"general","message":"goodbye"}}` {
			t.Errorf("the command was sent %q, %v", reply, err)
		}
	}
}

func TestADenialStopsTheToolThatAsked(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "posted")
	subject := postingTool(t, askToPost+`touch `+marker+`; goodbye posted`, 0,
		func(context.Context, string, string, protocol.Approval, time.Duration) (map[string]string, error) {
			return nil, tool.BuildRefusal("user denied it")
		},
	)
	output, err := call(t, subject, `{}`)
	if err == nil || err.Error() != "The command stopped (user denied it)." || tool.ReasonOf(err) != "user denied it" {
		t.Errorf("got %v", err)
	}
	if output != "working\nnote: The command stopped (user denied it)." {
		t.Errorf("got %q", output)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the command went on after the denial: %v", err)
	}
}

func TestAToolThatAsksWithNobodyToAskIsStopped(t *testing.T) {
	_, err := call(t, postingTool(t, askToPost+`goodbye posted`, 0, nil), `{}`)
	if err == nil || err.Error() != "The command stopped (nobody to ask for approval)." {
		t.Errorf("got %v", err)
	}
}

func TestTheTimeLimitWaitsWhileThePersonDecides(t *testing.T) {
	const timeLimit = 400 * time.Millisecond
	approve := func(ctx context.Context, _ string, _ string, request protocol.Approval, _ time.Duration) (map[string]string, error) {
		defer waiting.Begin(ctx)()
		time.Sleep(2 * timeLimit)
		return answering(request, nil), nil
	}
	if output, err := call(t, postingTool(t, askToPost+`goodbye posted`, timeLimit, approve), `{}`); err != nil || output != "posted" {
		t.Errorf("got %q, %v", output, err)
	}
	if _, err := call(t, postingTool(t, askToPost+`sleep 60`, timeLimit, approve), `{}`); err == nil || !strings.Contains(err.Error(), "time limit reached") {
		t.Errorf("got %v, want the limit to count again after the answer", err)
	}
}

func TestAPromptIsWithdrawnWhenItsToolEnds(t *testing.T) {
	subject := postingTool(t, `read -r hello; echo '`+postApproval+`'; exit 3`, 0,
		func(ctx context.Context, _ string, _ string, _ protocol.Approval, _ time.Duration) (map[string]string, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	)
	if output, err := call(t, subject, `{}`); !errors.Is(err, command.ErrCommandFailed) || output != "exit(3)" {
		t.Errorf("got %q, %v", output, err)
	}
}

func TestAToolThatDoesNotReadItsAnswerStillFinishes(t *testing.T) {
	subject := postingTool(t, `read -r hello; echo '`+postApproval+`'; exec 0<&-; goodbye posted`, 0,
		func(_ context.Context, _ string, _ string, request protocol.Approval, _ time.Duration) (map[string]string, error) {
			return answering(request, map[string]string{"message": strings.Repeat("goodbye", 1<<16)}), nil
		},
	)
	if output, err := call(t, subject, `{}`); err != nil || !strings.HasSuffix(output, "\n\nposted") {
		t.Errorf("got %.80q, %v", output, err)
	}
}

func TestStoppingACallWithdrawsItsPrompt(t *testing.T) {
	asked := make(chan struct{})
	subject := postingTool(t, askToPost+`goodbye posted`, 0,
		func(ctx context.Context, _ string, _ string, _ protocol.Approval, _ time.Duration) (map[string]string, error) {
			close(asked)
			<-ctx.Done()
			return nil, ctx.Err()
		},
	)
	parsed, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-asked
		cancel()
	}()
	if _, err := parsed.Exec(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}
