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
		Approve: func(_ context.Context, name string, request protocol.Approval, timeout time.Duration) (map[string]string, error) {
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

func TestAnApprovedToolRunsAndItsConfiguredTimeoutIsUsed(t *testing.T) {
	declaration := echoingDeclaration(t)
	declaration.MustAsk = true
	declaration.ApprovalTimeout = 10 * time.Minute
	var askedTimeout time.Duration

	subject, err := command.New(declaration, command.Options{
		Approve: func(_ context.Context, _ string, _ protocol.Approval, timeout time.Duration) (map[string]string, error) {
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
		Approve: func(context.Context, string, protocol.Approval, time.Duration) (map[string]string, error) {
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
		Approve: func(context.Context, string, protocol.Approval, time.Duration) (map[string]string, error) {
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
