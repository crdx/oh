package umwelt

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/bar"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/stash"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

var controlComma = key.Key{Code: key.Rune, Value: ',', Mod: key.Ctrl}

func pressControlComma(self *App) {
	self.handleKeypressAndShowInput(self.inputLine, nil, controlComma)
}

func defaultViews(t *testing.T) output.Views {
	t.Helper()

	return builtInConfig(t).Ui.Views
}

func compactViews(t *testing.T) output.Views {
	t.Helper()

	return viewsWritten(t, compactViewsConfig)
}

func viewsJournal(t *testing.T) []replayEntry {
	t.Helper()

	return readJournal(t, filepath.Join("testdata", "input", "subagents.jsonl"))
}

func replayThenPress(t *testing.T, entries []replayEntry, keypresses ...key.Key) string {
	t.Helper()

	return replayInViewsThenPress(t, entries, compactViews(t), keypresses...)
}

func replayInViewsThenPress(t *testing.T, entries []replayEntry, views output.Views, keypresses ...key.Key) string {
	t.Helper()

	return replayInViewsThenShowAndPress(t, entries, views, false, keypresses...)
}

func replayInViewsThenShowAndPress(
	t *testing.T, entries []replayEntry, views output.Views, isInputShown bool, keypresses ...key.Key,
) string {
	t.Helper()

	rig := newReplayRig(t, replayColumns)
	rig.chat.views.Replace(views)
	rig.chat.inputLine = edit.NewInput(nil)
	rig.load(entries)
	rig.chat.replay()
	if isInputShown {
		rig.chat.show(rig.chat.inputLine)
	}
	for _, keypress := range keypresses {
		rig.chat.handleKeypressAndShowInput(rig.chat.inputLine, nil, keypress)
	}

	return rig.drawn()
}

type cycleStep int

const (
	compactBeforeTheResult cycleStep = iota
	compactAfterTheReport
	fullAgainAfterTheReport
)

func cycleBesideARunningCall(t *testing.T, step cycleStep) string {
	t.Helper()

	var drawn string

	synctest.Test(t, func(t *testing.T) {
		var screenOutput bytes.Buffer
		self := frameEdgeConversation(t, &screenOutput, replayLines)
		self.views.Replace(compactViews(t))
		requestTwoCalls(self)
		pressControlComma(self)
		if step == compactBeforeTheResult {
			drawn = screenOutput.String()
			self.currentTurn.painter.Stop()
			return
		}

		self.recordEvent(agent.Event{Kind: agent.ToolCallResultEvent, ID: "sleep 60", Name: "bash", Took: time.Minute})
		self.recordEvent(subagentrecord.DeliveryEvent([]string{"tame-adder"}, "report", []subagentrecord.Report{{
			Name:   "tame-adder",
			State:  subagentrecord.Done,
			Answer: "The parser is in parse.go.",
		}}))
		self.taskEnded(endedTaskConclusion())
		self.show(self.inputLine)
		if step == fullAgainAfterTheReport {
			pressControlComma(self)
		}

		drawn = screenOutput.String()
		self.currentTurn.painter.Stop()
	})

	return drawn
}

func cyclePendingReport(t *testing.T, presses int) string {
	t.Helper()

	rig := newReplayRig(t, replayColumns)
	self := rig.chat
	self.views.Replace(compactViews(t))
	self.inputLine = edit.NewInput(nil)
	self.recordedEvents = []agent.Event{
		{Kind: agent.UserMessageEvent, Text: "count the TODOs"},
		{Kind: agent.ModelMessageEvent, Text: "tame-alpaca is counting them."},
	}
	self.replay()
	self.pendingNotices.add(subagentrecord.DeliveryEvent([]string{"tame-alpaca"}, "report", []subagentrecord.Report{{
		Name:   "tame-alpaca",
		State:  subagentrecord.Done,
		Answer: "There are three TODOs.",
	}}))
	self.refreshPendingMessages()
	self.show(self.inputLine)
	for range presses {
		pressControlComma(self)
	}

	return rig.drawn()
}

