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
	"crdx.org/oh/pkg/tool/protocol"
)

func jsonlDeclaration(t *testing.T, body string) command.Declaration {
	t.Helper()

	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, body), "--fixed"}
	declaration.Protocol = command.ProtocolJSONL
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

func TestAJSONLCommandStartsWithItsArgumentsAndFinishes(t *testing.T) {
	record := filepath.Join(t.TempDir(), "record")
	declaration := jsonlDeclaration(t, `printf '%s|%s\n' "$*" "$OH_TOOL" > `+record+`.argv
read -r start
printf '%s\n' "$start" > `+record+`
echo working >&2
echo '{"type":"finish","text":"done","later":{"any":true}}'`)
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
		"type": "start",
		"arguments": map[string]any{
			"environment": "live",
			"dry_run":     true,
			"retries":     float64(3),
			"tag":         []any{"a", "b"},
		},
	}}
	if starts := readJSONLines(t, record); !reflect.DeepEqual(starts, want) {
		t.Errorf("got %v, want %v", starts, want)
	}
	argv, err := os.ReadFile(record + ".argv") //nolint:gosec // the test's own record
	if err != nil || string(argv) != "--fixed|deploy\n" {
		t.Errorf("got argv %q, %v", argv, err)
	}
}

func TestAJSONLCommandAsksTheUser(t *testing.T) {
	record := filepath.Join(t.TempDir(), "record")
	declaration := jsonlDeclaration(t, `read -r start
echo '{"type":"form","id":"q1","title":"Commit?","fields":[{"name":"subject","kind":"input","value":"Drop krea"},{"kind":"text","value":" f | 2 +-"}]}'
read -r reply
printf '%s\n' "$reply" > `+record+`
echo '{"type":"finish","text":"answered"}'`)
	var asked []string
	subject, err := command.New(declaration, command.Options{
		Approve: func(_ context.Context, name string, form protocol.Form, timeout time.Duration) (map[string]string, error) {
			asked = append(asked, name, form.Title, form.Fields[0].Value, form.Fields[1].Value, timeout.String())
			return map[string]string{"subject": "Drop the krea tool"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{"environment":"live"}`); err != nil || output != "answered" {
		t.Fatalf("got %q, %v", output, err)
	}
	if !reflect.DeepEqual(asked, []string{"deploy", "Commit?", "Drop krea", " f | 2 +-", "5m0s"}) {
		t.Errorf("asked %q", asked)
	}
	want := []map[string]any{{"type": "reply", "id": "q1", "values": map[string]any{"subject": "Drop the krea tool"}}}
	if replies := readJSONLines(t, record); !reflect.DeepEqual(replies, want) {
		t.Errorf("got %v", replies)
	}
}

func TestARefusalEndsAJSONLCommandAsOhsOwn(t *testing.T) {
	refusal := tool.Refused("denied")
	declaration := jsonlDeclaration(t, `read -r start
echo '{"type":"form","id":"q1","title":"Commit?"}'
read -r reply
echo '{"type":"finish","text":"went ahead"}'`)
	subject, err := command.New(declaration, command.Options{
		Approve: func(context.Context, string, protocol.Form, time.Duration) (map[string]string, error) {
			return nil, refusal
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{"environment":"live"}`); !errors.Is(err, refusal) || output != "" {
		t.Errorf("got %q, %v", output, err)
	}
}

func TestAJSONLCommandApprovedBeforeItStartsIsNotAskedAgain(t *testing.T) {
	declaration := jsonlDeclaration(t, `read -r start
echo '{"type":"form","id":"q1","title":"Commit?"}'
read -r reply
echo '{"type":"finish","text":"ok"}'`)
	declaration.MustAsk = true
	var asked []protocol.Form
	subject, err := command.New(declaration, command.Options{
		Approve: func(_ context.Context, _ string, form protocol.Form, _ time.Duration) (map[string]string, error) {
			asked = append(asked, form)
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{"environment":"live"}`); err != nil || output != "ok" {
		t.Errorf("got %q, %v", output, err)
	}
	if len(asked) != 1 || asked[0].Title != "" || len(asked[0].Fields) != 1 || asked[0].Fields[0].Value != "live" {
		t.Errorf("asked %+v", asked)
	}
}

func TestAJSONLCommandIsToldOhDoesNotKnowARequest(t *testing.T) {
	record := filepath.Join(t.TempDir(), "record")
	declaration := jsonlDeclaration(t, `read -r start
echo '{"type":"choose","id":"7","choices":["a"]}'
read -r reply
printf '%s\n' "$reply" > `+record+`
echo '{"type":"finish","text":"fell back"}'`)
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{"environment":"live"}`); err != nil || output != "fell back" {
		t.Fatalf("got %q, %v", output, err)
	}
	want := []map[string]any{{"type": "reply", "id": "7", "error": `"choose" not supported`}}
	if replies := readJSONLines(t, record); !reflect.DeepEqual(replies, want) {
		t.Errorf("got %v", replies)
	}
}

func TestAJSONLCommandFails(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		reason string
		output string
	}{
		{"with an error", `echo '{"type":"finish","error":"patch does not apply"}'`, "patch does not apply", "patch does not apply"},
		{"with an error and text", `echo '{"type":"finish","text":"checked 2 files","error":"refused"}'`, "refused", "refused:\nchecked 2 files"},
		{"by exiting without finishing", `echo lost >&2`, "the command ended without finishing", "the command ended without finishing:\nlost"},
		{"with a status and no finish", `echo broken >&2; exit 3`, "the command exited with status 3", "exit(3):\nbroken"},
		{"with a status after finishing", `echo '{"type":"finish","text":"done"}'; echo crashed >&2; exit 2`, "the command exited with status 2 after finishing", "the command exited with status 2 after finishing:\ncrashed"},
		{"by printing to stdout", `echo debugging; sleep 5`, "stdout line is not a message: debugging", "stdout line is not a message: debugging"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			subject, err := command.New(jsonlDeclaration(t, "read -r start\n"+test.body), command.Options{})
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

func TestAJSONLCommandStopsAtItsTimeLimit(t *testing.T) {
	declaration := jsonlDeclaration(t, `read -r start; sleep 5`)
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

func TestTheTimeLimitWaitsWhileTheUserIsAsked(t *testing.T) {
	declaration := jsonlDeclaration(t, `read -r start
echo '{"type":"form","id":"1","title":"Commit?"}'
read -r reply
echo '{"type":"finish","text":"in time"}'`)
	declaration.TimeLimit = 200 * time.Millisecond
	subject, err := command.New(declaration, command.Options{
		Approve: func(context.Context, string, protocol.Form, time.Duration) (map[string]string, error) {
			time.Sleep(500 * time.Millisecond)
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{"environment":"live"}`); err != nil || output != "in time" {
		t.Errorf("got %q, %v", output, err)
	}
}

func TestAStoppedJSONLCommandSeesItsInputClose(t *testing.T) {
	record := filepath.Join(t.TempDir(), "record")
	declaration := jsonlDeclaration(t, `trap '' TERM
read -r start
echo started >&2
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
	if _, err := parsed.Exec(tool.WithOutput(ctx, tool.NewOutputBuffer(cancel))); err == nil {
		t.Fatal("a stopped command succeeded")
	}
	if content, _ := os.ReadFile(record); string(content) != "closed\n" { //nolint:gosec // the test's own record
		t.Errorf("got %q", content)
	}
}

func buildRealTool(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "jsonltool")
	//nolint:gosec // the test builds its own fixture
	output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "./testdata/jsonltool").CombinedOutput()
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
		Protocol:    command.ProtocolJSONL,
		Parameters: []command.Parameter{
			{Name: "subject", Kind: command.KindString, Description: "what to change"},
			{Name: "ask", Kind: command.KindBoolean, Description: "whether to ask first", IsOptional: true},
		},
	}
	var asked []string
	refusal := tool.Refused("denied")
	answer := error(nil)
	subject, err := command.New(declaration, command.Options{
		Approve: func(_ context.Context, _ string, form protocol.Form, _ time.Duration) (map[string]string, error) {
			asked = append(asked, form.Title+" "+form.Fields[0].Value)
			return form.Values(), answer
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if output, err := call(t, subject, `{"subject":"f"}`); err != nil || output != "changed f" || len(asked) != 0 {
		t.Errorf("without asking: got %q, %v, asked %q", output, err, asked)
	}
	if output, err := call(t, subject, `{"subject":"g","ask":true}`); err != nil || output != "changed g" ||
		!reflect.DeepEqual(asked, []string{"Change g? one file"}) {
		t.Errorf("approved: got %q, %v, asked %q", output, err, asked)
	}
	answer = refusal
	if output, err := call(t, subject, `{"subject":"h","ask":true}`); !errors.Is(err, refusal) || output != "" {
		t.Errorf("refused: got %q, %v", output, err)
	}
}

func TestAnUnknownProtocolIsRefused(t *testing.T) {
	declaration := echoingDeclaration(t)
	declaration.Protocol = "xml"
	if _, err := command.New(declaration, command.Options{}); err == nil ||
		err.Error() != `protocol "xml" is not one of: argv, jsonl` {
		t.Errorf("got %v", err)
	}
}
