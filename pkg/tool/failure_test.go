package tool_test

import (
	"errors"
	"fmt"
	"testing"

	"crdx.org/oh/pkg/tool"
)

func TestAnExplanationTellsTheModelTheOutcomeAndItsCause(t *testing.T) {
	for _, test := range []struct {
		explanation *tool.ExplanationError
		want        string
	}{
		{explanation: tool.BuildRefusal("user denied it"), want: "The tool call did not run (user denied it)."},
		{
			explanation: tool.BuildRefusal("shell access not granted").Guide("The user can grant it with ctrl+x x."),
			want:        "The tool call did not run (shell access not granted). The user can grant it with ctrl+x x.",
		},
		{explanation: &tool.ExplanationError{Outcome: "The command stopped", Guidance: "It ran for 2s"}, want: "The command stopped. It ran for 2s"},
	} {
		if got := test.explanation.Error(); got != test.want {
			t.Errorf("got %q, want %q", got, test.want)
		}
	}
}

func TestTheReasonOfAnErrorIsItsCause(t *testing.T) {
	denial := tool.BuildRefusal("user denied it")
	if got := tool.ReasonOf(fmt.Errorf("wrapped: %w", denial)); got != "user denied it" {
		t.Errorf("got %q", got)
	}
	if got := tool.ReasonOf(errors.New("plain")); got != "" {
		t.Errorf("got %q from an error with no reason", got)
	}
	if got := tool.ReasonOf(nil); got != "" {
		t.Errorf("got %q from no error", got)
	}
}