func TestGoldenViews(t *testing.T) {
	entries := viewsJournal(t)
	passes := map[string]func() string{
		"a replayed conversation in the default view": func() string { return replayThenPress(t, entries, controlL) },
		"a replayed conversation made compact":        func() string { return replayThenPress(t, entries, controlComma) },
		"a replayed conversation cycled to full":      func() string { return replayThenPress(t, entries, controlComma, controlComma) },
		"a replayed conversation cycled back to the default view": func() string {
			return replayThenPress(t, entries, controlComma, controlComma, controlComma)
		},
		"a running call made compact":                func() string { return cycleBesideARunningCall(t, compactBeforeTheResult) },
		"a compact turn takes a result and a report": func() string { return cycleBesideARunningCall(t, compactAfterTheReport) },
		"a compact turn made full again":             func() string { return cycleBesideARunningCall(t, fullAgainAfterTheReport) },
		"a pending report made compact":              func() string { return cyclePendingReport(t, 1) },
		"a pending report made full again":           func() string { return cyclePendingReport(t, 2) },
		"a replayed conversation made compact, showing calls without their thinking": func() string {
			return replayInViewsThenPress(t, entries, onlyView(t, "calls without their thinking"), controlComma)
		},
		"a replayed conversation opening in its default view, which is compact": func() string {
			return replayInViewsThenPress(t, entries, viewsWritten(t, compactByDefault), controlL)
		},
		"turns taken live in the compact view, across a report it hides": func() string {
			return liveTurnsInAView(t, "compact")
		},
		"turns taken live in a view that hides your messages": func() string {
			return liveTurnsInAView(t, "answers alone")
		},
	}

	compareWithGolden(t, "views", ".screen", shownPasses(t, passes))
}

func TestTheCompactViewShowsOnlyMessagesAnswersAndFailures(t *testing.T) {
	compact := style.Plain(shown(t, replayThenPress(t, viewsJournal(t), controlComma), replayColumns))
	for _, hidden := range []string{"README.md", "children are still working", "The parser is in parse.go.", finishedSubagentRow("tame-adder"), "Bash is now refused", "anchovy stopped"} {
		if strings.Contains(compact, hidden) {
			t.Errorf("the compact view shows %q:\n%s", hidden, compact)
		}
	}
	for _, kept := range []string{"split the review", "tame-alpaca counted three TODOs", "the parser is in parse.go.", "carry on", "Carrying on without it."} {
		if !strings.Contains(compact, kept) {
			t.Errorf("the compact view hides %q:\n%s", kept, compact)
		}
	}
}

func TestTheCompactViewHidesAPendingReport(t *testing.T) {
	compact := style.Plain(shown(t, cyclePendingReport(t, 1), replayColumns))
	if strings.Contains(compact, finishedSubagentRow("tame-alpaca")) || strings.Contains(compact, "double-enter") {
		t.Errorf("the compact view shows the pending report:\n%s", compact)
	}
	full := style.Plain(shown(t, cyclePendingReport(t, 2), replayColumns))
	if !strings.Contains(full, finishedSubagentRow("tame-alpaca")) {
		t.Errorf("the full view lost the pending report:\n%s", full)
	}
}

func TestControlCommaCyclesEveryViewBackToTheFirst(t *testing.T) {
	entries := viewsJournal(t)
	views := append(compactViews(t), testView(t, "calls without their thinking"))
	presses := []key.Key{}
	for range views {
		presses = append(presses, controlComma)
	}
	requireSameVisibleScreen(
		t,
		"cycling through every view changed the conversation",
		replayInViewsThenPress(t, entries, views, controlL),
		replayInViewsThenPress(t, entries, views, presses...),
	)
}

func TestControlCommaWithNoViewsLeavesTheConversationWhole(t *testing.T) {
	entries := viewsJournal(t)
	requireSameVisibleScreen(
		t,
		"control comma with no views changed the conversation",
		replayInViewsThenPress(t, entries, nil, controlL),
		replayInViewsThenPress(t, entries, nil, controlComma, controlL),
	)
}

var testViews = map[string][]string{
	"compact":                      {"user", "answer", "failure"},
	"calls without their thinking": {"user", "answer", "tool", "task", "subagent", "command"},
	"thinking without answers":     {"reasoning", "task", "notice"},
	"answers alone":                {"answer"},
}

