package fit

import (
	"slices"
	"strconv"
	"strings"

	"crdx.org/oh/pkg/ui/style"
)

const (
	separator  = ", "
	hiddenMark = "+"
)

func BuildLadder(rungs ...string) []string {
	keptRungs := make([]string, 0, len(rungs))

	for _, rung := range rungs {
		if len(keptRungs) > 0 && rung != "" && style.MeasureWidth(rung) >= style.MeasureWidth(keptRungs[len(keptRungs)-1]) {
			continue
		}

		keptRungs = append(keptRungs, rung)

		if rung == "" {
			break
		}
	}

	return keptRungs
}

func ShowParts(parts []string) []string {
	return Show(len(parts), func(shownCount int) []string { return parts[:shownCount] })
}

func Show(count int, partsShowing func(int) []string) []string {
	if count == 0 {
		return nil
	}

	rungs := make([]string, 0, count+2)
	rungs = append(rungs, join(partsShowing(count)))

	for shownCount := count - 1; shownCount >= 0; shownCount-- {
		shownParts := append(slices.Clone(partsShowing(shownCount)), markHidden(count-shownCount))
		rungs = append(rungs, join(shownParts))
	}

	return BuildLadder(append(rungs, style.Subtle(hiddenMark))...)
}

func ShowDetailsAtMost(count int, maximumDetailed int, partsShowing func(int) []string) []string {
	if count == 0 {
		return nil
	}

	maximumDetailed = min(max(maximumDetailed, 0), count)
	rungs := make([]string, 0, maximumDetailed+2)
	for detailedCount := maximumDetailed; detailedCount >= 0; detailedCount-- {
		rungs = append(rungs, join(partsShowing(detailedCount)))
	}

	return BuildLadder(append(rungs, style.Subtle(hiddenMark))...)
}

func join(parts []string) string {
	return strings.Join(parts, style.Subtle(separator))
}

func markHidden(count int) string {
	return style.Subtle(hiddenMark + strconv.Itoa(count))
}
