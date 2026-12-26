package scene

import (
	"slices"
	"testing"
)

func TestAQuestionInsideALongerOneIsLeftToTheLongerOne(t *testing.T) {
	answers := map[string]string{
		"\x1b[6n":                "\x1b[1;1R",
		"\x1b]66;\x1b[6n\x1b[6n": "\x1b[1;3R\x1b[1;5R",
	}
	text := "\x1b[6n" + "\x1b]66;\x1b[6n\x1b[6n" + "\x1b[6n"

	if got := countTimesAsked(text, "\x1b[6n", answers); got != 2 {
		t.Errorf("the cursor was asked for %d times on its own, want 2", got)
	}
	if got := countTimesAsked(text, "\x1b]66;\x1b[6n\x1b[6n", answers); got != 1 {
		t.Errorf("the probe was asked %d times, want 1", got)
	}
}

func TestLongerQuestionsAreAnsweredFirst(t *testing.T) {
	answers := map[string]string{"a": "", "abc": "", "ab": "", "b": ""}

	if got, want := sortLongestFirst(answers), []string{"abc", "ab", "a", "b"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