func testView(t *testing.T, name string) output.View {
	t.Helper()

	view, err := output.NewView(name, testViews[name])
	if err != nil {
		t.Fatal(err)
	}

	return view
}

func onlyView(t *testing.T, name string) output.Views {
	t.Helper()

	return output.Views{output.FullView(output.FullViewName), testView(t, name)}
}

func viewsWritten(t *testing.T, body string) output.Views {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.toml")
	writeLiveConfig(t, path, body)
	settings, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	return settings.Ui.Views
}

const shippedViews = "[[ui.view]]\nname = \"default\"\nicon = \"🙈\"\n" +
	"show = [\"user\", \"answer\", \"tool\", \"task\", \"subagent\", \"command\", \"notice\", \"failure\"]\ndefault = true\n" +
	"[[ui.view]]\nname = \"full\"\nicon = \"👀\"\n"

const compactViewsConfig = "[[ui.view]]\nname = \"default\"\nicon = \"🙈\"\n" +
	"show = [\"user\", \"answer\", \"tool\", \"task\", \"subagent\", \"command\", \"notice\", \"failure\"]\ndefault = true\n" +
	"[[ui.view]]\nname = \"compact\"\nicon = \"📝\"\nshow = [\"user\", \"answer\", \"failure\"]\n" +
	"[[ui.view]]\nname = \"full\"\nicon = \"📖\"\n"

const compactByDefault = "[[ui.view]]\nname = \"full\"\n[[ui.view]]\nname = \"compact\"\nshow = [\"user\", \"answer\", \"failure\"]\ndefault = true\n"

func replayInView(t *testing.T, entries []replayEntry, viewName string, isRestricted bool) string {
	t.Helper()

	rig := newReplayRig(t, replayColumns)
	rig.chat.views.Replace(onlyView(t, viewName))
	if isRestricted {
		rig.chat.views.Cycle()
	}

	return replayInto(rig, entries)
}

func TestEveryJournalStreamedInAViewDrawsItsReplayInThatView(t *testing.T) {
	modes := map[string]output.StreamingMode{
		"asap":  output.StreamingModeASAP,
		"line":  output.StreamingModeLine,
		"paced": output.StreamingModePaced,
	}

	for _, journal := range everyJournal(t) {
		entries := readJournal(t, journal.path)

		for viewName := range testViews {
			replayed := replayInView(t, entries, viewName, true)

			for modeName, mode := range modes {
				t.Run(journal.name+"/"+viewName+"/"+modeName, func(t *testing.T) {
					rig := newReplayRig(t, replayColumns)
					rig.chat.display.streamingMode = mode
					rig.chat.views.Replace(onlyView(t, viewName))
					rig.chat.views.Cycle()

					requireSameVisibleScreen(t, "a stream in a view differs from its replay in that view", replayed, streamThrough(t, rig, entries))
				})
			}
		}
	}
}

type togglePoint struct {
	event int
	piece int
}

func togglePointsOf(entries []replayEntry) map[string]togglePoint {
	points := map[string]togglePoint{"midway": {event: len(entries) / 2}}

	for index, entry := range entries {
		event := entry.Event
		name := ""
		piece := 0
		switch {
		case index > 0 && entries[index-1].Event.Kind == agent.ToolCallRequestEvent:
			name = "beside a running call"
		case event.Subagent == "" && event.Kind == agent.ModelReasoningEvent:
			name = "within a thought"
			piece = len([]rune(event.Text)) / deltaRunes / 2
		case event.Subagent == "" && event.Kind == agent.ModelMessageEvent:
			name = "within an answer"
			piece = len([]rune(event.Text)) / deltaRunes / 2
		}
		if _, isTaken := points[name]; name != "" && !isTaken {
			points[name] = togglePoint{event: index, piece: piece}
		}
	}

	return points
}

