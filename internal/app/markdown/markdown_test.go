package markdown

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const answer = `# Findings

The **first** thing is that ` + "`read`" + ` is *cheap*, and the second is not.

` + "```go" + `
func main() {
	fmt.Println("hello")
}
` + "```" + `

- one
- two
    - nested

| Name | What it does  |  Cost |
|:-----|:-------------:|------:|
| read | takes a file  |     1 |
| bash | runs a thing  |    40 |

> and that is that
`

const columns = 80

func TestAnAnswerDrawnADeltaAtATimeStaysWithinTheColumns(t *testing.T) {
	for length := range len(answer) + 1 {
		for _, row := range Render(answer[:length], columns) {
			if got := style.MeasureWidth(row); got > columns {
				t.Fatalf("a prefix of %d gave a row of %d cells: %q", length, got, row)
			}
		}
	}
}

func TestAStreamRendererDrawsEveryPrefixAsARenderFromScratch(t *testing.T) {
	source := answer + "\n```go\nfunc second() {}\n```\n\n> ```bash\n> echo quoted\n> ```\n"
	var stream StreamRenderer

	for length := range len(source) + 1 {
		got := stream.Render(source[:length], columns)
		if want := width.ListTexts(render(source[:length], Options{Columns: columns}, nil)); !slices.Equal(got, want) {
			t.Fatalf("a prefix of %d drew %q, want %q", length, got, want)
		}
	}
}

func TestAHeadingResumesItsColourAfterAnInlineStyle(t *testing.T) {
	t.Cleanup(style.ForceColour())

	headingOpening, _, _ := strings.Cut(style.Heading("\x00"), "\x00")
	for _, inline := range []string{
		"*inside*",
		"**inside**",
		"***inside***",
		"`inside`",
		"[inside](https://example.test)",
	} {
		for level := 1; level <= 6; level++ {
			source := strings.Repeat("#", level) + " before " + inline + " after"
			rows := Render(source, columns)
			if len(rows) != 1 {
				t.Fatalf("Render(%q) drew %d rows, want one", source, len(rows))
			}

			beforeTail, _, found := strings.Cut(rows[0], " after")
			if !found {
				t.Fatalf("Render(%q) lost the text after the inline style: %q", source, rows[0])
			}
			afterReset := beforeTail[strings.LastIndex(beforeTail, reset)+len(reset):]
			if !strings.Contains(afterReset, headingOpening) {
				t.Errorf("Render(%q) lost the heading colour after the inline style: %q", source, rows[0])
			}
		}
	}
}

func TestATableWidensAsItsRowsArrive(t *testing.T) {
	short := Render("| a | b |\n|---|---|\n| x | y |\n", columns)
	long := Render("| a | b |\n|---|---|\n| x | y |\n| a much wider cell | y |\n", columns)

	if style.MeasureWidth(long[0]) <= style.MeasureWidth(short[0]) {
		t.Errorf("expected the table to widen, got %q and %q", short[0], long[0])
	}

	for _, row := range long {
		if style.MeasureWidth(row) != style.MeasureWidth(long[0]) {
			t.Errorf("expected every row the same width, got %q against %q", row, long[0])
		}
	}
}

func TestATableTooNarrowForItsColumnsIsAbandoned(t *testing.T) {
	source := "| a | b |\n|---|---|\n| x | y |"

	got := style.Strip(strings.Join(Render(source, 8), " "))

	for _, want := range []string{"a", "b", "x", "y"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q to survive, got %q", want, got)
		}
	}

	if strings.ContainsAny(got, "┌│└") {
		t.Errorf("expected no borders to be drawn, got %q", got)
	}
}

func TestAnUnclosedFenceIsStillCode(t *testing.T) {
	got := Render("```go\nfunc main() {\n", columns)

	if len(got) != 1 || !strings.Contains(style.Strip(got[0]), "func main() {") {
		t.Errorf("expected the open block to be drawn as code, got %q", got)
	}

	if strings.HasPrefix(style.Strip(got[0]), " ") {
		t.Errorf("expected the code to start at the left edge, got %q", got[0])
	}
}

