package modal

import (
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/table"
	"crdx.org/oh/internal/app/width"
)

func TestSectionsWrapValuesWithoutLosingTheirColumns(t *testing.T) {
	commands := Section{Heading: "Commands"}
	commands.AddLabelledRow("//run <path>", "Read the file and report every difference.")
	commands.AddLabelledRow("//試", "List the directory.")
	content := Content{Sections: []Section{commands, {Heading: "Hidden"}, {Heading: "Targets", Rows: [][]string{{"first"}, {"last"}}}}}
	rows := content.Rows(36)
	want := "Commands\n  //run <path>  Read the file and\n                report every\n                difference.\n  //試          List the directory.\n\nTargets\n  first\n  last"
	if got := style.Plain(strings.Join(rows, "\n")); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(rows[0], style.Info("Commands")) || !strings.Contains(rows[1], style.Normal("//run <path>")) ||
		!strings.Contains(rows[1], style.Subtle("Read the file and")) {
		t.Error("missing heading or command styling")
	}
	if !strings.Contains(content.PrintText(), style.Subtle("Read the file and report every difference.")) {
		t.Error("printing wrapped the text to the last dialog width")
	}
}

func TestOneLabelGroupsSeveralDetailsAtAnyWidth(t *testing.T) {
	section := Section{Heading: "Actions"}
	section.AddLabelledRow("Tab", "Complete a word")
	section.Add("", style.Subtle("Choose a suggestion"))
	section.AddLabelledRow("Escape", "Close")
	content := Content{Sections: []Section{section}}
	for columns, want := range map[int]string{
		30: "Actions\n  Tab     Complete a word\n          Choose a suggestion\n  Escape  Close",
		29: "Actions\n  Tab\n    Complete a word\n    Choose a suggestion\n  Escape\n    Close",
	} {
		if got := style.Plain(strings.Join(content.Rows(columns), "\n")); got != want {
			t.Errorf("at %d columns got %q, want %q", columns, got, want)
		}
	}
}

func TestNarrowSectionsStackInsteadOfEliding(t *testing.T) {
	paths := Section{Heading: "Paths"}
	paths.Add("rx", "config + temporary", "/reference/一二三/other")
	paths.Add("r", "system", "/short")
	content := Content{Sections: []Section{paths}}
	compact := func(body string) string { return strings.Join(strings.Fields(style.Plain(body)), "") }
	want := compact(content.PrintText())
	for columns := 2; columns <= 84; columns++ {
		rows := content.Rows(columns)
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
	var dialog *Dialog
	label := "a"
	err := ShowLive(func(content Content) { dialog = New(content) }, func() (Content, error) {
		section := Section{FirstColumn: table.Right}
		section.Add("ab", "one")
		section.Add(label, "two")
		return Content{Sections: []Section{section}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	dialog.Refresh(time.Unix(10, 0))
	dialog.Frame(80, 12)
	if dialog.rows[1] != " a  two" {
		t.Fatalf("initial rows: %q", dialog.rows)
	}
	label = "longer"
	dialog.Refresh(dialog.NextRefresh())
	if dialog.rows[0] != "    ab  one" || dialog.rows[1] != "longer  two" {
		t.Fatalf("updated rows: %q", dialog.rows)
	}
}

func TestLabelledRowsStayNeutralWithoutBlankDetails(t *testing.T) {
	var section Section
	for _, label := range []string{"/help", "//note", "^X"} {
		section.AddLabelledRow(label, "")
	}
	content := Content{Sections: []Section{section}}
	want := strings.Join([]string{style.Normal("/help"), style.Normal("//note"), style.Normal("^X")}, "\n")
	for _, columns := range []int{10, 80} {
		if got := strings.Join(content.Rows(columns), "\n"); got != want {
			t.Errorf("at %d columns got %q, want %q", columns, got, want)
		}
	}
}

func TestSectionTextKeepsLiteralIndentationAndBlankLines(t *testing.T) {
	const text = "# Title\n\n    **literal**\ncode: `x`"
	section := Section{Heading: "Prompt", Document: text}
	content := Listing("Context", "None", section)
	want := "Prompt\n\n" + text
	if got := style.Plain(strings.Join(content.Rows(20), "\n")); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := style.Plain(content.PrintText()); got != want {
		t.Errorf("printing added layout spaces to %q", got)
	}
}

func TestSummaryRowsAndDocumentsUseDistinctSpacing(t *testing.T) {
	summary := Section{Heading: "System"}
	summary.Add("instructions")
	prompt := Section{Heading: "Prompt", Document: "12345678901234\n  indented"}
	content := Listing("Context", "None", summary, Section{Heading: "Empty"}, prompt)
	want := "System\n  instructions\n\nPrompt\n\n12345678901234\n  indented"
	if got := style.Plain(strings.Join(content.Rows(14), "\n")); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := style.Plain(content.PrintText()); got != want {
		t.Errorf("printed %q, want %q", got, want)
	}
}
