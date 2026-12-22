package command_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/tool/command"
)

func TestAToolThatMustAskShowsItsArgumentsAndCanBeRefused(t *testing.T) {
	refusal := errors.New("the user said no")
	marker := filepath.Join(t.TempDir(), "executed")
	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, `touch "$1"; read -r hello; goodbye deployed`), marker}
	declaration.Subject = "retries"
	declaration.MustAsk = true
	var asked []string

	subject, err := command.New(declaration, command.Options{
		Approve: func(_ context.Context, name string, question string, detail string, timeout time.Duration) error {
			asked = []string{name, question, detail, timeout.String()}
			return refusal
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	arguments := `{"environment":"live","dry_run":false,"retries":2,"tag":["a b","release"]}`
	if _, err := call(t, subject, arguments); !errors.Is(err, refusal) {
		t.Fatalf("got %v", err)
	}
	want := []string{"deploy", "", "retries: 2\nenvironment: live\ndry_run: false\ntag: a b, release", "5m0s"}
	if strings.Join(asked, "|") != strings.Join(want, "|") {
		t.Errorf("asked %q, want %q", asked, want)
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
		Approve: func(_ context.Context, _ string, _ string, _ string, timeout time.Duration) error {
			askedTimeout = timeout
			return nil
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
		Approve: func(context.Context, string, string, string, time.Duration) error {
			t.Error("the tool was asked about")
			return nil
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
		Approve: func(context.Context, string, string, string, time.Duration) error {
			isAllowed = false
			return nil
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
