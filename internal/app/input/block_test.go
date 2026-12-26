package input

import (
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/pkg/ui/style"
)

func TestTheRuleIsExactlyAsWideAsTheScreen(t *testing.T) {
	for _, width := range []int{0, 1, 40, 100} {
		for _, label := range []string{"", "gpt ⠶ 6 tools ⠶ io", strings.Repeat("wide", 40)} {
			rule := Ruler{Right: label}
			if got := style.MeasureWidth(rule.render(width, style.Rule)); got != width {
				t.Errorf("expected a rule of %d columns, got %d", width, got)
			}
		}
	}
}

func TestTheLabelSitsAtTheRightHandEndOfTheRule(t *testing.T) {
	rule := Ruler{Right: style.Subtle("here")}

	want := " " + style.Subtle("here") + " " + style.Rule("──")
	if got := rule.render(20, style.Rule); !strings.HasSuffix(got, want) {
		t.Errorf("expected %q to end in %q", got, want)
	}
}

func TestARuleWithBothLabelsIsExactlyAsWideAsTheScreen(t *testing.T) {
	for _, width := range []int{0, 1, 20, 40, 100} {
		rule := Ruler{Left: "↑ 12", Right: "gpt ⠶ io"}
		if got := style.MeasureWidth(rule.render(width, style.Rule)); got != width {
			t.Errorf("expected a rule of %d columns, got %d", width, got)
		}
	}
}

func TestLeftContentRoomKeepsAFittingRightLabel(t *testing.T) {
	if got := MeasureLeftContentWidth(20, "right"); got != 6 {
		t.Errorf("got %d cells, want 6", got)
	}
	if got := MeasureLeftContentWidth(20, ""); got != 16 {
		t.Errorf("got %d cells without a right label, want 16", got)
	}
	if got := MeasureLeftContentWidth(5, "far too long"); got != 1 {
		t.Errorf("got %d cells beside an unfit right label, want 1", got)
	}
}

func TestCentreContentRoomIsTheGapBetweenTheSides(t *testing.T) {
	for _, test := range []struct {
		width int
		left  string
		right string
		want  int
	}{
		{width: 40, left: "", right: "", want: 38},
		{width: 40, left: "abcde", right: "", want: 28},
		{width: 40, left: "", right: "abcde", want: 28},
		{width: 40, left: "abcde", right: "abc", want: 20},
		{width: 40, left: "abc", right: "abcde", want: 20},
		{width: 10, left: "abcdefgh", right: "", want: 8},
	} {
		if got := CenterContentWidth(test.width, test.left, test.right); got != test.want {
			t.Errorf(
				"%d columns between %q and %q left %d cells, want %d",
				test.width, test.left, test.right, got, test.want,
			)
		}
	}
}

func TestWhateverTheCentreRoomAllowsIsDrawn(t *testing.T) {
	for _, width := range []int{20, 40, 41, 80} {
		for _, sides := range [][2]string{
			{"", ""},
			{"abc", "abc"},
			{"a longer label", "a longer label"},
			{"a longer label", ""},
			{"", "a longer label"},
			{"abc", "a longer label"},
		} {
			side := sides[0] + "|" + sides[1]
			cells := CenterContentWidth(width, sides[0], sides[1])
			if cells == 0 {
				continue
			}

			center := strings.Repeat("x", cells)
			drawn := Ruler{Left: sides[0], Center: center, Right: sides[1]}.render(width, style.Rule)
			if !strings.Contains(drawn, center) {
				t.Errorf("%d columns beside %q dropped a centre of %d cells: %q", width, side, cells, drawn)
			}
			if got := style.MeasureWidth(drawn); got != width {
				t.Errorf("expected a rule of %d columns, got %d", width, got)
			}

			wider := center + "x"
			drawn = Ruler{Left: sides[0], Center: wider, Right: sides[1]}.render(width, style.Rule)
			if strings.Contains(drawn, wider) {
				t.Errorf("%d columns beside %q drew a centre wider than its room: %q", width, side, drawn)
			}
		}
	}
}

func TestTheLeftLabelIsDroppedFirstWhenTheRightIsKept(t *testing.T) {
	rule := Ruler{Left: "↑ 12", Right: "gpt ⠶ io"}

	got := rule.render(18, style.Rule)
	if strings.Contains(got, "12") {
		t.Errorf("expected the left label to be dropped, got %q", got)
	}
	if !strings.Contains(got, "gpt ⠶ io") {
		t.Errorf("expected the right label to be kept, got %q", got)
	}
}

