package fit

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"crdx.org/oh/pkg/ui/style"
)

const (
	fuzzedPartSeparator = "\n"
	fuzzedPartsLength   = 512
)

func narrowing(rungs []string) []string {
	kept := make([]string, 0, len(rungs))

	for _, rung := range rungs {
		if len(kept) > 0 && rung != "" && style.MeasureWidth(rung) >= style.MeasureWidth(kept[len(kept)-1]) {
			continue
		}

		kept = append(kept, rung)

		if rung == "" {
			break
		}
	}

	return kept
}

func FuzzEveryRungHidesOneMorePartThanTheOneAboveIt(fuzzer *testing.F) {
	for _, seed := range []string{
		"one\ntwo\nthree",
		"one",
		"",
		"\n",
		"a\na\na",
		"日本語\n한국어",
		"👨‍👩‍👧‍👦\n🇬🇧",
		"e\u0301\n\u0301",
		"\u200d\nx",
		"+1\n+2",
		"rw:output\nr:reference\nrx:tools",
		strings.Repeat("wide", 40) + "\nnarrow",
	} {
		fuzzer.Add(seed)
	}

	fuzzer.Fuzz(func(t *testing.T, written string) {
		if len(written) > fuzzedPartsLength {
			t.Skip("longer than a bar is ever drawn")
		}

		parts := strings.Split(written, fuzzedPartSeparator)
		ladder := ShowParts(parts)

		candidates := []string{strings.Join(parts, style.Subtle(separator))}

		for shownCount := range slices.Backward(parts) {
			hiddenCount := strconv.Itoa(len(parts) - shownCount)
			shown := append(slices.Clone(parts[:shownCount]), style.Subtle("+"+hiddenCount))
			candidates = append(candidates, strings.Join(shown, style.Subtle(separator)))
		}

		candidates = append(candidates, style.Subtle("+"))

		if want := narrowing(candidates); !slices.Equal(ladder, want) {
			t.Fatalf("%q made the ladder %q, want %q", parts, ladder, want)
		}

		for at, rung := range ladder {
			if rung == "" && at != len(ladder)-1 {
				t.Fatalf("%q went on drawing after rung %d drew nothing", parts, at)
			}
		}

		if again := ShowParts(parts); !slices.Equal(again, ladder) {
			t.Fatalf("%q made two different ladders", parts)
		}
	})
}

func FuzzALadderStopsAtTheRungThatDrawsNothing(fuzzer *testing.F) {
	for _, seed := range []string{
		"whole\nless\nleast\n",
		"whole\nwhole\n\nless",
		"\n\n\n",
		"",
		"日本語\n日\n",
		"🇬🇧\n🇬\n",
		"e\u0301\ne\n",
	} {
		fuzzer.Add(seed)
	}

	fuzzer.Fuzz(func(t *testing.T, written string) {
		if len(written) > fuzzedPartsLength {
			t.Skip("longer than a bar is ever drawn")
		}

		rungs := strings.Split(written, fuzzedPartSeparator)
		ladder := BuildLadder(rungs...)

		if len(ladder) > len(rungs) {
			t.Fatalf("%q made the longer ladder %q", rungs, ladder)
		}

		for at, rung := range ladder {
			if at > 0 && rung != "" && style.MeasureWidth(rung) >= style.MeasureWidth(ladder[at-1]) {
				t.Fatalf("%q kept %q, which is no narrower than the rung above it", rungs, rung)
			}

			if rung == "" && at != len(ladder)-1 {
				t.Fatalf("%q went on drawing after rung %d drew nothing", rungs, at)
			}

			if !slices.Contains(rungs, rung) {
				t.Fatalf("%q made up the rung %q", rungs, rung)
			}
		}

		if again := BuildLadder(ladder...); !slices.Equal(again, ladder) {
			t.Fatalf("%q did not settle: %q became %q", rungs, ladder, again)
		}
	})
}