func streamTogglingAt(t *testing.T, rig *replayRig, entries []replayEntry, point togglePoint) string {
	t.Helper()

	rig.chat.currentTurn = Turn{Stream: testRunningTurnStream(), painter: rig.chat.newPainter(true)}
	rig.chat.screen.ReportProgress(true)

	for index, entry := range entries {
		event := *entry.Event
		piece := 0
		if event.Subagent == "" && (event.Kind == agent.ModelMessageEvent || event.Kind == agent.ModelReasoningEvent) {
			for text := range deltaSized(event.Text) {
				if index == point.event && piece == point.piece {
					rig.chat.cycleView()
				}
				streamDelta(rig.chat, agent.Delta{Kind: event.Kind, Text: text})
				piece++
			}
		}
		if index == point.event && piece <= point.piece {
			rig.chat.cycleView()
		}

		rig.chat.recordedEvents = append(rig.chat.recordedEvents, event)
		rig.chat.currentTurn.painter.DrawEvent(event)

		if rig.chat.currentTurn.painter.Stale() {
			rig.chat.redraw()
		}
	}

	rig.chat.currentTurn.painter.Close(dynamic.Done)
	if rig.chat.currentTurn.painter.Stale() {
		rig.chat.redraw()
	}
	rig.chat.screen.End()
	rig.chat.screen.ReportProgress(false)

	return rig.drawn()
}

func TestEveryJournalCycledMidStreamDrawsTheReplayOfItsNewView(t *testing.T) {
	for _, journal := range everyJournal(t) {
		entries := readJournal(t, journal.path)

		for viewName := range testViews {
			for _, isRestrictedAfter := range []bool{true, false} {
				replayed := replayInView(t, entries, viewName, isRestrictedAfter)

				for pointName, point := range togglePointsOf(entries) {
					name := fmt.Sprintf("%s/%s/%s/restricted after %t", journal.name, viewName, pointName, isRestrictedAfter)
					t.Run(name, func(t *testing.T) {
						rig := newReplayRig(t, replayColumns)
						rig.chat.views.Replace(onlyView(t, viewName))
						if !isRestrictedAfter {
							rig.chat.views.Cycle()
						}

						drawn := streamTogglingAt(t, rig, entries, point)
						if rig.chat.views.IsRestricted() != isRestrictedAfter {
							t.Fatal("the stream never reached its toggle")
						}
						requireSameVisibleScreen(t, "a stream toggled midway differs from the replay of its new view", replayed, drawn)
					})
				}
			}
		}
	}
}

func reloadIntoTheCompactView(t *testing.T, drawn *bytes.Buffer) (*App, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.toml")
	writeLiveConfig(t, path, compactViewsConfig)
	self := testConversation(t, drawn)
	self.screen = output.NewTerminalOfSize(drawn, replayColumns, replayLines)
	self.inputLine = edit.NewInput(nil)
	prepareLiveConfig(t, self, path)
	self.recordedEvents = []agent.Event{
		{Kind: agent.UserMessageEvent, Text: "read the readme"},
		{Kind: agent.ToolCallRequestEvent, ID: "1", Name: "read", Subject: "README.md"},
		{Kind: agent.ToolCallResultEvent, ID: "1", Name: "read", Took: time.Second},
		{Kind: agent.ModelMessageEvent, Text: "It is one heading."},
	}
	self.replay()
	pressControlComma(self)
	if compact := shown(t, drawn.String(), replayColumns); strings.Contains(compact, "README.md") {
		t.Fatalf("the default compact view shows the call:\n%s", compact)
	}

	return self, path
}

func TestReloadingTheShownViewRedrawsTheConversation(t *testing.T) {
	var drawn bytes.Buffer
	self, path := reloadIntoTheCompactView(t, &drawn)

	writeLiveConfig(t, path, "[[ui.view]]\nname = \"compact\"\nshow = [\"user\", \"answer\", \"tool\"]\n")
	settleLiveConfig(t, self)

	if reloaded := shown(t, drawn.String(), replayColumns); !strings.Contains(reloaded, "README.md") || !strings.Contains(reloaded, "It is one heading.") {
		t.Errorf("the reloaded compact view does not show the call beside the answer:\n%s", reloaded)
	}
}