func TestALabelTooWideForTheScreenIsDropped(t *testing.T) {
	rule := Ruler{Right: "far too long"}

	if got := rule.render(5, style.Rule); strings.Contains(got, "far") {
		t.Errorf("expected the label to be dropped, got %q", got)
	}
}

func TestTheBottomRuleCarriesALabelAtEitherEnd(t *testing.T) {
	block := Block{Bottom: Ruler{Left: "⠶ ─ io ─ gpt", Right: "↓ 2"}}

	got := style.Strip(bottomRuleOf(block, 40))
	if !strings.HasPrefix(got, "── ⠶ ─ io ─ gpt ") {
		t.Errorf("expected the label at the left, got %q", got)
	}
	if !strings.HasSuffix(got, " ↓ 2 ──") {
		t.Errorf("expected the scroll marker at the right, got %q", got)
	}
}

func TestTheBottomRuleDropsItsRightLabelToKeepItsLeftOne(t *testing.T) {
	block := Block{Bottom: Ruler{Left: "⠶ ─ io ─ gpt", Right: "↓ 200"}}

	got := style.Strip(bottomRuleOf(block, 20))
	if !strings.Contains(got, "⠶ ─ io ─ gpt") {
		t.Errorf("expected the left label to survive, got %q", got)
	}
	if strings.Contains(got, "200") {
		t.Errorf("expected the scroll marker to give way, got %q", got)
	}
}

func bottomRuleOf(block Block, width int) string {
	rows, _, _ := block.RenderRows(width)

	return rows[len(block.QueuedMessages)+len(block.Feedback)+len(block.Input.Rows)+1]
}

func TestALabelPaintedDownToNothingCostsNothing(t *testing.T) {
	bare := Ruler{Right: "here"}
	painted := Ruler{Left: style.ScrolledInput(""), Right: "here"}

	if want, got := bare.render(20, style.Rule), painted.render(20, style.Rule); want != got {
		t.Errorf("expected an empty painted label to be ignored, got %q rather than %q", got, want)
	}
}

func TestTheBlockFramesTheInputBetweenItsRules(t *testing.T) {
	block := Block{
		Top:    Ruler{Left: "↑ 3"},
		Input:  edit.Frame{Rows: []string{"one", "two"}, Row: 1, Column: 2},
		Bottom: Ruler{Left: "⠶ ─ io"},
	}

	rows, cursorRow, cursorColumn := block.RenderRows(40)

	if len(rows) != 4 {
		t.Fatalf("expected a rule either side of two input rows, got %d rows", len(rows))
	}
	if rows[1] != "one" || rows[2] != "two" {
		t.Errorf("expected the input rows between the rules, got %q", rows)
	}
	if cursorRow != 2 {
		t.Errorf("expected the cursor a row below the top rule, got %d", cursorRow)
	}
	if cursorColumn != 2 {
		t.Errorf("expected the cursor column to be carried over, got %d", cursorColumn)
	}
}

func TestAHistorySearchLabelsTheLeftOfTheTopRule(t *testing.T) {
	block := Block{
		Top:   Ruler{Left: "ordinary"},
		Input: edit.Frame{Rows: []string{"git diff"}, IsSearching: true, SearchQuery: "git"},
	}

	rows, _, _ := block.RenderRows(40)
	if got := style.Strip(rows[0]); !strings.HasPrefix(got, "── reverse-i-search: git ") {
		t.Errorf("expected the search query at the left of the top rule, got %q", got)
	}
}

func plainRowsOf(block Block, width int) ([]string, int) {
	rows, cursorRow, _ := block.RenderRows(width)
	plainRows := make([]string, len(rows))
	for i, row := range rows {
		plainRows[i] = style.Strip(row)
	}

	return plainRows, cursorRow
}

