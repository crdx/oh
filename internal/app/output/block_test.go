package output

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

type mutableBlock struct {
	text string
}

func (self *mutableBlock) RenderRows(_ int) []string {
	return []string{self.text}
}

func TestARefreshInsideASynchronisedUpdateIsDrawnOnceAtItsClose(t *testing.T) {
	screen, screenOutput := region()
	block := &mutableBlock{text: "first"}

	screen.Sync(func() {
		screen.OpenTool(block)
		block.text = "second"
		screen.Refresh()
		block.text = "third"
		screen.Refresh()
	})

	drawn := screenOutput.String()

	for _, unseen := range []string{"first", "second"} {
		if strings.Contains(drawn, unseen) {
			t.Errorf("an unseen state of the block was drawn: %q in %q", unseen, drawn)
		}
	}
	if count := strings.Count(drawn, "third"); count != 1 {
		t.Errorf("the last state of the block was drawn %d times, want once: %q", count, drawn)
	}
}

func TestSealingInsideASynchronisedUpdateDrawsTheRefreshItOwes(t *testing.T) {
	screen, screenOutput := region()
	block := &mutableBlock{text: "running"}

	screen.Sync(func() {
		screen.OpenTool(block)
		block.text = "finished"
		screen.Refresh()
		screen.Seal()
	})

	drawn := screenOutput.String()

	if !strings.Contains(drawn, "finished") {
		t.Errorf("the sealed block lost the refresh it was owed: %q", drawn)
	}
	if strings.Contains(drawn, "running") {
		t.Errorf("a superseded state of the block was drawn: %q", drawn)
	}
}

func TestDiscardingANoticeBlockRestoresTheDrawingOrigin(t *testing.T) {
	screen, _ := screenWithInput()
	before := screen.sealedState()
	beforeFrame := screen.canvas

	handle := screen.OpenPanel(textBlock{text: "temporary notice"})
	if !screen.DiscardBlock(handle) {
		t.Fatal("expected the notice block to remain retractable")
	}

	if got := screen.sealedState(); got != before {
		t.Errorf("drawing state was not restored: got %+v, want %+v", got, before)
	}
	if !slices.Equal(screen.canvas.rows, beforeFrame.rows) || screen.canvas.cursorRow != beforeFrame.cursorRow {
		t.Errorf("input was not restored: got %+v, want %+v", screen.canvas, beforeFrame)
	}
}

func TestAnOldBlockHandleCannotDiscardANewerBlock(t *testing.T) {
	screen, _ := region()

	oldHandle := screen.OpenPanel(textBlock{text: "old"})
	screen.Seal()
	newHandle := screen.OpenPanel(textBlock{text: "new"})

	if screen.DiscardBlock(oldHandle) {
		t.Error("an old handle discarded a newer block")
	}
	if !screen.DiscardBlock(newHandle) {
		t.Error("the current block could not be discarded")
	}
}

func TestANoticeBlockStaysItsOwnBesideALaterLine(t *testing.T) {
	screen, screenOutput := region()
	block := &mutableBlock{text: "unsent"}

	handle := screen.OpenPanel(block)
	screen.DrawLine("the umwelt said something")

	block.text = "submitted"
	if !screen.RefreshBlock(handle) {
		t.Fatal("a line drawn beside the notice took its handle away")
	}
	screen.Seal()

	drawn := screenOutput.String()
	if !strings.Contains(drawn, "submitted") {
		t.Errorf("the notice kept its superseded state: %q", drawn)
	}
	if !strings.Contains(drawn, "the umwelt said something") {
		t.Errorf("the line beside the notice was lost: %q", drawn)
	}
}

func frameRows(rows []string, _ int) []string {
	return slices.Concat([]string{"top"}, rows, []string{"bottom"})
}

func panelRows(screen *Screen) []string {
	rows, _, _ := renderGroupedBlocks(screen.blocks, screen.columns, screen.grouping)

	return rows
}