func TestReloadingAwayTheShownViewFallsBackToTheDefault(t *testing.T) {
	var drawn bytes.Buffer
	self, path := reloadIntoTheCompactView(t, &drawn)

	writeLiveConfig(t, path, "[[ui.view]]\nname = \"everything\"\n")
	settleLiveConfig(t, self)

	if view, _ := self.views.Current(); view.Name != "everything" {
		t.Errorf("got view %q, want the first view, which is the default", view.Name)
	}
	if reloaded := shown(t, drawn.String(), replayColumns); !strings.Contains(reloaded, "README.md") {
		t.Errorf("the conversation was not redrawn in the default view:\n%s", reloaded)
	}
}

type viewIcon struct {
	icon     string
	isCycled bool
}

func TestTheViewSegmentShowsOnlyOffTheDefaultView(t *testing.T) {
	compactAsDefault := viewsWritten(t, compactByDefault)
	for _, scenario := range []struct {
		views output.Views
		icons []viewIcon
	}{
		{views: defaultViews(t), icons: []viewIcon{{icon: "🙈"}, {icon: "👀", isCycled: true}, {icon: "🙈"}}},
		{views: compactViews(t), icons: []viewIcon{{icon: "🙈"}, {icon: "📝", isCycled: true}, {icon: "📖", isCycled: true}, {icon: "🙈"}}},
		{views: compactAsDefault, icons: []viewIcon{{}, {isCycled: true}, {}}},
		{views: nil, icons: []viewIcon{{}, {}, {}}},
	} {
		self := &App{}
		self.views.Replace(scenario.views)
		for press, want := range scenario.icons {
			if icon, isCycled := self.getViewIcon(); icon != want.icon || isCycled != want.isCycled {
				t.Errorf("views %v after %d presses: got %q and %t, want %q and %t", scenario.views, press, icon, isCycled, want.icon, want.isCycled)
			}
			self.views.Cycle()
		}
	}
}

func replayNamedViewThenPress(t *testing.T, view output.View, keypresses ...key.Key) string {
	t.Helper()

	return replayInViewsThenPress(t, viewsJournal(t), output.Views{output.FullView(output.FullViewName), view}, keypresses...)
}

func cycleMidThought(t *testing.T, presses int) string {
	t.Helper()

	var screenOutput bytes.Buffer
	self := frameEdgeConversation(t, &screenOutput, replayLines)
	self.views.Replace(onlyView(t, "compact"))
	middle := len(longProse) / 2
	streamProse(self, agent.ModelReasoningEvent, longProse[:middle])
	for range presses {
		pressControlComma(self)
	}
	streamProse(self, agent.ModelReasoningEvent, longProse[middle:])

	return screenOutput.String()
}

func TestOnlyADeltaTheViewShowsAsksForAFrame(t *testing.T) {
	var screenOutput bytes.Buffer
	self := frameEdgeConversation(t, &screenOutput, replayLines)
	self.views.Replace(compactViews(t))

	thought := agent.Delta{Kind: agent.ModelReasoningEvent, Text: "thinking "}
	if self.takeTurn(TurnEvent{Update: agent.Update{Delta: &thought}}) {
		t.Error("a thought the default view hides asked for a frame")
	}
	answer := agent.Delta{Kind: agent.ModelMessageEvent, Text: "answering "}
	if !self.takeTurn(TurnEvent{Update: agent.Update{Delta: &answer}}) {
		t.Error("an answer the default view shows asked for no frame")
	}

	pressControlComma(self)
	pressControlComma(self)
	if !self.takeTurn(TurnEvent{Update: agent.Update{Delta: &thought}}) {
		t.Error("a thought the full view shows asked for no frame")
	}
}

func cycleInterruptedCall(t *testing.T, isRestrictedAfter bool) string {
	t.Helper()

	entries := readJournal(t, filepath.Join("testdata", "input", "interrupted.jsonl"))
	rig := newReplayRig(t, replayColumns)
	rig.chat.views.Replace(onlyView(t, "calls without their thinking"))
	if !isRestrictedAfter {
		rig.chat.views.Cycle()
	}

	return streamTogglingAt(t, rig, entries, togglePoint{event: 4})
}

