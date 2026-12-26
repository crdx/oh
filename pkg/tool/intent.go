package tool

import (
	"cmp"
	"fmt"
	"strings"
	"unicode"
)

const (
	IntentName = "intent"

	intentDescription     = `%s, as a 5 to 7 word phrase opening with a capitalised -ing verb, such as "%s"`
	defaultIntentQuestion = "what you are doing"
	defaultIntentExample  = "Checking the result before carrying on"
)

func DeclareIntent(question string, example string) Parameter {
	question = cmp.Or(strings.TrimSpace(question), defaultIntentQuestion)
	example = cmp.Or(strings.TrimSpace(example), defaultIntentExample)

	return DeclareString(IntentName, fmt.Sprintf(intentDescription, question, example))
}

func FormatSpokenIntent(intent string) string {
	runes := []rune(strings.TrimSpace(intent))
	if len(runes) == 0 {
		return ""
	}

	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}
