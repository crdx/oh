package roundrobin

import "testing"

func TestNextIndexStartsAtTheBeginningAndWraps(t *testing.T) {
	entries := []string{"first", "second"}

	if got := FindNextIndex(entries, "", -1); got != 0 {
		t.Errorf("got %d, want 0", got)
	}
	if got := FindNextIndex(entries, "first", 0); got != 1 {
		t.Errorf("got %d, want 1", got)
	}
	if got := FindNextIndex(entries, "second", 1); got != 0 {
		t.Errorf("got %d, want 0", got)
	}
}

func TestNextIndexStartsOverWhenTheLastEntryWasRemoved(t *testing.T) {
	if got := FindNextIndex([]string{"second", "third"}, "first", 0); got != 0 {
		t.Errorf("got %d, want 0", got)
	}
}

func TestNextIndexReturnsTheOnlyEntry(t *testing.T) {
	if got := FindNextIndex([]string{"only"}, "only", 0); got != 0 {
		t.Errorf("got %d, want 0", got)
	}
}

func TestNextIndexReturnsMinusOneForNoEntries(t *testing.T) {
	if got := FindNextIndex(nil, "last", 0); got != -1 {
		t.Errorf("got %d, want -1", got)
	}
}

func TestNextIndexWalksRepeatedEntriesOneAtATime(t *testing.T) {
	entries := []string{"first", "first", "second"}

	if got := FindNextIndex(entries, "first", 0); got != 1 {
		t.Errorf("got %d, want 1", got)
	}
	if got := FindNextIndex(entries, "first", 1); got != 2 {
		t.Errorf("got %d, want 2", got)
	}
	if got := FindNextIndex(entries, "second", 2); got != 0 {
		t.Errorf("got %d, want 0", got)
	}
}

func TestNextIndexFallsBackToTheFirstMatchWhenTheIndexIsStale(t *testing.T) {
	entries := []string{"first", "second", "third"}

	if got := FindNextIndex(entries, "second", 0); got != 2 {
		t.Errorf("got %d, want 2", got)
	}
	if got := FindNextIndex(entries, "second", 99); got != 2 {
		t.Errorf("got %d, want 2", got)
	}
}

func TestNextIndexWhereSkipsIneligibleEntriesWithoutChangingTheirPositions(t *testing.T) {
	entries := []string{"frequent", "frequent", "available"}
	isEligible := func(entry string) bool { return entry == "available" }

	if got := FindNextIndexWhere(entries, "frequent", 0, isEligible); got != 2 {
		t.Errorf("got %d, want 2", got)
	}
	if got := FindNextIndexWhere(entries, "available", 2, isEligible); got != 2 {
		t.Errorf("got %d, want 2 after wrapping", got)
	}
}

func TestNextIndexWhereReturnsMinusOneWhenNothingIsEligible(t *testing.T) {
	if got := FindNextIndexWhere([]string{"first", "second"}, "", -1, func(string) bool { return false }); got != -1 {
		t.Errorf("got %d, want -1", got)
	}
}
