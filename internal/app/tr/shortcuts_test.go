package tr

import (
	"reflect"
	"testing"
)

func TestSectionGroupsEntriesInFirstAppearanceOrder(t *testing.T) {
	group := buildSection("Actions",
		when("Tab", "Draft", "Complete"),
		buildKey("Escape", "Close"),
		when("Tab", "List", "Select"),
		when("^X", "", "Unavailable"),
	)
	want := ShortcutSection{
		Heading: "Actions",
		Shortcuts: []Shortcut{
			{Keys: "Tab", Actions: []ShortcutAction{{Context: "Draft", Text: "Complete"}, {Context: "List", Text: "Select"}}},
			{Keys: "Escape", Actions: []ShortcutAction{{Text: "Close"}}},
		},
	}
	if !reflect.DeepEqual(group, want) {
		t.Errorf("got %+v, want %+v", group, want)
	}
}