func TestAnUnclosedDelimiterIsLiteral(t *testing.T) {
	for text, want := range map[string]string{
		"**bold":         "**bold",
		"**bold**":       "bold",
		"a `code` span":  "a code span",
		"`**not bold**`": "**not bold**",
		"~~struck~~":     "struck",
		"[text](url)":    "text (url)",
		"\\*starred\\*":  "*starred*",
	} {
		got := style.Strip(strings.Join(Render(text, columns), "\n"))

		if got != want {
			t.Errorf("Render(%q) drew %q, want %q", text, got, want)
		}
	}
}

func TestMarkdownLinksAndBareURLsCanBeTerminalHyperlinks(t *testing.T) {
	source := "[docs](https://example.test/docs) https://example.test/bare person@example.test"
	plainRows := Render(source, columns)
	if plain := strings.Join(plainRows, "\n"); strings.Contains(plain, "\x1b]8;;") {
		t.Errorf("plain rendering contains a terminal hyperlink: %q", plain)
	}

	linked := strings.Join(RenderWithHyperlinksUnder(source, columns, link.Roots{}), "\n")
	if got := strings.Count(linked, "\x1b]8;;"); got != 6 {
		t.Errorf("got %d OSC 8 openings and closings, want 6: %q", got, linked)
	}
	for _, address := range []string{
		"https://example.test/docs",
		"https://example.test/bare",
		"mailto:person@example.test",
	} {
		if !strings.Contains(linked, "\x1b]8;;"+address+"\x1b\\") {
			t.Errorf("missing hyperlink to %q in %q", address, linked)
		}
	}
}

func TestUnsupportedMarkdownDestinationsStayPlain(t *testing.T) {
	got := strings.Join(RenderWithHyperlinksUnder("[unsafe](javascript:alert(1))", columns, link.Roots{}), "\n")
	if strings.Contains(got, "\x1b]8;;") {
		t.Errorf("unsupported destination became a terminal hyperlink: %q", got)
	}
}

func TestAPathIsLinkedBeforeItWraps(t *testing.T) {
	linkRoot, relativePath := linkedPathFixture(t)
	source := "```bash\n    " + relativePath + "\n```"
	rows := RenderWithHyperlinksUnder(source, 12, link.Roots{Workspace: linkRoot})

	if got, want := style.Strip(strings.Join(rows, "")), "    "+relativePath; got != want {
		t.Errorf("wrapped path drew %q, want %q", got, want)
	}

	for i, row := range rows {
		if strings.Count(row, "\x1b]8;;file://") != 1 || strings.Count(row, "\x1b]8;;\x1b\\") != 1 {
			t.Errorf("row %d does not contain one complete path hyperlink: %q", i, row)
		}
	}
}

func TestAPathInATableIsLinkedBeforeItWraps(t *testing.T) {
	linkRoot, relativePath := linkedPathFixture(t)
	source := "| Path |\n|---|\n| " + relativePath + " |"
	rows := RenderWithHyperlinksUnder(source, 20, link.Roots{Workspace: linkRoot})
	linked := strings.Join(rows, "\n")
	openings := strings.Count(linked, "\x1b]8;;file://")
	closings := strings.Count(linked, "\x1b]8;;\x1b\\")

	if openings < 2 || closings != openings {
		t.Errorf("wrapped table path has %d openings and %d closings: %q", openings, closings, linked)
	}
}

