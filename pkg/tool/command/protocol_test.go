package command_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/command"
)

func scriptDeclaration(t *testing.T, body string) command.Declaration {
	t.Helper()

	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, body), "--fixed"}
	return declaration
}

func readJSONLines(t *testing.T, path string) []map[string]any {
	t.Helper()

	content, err := os.ReadFile(path) //nolint:gosec // the test's own record
	if err != nil {
		t.Fatal(err)
	}
	var messages []map[string]any
	for line := range strings.Lines(string(content)) {
		var message map[string]any
		if err := json.Unmarshal([]byte(line), &message); err != nil {
			t.Fatalf("unreadable line %q: %v", line, err)
		}
		messages = append(messages, message)
	}
	return messages
}

func TestACommandStartsWithItsArgumentsAndFinishes(t *testing.T) {
	record := filepath.Join(t.TempDir(), "record")
	declaration := scriptDeclaration(t, `printf '%s|%s\n' "$*" "$OH_TOOL" > `+record+`.argv
read -r hello
printf '%s\n' "$hello" > `+record+`
echo working >&2
echo '{"type":"goodbye","text":"done","later":{"any":true}}'`)
	subject, err := command.New(declaration, command.Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{"environment":"live","dry_run":true,"retries":3,"tag":["a","b"]}`)
	if err != nil {
		t.Fatal(err)
	}
	var output tool.OutputBuffer
	result, err := parsed.Exec(tool.WithOutput(t.Context(), &output))
	if err != nil || result.Output != "done" {
		t.Fatalf("got %q, %v", result.Output, err)
	}
	if output.String() != "working\n" {
		t.Errorf("got live output %q", output.String())
	}
	want := []map[string]any{{
		"type": "hello",
		"arguments": map[string]any{
			"environment": "live",
			"dry_run":     true,
			"retries":     float64(3),
			"tag":         []any{"a", "b"},
		},
	}}
	if hellos := readJSONLines(t, record); !reflect.DeepEqual(hellos, want) {
		t.Errorf("got %v, want %v", hellos, want)
	}
	argv, err := os.ReadFile(record + ".argv") //nolint:gosec // the test's own record
	if err != nil || string(argv) != "--fixed|deploy\n" {
		t.Errorf("got argv %q, %v", argv, err)
	}
}

func TestACommandFails(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		reason string
		output string
	}{
		{"with an error", `echo '{"type":"goodbye","error":"patch does not apply"}'`, "patch does not apply", "patch does not apply"},
		{"with an error and text", `echo '{"type":"goodbye","text":"checked 2 files","error":"refused"}'`, "refused", "refused:\nchecked 2 files"},
		{"by exiting without finishing", `echo lost >&2`, "the command ended without finishing", "the command ended without finishing:\nlost"},
		{"with a status and no goodbye", `echo broken >&2; exit 3`, "the command exited with status 3", "exit(3):\nbroken"},
		{"with a status after finishing", `echo '{"type":"goodbye","text":"done"}'; echo crashed >&2; exit 2`, "the command exited with status 2 after finishing", "the command exited with status 2 after finishing:\ncrashed"},
		{"by a signal after its goodbye", `echo '{"type":"goodbye","text":"done"}'; kill -KILL $$`, "The command stopped (received SIGKILL)", "The command stopped (received SIGKILL)"},
		{"by printing to stdout", `echo debugging; sleep 5`, "stdout line is not a message: debugging", "stdout line is not a message: debugging"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			subject, err := command.New(scriptDeclaration(t, "read -r hello\n"+test.body), command.Options{})
			if err != nil {
				t.Fatal(err)
			}
			output, err := call(t, subject, `{"environment":"live"}`)
			if !errors.Is(err, command.ErrCommandFailed) || err.Error() != test.reason {
				t.Errorf("got error %v, want %q", err, test.reason)
			}
			if output != test.output {
				t.Errorf("got output %q, want %q", output, test.output)
			}
		})
	}
}

func TestACommandStopsAtItsTimeLimit(t *testing.T) {
	declaration := scriptDeclaration(t, `read -r hello; sleep 5`)
	declaration.TimeLimit = 100 * time.Millisecond
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{"environment":"live"}`); !errors.Is(err, command.ErrCommandFailed) ||
		!strings.Contains(err.Error(), "100ms time limit reached") {
		t.Errorf("got %v", err)
	}
}

func TestAnArgumentTooBigForThePipeStillStopsAtTheTimeLimit(t *testing.T) {
	record := filepath.Join(t.TempDir(), "record")
	declaration := scriptDeclaration(t, `trap 'echo stopped > `+record+`; exit 1' TERM
sleep 5 &
wait $!`)
	declaration.TimeLimit = 100 * time.Millisecond
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	arguments := `{"environment":"live","tag":["` + strings.Repeat("a", 200<<10) + `"]}`
	if _, err := call(t, subject, arguments); !errors.Is(err, command.ErrCommandFailed) ||
		!strings.Contains(err.Error(), "100ms time limit reached") {
		t.Errorf("got %v", err)
	}
	if content, _ := os.ReadFile(record); string(content) != "stopped\n" { //nolint:gosec // the test's own record
		t.Errorf("the command ran on past its limit: %q", content)
	}
}

func TestAStoppedCommandSeesItsInputClose(t *testing.T) {
	directory := t.TempDir()
	started := filepath.Join(directory, "started")
	record := filepath.Join(directory, "record")
	declaration := scriptDeclaration(t, `trap '' TERM
read -r hello
touch `+started+`
read -r more || echo closed > `+record+`
sleep 5`)
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{"environment":"live"}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	outcome := make(chan error, 1)
	go func() {
		_, err := parsed.Exec(ctx)
		outcome <- err
	}()
	waitForFile(t, started)
	cancel()
	if err := <-outcome; err == nil {
		t.Fatal("a stopped command succeeded")
	}
	if content, _ := os.ReadFile(record); string(content) != "closed\n" { //nolint:gosec // the test's own record
		t.Errorf("got %q", content)
	}
}

func buildRealTool(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "realtool")
	//nolint:gosec // the test builds its own fixture
	output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "./testdata/realtool").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	return binary
}

func TestARealToolTalksToTheRealHost(t *testing.T) {
	declaration := command.Declaration{
		Name:        "change",
		Description: "change a file",
		Command:     []string{buildRealTool(t)},
		Parameters: []command.Parameter{
			{Name: "subject", Kind: command.KindString, Description: "what to change"},
		},
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{"subject":"f"}`)
	if err != nil {
		t.Fatal(err)
	}
	var output tool.OutputBuffer
	result, err := parsed.Exec(tool.WithOutput(t.Context(), &output))
	if err != nil || result.Output != "changed f" || output.String() != "checking f\n" {
		t.Errorf("got %q, %v, with live output %q", result.Output, err, output.String())
	}
}