func reloadedView(t *testing.T, body string) string {
	t.Helper()

	var drawn bytes.Buffer
	self, path := reloadIntoTheCompactView(t, &drawn)
	writeLiveConfig(t, path, body)
	settleLiveConfig(t, self)
	self.feedback.Dismiss()
	self.show(self.inputLine)

	return drawn.String()
}

var controlSlash = key.Key{Code: key.Rune, Value: '/', Mod: key.Ctrl}

func TestGoldenViewsInEveryCorner(t *testing.T) {
	everyView := append(compactViews(t), testView(t, "calls without their thinking"))
	entries := viewsJournal(t)
	nothing, err := output.NewView("nothing", nil)
	if err != nil {
		t.Fatal(err)
	}
	passes := map[string]func() string{
		"the shipped views and one more, cycled to compact": func() string {
			return replayInViewsThenPress(t, entries, everyView, controlComma)
		},
		"the shipped views and one more, cycled to full": func() string {
			return replayInViewsThenPress(t, entries, everyView, controlComma, controlComma)
		},
		"the shipped views and one more, cycled to calls without their thinking": func() string {
			return replayInViewsThenPress(t, entries, everyView, controlComma, controlComma, controlComma)
		},
		"a view hiding the answers": func() string {
			return replayNamedViewThenPress(t, testView(t, "thinking without answers"), controlComma)
		},
		"notices either side of a hidden user message": func() string {
			return replayInViewsThenPress(t, readJournal(t, filepath.Join("testdata", "input", "modes.jsonl")),
				onlyView(t, "thinking without answers"), controlComma)
		},
		"a view showing nothing":                  func() string { return replayNamedViewThenPress(t, nothing, controlComma) },
		"a thought arriving, made compact":        func() string { return cycleMidThought(t, 1) },
		"a thought arriving, made full again":     func() string { return cycleMidThought(t, 2) },
		"an interrupted call, cycled to its view": func() string { return cycleInterruptedCall(t, true) },
		"an interrupted call, cycled to full":     func() string { return cycleInterruptedCall(t, false) },
		"the shown view reloaded to show calls": func() string {
			return reloadedView(t, "[[ui.view]]\nname = \"full\"\n[[ui.view]]\nname = \"compact\"\nshow = [\"user\", \"answer\", \"tool\"]\n")
		},
		"the shown view reloaded away": func() string {
			return reloadedView(t, "[[ui.view]]\nname = \"full\"\n[[ui.view]]\nname = \"calls\"\nshow = [\"user\", \"answer\", \"tool\"]\n")
		},
		"made compact beneath the keyboard help": func() string {
			return replayInViewsThenPress(t, entries, compactViews(t), controlSlash, controlComma)
		},
		"the shown view reloaded only to become the default": func() string {
			return reloadedView(t, compactByDefault)
		},
		"ctrl+, with no view but full": func() string {
			return replayInViewsThenShowAndPress(t, entries, nil, true, controlComma)
		},
		"ctrl+, pasted beside a draft": func() string {
			return replayInViewsThenPress(t, entries, compactViews(t),
				key.Key{Code: key.PasteStart}, key.Key{Code: key.Rune, Value: 'a'}, controlComma, key.Key{Code: key.PasteEnd})
		},
	}

	compareWithGolden(t, "views-corners", ".screen", shownPasses(t, passes))
}

func TestGoldenViewsBeneathAQuestion(t *testing.T) {
	passes := map[string]func() string{
		"made compact beneath a question": func() string {
			drawn := askBeneathTwoCalls(t, func(self *App) {
				self.views.Replace(compactViews(t))
				pressControlComma(self)
			})
			return shownInLines(t, drawn, questionLines)
		},
	}

	compareWithGolden(t, "views-question", ".screen", passes)
}

