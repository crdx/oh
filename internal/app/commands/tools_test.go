package commands

import (
	"strings"
	"testing"

	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/style"
)

func TestArgumentsShowMarkupEscapesAsTheCharactersTheyStandFor(t *testing.T) {
	for escaped, want := range map[string]string{
		`"a \u0026\u0026 b"`:      `"a && b"`,
		`"\u003cdone\u003e"`:      `"<done>"`,
		`"\\u0026"`:               `"\\u0026"`,
		`"\\\u0026"`:              `"\\&"`,
		`"\u00e9 \n \u2028"`:      `"\u00e9 \n \u2028"`,
		`"ends with \u002`:        `"ends with \u002`,
		`"ends with a backslash\`: `"ends with a backslash\`,
	} {
		if got := unescapeMarkup(escaped); got != want {
			t.Errorf("%s became %s, want %s", escaped, got, want)
		}
	}
}

func TestAToolCallShowsWhateverItWasGivenAndReturned(t *testing.T) {
	const arguments = `{"path":"a"}`
	const indented = "{\n    \"path\": \"a\"\n}"

	for name, test := range map[string]struct {
		arguments string
		result    *agent.Event
		want      string
	}{
		"arguments and output": {arguments: arguments, result: &agent.Event{Text: "one\ntwo\n"}, want: indented + "\n\none\ntwo"},
		"still running":        {arguments: arguments, want: indented},
		"no output":            {arguments: arguments, result: &agent.Event{Text: "\n"}, want: indented},
		"no arguments":         {result: &agent.Event{Text: "one\n"}, want: "one"},
		"malformed arguments":  {arguments: `{"path":`, want: `{"path":`},
		"control sequences": {
			arguments: "{\"path\":\x1b[2J",
			result:    &agent.Event{Text: "\x1b]8;;https://example.com\x1b\\one\x1b]8;;\x1b\\\x1b[2J\x07"},
			want:      "{\"path\":\n\none",
		},
	} {
		t.Run(name, func(t *testing.T) {
			toolCall := ToolCall{Request: agent.Event{Arguments: test.arguments}, Result: test.result}
			drawn := formatToolText(toolCall)
			if got := style.Strip(drawn); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
			for _, sequence := range []string{"\x1b]", "\x1b[2J", "\a"} {
				if strings.Contains(drawn, sequence) {
					t.Errorf("%q reached the terminal in %q", sequence, drawn)
				}
			}
		})
	}
}

func TestAStoppedToolCallIsListedAsStopped(t *testing.T) {
	toolCall := ToolCall{Result: &agent.Event{Status: agent.CancelledStatus, Reason: "stopped by hand"}}
	if state := toolCall.resolveState(); state.FormatSpoken() != "stopped" {
		t.Errorf("got state %q", state.FormatSpoken())
	}
	if got := toolCall.getFailure(); got != "stopped by hand" {
		t.Errorf("got failure %q", got)
	}
}