func TestQueuedMessagesFormABoxHeadedByTheirHint(t *testing.T) {
	block := Block{
		Input:          edit.Frame{Rows: []string{"input"}, Row: 0, Column: 3},
		QueuedMessages: []string{"first", "second"},
		QueueHint:      "send",
	}

	rows, cursorRow := plainRowsOf(block, 20)

	want := []string{
		" ╭── send ────────╮",
		" │ first          │",
		" │ second         │",
		"─┴────────────────┴─",
		"input",
		"────────────────────",
	}
	if !slices.Equal(rows, want) {
		t.Errorf("got rows %q, want %q", rows, want)
	}
	if rowsFromBottom := len(rows) - cursorRow; rowsFromBottom != 2 {
		t.Errorf("the queue moved the input to %d rows from the bottom, want 2", rowsFromBottom)
	}
}

func TestOnlyTheSendingQueueHintTakesTheWarningColour(t *testing.T) {
	block := Block{
		Input:          edit.Frame{Rows: []string{""}},
		QueuedMessages: []string{"one"},
		QueueHint:      "sending…",
		IsQueueSending: true,
	}

	rows, _, _ := block.RenderRows(25)
	if !strings.Contains(rows[0], style.Change("sending…")) {
		t.Errorf("sending hint is not in the warning colour: %q", rows[0])
	}
	if strings.Contains(rows[0], style.Change(" sending… ")) {
		t.Errorf("sending hint coloured its surrounding spaces: %q", rows[0])
	}
	if !strings.Contains(rows[0], style.Rule("╭──")) || !strings.Contains(rows[0], style.Rule("─────────╮")) {
		t.Errorf("sending hint changed the border colour: %q", rows[0])
	}
}

func TestAQueueHintThatDoesNotFitTheBorderIsDropped(t *testing.T) {
	block := Block{
		Input:          edit.Frame{Rows: []string{""}},
		QueuedMessages: []string{"one"},
		QueueHint:      "a hint far too wide",
	}

	rows, _ := plainRowsOf(block, 20)

	if rows[0] != " ╭────────────────╮" {
		t.Errorf("got a top border %q, want a plain one", rows[0])
	}
}

func TestFeedbackAloneTakesNoQueueHint(t *testing.T) {
	block := Block{
		Input:     edit.Frame{Rows: []string{""}},
		QueueHint: "send",
		Feedback:  []string{"note"},
	}

	rows, _ := plainRowsOf(block, 20)

	if rows[0] != " ╭────────────────╮" {
		t.Errorf("got a top border %q, want no hint without a queue", rows[0])
	}
}

func TestDropdownRowsSitBetweenTheInputAndTheBottomRule(t *testing.T) {
	block := Block{
		Input:    edit.Frame{Rows: []string{"@in"}, Row: 0, Column: 3},
		Dropdown: []string{"› internal/", "  input/"},
	}

	rows, cursorRow, cursorColumn := block.RenderRows(20)

	want := []string{"────────────────────", "@in", "› internal/", "  input/", "────────────────────"}
	plainRows := make([]string, len(rows))
	for i, row := range rows {
		plainRows[i] = style.Strip(row)
	}
	if !slices.Equal(plainRows, want) {
		t.Errorf("got rows %q, want %q", plainRows, want)
	}
	if cursorRow != 1 || cursorColumn != 3 {
		t.Errorf("the dropdown moved the cursor to %d,%d within the footer", cursorRow, cursorColumn)
	}
}

func TestAnApprovalHidesTheDropdown(t *testing.T) {
	block := Block{
		Input:    edit.Frame{Rows: []string{"@in"}, Row: 0, Column: 3},
		Dropdown: []string{"› internal/"},
		Approval: []string{"Allow this?"},
	}

	rows, _, _ := block.RenderRows(20)

	for _, row := range rows {
		if strings.Contains(style.Strip(row), "internal/") {
			t.Errorf("drew the dropdown beneath an approval: %q", rows)
		}
	}
}

func TestFeedbackRowsFormABoxAttachedToTheTopRule(t *testing.T) {
	const columns = 20
	block := Block{
		Input:    edit.Frame{Rows: []string{"input"}, Row: 0, Column: 3},
		Feedback: []string{"first", "second"},
	}

	rows, cursorRow, cursorColumn := block.RenderRows(columns)
	plainRows := make([]string, len(rows))
	for i, row := range rows {
		plainRows[i] = style.Strip(row)
		if i == 3 || i == 5 {
			if got := style.MeasureWidth(row); got != columns {
				t.Errorf("row %d is %d columns wide, want %d: %q", i, got, columns, plainRows[i])
			}
		}
	}

	want := []string{
		" ╭────────────────╮",
		" │ first          │",
		" │ second         │",
		"─┴────────────────┴─",
		"input",
		"────────────────────",
	}
	if !slices.Equal(plainRows, want) {
		t.Errorf("got rows %q, want %q", plainRows, want)
	}
	if cursorRow != 4 || cursorColumn != 3 {
		t.Errorf("feedback moved the cursor to %d,%d within the footer", cursorRow, cursorColumn)
	}
	if rowsFromBottom := len(rows) - cursorRow; rowsFromBottom != 2 {
		t.Errorf("feedback moved the input to %d rows from the bottom, want 2", rowsFromBottom)
	}
}

