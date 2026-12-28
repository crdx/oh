package command_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/command"
	"crdx.org/oh/pkg/tool/protocol"
)

func argvDeclaration(t *testing.T, body string) command.Declaration {
	t.Helper()

	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, body)}
	declaration.IsArgv = true
	return declaration
}

func requestingDeclaration(t *testing.T, body string) command.Declaration {
	t.Helper()

	return command.Declaration{
		Name:        "remember",
		Description: "remember a fact",
		Command:     []string{writeScript(t, body)},
		IsArgv:      true,
	}
}

const requestingScript = `if [[ "${OH_APPROVED-}" == 1 ]]; then
    echo saved
else
    printf 'Add to global memory?\n\nNew fact\n'
    exit 75
fi`

func TestAnArgvToolReceivesItsParametersAsOptions(t *testing.T) {
	subject, err := command.New(argvDeclaration(t, `printf '%s\n' "$@"`), command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for arguments, want := range map[string][]string{
		`{"environment":"live","dry_run":true,"retries":2,"tag":["one","two words"]}`: {
			"--environment", "live", "--dry-run", "--retries", "2", "--tag", "one", "--tag", "two words",
		},
		`{"environment":"staging","dry_run":false}`: {"--environment", "staging"},
	} {
		output, err := call(t, subject, arguments)
		if err != nil || output != strings.Join(want, "\n") {
			t.Errorf("%s: got %q, %v", arguments, output, err)
		}
	}
}

func TestAnArgvArgumentIsOneWordHoweverItIsWritten(t *testing.T) {
	declaration := argvDeclaration(t, `printf '%s\n' "$@"`)
	declaration.Parameters = []command.Parameter{
		{Name: "message", Kind: command.KindString, Description: "what to say"},
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	output, err := call(t, subject, `{"message":"; rm -rf / # $(whoami) 'quoted'"}`)
	if err != nil || output != "--message\n; rm -rf / # $(whoami) 'quoted'" {
		t.Errorf("got %q, %v", output, err)
	}
}

func TestAnArgvToolReportsEverythingItPrintedAndItsExitStatus(t *testing.T) {
	subject, err := command.New(argvDeclaration(t, `echo out; echo err >&2; [[ "$2" == live ]]`), command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{"environment":"live"}`); err != nil || output != "out\nerr" {
		t.Errorf("got %q, %v", output, err)
	}
	output, err := call(t, subject, `{"environment":"staging"}`)
	if !errors.Is(err, command.ErrCommandFailed) || err.Error() != "the command exited with status 1" {
		t.Errorf("got %v", err)
	}
	if output != "exit(1):\nout\nerr" {
		t.Errorf("got %q", output)
	}
}

func TestAnArgvToolStopsAtItsTimeLimit(t *testing.T) {
	declaration := argvDeclaration(t, `echo started; sleep 5`)
	declaration.TimeLimit = 100 * time.Millisecond
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	output, err := call(t, subject, `{"environment":"live"}`)
	if !errors.Is(err, command.ErrCommandFailed) || !strings.Contains(err.Error(), "100ms time limit reached") {
		t.Errorf("got %v", err)
	}
	if !strings.HasPrefix(output, "started\n") {
		t.Errorf("got %q", output)
	}
}

func TestAnArgvToolAsksWithItsRequestStatusAndRunsAgainOnceApproved(t *testing.T) {
	var asked []string
	subject, err := command.New(requestingDeclaration(t, requestingScript), command.Options{
		Approve: func(_ context.Context, name string, _ string, request protocol.Approval, timeout time.Duration) (map[string]string, error) {
			asked = append(asked, name, request.Question, request.Text, timeout.String())
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	var output tool.OutputBuffer
	result, err := parsed.Exec(tool.WithOutput(t.Context(), &output))
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "saved" || output.String() != "saved\n" {
		t.Errorf("got result %q and live output %q, want only the approved run", result.Output, output.String())
	}
	if want := []string{"remember", "Add to global memory?", "\nNew fact", "0s"}; strings.Join(asked, "|") != strings.Join(want, "|") {
		t.Errorf("asked %q, want %q", asked, want)
	}
}

func TestARefusedRequestDoesNotRunTheArgvToolAgain(t *testing.T) {
	refusal := errors.New("the user said no")
	runs := filepath.Join(t.TempDir(), "runs")
	subject, err := command.New(
		requestingDeclaration(t, "echo run >> "+runs+"\n"+requestingScript),
		command.Options{
			Approve: func(context.Context, string, string, protocol.Approval, time.Duration) (map[string]string, error) {
				return nil, refusal
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{}`); !errors.Is(err, refusal) {
		t.Fatalf("got %v", err)
	}
	if recorded, _ := os.ReadFile(runs); string(recorded) != "run\n" { //nolint:gosec // the test's own run log
		t.Errorf("the command ran %d times", strings.Count(string(recorded), "run"))
	}
}

func TestAnArgvToolApprovedBeforeItRunsIsToldSoAndNeverAskedAgain(t *testing.T) {
	declaration := requestingDeclaration(t, requestingScript)
	declaration.MustAsk = true
	asked := 0
	subject, err := command.New(declaration, command.Options{
		Approve: func(context.Context, string, string, protocol.Approval, time.Duration) (map[string]string, error) {
			asked++
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{}`); err != nil || output != "saved" || asked != 1 {
		t.Errorf("got %q, %v, after asking %d times", output, err, asked)
	}
}

func TestARequestNobodyCanAnswerFailsWithItsStatus(t *testing.T) {
	subject, err := command.New(requestingDeclaration(t, requestingScript), command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	output, err := call(t, subject, `{}`)
	if !errors.Is(err, command.ErrCommandFailed) || !strings.Contains(err.Error(), "status 75") {
		t.Errorf("got %v", err)
	}
	if output != "exit(75):\nAdd to global memory?\n\nNew fact" {
		t.Errorf("got output %q", output)
	}
}

func TestAnArgvToolThatAsksAgainAfterApprovalFails(t *testing.T) {
	asked := 0
	subject, err := command.New(requestingDeclaration(t, "echo again; exit 75"), command.Options{
		Approve: func(context.Context, string, string, protocol.Approval, time.Duration) (map[string]string, error) {
			asked++
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{}`); !errors.Is(err, command.ErrCommandFailed) || !strings.Contains(err.Error(), "status 75") {
		t.Errorf("got %v", err)
	}
	if asked != 1 {
		t.Errorf("asked %d times, want 1", asked)
	}
}

func TestAnInheritedApprovalNeverReachesAnArgvTool(t *testing.T) {
	t.Setenv("OH_APPROVED", "1")
	subject, err := command.New(
		requestingDeclaration(t, `printf '%s\n' "${OH_APPROVED-unset}"`),
		command.Options{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{}`); err != nil || output != "unset" {
		t.Errorf("got %q, %v", output, err)
	}
}
