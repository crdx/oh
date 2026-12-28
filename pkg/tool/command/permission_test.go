package command_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/tool/command"
	"crdx.org/oh/pkg/tool/protocol"
)

func TestAToolThatMustAskShowsItsArgumentsAndCanBeRefused(t *testing.T) {
	refusal := errors.New("the user said no")
	marker := filepath.Join(t.TempDir(), "executed")
	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, `touch "$1"; read -r hello; goodbye deployed`), marker}
	declaration.Subject = "retries"
	declaration.MustAsk = true
	var asked protocol.Approval

	subject, err := command.New(declaration, command.Options{
		Approve: func(_ context.Context, name string, _ string, request protocol.Approval, timeout time.Duration) (map[string]string, error) {
			asked = request
			return nil, refusal
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	arguments := `{"environment":"live","dry_run":false,"retries":2,"tag":["a b","release"]}`
	if _, err := call(t, subject, arguments); !errors.Is(err, refusal) {
		t.Fatalf("got %v", err)
	}
	want := protocol.Approval{Fields: []protocol.Field{
		{Name: "retries", Value: "2"},
		{Name: "environment", Value: "live"},
		{Name: "dry_run", Value: "false"},
		{Name: "tag", Value: "a b, release"},
	}}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %+v, want %+v", asked, want)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused call reached the command: %v", err)
	}
}

func TestEveryQuestionAboutAToolCarriesItsIntentApartFromItsArguments(t *testing.T) {
	intent := command.Parameter{Name: "intent", Kind: command.KindIntent}
	channel := command.Parameter{Name: "channel", Kind: command.KindString, Description: "where to post"}
	request := protocol.Approval{Question: "Post it?"}
	arguments := protocol.Approval{Fields: []protocol.Field{{Name: "channel", Value: "general"}}}

	for name, test := range map[string]struct {
		body       string
		parameters []command.Parameter
		subject    string
		mustAsk    bool
		isArgv     bool
		calledWith string
		wantIntent string
		want       protocol.Approval
	}{
		"before it runs": {
			body: "read -r hello; goodbye posted", parameters: []command.Parameter{intent, channel}, mustAsk: true,
			calledWith: `{"intent":"telling everyone","channel":"general"}`, wantIntent: "Telling everyone", want: arguments,
		},
		"before it runs, with the intent as its subject": {
			body: "read -r hello; goodbye posted", parameters: []command.Parameter{channel, intent}, subject: "intent", mustAsk: true,
			calledWith: `{"intent":"telling everyone","channel":"general"}`, wantIntent: "Telling everyone", want: arguments,
		},
		"before it runs, with no intent": {
			body: "read -r hello; goodbye posted", parameters: []command.Parameter{channel}, mustAsk: true,
			calledWith: `{"channel":"general"}`, want: arguments,
		},
		"while it runs": {
			body:       `read -r hello; echo '{"type":"approval","question":"Post it?"}'; read -r reply; goodbye posted`,
			parameters: []command.Parameter{intent, channel},
			calledWith: `{"intent":"telling everyone","channel":"general"}`, wantIntent: "Telling everyone", want: request,
		},
		"by its exit status": {
			body: `if [[ "${OH_APPROVED-}" != 1 ]]; then echo "Post it?"; exit 75; fi; echo posted`, isArgv: true,
			parameters: []command.Parameter{intent, channel},
			calledWith: `{"intent":"telling everyone","channel":"general"}`, wantIntent: "Telling everyone", want: request,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var askedIntent string
			var asked protocol.Approval
			subject, err := command.New(command.Declaration{
				Name:        "post",
				Description: "post a message",
				Command:     []string{writeScript(t, test.body)},
				Parameters:  test.parameters,
				Subject:     test.subject,
				MustAsk:     test.mustAsk,
				IsArgv:      test.isArgv,
			}, command.Options{
				Approve: func(_ context.Context, _ string, intent string, request protocol.Approval, _ time.Duration) (map[string]string, error) {
					askedIntent, asked = intent, request
					return map[string]string{}, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if output, err := call(t, subject, test.calledWith); err != nil || output != "posted" {
				t.Fatalf("got %q, %v", output, err)
			}
			if askedIntent != test.wantIntent {
				t.Errorf("asked with intent %q, want %q", askedIntent, test.wantIntent)
			}
			if !reflect.DeepEqual(asked, test.want) {
				t.Errorf("asked %+v, want %+v", asked, test.want)
			}
		})
	}
}

func TestAnApprovedToolRunsAndItsConfiguredTimeoutIsUsed(t *testing.T) {
	declaration := echoingDeclaration(t)
	declaration.MustAsk = true
	declaration.ApprovalTimeout = 10 * time.Minute
	var askedTimeout time.Duration

	subject, err := command.New(declaration, command.Options{
		Approve: func(_ context.Context, _ string, _ string, _ protocol.Approval, timeout time.Duration) (map[string]string, error) {
			askedTimeout = timeout
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{"environment":"live"}`); err != nil || output != "deployed" {
		t.Errorf("got %q, %v", output, err)
	}
	if askedTimeout != 10*time.Minute {
		t.Errorf("got timeout %s", askedTimeout)
	}
}

func TestAToolThatNeedNotAskIsNeverAskedAbout(t *testing.T) {
	subject, err := command.New(echoingDeclaration(t), command.Options{
		Approve: func(context.Context, string, string, protocol.Approval, time.Duration) (map[string]string, error) {
			t.Error("the tool was asked about")
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{"environment":"live"}`); err != nil {
		t.Fatal(err)
	}
}

func TestACommandDoesNotStartIfItsGroupIsWithdrawnDuringApproval(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "executed")
	declaration := command.Declaration{
		Name:        "report",
		Description: "write a marker",
		Command:     []string{writeScript(t, `touch "$1"; read -r hello; goodbye done`), marker},
		Group:       "a",
		MustAsk:     true,
	}
	isAllowed := true
	subject, err := command.New(declaration, command.Options{
		IsGroupAllowed: func(string) bool { return isAllowed },
		Approve: func(context.Context, string, string, protocol.Approval, time.Duration) (map[string]string, error) {
			isAllowed = false
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{}`); err == nil || !strings.Contains(err.Error(), "report tool not granted") {
		t.Errorf("expected withdrawn group refusal, got %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the command ran after withdrawal: %v", err)
	}
}
