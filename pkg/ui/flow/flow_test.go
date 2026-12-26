package flow

import (
	"slices"
	"testing"
)

func TestJoinSkipsEmptyParts(t *testing.T) {
	if got := Join([]string{"", "3m", "", "Haiku", ""}, " ─ "); got != "3m ─ Haiku" {
		t.Errorf("got %q", got)
	}
}

func TestRowsBreakWhereAPartWontFit(t *testing.T) {
	parts := []string{"3m", "Haiku", "Surveying interfaces", "it died"}
	cases := []struct {
		name    string
		columns int
		want    []string
	}{
		{
			name:    "everything fits on one row",
			columns: 80,
			want:    []string{"3m ─ Haiku ─ Surveying interfaces ─ it died"},
		},
		{
			name:    "no width keeps one row",
			columns: 0,
			want:    []string{"3m ─ Haiku ─ Surveying interfaces ─ it died"},
		},
		{
			name:    "a part that won't fit starts a row without a separator",
			columns: 40,
			want:    []string{"3m ─ Haiku ─ Surveying interfaces", "it died"},
		},
		{
			name:    "later parts follow on the new row while they fit",
			columns: 32,
			want:    []string{"3m ─ Haiku", "Surveying interfaces ─ it died"},
		},
		{
			name:    "a part too wide for any row wraps on rows of its own",
			columns: 14,
			want:    []string{"3m ─ Haiku", "Surveying", "interfaces", "it died"},
		},
	}
	for _, test := range cases {
		if got := WrapRows(parts, " ─ ", test.columns); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestRowsOfNothingAreNone(t *testing.T) {
	for _, columns := range []int{0, 10} {
		if got := WrapRows([]string{"", ""}, " ─ ", columns); got != nil {
			t.Errorf("columns %d: got %q", columns, got)
		}
	}
}