func TestTheFeedbackFrameStandsInsideTheEndsOfTheRule(t *testing.T) {
	const columns = 20
	block := Block{
		Input:    edit.Frame{Rows: []string{""}},
		Feedback: []string{"note"},
	}

	rows, _, _ := block.RenderRows(columns)
	box := []rune(style.Strip(rows[0]))
	join := []rune(style.Strip(rows[2]))

	if len(join) != columns {
		t.Fatalf("the joined rule is %d columns wide, want %d", len(join), columns)
	}
	for i := range feedbackInset {
		if join[i] != '─' || join[columns-1-i] != '─' {
			t.Errorf("the rule stops short of the edge: %q", string(join))
		}
	}
	if join[feedbackInset] != '┴' || join[columns-1-feedbackInset] != '┴' {
		t.Errorf("the frame does not stand on the rule: %q", string(join))
	}
	if box[feedbackInset] != '╭' || box[columns-1-feedbackInset] != '╮' {
		t.Errorf("the frame corners do not sit above the junctions: %q", string(box))
	}
}

func TestQueuedMessagesShareTheFeedbackBoxAboveADivider(t *testing.T) {
	block := Block{
		Input:          edit.Frame{Rows: []string{"input"}, Row: 0, Column: 3},
		QueuedMessages: []string{"queued"},
		QueueHint:      "send",
		Feedback:       []string{"note"},
	}

	rows, cursorRow := plainRowsOf(block, 20)

	want := []string{
		" ╭── send ────────╮",
		" │ queued         │",
		" ├────────────────┤",
		" │ note           │",
		"─┴────────────────┴─",
		"input",
		"────────────────────",
	}
	if !slices.Equal(rows, want) {
		t.Errorf("got rows %q, want %q", rows, want)
	}
	if cursorRow != 5 {
		t.Errorf("the cursor is on footer row %d, want 5", cursorRow)
	}
}

func TestQueueAndFeedbackStandUnframedWhereNoFrameFits(t *testing.T) {
	block := Block{
		Input:          edit.Frame{Rows: []string{""}},
		QueuedMessages: []string{"q"},
		QueueHint:      "send",
		Feedback:       []string{"f"},
	}

	rows, _ := plainRowsOf(block, MinimumFramedFeedbackWidth-1)

	if rows[0] != "q" || rows[1] != "f" {
		t.Errorf("got rows %q, want the queue then the feedback, unframed", rows)
	}
}

func TestFeedbackFrameIsDroppedWhenItCannotHoldContent(t *testing.T) {
	for columns := range MinimumFramedFeedbackWidth {
		block := Block{
			Input:    edit.Frame{Rows: []string{""}},
			Feedback: []string{"x"},
		}

		rows, _, _ := block.RenderRows(columns)
		if strings.ContainsAny(style.Strip(strings.Join(rows, "")), "╭╮│┴") {
			t.Errorf("feedback was framed in %d columns: %q", columns, rows)
		}
		if got := MeasureFeedbackContentWidth(columns); got != columns {
			t.Errorf("content width in %d columns is %d", columns, got)
		}
		if got := MeasureFeedbackRuleWidth(columns); got != columns {
			t.Errorf("rule width in %d columns is %d", columns, got)
		}
	}
}

func TestACentredLabelSitsInTheMiddleOfTheDashes(t *testing.T) {
	rule := Ruler{Center: "io"}

	got := style.Strip(rule.render(40, style.Rule))
	if want := strings.Repeat("─", 18) + " io " + strings.Repeat("─", 18); got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
}