func viewBarStream(t *testing.T, columns int, body string, stashed int, presses int) string {
	t.Helper()

	var screenOutput bytes.Buffer
	self := testConversation(t, &screenOutput)
	self.screen = output.NewTerminalOfSize(&screenOutput, columns, replayLines)
	self.draftStash = stash.NewMemory()
	settings := configFrom(t, body)
	self.views.Replace(settings.Ui.Views)
	layout, err := settings.BuildLayout(availableSegments(work.At(workspaceMarker), self))
	if err != nil {
		t.Fatal(err)
	}
	self.display.bar = bar.NewConfiguration(nil, layout)

	self.inputLine = edit.NewInput(nil)
	self.show(self.inputLine)
	for range stashed {
		self.inputLine.SetText("a draft for later")
		self.handleKeypressAndShowInput(self.inputLine, nil, stashKey)
	}
	for range presses {
		pressControlComma(self)
	}

	return screenOutput.String()
}

func TestGoldenTheViewSegmentShowsOffTheDefaultView(t *testing.T) {
	passes := map[string]func() string{
		"the default view draws nothing":           func() string { return viewBarStream(t, replayColumns, "", 0, 0) },
		"the shipped views cycled to full":         func() string { return viewBarStream(t, replayColumns, "", 0, 1) },
		"the shipped views cycled back":            func() string { return viewBarStream(t, replayColumns, "", 0, 2) },
		"cycled to compact":                        func() string { return viewBarStream(t, replayColumns, compactViewsConfig, 0, 1) },
		"cycled to full":                           func() string { return viewBarStream(t, replayColumns, compactViewsConfig, 0, 2) },
		"cycled back to the default view":          func() string { return viewBarStream(t, replayColumns, compactViewsConfig, 0, 3) },
		"compact by default, cycled to full":       func() string { return viewBarStream(t, replayColumns, compactByDefault, 0, 1) },
		"compact by default, before cycling":       func() string { return viewBarStream(t, replayColumns, compactByDefault, 0, 0) },
		"cycled to compact beside a stashed draft": func() string { return viewBarStream(t, replayColumns, compactViewsConfig, 1, 1) },
		"cycled to compact on a narrow screen":     func() string { return viewBarStream(t, narrowColumns, compactViewsConfig, 1, 1) },
	}

	compareWithGolden(t, "view-bar", ".ansi", passes)
	screens := map[string]func() string{}
	for name, pass := range passes {
		columns := replayColumns
		if strings.Contains(name, "narrow") {
			columns = narrowColumns
		}
		screens[name] = func() string { return shown(t, pass(), columns) }
	}
	compareWithGolden(t, "view-bar", ".screen", screens)
}

func TestControlCommaCyclesTheViewThroughTheBinary(t *testing.T) {
	rig := newInteractiveRig(t, "Ready to change view.")
	rig.useConfig("")
	session := rig.start("--yolo", "-m", "opencode-go/fake", "say you are ready")
	session.waitFor("Ready to change view.")
	session.requireHidden("👀")

	session.typeAndSettle(kittyControlComma)
	session.requireShown("👀")
	session.requireShown("Ready to change view.")

	session.typeAndSettle(kittyControlComma)
	session.requireHidden("👀")
	session.quit()
}

const kittyControlComma = "\x1b[44;5u"

func TestAThoughtCycledAwayAndBackDrawsWhatItWouldHaveDrawn(t *testing.T) {
	requireSameVisibleScreen(
		t,
		"a thought cycled to compact and back differs from one never cycled",
		cycleMidThought(t, 0),
		cycleMidThought(t, 2),
	)
}

func takeWholeTurn(self *App, message string) {
	self.start(message)
	for report := range self.currentTurn.Events() {
		self.takeTurn(report)
	}
	self.finish()
	self.show(self.inputLine)
}

func turnsInAView(t *testing.T, viewName string, drawn *bytes.Buffer) *App {
	t.Helper()

	self := testConversation(t, drawn)
	self.screen = output.NewTerminalOfSize(drawn, replayColumns, replayLines)
	self.views.Replace(onlyView(t, viewName))
	self.views.Cycle()
	self.agent = agent.New("", &plainTurnProvider{}, nil)
	self.inputLine = edit.NewInput(edit.NewHistory("", historyLimit))
	return self
}

func takeTurnsAcrossAReport(self *App) {
	takeWholeTurn(self, "first")
	self.pendingNotices.add(subagentrecord.DeliveryEvent([]string{"tame-adder"}, "report", []subagentrecord.Report{{
		Name:   "tame-adder",
		State:  subagentrecord.Done,
		Answer: "The parser is in parse.go.",
	}}))
	self.refreshPendingMessages()
	takeWholeTurn(self, "")
	takeWholeTurn(self, "second")
}