func TestConsecutivePanelRowsShareOneFrame(t *testing.T) {
	screen, _ := region()

	screen.DrawPanel(textBlock{text: "first notice"}, frameRows)
	screen.DrawPanel(textBlock{text: "second notice"}, frameRows)
	screen.DrawPanel(textBlock{text: "third notice"}, frameRows)

	if len(screen.blocks) != 1 {
		t.Fatalf("the panel was drawn as %d blocks, want one", len(screen.blocks))
	}

	want := []string{"top", "first notice", "second notice", "third notice", "bottom"}
	if got := panelRows(screen); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

type looseTextBlock struct {
	textBlock
}

func (looseTextBlock) IsLoose() bool {
	return true
}

func TestOnlyANoticeAfterALooseOneStandsApart(t *testing.T) {
	screen, _ := region()

	screen.DrawPanel(textBlock{text: "first notice"}, frameRows)
	screen.DrawPanel(textBlock{text: "second notice"}, frameRows)
	screen.DrawPanel(looseTextBlock{textBlock{text: "third notice\nwith more"}}, frameRows)
	screen.DrawPanel(textBlock{text: "fourth notice"}, frameRows)

	want := []string{
		"top",
		"first notice",
		"second notice",
		"third notice",
		"with more",
		"",
		"fourth notice",
		"bottom",
	}
	if got := panelRows(screen); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestStackSpacesOnlyAfterALoosePart(t *testing.T) {
	tight := []StackPart{{Rows: []string{"first"}}, {Rows: []string{"second", "third"}}, {Rows: []string{"fourth"}}}
	if got, want := Stack(tight), []string{"first", "second", "third", "fourth"}; !slices.Equal(got, want) {
		t.Errorf("tight: got %q, want %q", got, want)
	}

	loose := []StackPart{{Rows: []string{"first"}}, {Rows: []string{"second", "third"}, IsLoose: true}, {Rows: []string{"fourth"}}}
	if got, want := Stack(loose), []string{"first", "second", "third", "", "fourth"}; !slices.Equal(got, want) {
		t.Errorf("loose: got %q, want %q", got, want)
	}
}

func TestAPanelOpenedBesideAToolBlockLeavesItAlone(t *testing.T) {
	screen, _ := region()

	screen.OpenTool(textBlock{text: "read notes.txt"})
	screen.DrawPanel(textBlock{text: "first notice"}, frameRows)
	screen.DrawPanel(textBlock{text: "second notice"}, frameRows)

	if len(screen.blocks) != 2 {
		t.Fatalf("the panel was drawn as %d blocks beside the tool, want two", len(screen.blocks))
	}

	want := []string{"read notes.txt", "", "top", "first notice", "second notice", "bottom"}
	if got := panelRows(screen); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAPanelAfterALineStartsItsOwnFrame(t *testing.T) {
	screen, _ := region()

	screen.DrawPanel(textBlock{text: "first notice"}, frameRows)
	screen.DrawLine("the umwelt said something")
	screen.DrawPanel(textBlock{text: "second notice"}, frameRows)

	want := []string{
		"top", "first notice", "bottom",
		"",
		"the umwelt said something",
		"",
		"top", "second notice", "bottom",
	}
	if got := panelRows(screen); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAPanelSealedIntoScrollbackFramesTheNextOneApart(t *testing.T) {
	screen, screenOutput := region()

	screen.DrawPanel(textBlock{text: "first notice"}, frameRows)
	screen.Seal()
	screen.DrawPanel(textBlock{text: "second notice"}, frameRows)
	screen.Seal()

	drawn := style.Strip(screenOutput.String())
	if count := strings.Count(drawn, "top"); count != 2 {
		t.Errorf("the sealed panel was reopened: %d frames in %q, want two", count, drawn)
	}
}

func TestDiscardingANoticeBesideALaterLineKeepsTheLine(t *testing.T) {
	screen, screenOutput := region()

	handle := screen.OpenPanel(textBlock{text: "temporary notice"})
	screen.DrawLine("the umwelt said something")

	if !screen.DiscardBlock(handle) {
		t.Fatal("a line drawn beside the notice left the notice undiscardable")
	}

	screen.Seal()

	drawn := screenOutput.String()
	if !strings.Contains(drawn, "the umwelt said something") {
		t.Errorf("the line beside the discarded notice was lost: %q", drawn)
	}
}

type rowsBlock struct {
	rows []string
}

func (self *rowsBlock) RenderRows(_ int) []string {
	return self.rows
}

func TestARegionTallerThanTheTerminalIsWindowedToTheRoomItHas(t *testing.T) {
	screenOutput := &strings.Builder{}
	screen := &Screen{writer: screenOutput, isTerminal: true, canRepaint: true, columns: 40, lines: 8}

	block := &rowsBlock{}
	for i := range 20 {
		block.rows = append(block.rows, "row "+strconv.Itoa(i))
	}
	handle := screen.OpenPanel(block)
	screen.DrawFooter([]string{"> "}, 0, 2)

	block.rows[0] = "the row that was windowed away changed"
	screen.RefreshBlock(handle)

	if got := len(screen.canvas.rows); got > screen.lines {
		t.Errorf("painted %d rows on a terminal of %d", got, screen.lines)
	}
	if !strings.Contains(screen.canvas.rows[0].Text, "more lines") {
		t.Errorf("the window opened with %q, want it to say what it hid", screen.canvas.rows[0].Text)
	}
	if !slices.Contains(drawnTexts(screen), "row 19") {
		t.Errorf("the window lost the newest row: %q", drawnTexts(screen))
	}
}

func TestAShortRunningCallStaysVisibleBesideATallReport(t *testing.T) {
	screenOutput := &strings.Builder{}
	screen := &Screen{writer: screenOutput, isTerminal: true, canRepaint: true, columns: 40, lines: 8}
	screen.OpenTool(textBlock{text: "lookup RFC 8620 2m 4s"})
	report := &rowsBlock{rows: make([]string, 80)}
	for index := range report.rows {
		report.rows[index] = "subagent report line"
	}
	screen.DrawPanel(report, frameRows)
	screen.DrawFooter([]string{"> "}, 0, 2)

	rows := drawnTexts(screen)
	if !slices.Contains(rows, "lookup RFC 8620 2m 4s") {
		t.Errorf("short running call was windowed away: %q", rows)
	}
	if !strings.Contains(strings.Join(rows, "\n"), "report") {
		t.Errorf("long report disappeared: %q", rows)
	}
	if !strings.Contains(strings.Join(rows, "\n"), "more lines") {
		t.Errorf("long report did not name its hidden rows: %q", rows)
	}
}

type priorityBlock struct {
	rows     []string
	priority []int
}

func (self priorityBlock) RenderRows(_ int) []string { return self.rows }

func (self priorityBlock) RenderRowsWithPriority(_ int) ([]string, []int) {
	return self.rows, self.priority
}

func TestPictureRowsCannotDisplaceOtherRunningCalls(t *testing.T) {
	screenOutput := &strings.Builder{}
	screen := &Screen{writer: screenOutput, isTerminal: true, canRepaint: true, columns: 40, lines: 8}
	screen.OpenTool(priorityBlock{
		rows:     []string{"call one", "picture one", "picture two", "call two"},
		priority: []int{0, 3},
	})
	report := &rowsBlock{rows: make([]string, 80)}
	for index := range report.rows {
		report.rows[index] = "report line"
	}
	screen.DrawPanel(report, frameRows)
	screen.DrawFooter([]string{"> "}, 0, 2)

	rows := drawnTexts(screen)
	for _, call := range []string{"call one", "call two"} {
		if !slices.Contains(rows, call) {
			t.Errorf("lost %q behind a picture or report: %q", call, rows)
		}
	}
	callOne := slices.Index(rows, "call one")
	callTwo := slices.Index(rows, "call two")
	if callOne >= 0 && callTwo >= 0 && (callOne >= callTwo || !strings.Contains(rows[callOne+1], "more lines")) {
		t.Errorf("hidden picture did not stand between its calls: %q", rows)
	}
}

func TestABlankFinalCallCannotPointOutsideTheWindow(t *testing.T) {
	screen := &Screen{columns: 40}
	rows := width.BuildHardRows([]string{"call one", "picture row", ""})
	visible := screen.windowBlock(rows, 1, blockSpan{group: ToolGroup, priority: []int{0, 2}})
	if len(visible) != 1 || visible[0].Text != "call one" {
		t.Errorf("got %v, want the nonblank call row", visible)
	}
}

func TestPriorityCallRowsSurviveEveryPictureAndBlankBoundary(t *testing.T) {
	screen := &Screen{columns: 40}
	for callCount := 1; callCount <= 5; callCount++ {
		for pictureRows := range 7 {
			for trailingBlanks := range 4 {
				rows := make([]string, 0, callCount+pictureRows+trailingBlanks)
				priority := make([]int, 0, callCount)
				for index := range callCount {
					priority = append(priority, len(rows))
					rows = append(rows, "call "+strconv.Itoa(index))
					if index == 0 {
						for range pictureRows {
							rows = append(rows, "picture")
						}
					}
				}
				for range trailingBlanks {
					rows = append(rows, "")
				}
				for room := 1; room <= 8; room++ {
					visible := screen.windowBlock(width.BuildHardRows(rows), room, blockSpan{group: ToolGroup, priority: priority})
					if len(visible) > room {
						t.Errorf("%d calls, %d picture rows, %d blanks, %d-room window drew %d rows", callCount, pictureRows, trailingBlanks, room, len(visible))
					}
					if room > callCount {
						shown := strings.Join(width.ListTexts(visible), "\n")
						for index := range callCount {
							if !strings.Contains(shown, "call "+strconv.Itoa(index)) {
								t.Errorf("%d calls, %d picture rows, %d blanks, %d-room window hid call %d: %q", callCount, pictureRows, trailingBlanks, room, index, shown)
							}
						}
					}
				}
			}
		}
	}
}

func TestPriorityCallsUseSpareRoomAroundPictures(t *testing.T) {
	screen := &Screen{columns: 40}
	rows := width.BuildHardRows([]string{"call one", "picture one", "picture two", "picture three", "call two"})
	visible := screen.windowPriorityRows(rows, 4, []int{0, 4})
	texts := width.ListTexts(visible)
	for index, text := range texts {
		texts[index] = style.Strip(text)
	}
	if !slices.Equal(texts, []string{"call one", "⋮ 2 more lines", "picture three", "call two"}) {
		t.Errorf("window drew %q, want the spare row around both calls", texts)
	}
}

func TestSeveralShortCallsStayVisibleBesideATallReport(t *testing.T) {
	screenOutput := &strings.Builder{}
	screen := &Screen{writer: screenOutput, isTerminal: true, canRepaint: true, columns: 40, lines: 10}
	screen.OpenTool(&rowsBlock{rows: []string{"call one", "call two", "call three"}})
	report := &rowsBlock{rows: make([]string, 80)}
	for index := range report.rows {
		report.rows[index] = "report line"
	}
	screen.DrawPanel(report, frameRows)
	screen.DrawFooter([]string{"> "}, 0, 2)

	rows := drawnTexts(screen)
	for _, call := range []string{"call one", "call two", "call three"} {
		if !slices.Contains(rows, call) {
			t.Errorf("lost %q among the report rows: %q", call, rows)
		}
	}
	if len(rows) > screen.lines {
		t.Errorf("live viewport grew to %d rows on %d-line terminal", len(rows), screen.lines)
	}
}

func TestATinyViewportPrefersTheCallOverTheReport(t *testing.T) {
	screenOutput := &strings.Builder{}
	screen := &Screen{writer: screenOutput, isTerminal: true, canRepaint: true, columns: 40, lines: 3}
	screen.OpenTool(textBlock{text: "lookup still running"})
	screen.DrawPanel(&rowsBlock{rows: []string{"report one", "report two", "report three"}}, frameRows)
	screen.DrawFooter([]string{"> "}, 0, 2)

	if !slices.Contains(drawnTexts(screen), "lookup still running") {
		t.Errorf("running lookup vanished in a tiny window: %q", drawnTexts(screen))
	}
}

func TestMoreChildrenThanRowsStillNameTheRunningCall(t *testing.T) {
	screenOutput := &strings.Builder{}
	screen := &Screen{writer: screenOutput, isTerminal: true, canRepaint: true, columns: 40, lines: 4}
	screen.OpenTool(textBlock{text: "lookup still running"})
	screen.DrawPanel(textBlock{text: "first report"}, frameRows)
	screen.DrawLine("another bot message")
	screen.DrawFooter([]string{"> "}, 0, 2)

	rows := drawnTexts(screen)
	if !slices.Contains(rows, "lookup still running") {
		t.Errorf("lost running call among %d children: %q", len(screen.blocks), rows)
	}
	if !strings.Contains(strings.Join(rows, "\n"), "more blocks") {
		t.Errorf("did not count omitted children: %q", rows)
	}
	if len(rows) > screen.lines {
		t.Errorf("drew %d rows in %d-line terminal", len(rows), screen.lines)
	}
}

func TestMoreSettledRowsThanRoomKeepEveryRunningCall(t *testing.T) {
	screen := &Screen{writer: &strings.Builder{}, isTerminal: true, canRepaint: true, columns: 40, lines: 8}
	screen.OpenTool(priorityBlock{rows: []string{"call one", "call two"}, priority: []int{0, 1}})
	for index := range 30 {
		screen.DrawToolRow(textBlock{text: "settled row " + strconv.Itoa(index)})
	}
	screen.DrawFooter([]string{"> "}, 0, 2)

	rows := drawnTexts(screen)
	want := []string{"call one", "call two", "settled row 27", "settled row 28", "settled row 29"}
	if !slices.Equal(rows[:len(want)], want) {
		t.Errorf("drew %q, want the running calls and then the newest settled rows", rows)
	}
	if notice := style.Strip(rows[len(want)]); !strings.HasSuffix(notice, " 27 more lines") {
		t.Errorf("counted the hidden settled rows as %q", notice)
	}
	if len(rows) > screen.lines {
		t.Errorf("drew %d rows in %d-line terminal", len(rows), screen.lines)
	}
}

func TestACrowdedRegionCountsTheCallsItHides(t *testing.T) {
	screen := &Screen{writer: &strings.Builder{}, isTerminal: true, canRepaint: true, columns: 40, lines: 5}
	screen.OpenTool(priorityBlock{rows: []string{"call one", "call two", "call three", "call four"}, priority: []int{0, 1, 2, 3}})
	for index := range 4 {
		screen.DrawToolRow(textBlock{text: "settled row " + strconv.Itoa(index)})
	}
	screen.DrawFooter([]string{"> "}, 0, 2)

	rows := drawnTexts(screen)
	want := []string{"call three", "call four"}
	if !slices.Equal(rows[:len(want)], want) {
		t.Errorf("drew %q, want the newest running calls", rows)
	}
	if notice := style.Strip(rows[len(want)]); !strings.Contains(notice, "4 more blocks · 6 lines") {
		t.Errorf("counted the hidden calls and settled rows as %q", notice)
	}
}

func TestManyLiveChildrenAlwaysFitTheTerminal(t *testing.T) {
	for lines := 1; lines <= 12; lines++ {
		for calls := 1; calls <= 6; calls++ {
			for reportLines := 1; reportLines <= 12; reportLines++ {
				screen := &Screen{writer: &strings.Builder{}, isTerminal: true, canRepaint: true, columns: 40, lines: lines}
				toolRows := make([]string, calls)
				for index := range toolRows {
					toolRows[index] = "running call " + strconv.Itoa(index)
				}
				screen.OpenTool(&rowsBlock{rows: toolRows})
				report := &rowsBlock{rows: make([]string, reportLines)}
				for index := range report.rows {
					report.rows[index] = "report line"
				}
				screen.DrawPanel(report, frameRows)
				screen.DrawLine("other notice")
				screen.DrawFooter([]string{"─", "> ", "─"}, 1, 2)
				if got := len(screen.canvas.rows); got > lines {
					t.Errorf("height %d, %d calls, %d report rows painted %d rows", lines, calls, reportLines, got)
				}
			}
		}
	}
}

type paddedPanel struct {
	*rowsBlock
}

func (self paddedPanel) RenderRows(columns int) []string {
	return slices.Concat(
		[]string{style.Note("top")},
		self.rowsBlock.RenderRows(columns),
		[]string{style.Note(strings.Repeat(" ", columns))},
	)
}

func (paddedPanel) KeepsBottomPadding() bool {
	return true
}

func TestAWindowedPanelKeepsItsBottomPadding(t *testing.T) {
	for _, columns := range []int{20, 40} {
		for _, lines := range []int{7, 9} {
			screen := &Screen{writer: &strings.Builder{}, isTerminal: true, canRepaint: true, columns: columns, lines: lines}
			block := &rowsBlock{}
			for i := range 20 {
				block.rows = append(block.rows, "line "+strconv.Itoa(i))
			}
			screen.OpenPanel(paddedPanel{block})
			screen.DrawFooter([]string{"─", "> ", "─"}, 1, 2)

			shown := drawnTexts(screen)
			if len(shown) > lines {
				t.Errorf("painted %d rows in %d lines: %q", len(shown), lines, shown)
			}
			if len(shown) < 6 || !strings.Contains(shown[0], "more lines") || shown[len(shown)-6] != "line 19" ||
				shown[len(shown)-5] != style.Note(strings.Repeat(" ", columns)) {
				t.Errorf("width %d height %d windowed to %q, want the last content line followed by the blue padding", columns, lines, shown)
			}
		}
	}
}

func TestATwoRowPanelWindowPrefersContentOverPadding(t *testing.T) {
	screen := &Screen{writer: &strings.Builder{}, isTerminal: true, canRepaint: true, columns: 40, lines: 6}
	block := &rowsBlock{rows: []string{"first", "second", "last word"}}
	screen.OpenPanel(paddedPanel{block})
	screen.DrawFooter([]string{"─", "> ", "─"}, 1, 2)

	shown := drawnTexts(screen)
	if !strings.Contains(shown[0], "more lines") || shown[1] != "last word" {
		t.Errorf("two-row window showed %q, want the notice and the last content line", shown)
	}
}

func TestAPanelBesideAToolKeepsItsBottomPadding(t *testing.T) {
	screen := &Screen{writer: &strings.Builder{}, isTerminal: true, canRepaint: true, columns: 40, lines: 10}
	screen.OpenTool(textBlock{text: "lookup docs"})
	block := &rowsBlock{}
	for i := range 20 {
		block.rows = append(block.rows, "line "+strconv.Itoa(i))
	}
	screen.DrawPanel(block, func(rows []string, columns int) []string {
		return slices.Concat([]string{style.Note("top")}, rows, []string{style.Note(strings.Repeat(" ", columns))})
	})
	screen.DrawFooter([]string{"─", "> ", "─"}, 1, 2)

	shown := drawnTexts(screen)
	padding := style.Note(strings.Repeat(" ", 40))
	if !slices.Contains(shown, padding) || shown[len(shown)-6] != "line 19" {
		t.Errorf("tool and panel windowed to %q, want the last content line and its blue bottom padding", shown)
	}
}

func TestAWindowedRegionKeepsItsGroupingGap(t *testing.T) {
	screenOutput := &strings.Builder{}
	screen := &Screen{writer: screenOutput, isTerminal: true, canRepaint: true, columns: 40, lines: 8}
	screen.DrawLinkedAnswer(width.BuildHardRows([]string{"answer"}))
	screen.Seal()
	screen.DrawFooter([]string{"> "}, 0, 2)

	block := &rowsBlock{}
	for i := range 20 {
		block.rows = append(block.rows, "row "+strconv.Itoa(i))
	}
	screen.OpenPanel(block)
	screen.DrawFooter([]string{"> "}, 0, 2)

	if strings.TrimSpace(style.Strip(screen.canvas.rows[0].Text)) != "" {
		t.Errorf("window opened with %q, want its grouping gap", screen.canvas.rows[0].Text)
	}
	if !strings.Contains(screen.canvas.rows[1].Text, "more lines") {
		t.Errorf("window continued with %q, want it to say what it hid", screen.canvas.rows[1].Text)
	}
	if got := len(screen.canvas.rows); got > screen.lines {
		t.Errorf("painted %d rows on a terminal of %d", got, screen.lines)
	}
}

func TestAWindowedRegionDropsItsGroupingGapBeforeHidingEveryContentRow(t *testing.T) {
	screenOutput := &strings.Builder{}
	screen := &Screen{writer: screenOutput, isTerminal: true, canRepaint: true, columns: 40, lines: 4}
	screen.DrawLinkedAnswer(width.BuildHardRows([]string{"answer"}))
	screen.Seal()
	screen.DrawFooter([]string{"> "}, 0, 2)

	block := &rowsBlock{}
	for i := range 20 {
		block.rows = append(block.rows, "row "+strconv.Itoa(i))
	}
	screen.OpenPanel(block)
	screen.DrawFooter([]string{"> "}, 0, 2)

	if !strings.Contains(screen.canvas.rows[0].Text, "more lines") {
		t.Errorf("window opened with %q, want it to say what it hid", screen.canvas.rows[0].Text)
	}
	if !slices.Contains(drawnTexts(screen), "row 19") {
		t.Errorf("window lost its newest content row: %q", drawnTexts(screen))
	}
	if got := len(screen.canvas.rows); got > screen.lines {
		t.Errorf("painted %d rows on a terminal of %d", got, screen.lines)
	}
}

func TestARegionWithRoomToDrawShowsEveryRow(t *testing.T) {
	screenOutput := &strings.Builder{}
	screen := &Screen{writer: screenOutput, isTerminal: true, canRepaint: true, columns: 40, lines: 24}

	block := &rowsBlock{rows: []string{"first", "second"}}
	handle := screen.OpenPanel(block)
	screen.DrawFooter([]string{"> "}, 0, 2)

	block.rows[0] = "first changed"
	screen.RefreshBlock(handle)

	if !slices.Contains(drawnTexts(screen), "first changed") || !slices.Contains(drawnTexts(screen), "second") {
		t.Errorf("a region with room to draw lost a row: %q", drawnTexts(screen))
	}
}

const tallBlockRows = 100

type numberedBlock struct {
	prefix string
	count  int
}

func (self numberedBlock) RenderRows(_ int) []string {
	rows := make([]string, self.count)
	for i := range rows {
		rows[i] = self.prefix + " row " + strconv.Itoa(i) + "."
	}

	return rows
}

func requireEachRowWrittenOnce(t *testing.T, drawn string, prefix string) {
	t.Helper()

	at := 0
	for i := range tallBlockRows {
		row := prefix + " row " + strconv.Itoa(i) + "."
		if written := strings.Count(drawn, row); written != 1 {
			t.Fatalf("%q was written %d times, want once", row, written)
		}

		next := strings.Index(drawn, row)
		if next < at {
			t.Fatalf("%q was written out of order", row)
		}
		at = next
	}
}

func TestAPanelTallerThanTheRoomCommitsItsSettledRows(t *testing.T) {
	screen, screenOutput := region()

	screen.DrawPanel(numberedBlock{prefix: "report", count: tallBlockRows}, frameRows)

	requireEachRowWrittenOnce(t, screenOutput.String(), "report")
	if strings.Contains(screenOutput.String(), "more lines") {
		t.Errorf("the panel was windowed rather than committed: %q", screenOutput)
	}
	if !slices.Contains(drawnTexts(screen), "bottom") {
		t.Errorf("the bottom of the frame left the live frame: %q", drawnTexts(screen))
	}
	if len(screen.live.committedRows) == 0 || len(screen.blocks) != 1 {
		t.Fatalf("committed %d rows of %d blocks, want some rows of one open panel", len(screen.live.committedRows), len(screen.blocks))
	}
}

func TestANoticeJoinsAPanelThatCommittedRows(t *testing.T) {
	screen, screenOutput := region()

	screen.DrawPanel(numberedBlock{prefix: "report", count: tallBlockRows}, frameRows)
	screen.DrawPanel(numberedBlock{prefix: "notice", count: tallBlockRows}, frameRows)
	if committed := width.ListTexts(screen.live.committedRows); committed[0] != "top" || slices.Contains(committed, "bottom") {
		t.Errorf("committed %q, want the top of the frame and never its bottom", committed)
	}
	screen.Seal()

	drawn := screenOutput.String()
	requireEachRowWrittenOnce(t, drawn, "report")
	requireEachRowWrittenOnce(t, drawn, "notice")
	if strings.LastIndex(drawn, "bottom") < strings.Index(drawn, "notice row "+strconv.Itoa(tallBlockRows-1)+".") {
		t.Errorf("the frame closed before its last notice: %q", drawn)
	}
}

func TestALineBesideAPanelThatCommittedRowsDrawsNoRowTwice(t *testing.T) {
	screen, screenOutput := region()

	screen.DrawPanel(numberedBlock{prefix: "report", count: tallBlockRows}, frameRows)
	screen.DrawLine("a line beside the panel")
	screen.Refresh()
	screen.Seal()

	drawn := screenOutput.String()
	requireEachRowWrittenOnce(t, drawn, "report")
	if strings.Index(drawn, "a line beside the panel") < strings.Index(drawn, "bottom") {
		t.Errorf("the line was drawn above the bottom of the frame: %q", drawn)
	}
}

func TestAToolBlockTallerThanTheRoomCommitsNothing(t *testing.T) {
	screen, _ := region()

	screen.OpenTool(numberedBlock{prefix: "call", count: tallBlockRows})

	if len(screen.live.committedRows) != 0 || screen.live.isStarted {
		t.Errorf("a block that settles no rows committed %d", len(screen.live.committedRows))
	}
}

type settledBlock struct {
	numberedBlock
}

func (settledBlock) CountSettledRows(rowCount int) int {
	return rowCount
}

func TestABlockThatCommittedRowsIsNotDiscarded(t *testing.T) {
	screen, _ := region()
	handle := screen.OpenPanel(settledBlock{numberedBlock{prefix: "report", count: tallBlockRows}})

	if screen.DiscardBlock(handle) {
		t.Error("a block with rows in scrollback was discarded as though it had none")
	}
}

func renderGroupedBlocks(blocks []groupedBlock, columns int, grouping Grouping) ([]string, Group, Group) {
	rows, firstGroup, lastGroup, _ := renderGroupedBlocksWithSpans(blocks, columns, grouping)

	return rows, firstGroup, lastGroup
}