func TestACentredLabelIsPositionedRelativeToTheRuleEdges(t *testing.T) {
	rule := Ruler{Left: "L", Center: "io", Right: "right side"}

	got := style.Strip(rule.render(40, style.Rule))
	beforeCenter, _, _ := strings.Cut(got, " io ")
	if want := (40 - len(" io ")) / 2; style.MeasureWidth(beforeCenter) != want {
		t.Errorf("expected the centred label to start at column %d, got %q", want, got)
	}
}

func TestACentredLabelSqueezedBetweenTheSidesKeepsADividerEachSide(t *testing.T) {
	rule := Ruler{Left: "left", Center: "mid", Right: "right"}

	if want, got := "── left ─ mid ─ right ──", style.Strip(rule.render(24, style.Rule)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := style.Strip(rule.render(23, style.Rule)); strings.Contains(got, "mid") {
		t.Errorf("expected the centred label to give way, got %q", got)
	}
}

func TestTheSidesKeepADividerBetweenThem(t *testing.T) {
	rule := Ruler{Left: "left", Right: "right"}

	if want, got := "── left ─ right ──", style.Strip(rule.render(18, style.Rule)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := style.Strip(rule.render(17, style.Rule)); strings.Contains(got, "left") {
		t.Errorf("expected the left label to give way, got %q", got)
	}
}

func TestEveryPairOfLabelsHasADividerBetweenThem(t *testing.T) {
	labels := []string{"", "a", "mid", "alongerlabel", "⚡wide🦦"}
	for width := range 61 {
		for _, left := range labels {
			for _, center := range labels {
				for _, right := range labels {
					got := style.Strip(Ruler{Left: left, Center: center, Right: right}.render(width, style.Rule))
					if style.MeasureWidth(got) != width {
						t.Errorf("%d columns drew %d: %q", width, style.MeasureWidth(got), got)
					}
					if strings.Contains(got, "  ") {
						t.Errorf("%d columns drew two spaces in a row: %q", width, got)
					}

					words := strings.Fields(got)
					for i := 1; i < len(words); i++ {
						if strings.Trim(words[i-1], "─") != "" && strings.Trim(words[i], "─") != "" {
							t.Errorf("%d columns drew %q beside %q with no divider: %q", width, words[i-1], words[i], got)
						}
					}
				}
			}
		}
	}
}

func TestACentredLabelIsNeverSetOffByAnUnevenGap(t *testing.T) {
	for width := range 121 {
		rule := Ruler{Left: "left", Center: "mid", Right: "right"}

		got := style.Strip(rule.render(width, style.Rule))
		if strings.Contains(got, "  mid") || strings.Contains(got, "mid  ") {
			t.Errorf("at %d columns the centred label has an uneven gap: %q", width, got)
		}
		if style.MeasureWidth(got) != width {
			t.Errorf("at %d columns the rule is %d columns wide: %q", width, style.MeasureWidth(got), got)
		}
	}
}

func TestARuleWithALabelAtEveryPlaceIsExactlyAsWideAsTheScreen(t *testing.T) {
	for _, width := range []int{0, 1, 5, 20, 21, 40, 100} {
		rule := Ruler{Left: "↑ 12", Center: "io", Right: "gpt ⠶ io"}
		if got := style.MeasureWidth(rule.render(width, style.Rule)); got != width {
			t.Errorf("expected a rule of %d columns, got %d", width, got)
		}
	}
}

func TestTheCentredLabelIsTheFirstToGiveWay(t *testing.T) {
	rule := Ruler{Left: "↑ 12", Center: "workspace", Right: "gpt ⠶ io"}

	got := style.Strip(rule.render(25, style.Rule))
	if strings.Contains(got, "workspace") {
		t.Errorf("expected the centred label to give way, got %q", got)
	}
	if !strings.Contains(got, "↑ 12") || !strings.Contains(got, "gpt ⠶ io") {
		t.Errorf("expected the labels at either end to be kept, got %q", got)
	}
}

func TestACentredLabelIsKeptWhenThereIsRoomForItBetweenTheEnds(t *testing.T) {
	rule := Ruler{Left: "↑ 12", Center: "io", Right: "gpt"}

	got := style.Strip(rule.render(40, style.Rule))
	for _, want := range []string{"↑ 12", "io", "gpt"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q to survive, got %q", want, got)
		}
	}
}

func TestACentredLabelGivesWayWhenNoGapHoldsIt(t *testing.T) {
	rule := Ruler{Left: "↑ 12", Center: "workspace", Right: "gpt ⠶ io"}

	got := style.Strip(rule.render(28, style.Rule))
	if strings.Contains(got, "workspace") {
		t.Errorf("expected the centred label to give way, got %q", got)
	}
}

func TestACentredLabelSlidesIntoTheRoomBesideAWideSide(t *testing.T) {
	rule := Ruler{Left: "a much wider left side", Center: "mid", Right: "r"}

	if want, got := "── a much wider left side ─ mid ─── r ──", style.Strip(rule.render(40, style.Rule)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestACentredLabelSlidesIntoTheRoomBesideAWideRightSide(t *testing.T) {
	rule := Ruler{Left: "l", Center: "mid", Right: "a much wider right side"}

	if want, got := "── l ─── mid ─ a much wider right side ──", style.Strip(rule.render(41, style.Rule)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestACentredLabelStaysInTheMiddleWheneverItFitsThere(t *testing.T) {
	rule := Ruler{Left: "a much wider left side", Center: "mid", Right: "r"}

	got := style.Strip(rule.render(80, style.Rule))
	if before, _, _ := strings.Cut(got, "mid"); style.MeasureWidth(before) != (80-3)/2 {
		t.Errorf("expected the label in the middle, got %q", got)
	}
}

func TestABlockDrawsItsRulesInTheStyleItWasGiven(t *testing.T) {
	build := func(rule style.Style) []string {
		block := Block{
			Top:    Ruler{Left: "left"},
			Input:  edit.Frame{Rows: []string{"> hello"}},
			Bottom: Ruler{Right: "right"},
			Rule:   rule,
		}

		rows, _, _ := block.RenderRows(40)
		return rows
	}

	given := build(style.Failure)
	byDefault := build(nil)

	for i, row := range given {
		if style.Strip(row) != style.Strip(byDefault[i]) {
			t.Errorf("row %d reads %q with a style and %q without one", i, style.Strip(row), style.Strip(byDefault[i]))
		}
	}

	if given[0] == byDefault[0] || given[2] == byDefault[2] {
		t.Error("expected the rules to be painted in the style the block was given")
	}

	if given[1] != byDefault[1] {
		t.Error("expected the input itself to be left alone")
	}
}

func TestAnApprovalTakesTheRoomTheInputWouldHave(t *testing.T) {
	block := Block{
		Input:    edit.Frame{Rows: []string{"one", "two"}, Row: 1, Column: 3},
		Approval: []string{"Continue?", "[y] yes"},
	}

	rows, cursorRow, cursorColumn := block.RenderRows(40)

	if len(rows) != 4 {
		t.Fatalf("got %d rows, want a rule, two approval rows and a rule", len(rows))
	}
	if rows[1] != "Continue?" || rows[2] != "[y] yes" {
		t.Errorf("got body rows %q and %q", rows[1], rows[2])
	}
	if cursorRow != 2 {
		t.Errorf("got cursor row %d, want the last approval row", cursorRow)
	}
	if cursorColumn != 0 {
		t.Errorf("got cursor column %d, want none while nobody may type", cursorColumn)
	}
}

func TestAnApprovalKeepsTheSearchPromptAway(t *testing.T) {
	block := Block{
		Input:    edit.Frame{Rows: []string{"one"}, IsSearching: true, SearchQuery: "curl"},
		Approval: []string{"Continue?"},
	}

	rows, _, _ := block.RenderRows(40)

	if strings.Contains(style.Strip(rows[0]), "reverse-i-search") {
		t.Errorf("an approval was headed by the search prompt: %q", style.Strip(rows[0]))
	}
}

func TestAFittingRulerDrawsEveryLabel(t *testing.T) {
	for _, left := range []string{"", "left", "日本語"} {
		for _, center := range []string{"", "centre", "日本語"} {
			for _, right := range []string{"", "right", "日本語"} {
				ruler := Ruler{Left: left, Center: center, Right: right}
				for width := range 61 {
					if !ruler.Fits(width) {
						continue
					}
					drawn := style.Strip(ruler.render(width, style.Rule))
					for _, label := range []string{left, center, right} {
						if !strings.Contains(drawn, label) {
							t.Errorf("%d columns lost %q: %q", width, label, drawn)
						}
					}
					if style.MeasureWidth(drawn) != width {
						t.Errorf("%d columns drew %q", width, drawn)
					}
				}
			}
		}
	}
}
