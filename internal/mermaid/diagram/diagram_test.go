package diagram

import (
	"reflect"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	config := DefaultConfig()
	if config.UseAscii || config.BoxBorderPadding != 1 || config.PaddingBetweenX != 5 || config.PaddingBetweenY != 5 || config.StyleType != "cli" || config.SequenceParticipantSpacing != 5 || config.SequenceMessageSpacing != 1 || config.SequenceSelfMessageWidth != 4 {
		t.Errorf("unexpected defaults: %#v", config)
	}
}

func TestCommentAndLineUtilitiesCoverEveryInputForm(t *testing.T) {
	lines := []string{"%% full", "one %% trailing", "", "  ", "two", "three %%"}
	if got, want := RemoveComments(lines), []string{"one", "two", "three"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	if got, want := SplitLines(`one\ntwo`+"\nthree"), []string{"one", "two", "three"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
