package util_test

import (
	"testing"

	"crdx.org/oh/internal/util"
)

func TestPluralAddsAnSToEveryCountButOne(t *testing.T) {
	for count, want := range map[int]string{
		0: "0 caches",
		1: "1 cache",
		2: "2 caches",
	} {
		if got := util.Pluralise(count, "cache"); got != want {
			t.Errorf("Pluralise(%d, %q) = %q, want %q", count, "cache", got, want)
		}
	}
}

func TestPluralKeepsTheNounItWasGiven(t *testing.T) {
	if got := util.Pluralise(1, "running session"); got != "1 running session" {
		t.Errorf("Pluralise(1, %q) = %q", "running session", got)
	}

	if got := util.Pluralise(3, "running session"); got != "3 running sessions" {
		t.Errorf("Pluralise(3, %q) = %q", "running session", got)
	}
}

func TestPluralNounCarriesNoCount(t *testing.T) {
	for count, want := range map[int]string{
		0: "caches",
		1: "cache",
		2: "caches",
	} {
		if got := util.PluraliseNoun(count, "cache"); got != want {
			t.Errorf("PluraliseNoun(%d, %q) = %q, want %q", count, "cache", got, want)
		}
	}
}