func linkedPathFixture(t *testing.T) (string, string) {
	t.Helper()

	linkRoot := t.TempDir()
	relativePath := "somewhere/a-very-long-patch-file-name.patch"
	path := filepath.Join(linkRoot, relativePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	return linkRoot, relativePath
}

func TestANestedListKeepsItsChildrenWithTheirParent(t *testing.T) {
	source := "- `one`\n\n  - child\n  - another\n- `two`\n\n  - child"
	got := style.Strip(strings.Join(Render(source, columns), "\n"))
	want := "• one\n  • child\n  • another\n• two\n  • child"

	if got != want {
		t.Errorf("nested list drew %q, want %q", got, want)
	}
}

func TestABlankLineBetweenItemsIsDrawn(t *testing.T) {
	for source, want := range map[string]string{
		"- one\n- two\n\n- three":             "• one\n• two\n\n• three",
		"- one\n\n- two\n\n- three":           "• one\n\n• two\n\n• three",
		"1. one\n2. two\n\n3. three":          "1. one\n2. two\n\n3. three",
		"- one\n  - child\n\n  - another":     "• one\n  • child\n\n  • another",
		"- one\n  - child\n\n- two":           "• one\n  • child\n\n• two",
		"before\n\n- one\n- two":              "before\n\n• one\n• two",
		"- one\n\n-\n\n- two":                 "• one\n\n• two",
		"-\n\n- one\n- two":                   "• one\n• two",
		"- one\n- two\n\n- three\n\nafter":    "• one\n• two\n\n• three\n\nafter",
		"> - one\n> - two\n>\n> - three":      "│ • one\n│ • two\n│ \n│ • three",
		"- one\n- two\n\n* three\n* four":     "• one\n• two\n\n• three\n• four",
		"- one\n\n  more\n- two\n\n- three":   "• one\n  more\n• two\n\n• three",
		"- `one`\n\n  - child\n- `two`":       "• one\n  • child\n• two",
		"- one\n- two\n\n\n\n- three":         "• one\n• two\n\n• three",
		"1. one\n\n   - child\n\n2. two":      "1. one\n   • child\n\n2. two",
		"- one\n- two\n\n- three\n- four\n\n": "• one\n• two\n\n• three\n• four",
	} {
		if got := style.Strip(strings.Join(Render(source, columns), "\n")); got != want {
			t.Errorf("%q drew %q, want %q", source, got, want)
		}
	}
}

func TestABlockThatDrawsNothingTakesNoBlankBesideIt(t *testing.T) {
	for name, block := range map[string]string{
		"quote":           ">",
		"quote in quote":  "> >",
		"bullet":          "-",
		"bullet in item":  "- -",
		"numbered item":   "1.",
		"quote in bullet": "- >",
		"fence":           "```\n```",
		"Go fence":        "```go\n```",
		"link definition": "[unused]: https://example.com",
		"heading":         "#",
		"heading of two":  "## ",
	} {
		for _, width := range []int{1, 2, 3, 4, columns} {
			got := style.Strip(strings.Join(Render("before\n\n"+block+"\n\nafter", width), "\n"))
			want := style.Strip(strings.Join(Render("before", width), "\n") + "\n\n" + strings.Join(Render("after", width), "\n"))
			if got != want {
				t.Errorf("an empty %s at %d columns drew %q, want %q", name, width, got, want)
			}
		}
	}
}

func TestANarrowItemHoldingOnlyAFenceStillShowsItsMarker(t *testing.T) {
	if got := style.Strip(strings.Join(Render("- ```\n  code\n  ```", 1), "\n")); got == "" {
		t.Error("an item whose only content is a fence drew nothing at one column")
	}
}

func TestTheBlocksAreDrawnWithoutTheirPunctuation(t *testing.T) {
	got := style.Strip(strings.Join(Render(answer, columns), "\n"))

	for _, gone := range []string{"#", "```", "**", "- one", "|"} {
		if strings.Contains(got, gone) {
			t.Errorf("expected %q to be drawn rather than shown, got %q", gone, got)
		}
	}

	for _, want := range []string{"Findings", "• one", "│ and that is that", "┌", "read"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q to be drawn, got %q", want, got)
		}
	}
}

func TestAFenceIsClosedOnlyByALineThatIsAFence(t *testing.T) {
	got := style.Strip(strings.Join(Render("```\none\n```go still open\ntwo\n```\nafter", columns), "\n"))

	for _, want := range []string{"one", "```go still open", "two", "after"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q to survive, got %q", want, got)
		}
	}
}

func TestAStyleInsideAnotherKeepsTheOneOutsideIt(t *testing.T) {
	got := Render("**one `two` three**", columns)[0]

	if strings.Count(got, "\x1b[1m") < 2 {
		t.Errorf("expected the bold to be opened again after the inner style, got %q", got)
	}
}

func TestATableHeadingIsDrawnAsMarkdownRatherThanShown(t *testing.T) {
	got := style.Strip(strings.Join(Render("| **Name** | `Kind` |\n|---|---|\n| a | b |", columns), "\n"))

	if strings.Contains(got, "**") || strings.Contains(got, "`") {
		t.Errorf("expected the heading punctuation to be drawn, got %q", got)
	}
}

func TestADiagramFenceRendersAsOrdinaryCode(t *testing.T) {
	const source = "graph LR\nA[Start] --> B[Done]\n"
	for _, columns := range []int{12, 80} {
		want := Render("```\n"+source+"```", columns)
		got := Render("```mermaid\n"+source+"```", columns)
		if !slices.Equal(got, want) {
			t.Errorf("at %d columns, want ordinary code %q, got %q", columns, want, got)
		}
	}
}

