package output

import "testing"

func TestAViewShowsOnlyThePartsItNames(t *testing.T) {
	view, err := NewView("calls", []string{"answer", "tool"})
	if err != nil {
		t.Fatal(err)
	}
	for part, want := range map[ViewPart]bool{
		UserPart:      false,
		AnswerPart:    true,
		ReasoningPart: false,
		ToolPart:      true,
		TaskPart:      false,
		SubagentPart:  false,
		CommandPart:   false,
		NoticePart:    false,
		FailurePart:   false,
	} {
		if got := view.Shows(part); got != want {
			t.Errorf("part %b: got %t, want %t", part, got, want)
		}
	}
	if view.ShowsEverything() {
		t.Error("a view of two parts shows everything")
	}
}

func TestAViewNamingNoPartsShowsNothing(t *testing.T) {
	view, err := NewView("empty", nil)
	if err != nil {
		t.Fatal(err)
	}
	for part := UserPart; part <= FailurePart; part <<= 1 {
		if view.Shows(part) {
			t.Errorf("part %b is shown by an empty view", part)
		}
	}
}

func TestAFullViewShowsEverything(t *testing.T) {
	view := BuildFullView("full")
	for part := UserPart; part <= FailurePart; part <<= 1 {
		if !view.Shows(part) {
			t.Errorf("part %b is hidden by a full view", part)
		}
	}
	if !view.ShowsEverything() {
		t.Error("a full view does not show everything")
	}
}

func TestAViewNamingEveryPartShowsEverything(t *testing.T) {
	names := make([]string, 0, len(viewParts))
	for name := range viewParts {
		names = append(names, name)
	}
	view, err := NewView("all", names)
	if err != nil {
		t.Fatal(err)
	}
	if !view.ShowsEverything() {
		t.Error("a view naming every part does not show everything")
	}
}

func TestEveryViewPartHasAName(t *testing.T) {
	named := ViewPart(0)
	for _, part := range viewParts {
		named |= part
	}
	if named != everyPart {
		t.Errorf("named parts %b, want %b", named, everyPart)
	}
}
