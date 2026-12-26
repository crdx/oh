package tool_test

import (
	"strings"
	"testing"

	"crdx.org/oh/pkg/tool"
)

func TestTheIntentOpensWithACapitalLikeReasoning(t *testing.T) {
	for intent, want := range map[string]string{
		"running every test":  "Running every test",
		"Running every test":  "Running every test",
		"  checking around  ": "Checking around",
		"élan checking":       "Élan checking",
		"API checks only":     "API checks only",
		"":                    "",
	} {
		if got := tool.FormatSpokenIntent(intent); got != want {
			t.Errorf("%q: got %q, want %q", intent, got, want)
		}
	}
}

func TestAnIntentParameterAsksForAShortPhraseWithAnExample(t *testing.T) {
	parameter := tool.DeclareIntent("what you are doing", "Regenerating every golden in the scratch copy")

	if parameter.Name != tool.IntentName || parameter.Type != tool.TypeString {
		t.Errorf("got the parameter %q of type %q, want a string called %q", parameter.Name, parameter.Type, tool.IntentName)
	}
	want := `what you are doing, as a 5 to 7 word phrase opening with a capitalised -ing verb, such as "Regenerating every golden in the scratch copy"`
	if parameter.Description != want {
		t.Errorf("got the description %q, want %q", parameter.Description, want)
	}
	schema := tool.Schema{parameter}
	if _, err := schema.Decode(`{}`); err == nil {
		t.Error("a call with no intent was accepted")
	}
}

func TestAnIntentParameterFillsInWhatItIsNotGiven(t *testing.T) {
	bare := tool.DeclareIntent("", "  ")
	if bare.Description == tool.DeclareIntent("what this deploy is for", "").Description {
		t.Error("a question of its own made no difference to the description")
	}
	for _, part := range []string{"what you are doing, as a 5 to 7 word phrase", `such as "`} {
		if !strings.Contains(bare.Description, part) {
			t.Errorf("got the description %q, want it to hold %q", bare.Description, part)
		}
	}
	if strings.HasSuffix(bare.Description, `such as ""`) || strings.HasSuffix(bare.Description, `such as "  "`) {
		t.Errorf("got the description %q, want an example in it", bare.Description)
	}
}