func TestCodeIsHighlightedWhereTheLanguageIsKnown(t *testing.T) {
	known := Render("```go\nfunc main() {}\n```", columns)
	unknown := Render("```nosuchlanguage\nfunc main() {}\n```", columns)

	if style.Strip(known[0]) != style.Strip(unknown[0]) {
		t.Errorf("expected the same code either way, got %q and %q", known[0], unknown[0])
	}

	if known[0] == unknown[0] {
		t.Errorf("expected the known language to be highlighted, got %q", known[0])
	}

	if strings.Count(unknown[0], "\x1b[") != 2 {
		t.Errorf("expected the unknown language to be drawn as one run, got %q", unknown[0])
	}
}

func TestADiffIsPaintedByWhatEachLineDoes(t *testing.T) {
	for line, want := range map[string]style.Style{
		"@@ -1,2 +1,2 @@": style.Hunk,
		"-gone":           style.DeletedText,
		"+here":           style.InsertedText,
		" kept":           style.Block,
	} {
		if got := Highlight(line, line, "diff", false); got != want(line) {
			t.Errorf("%q: got %q, want %q", line, got, want(line))
		}
	}
}

func TestBashCommandNamesAndFirstParametersAreHighlighted(t *testing.T) {
	for name, test := range map[string]struct {
		source string
		want   string
	}{
		"simple": {
			"go test ./cmd/oh",
			style.Function("go") + style.Block(" ") + style.Function("test") + style.Block(" ./cmd/oh"),
		},
		"assignment": {
			"GOCACHE=/tmp/io-go-cache go list",
			style.Block("GOCACHE") + style.Operator("=") + style.Block("/tmp/io-go-cache") +
				style.Block(" ") + style.Function("go") + style.Block(" ") + style.Function("list"),
		},
		"pipeline": {
			"printf one | grep one",
			style.Function("printf") + style.Block(" ") + style.Function("one") + style.Block(" ") +
				style.Operator("|") + style.Block(" ") + style.Function("grep") + style.Block(" ") +
				style.Function("one"),
		},
		"combined output pipeline": {
			"printf one |& grep one",
			style.Function("printf") + style.Block(" ") + style.Function("one") + style.Block(" ") +
				style.Operator("|&") + style.Block(" ") + style.Function("grep") + style.Block(" ") +
				style.Function("one"),
		},
		"background": {
			"sleep 1 & wait",
			style.Function("sleep") + style.Block(" ") + style.Function("1") + style.Block(" ") +
				style.Operator("&") + style.Block(" ") + style.Function("wait"),
		},
		"and conditional": {
			"go test && git status --short",
			style.Function("go") + style.Block(" ") + style.Function("test") + style.Block(" ") +
				style.Operator("&&") + style.Block(" ") + style.Function("git") + style.Block(" ") +
				style.Function("status") + style.Block(" --short"),
		},
		"or conditional": {
			"go test || git status --short",
			style.Function("go") + style.Block(" ") + style.Function("test") + style.Block(" ") +
				style.Operator("||") + style.Block(" ") + style.Function("git") + style.Block(" ") +
				style.Function("status") + style.Block(" --short"),
		},
		"command substitution": {
			"echo one $(go list)",
			style.Function("echo") + style.Block(" ") + style.Function("one") + style.Block(" $(") +
				style.Function("go") + style.Block(" ") + style.Function("list") + style.Block(")"),
		},
		"executable only": {
			"true",
			style.Function("true"),
		},
	} {
		if got := Highlight(test.source, test.source, "bash", false); got != test.want {
			t.Errorf("%s: got %q, want %q", name, got, test.want)
		}
	}
}

