package document

import (
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/table"
	"crdx.org/oh/pkg/ui/width"
)

func TestSectionsWrapValuesWithoutLosingTheirColumns(t *testing.T) {
	commands := Section{Heading: "Commands"}
	commands.AddLabelledRow("//run <path>", "Read the file and report every difference.")
	commands.AddLabelledRow("//試", "List the directory.")
	content := Content{Body: BuildSections(commands, Section{Heading: "Hidden"}, Section{Heading: "Targets", Rows: [][]string{{"first"}, {"last"}}})}
	rows := content.RenderRows(36)
	want := "Commands\n  //run <path>  Read the file and\n                report every\n                difference.\n  //試          List the directory.\n\nTargets\n  first\n  last"
	if got := style.Strip(strings.Join(rows, "\n")); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(rows[0], style.Info("Commands")) || !strings.Contains(rows[1], style.Normal("//run <path>")) ||
		!strings.Contains(rows[1], style.Subtle("Read the file and")) {
		t.Error("missing heading or command styling")
	}
}

func TestOneLabelGroupsSeveralDetailsAtAnyWidth(t *testing.T) {
	section := Section{Heading: "Actions"}
	section.AddLabelledRow("Tab", "Complete a word")
	section.Add("", style.Subtle("Choose a suggestion"))
	section.AddLabelledRow("Escape", "Close")
	content := Content{Body: BuildSections(section)}
	for columns, want := range map[int]string{
		30: "Actions\n  Tab     Complete a word\n          Choose a suggestion\n  Escape  Close",
		29: "Actions\n  Tab\n    Complete a word\n    Choose a suggestion\n  Escape\n    Close",
	} {
		if got := style.Strip(strings.Join(content.RenderRows(columns), "\n")); got != want {
			t.Errorf("at %d columns got %q, want %q", columns, got, want)
		}
	}
}

func TestNarrowSectionsStackInsteadOfEliding(t *testing.T) {
	paths := Section{Heading: "Paths"}
	paths.Add("rx", "config + temporary", "/reference/一二三/other")
	paths.Add("r", "system", "/short")
	content := Content{Body: BuildSections(paths)}
	compact := func(body string) string { return strings.Join(strings.Fields(style.Strip(body)), "") }
	want := compact(strings.Join(content.RenderRows(0), ""))
	for columns := 2; columns <= 84; columns++ {
		rows := content.RenderRows(columns)
		if compact(strings.Join(rows, "")) != want {
			t.Fatalf("at %d columns, lost content: %q", columns, rows)
		}
		for _, row := range rows {
			if width.Of(row) > columns {
				t.Fatalf("%q exceeds %d cells", row, columns)
			}
		}
	}
}

func TestLiveSectionsRefreshAndRealign(t *testing.T) {
	var view *View
	label := "a"
	err := showLiveInto(&view, func() (Content, error) {
		section := Section{FirstColumn: table.Right}
		section.Add("ab", "one")
		section.Add(label, "two")
		return Content{Body: BuildSections(section)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	view.Refresh(time.Unix(10, 0))
	view.Frame(80, 12)
	if view.rows[1] != " a  two" {
		t.Fatalf("initial rows: %q", view.rows)
	}
	label = "longer"
	view.Refresh(time.Time{})
	if view.rows[0] != "    ab  one" || view.rows[1] != "longer  two" {
		t.Fatalf("updated rows: %q", view.rows)
	}
}

func TestLabelledRowsStayNeutralWithoutBlankDetails(t *testing.T) {
	var section Section
	for _, label := range []string{"/help", "//note", "^X"} {
		section.AddLabelledRow(label, "")
	}
	content := Content{Body: BuildSections(section)}
	want := strings.Join([]string{style.Normal("/help"), style.Normal("//note"), style.Normal("^X")}, "\n")
	for _, columns := range []int{10, 80} {
		if got := strings.Join(content.RenderRows(columns), "\n"); got != want {
			t.Errorf("at %d columns got %q, want %q", columns, got, want)
		}
	}
}

func TestSectionTextKeepsLiteralIndentationAndBlankLines(t *testing.T) {
	const text = "# Title\n\n    **literal**\ncode: `x`"
	section := Section{Heading: "Prompt", Document: text}
	content := BuildListing("Context", "None", section)
	want := "Prompt\n\n" + text
	if got := style.Strip(strings.Join(content.RenderRows(20), "\n")); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSummaryRowsAndDocumentsUseDistinctSpacing(t *testing.T) {
	summary := Section{Heading: "System"}
	summary.Add("instructions")
	prompt := Section{Heading: "Prompt", Document: "12345678901234\n  indented"}
	content := BuildListing("Context", "None", summary, Section{Heading: "Empty"}, prompt)
	want := "System\n  instructions\n\nPrompt\n\n12345678901234\n  indented"
	if got := style.Strip(strings.Join(content.RenderRows(14), "\n")); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
