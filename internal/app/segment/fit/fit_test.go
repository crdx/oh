package fit

import (
	"slices"
	"testing"

	"crdx.org/oh/pkg/ui/style"
)

func plainly(rungs []string) []string {
	drawn := make([]string, 0, len(rungs))

	for _, rung := range rungs {
		drawn = append(drawn, style.Strip(rung))
	}

	return drawn
}

func TestALadderKeepsEveryRungItIsGiven(t *testing.T) {
	got := BuildLadder("whole", "less", "low", "")
	if want := []string{"whole", "less", "low", ""}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestALadderDropsARungNoNarrowerThanTheOneAboveIt(t *testing.T) {
	got := BuildLadder("whole", "whole", "wider", "same!", "less", "less", "")
	if want := []string{"whole", "less", ""}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestALadderStopsAtTheRungThatDrawsNothing(t *testing.T) {
	got := BuildLadder("whole", "", "less")
	if want := []string{"whole", ""}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPartsHideOneMoreAtEveryRung(t *testing.T) {
	got := plainly(ShowParts([]string{"one", "two", "three"}))
	want := []string{
		"one, two, three",
		"one, two, +1",
		"one, +2",
		"+3",
		"+",
	}

	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDetailsAtMostStartsAtItsMaximumAndShortensEverythingElse(t *testing.T) {
	parts := []string{"one", "two", "three", "four", "five"}
	got := plainly(ShowDetailsAtMost(len(parts), 3, func(detailedCount int) []string {
		drawn := slices.Clone(parts)
		for i := detailedCount; i < len(drawn); i++ {
			drawn[i] = "•"
		}
		return drawn
	}))
	want := []string{
		"one, two, three, •, •",
		"one, two, •, •, •",
		"one, •, •, •, •",
		"•, •, •, •, •",
		"+",
	}

	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestASolePartIsHiddenBehindItsCountAndThenTheCountAlone(t *testing.T) {
	got := plainly(ShowParts([]string{"one"}))
	if want := []string{"one", "+1", "+"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestASoleDetailEndsAtItsMarkSinceTheHiddenMarkIsNoNarrower(t *testing.T) {
	got := plainly(ShowDetailsAtMost(1, 1, func(detailedCount int) []string {
		if detailedCount == 0 {
			return []string{"•"}
		}
		return []string{"• one"}
	}))
	if want := []string{"• one", "•"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNoPartsMakeNoLadderAtAll(t *testing.T) {
	if got := ShowParts(nil); got != nil {
		t.Errorf("got %q, want nothing", got)
	}
}
