package dispatch_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"crdx.org/oh/internal/app/dispatch"
	"crdx.org/oh/internal/app/slash"
)

func TestHandleTreatsAValidPathAsAnOrdinaryMessage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "valid path")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}

	registry := newTestRegistry(t)
	result, failure := dispatch.Handle(registry, dispatch.Actions{}, path)
	if result != dispatch.Proceed || failure != "" {
		t.Errorf("got result %d and failure %q", result, failure)
	}
}

func TestHandleRejectsExistingPathsWithFewerThanTwoParts(t *testing.T) {
	registry := newTestRegistry(t)
	for _, path := range []string{"/", "/home"} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}

		result, failure := dispatch.Handle(registry, dispatch.Actions{}, path)
		wantFailure := "Command not found: " + path + " (prepend a space to send)"
		if result != dispatch.Rejected || failure != wantFailure {
			t.Errorf("Handle(%q) got result %d and failure %q, want %q", path, result, failure, wantFailure)
		}
	}
}

func newTestRegistry(t *testing.T) slash.Registry {
	t.Helper()

	set, err := slash.NewCommandSet("/")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := slash.NewRegistry(set)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestAPastedPathIsAMessageRatherThanACommand(t *testing.T) {
	directory := t.TempDir()
	first := filepath.Join(directory, "image-8222fda1e66613ed.png")
	second := filepath.Join(directory, "image-d2667353b4d6223d.png")

	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("\x89PNG"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for name, message := range map[string]string{
		"one path":               first,
		"the same path repeated": first + "\n" + first + "\n" + first,
		"several paths":          first + "\n" + second,
		"a path and a question":  first + " what is in this screenshot?",
		"a question and a path":  "what is in " + first + "?",
		"a path that is gone":    filepath.Join(directory, "image-0000000000000000.png"),
	} {
		t.Run(name, func(t *testing.T) {
			result, feedback := dispatch.Handle(newTestRegistry(t), dispatch.Actions{}, message)

			if result != dispatch.Proceed {
				t.Errorf("got %v with %q, want it sent as a message", result, feedback)
			}
		})
	}
}

func TestALeadingSpaceSendsCommandsAndSnippetsLiterally(t *testing.T) {
	registry := newTestRegistry(t)
	for _, message := range []string{" /unknown", "  /!true", " //add review this"} {
		if !dispatch.IsLiteralSlash(message) {
			t.Errorf("%q was not recognised as a literal slash", message)
		}
		result, failure := dispatch.Handle(registry, dispatch.Actions{}, message)
		if result != dispatch.Proceed || failure != "" {
			t.Errorf("%q got result %d and failure %q, want a literal message", message, result, failure)
		}
	}
	for _, message := range []string{"/unknown", "//add review this", "x /unknown", "\t/unknown"} {
		if dispatch.IsLiteralSlash(message) {
			t.Errorf("%q was mistaken for an escaped slash", message)
		}
	}
}

func TestDispatchDistinguishesACommandThatSendsAMessage(t *testing.T) {
	set, err := slash.NewCommandSet("/",
		slash.Command{Name: "show", Run: func(slash.Context, slash.Arguments) error { return nil }},
		slash.Command{
			Name: "say",
			Run: func(context slash.Context, _ slash.Arguments) error {
				context.Send("hello")
				return nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := slash.NewRegistry(set)
	if err != nil {
		t.Fatal(err)
	}
	var sent string
	for _, test := range []struct {
		message string
		want    dispatch.Result
	}{
		{message: "/show", want: dispatch.Handled},
		{message: "/say", want: dispatch.PromptSent},
	} {
		result, failure := dispatch.Handle(registry, dispatch.Actions{SendPrompt: func(message string) { sent = message }}, test.message)
		if result != test.want || failure != "" {
			t.Errorf("%s returned %v and %q, want %v", test.message, result, failure, test.want)
		}
	}
	if sent != "hello" {
		t.Errorf("sent %q, want hello", sent)
	}
}

func TestACommandIsStillACommandBesideThatChange(t *testing.T) {
	commands, err := slash.NewCommandSet("/")
	if err != nil {
		t.Fatal(err)
	}
	snippets, err := slash.NewCommandSet("//")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := slash.NewRegistry(snippets, commands)
	if err != nil {
		t.Fatal(err)
	}

	for name, message := range map[string]string{
		"a command":            "/nosuchcommand",
		"a command with words": "/nosuchcommand and some arguments",
		"a snippet":            "//nosuchsnippet",
	} {
		t.Run(name, func(t *testing.T) {
			result, feedback := dispatch.Handle(registry, dispatch.Actions{}, message)

			if result != dispatch.Rejected {
				t.Errorf("got %v with %q, want it refused as an unknown command", result, feedback)
			}
		})
	}
}

func TestPrintedMessagesRunOnlySnippetsThatSendAPrompt(t *testing.T) {
	expand := func(arguments slash.Arguments) (string, error) {
		if arguments.Text == "" {
			return "", errors.New("needs a subject")
		}
		return "review " + arguments.Text, nil
	}
	run := func(slash.Context, slash.Arguments) error { return nil }
	commands, err := slash.NewCommandSet("/", slash.Command{Name: "info", Run: run})
	if err != nil {
		t.Fatal(err)
	}
	snippets, err := slash.NewCommandSet("//",
		slash.Command{Name: "review", Run: run}.WithExpansion(expand),
		slash.Command{Name: "help", Run: run},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := slash.NewRegistry(commands, snippets)
	if err != nil {
		t.Fatal(err)
	}

	for name, test := range map[string]struct {
		message string
		prompt  string
		failure string
	}{
		"a message":                {message: "what changed?", prompt: "what changed?"},
		"a snippet":                {message: "//review the diff", prompt: "review the diff"},
		"a literal slash":          {message: " /info please ", prompt: "/info please"},
		"a command":                {message: "/info", failure: "Only snippets that send a prompt run in print mode: /info (prepend a space to send)"},
		"a snippet with no prompt": {message: "//help", failure: "Only snippets that send a prompt run in print mode: //help (prepend a space to send)"},
		"a failed expansion":       {message: "//review", failure: "//review: Needs a subject (prepend a space to send)"},
		"an unknown command":       {message: "/nosuchcommand", failure: "Command not found: /nosuchcommand (prepend a space to send)"},
		"an unknown snippet":       {message: "//nosuchsnippet", failure: "Snippet not found: //nosuchsnippet (prepend a space to send)"},
	} {
		t.Run(name, func(t *testing.T) {
			prompt, failure := dispatch.ExpandPrompt(registry, test.message)
			if prompt != test.prompt || failure != test.failure {
				t.Errorf("got prompt %q and failure %q, want %q and %q", prompt, failure, test.prompt, test.failure)
			}
		})
	}
}