func liveTurnsInAView(t *testing.T, viewName string) string {
	t.Helper()

	var drawn bytes.Buffer
	takeTurnsAcrossAReport(turnsInAView(t, viewName, &drawn))
	return drawn.String()
}

func TestTurnsInAViewDrawWhatTheirReplayDraws(t *testing.T) {
	for _, viewName := range []string{"compact", "answers alone"} {
		t.Run(viewName, func(t *testing.T) {
			var drawn bytes.Buffer
			live := turnsInAView(t, viewName, &drawn)
			takeTurnsAcrossAReport(live)

			var replayed bytes.Buffer
			restored := turnsInAView(t, viewName, &replayed)
			restored.recordedEvents = live.recordedEvents
			restored.replay()
			restored.show(restored.inputLine)

			requireSameVisibleScreen(t, "the turns differ from their replay", replayed.String(), drawn.String())

			before := drawn.String()
			pressControlComma(live)
			pressControlComma(live)
			requireSameVisibleScreen(t, "cycling away and back changed the turns", before, drawn.String())
		})
	}
}

const clearScrollback = "\x1b[3J"

func TestAPastedControlCommaLeavesTheView(t *testing.T) {
	rig := newReplayRig(t, replayColumns)
	self := rig.chat
	self.views.Replace(compactViews(t))
	before, _ := self.views.Current()
	self.inputLine = edit.NewInput(nil)
	for _, keypress := range []key.Key{{Code: key.PasteStart}, {Code: key.Rune, Value: 'a'}, controlComma, {Code: key.PasteEnd}} {
		self.handleKeypressAndShowInput(self.inputLine, nil, keypress)
	}

	if view, _ := self.views.Current(); view.Name != before.Name {
		t.Errorf("a pasted ctrl+, cycled the view from %q to %q", before.Name, view.Name)
	}
}

func TestControlCommaWithNothingNewToShowLeavesTheScrollback(t *testing.T) {
	var drawn bytes.Buffer
	self := testConversation(t, &drawn)
	self.screen = output.NewTerminalOfSize(&drawn, replayColumns, replayLines)
	self.views.Replace(output.Views{output.FullView(output.FullViewName), output.FullView("everything")})
	self.inputLine = edit.NewInput(nil)
	self.recordedEvents = []agent.Event{{Kind: agent.UserMessageEvent, Text: "hello"}}
	self.replay()
	before := drawn.Len()

	pressControlComma(self)

	if view, _ := self.views.Current(); view.Name != "everything" {
		t.Errorf("got view %q, want the view after full", view.Name)
	}
	if strings.Contains(drawn.String()[before:], clearScrollback) {
		t.Error("cycling to a view that shows the same cleared the scrollback")
	}
}

func TestReloadingOnlyTheDefaultOfTheShownViewLeavesTheScrollback(t *testing.T) {
	var drawn bytes.Buffer
	self, path := reloadIntoTheCompactView(t, &drawn)
	before := drawn.Len()

	writeLiveConfig(t, path, compactByDefault)
	settleLiveConfig(t, self)

	if view, _ := self.views.Current(); view.Name != "compact" {
		t.Errorf("got view %q, want the compact view kept", view.Name)
	}
	if strings.Contains(drawn.String()[before:], clearScrollback) {
		t.Error("a reload that changed only the default redrew the conversation")
	}
}

func TestTheShippedViewsMatchTheBuiltInConfig(t *testing.T) {
	shipped := defaultViews(t)
	written := viewsWritten(t, shippedViews)
	if len(written) != len(shipped) {
		t.Fatalf("got %d written views, want %d", len(written), len(shipped))
	}
	for index, view := range written {
		if view.Name != shipped[index].Name || view.Icon() != shipped[index].Icon() ||
			view.IsDefault() != shipped[index].IsDefault() || !view.ShowsTheSameAs(shipped[index]) {
			t.Errorf("view %q differs from the built-in config", view.Name)
		}
	}
}