func TestBashHereDocumentOpeningLinesAreHighlightedFromTheCompleteCommand(t *testing.T) {
	prefix := "cd /tmp/io && python3 - <<'PY'"
	source := prefix + "\nprint('hello')\nPY"
	want := style.Function("cd") + style.Block(" ") + style.Function("/tmp/io") + style.Block(" ") +
		style.Operator("&&") + style.Block(" ") + style.Function("python3") + style.Block(" ") +
		style.Function("-") + style.Block(" ") + style.Operator("<<") + style.Block("'PY'")

	if got := Highlight(source, prefix, "bash", false); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBashLinesAreHighlightedFromTheCompleteCommand(t *testing.T) {
	lines := []string{"cd docs &&", `echo "a`, `b" > note`}
	want := []string{
		style.Function("cd") + style.Block(" ") + style.Function("docs") + style.Block(" ") + style.Operator("&&"),
		style.Function("echo") + style.Block(" ") + style.Function(`"a`),
		style.Function(`b"`) + style.Block(" ") + style.Operator(">") + style.Block(" note"),
	}

	if got := HighlightBashLines(lines); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMalformedBashLinesFallBackToPlainRuns(t *testing.T) {
	lines := []string{"if true; then", "echo"}
	want := []string{style.Block("if true; then"), style.Block("echo")}
	if got := HighlightBashLines(lines); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMalformedBashFallsBackToOnePlainRun(t *testing.T) {
	source := "if true; then"
	if got, want := Highlight(source, source, "bash", false), style.Block(source); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBashAssignmentsAndRedirectionsAreHighlighted(t *testing.T) {
	source := `PATCH=/tmp/change.patch; : >"$PATCH"`
	want := style.Block("PATCH") + style.Operator("=") + style.Block("/tmp/change.patch") +
		style.Operator(";") + style.Block(" ") + style.Function(":") + style.Block(" ") + style.Operator(">") +
		style.Block(`"$PATCH"`)

	if got := Highlight(source, source, "bash", false); got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	prefix := `PATCH=/tmp/cha`
	wantPrefix := style.Block("PATCH") + style.Operator("=") + style.Block("/tmp/cha") + style.Block("…")
	if got := Highlight(source, prefix, "bash", true); got != wantPrefix {
		t.Errorf("elided: got %q, want %q", got, wantPrefix)
	}
}

func TestNestedBashSpansDoNotSliceBackwards(t *testing.T) {
	source := `RESULT=$(printf one)`
	want := style.Block("RESULT") + style.Operator("=") + style.Block("$(printf one)")

	if got := Highlight(source, source, "bash", false); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBashForLoopKeywordsAreHighlighted(t *testing.T) {
	source := "for path in one; do true; done"
	want := style.Keyword("for") + style.Block(" path ") + style.Keyword("in") +
		style.Block(" one; ") + style.Keyword("do") +
		style.Block(" ") + style.Function("true") + style.Operator(";") + style.Block(" ") +
		style.Keyword("done")

	if got := Highlight(source, source, "bash", false); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBashCompoundKeywordsAreHighlighted(t *testing.T) {
	for name, test := range map[string]struct {
		source   string
		keywords []string
	}{
		"while": {"while true; do echo one; done", []string{"while", "do", "done"}},
		"until": {"until false; do echo one; done", []string{"until", "do", "done"}},
		"if":    {"if true; then echo one; fi", []string{"if", "then", "fi"}},
		"else":  {"if true; then echo one; else echo two; fi", []string{"if", "then", "else", "fi"}},
		"elif":  {"if true; then echo one; elif false; then echo two; fi", []string{"if", "then", "elif", "fi"}},
		"case":  {"case one in one) echo one;; esac", []string{"case", "in", "esac"}},
	} {
		got := Highlight(test.source, test.source, "bash", false)

		for _, keyword := range test.keywords {
			if !strings.Contains(got, style.Keyword(keyword)) {
				t.Errorf("%s: expected %q painted as a keyword, got %q", name, keyword, got)
			}
		}
	}
}

func TestACaseItemTerminatorIsAnOperator(t *testing.T) {
	got := Highlight("case one in one) echo one;; esac", "case one in one) echo one;; esac", "bash", false)

	if !strings.Contains(got, style.Operator(";;")) {
		t.Errorf("expected the terminator painted as an operator, got %q", got)
	}
}

func TestRegexpSyntaxIsHighlighted(t *testing.T) {
	source := `^(foo|bar)+\s[0-9]{2,4}$`
	want := style.Keyword("^") + style.Block("(") + style.Block("foo") +
		style.Operator("|") + style.Block("bar") + style.Block(")") +
		style.Operator("+") + style.Keyword(`\s`) + style.Block("[") +
		style.Block("0") + style.Operator("-") + style.Block("9") +
		style.Block("]") + style.Operator("{2,4}") + style.Keyword("$")

	if got := Highlight(source, source, "regexp", false); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestARegexpCharacterClassHoldsNoAnchors(t *testing.T) {
	source := `[^0-9]`
	want := style.Block("[") + style.Block("^0") +
		style.Operator("-") + style.Block("9") + style.Block("]")

	if got := Highlight(source, source, "regexp", false); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestElidedRegexpKeepsTheStyleOfAPartialEscape(t *testing.T) {
	source := `foo\p{Greek}bar`
	prefix := `foo\p{G`
	want := style.Block("foo") + style.Keyword(`\p{G`) + style.Keyword("…")

	if got := Highlight(source, prefix, "regexp", true); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNoBlockOverrunsANarrowTerminal(t *testing.T) {
	blocks := []string{
		"```\nabc\n```", "> quoted", "# heading", "- item", "| a | b |\n|---|---|\n| x | y |",
		"a paragraph of several words", "---",
	}

	for _, block := range blocks {
		for cells := 1; cells <= 12; cells++ {
			for _, row := range Render(block, cells) {
				if got := style.MeasureWidth(row); got > cells {
					t.Errorf("Render(%q, %d) gave a row of %d cells: %q", block, cells, got, row)
				}
			}
		}
	}
}

func TestAStyleOverAnotherLeavesTextAloneWhereNothingIsPainted(t *testing.T) {
	paintsNothing := func(format any, args ...any) string { return fmt.Sprint(format) }

	if got := over(paintsNothing, "hello"); got != "hello" {
		t.Errorf("got %q, want the text left alone when there is no reset to find", got)
	}
}

func TestMarkdownKnowsWhetherItEndsWithATable(t *testing.T) {
	for name, test := range map[string]struct {
		markdown      string
		isTableEnding bool
	}{
		"nothing at all":     {markdown: ""},
		"plain prose":        {markdown: "a paragraph with | a pipe in it"},
		"a header alone":     {markdown: "| tool | cost |\n"},
		"a delimited header": {markdown: "| tool | cost |\n|---|---|\n", isTableEnding: true},
		"a table with rows":  {markdown: "| tool | cost |\n|---|---|\n| read | 1 |\n", isTableEnding: true},
		"prose after one":    {markdown: "| tool | cost |\n|---|---|\n\nand then some prose\n"},
		"a fenced pipe":      {markdown: "```\n| tool | cost |\n|---|---|\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := EndsWithTable(test.markdown); got != test.isTableEnding {
				t.Errorf("EndsWithTable() = %t, want %t", got, test.isTableEnding)
			}
		})
	}
}

func TestAnImageWrittenOutNamesItsAddressWithoutAGap(t *testing.T) {
	for name, test := range map[string]struct {
		markdown string
		want     string
	}{
		"no words at all":  {markdown: "![](/pictures/chart.png)", want: "(/pictures/chart.png)"},
		"words of its own": {markdown: "![a chart](/pictures/chart.png)", want: "a chart (/pictures/chart.png)"},
	} {
		t.Run(name, func(t *testing.T) {
			rows := Render(test.markdown, 60)

			if got := style.Strip(strings.Join(rows, "\n")); got != test.want {
				t.Errorf("wrote %q, want %q", got, test.want)
			}
		})
	}
}

func TestOnlyCodeStandingOnItsOwnIsBrokenSoftly(t *testing.T) {
	const code = "```bash\necho one two three four\n```"

	for _, test := range []struct {
		name            string
		source          string
		shouldSoftWrap  bool
		wantsSoftBreaks bool
	}{
		{"code asked for", code, true, true},
		{"code not asked for", code, false, false},
		{"code in a list", "- " + strings.ReplaceAll(code, "\n", "\n  "), true, false},
		{"code in a quote", "> " + strings.ReplaceAll(code, "\n", "\n> "), true, false},
		{"prose", "echo one two three four", true, false},
	} {
		rows := RenderWith(test.source, Options{Columns: 10, ShouldSoftWrapCode: test.shouldSoftWrap})

		hasSoftBreaks := slices.ContainsFunc(rows, func(row width.ScreenRow) bool { return row.HasSoftBreak })
		if hasSoftBreaks != test.wantsSoftBreaks {
			t.Errorf("%s broke softly %t, want %t: %+v", test.name, hasSoftBreaks, test.wantsSoftBreaks, rows)
		}
		if len(rows) < 2 {
			t.Errorf("%s was never wider than the columns: %+v", test.name, rows)
		}
	}
}
