package layer_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/layer"
	"crdx.org/oh/pkg/ui/style"
)

func panelOverScreen() (*layer.Panel, layer.Stack, *recordingSurface) {
	surface := &recordingSurface{columns: 120, lines: 30}
	panel := layer.NewPanel()
	return panel, layer.NewStack(panel), surface
}

func TestThePanelLeavesTheRestOfTheWidthToWhatIsBeneath(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Show("panel", [][]string{{"notes"}}, 0)
	stack.Draw(surface, now, surface.drawBeneath)
	surface.requireCalls(t, "begin", "beneath in 81", "overlay beside the cursor", "end")
	if stack.HandlesKeys() {
		t.Error("the panel took the keys")
	}
}

func TestADialogOverThePanelIsDrawnAfterIt(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Show("panel", [][]string{{"notes"}}, 0)
	stack.Open(&stubContent{}, "")
	stack.Draw(surface, now, surface.drawBeneath)
	surface.requireCalls(t, "begin", "beneath in 81", "overlay", "end")
	if shown := style.Strip(surface.frame); strings.Index(shown, "notes") > strings.Index(shown, "body") {
		t.Errorf("the panel was drawn over the dialog: %q", shown)
	}
	stack.Press(surface, key.Key{Code: key.Escape})
	surface.requireCalls(t, "close")
	stack.Draw(surface, now, surface.drawBeneath)
	surface.requireCalls(t, "begin", "beneath in 81", "overlay beside the cursor", "end")
}

func TestThePanelStaysAwayUntilItIsWantedAgain(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	requireShown := func(want bool) {
		t.Helper()

		stack.Draw(surface, now, surface.drawBeneath)
		if want {
			surface.requireCalls(t, "begin", "beneath in 81", "overlay beside the cursor", "end")
			return
		}
		surface.requireCalls(t, "close", "beneath in 120")
	}

	requireShown(false)
	stack.TogglePanel()
	requireShown(true)
	stack.TogglePanel()
	requireShown(false)
	panel.Show("panel", [][]string{{"notes"}}, 0)
	requireShown(true)
	stack.TogglePanel()
	panel.Show("panel", [][]string{{"changed"}}, 0)
	requireShown(true)

	stack.ConcealPanel(true)
	requireShown(false)
	stack.TogglePanel()
	panel.Show("panel", [][]string{{"in the way"}}, 0)
	requireShown(false)
	stack.ConcealPanel(false)
	requireShown(true)
}

func TestShowingAPictureNeverWaitsAndReportsOneUpdate(t *testing.T) {
	panel, stack, _ := panelOverScreen()
	for range 3 {
		panel.Show("panel", [][]string{{"notes"}}, 0)
	}
	<-stack.GetUpdates()
	select {
	case <-stack.GetUpdates():
		t.Error("pictures shown before the first redraw reported a second update")
	default:
	}
}

func TestThePanelIsCutToTheTerminalButToolsAreToldOneSize(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Show("panel", [][]string{slices.Repeat([]string{strings.Repeat("=", 34)}, 15)}, 0)
	for _, test := range []struct {
		columns int
		lines   int
		beneath string
		isCut   bool
	}{
		{300, 90, "beneath in 261", false},
		{59, 17, "beneath in 20", false},
		{58, 17, "beneath in 20", true},
		{59, 16, "beneath in 20", true},
		{30, 17, "beneath in 14", true},
		{12, 3, "beneath in 5", true},
		{4, 1, "beneath in 1", true},
		{1, 1, "beneath in 1", true},
	} {
		surface.columns, surface.lines = test.columns, test.lines
		stack.Draw(surface, now, surface.drawBeneath)
		surface.requireCalls(t, "begin", test.beneath, "overlay beside the cursor", "end")
		if isCut := strings.ContainsAny(surface.frame, "…⋮"); isCut != test.isCut {
			t.Errorf("%dx%d: cut %v, want %v: %q", test.columns, test.lines, isCut, test.isCut, style.Strip(surface.frame))
		}
		if columns, lines := panel.GetSize(); columns != 34 || lines != 15 {
			t.Errorf("tools were told %dx%d", columns, lines)
		}
	}
}

func TestAnAnimationFollowsTheClockAndStopsOnItsLastFrame(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Show("panel", [][]string{{"one"}, {"two"}, {"three"}}, time.Second)
	if !stack.GetNextRefresh().IsZero() {
		t.Error("the animation started before it was drawn")
	}
	for _, test := range []struct {
		after time.Duration
		body  string
		count string
		next  time.Duration
	}{
		{0, "one", " 1 / 3 ", time.Second},
		{999 * time.Millisecond, "one", " 1 / 3 ", time.Second},
		{time.Second, "two", " 2 / 3 ", 2 * time.Second},
		{5 * time.Second, "three", " 3 / 3 ", 0},
		{time.Second, "two", " 2 / 3 ", 2 * time.Second},
		{-time.Second, "one", " 1 / 3 ", time.Second},
	} {
		stack.Draw(surface, now.Add(test.after), surface.drawBeneath)
		shown := style.Strip(surface.frame)
		if !strings.Contains(shown, "│ "+test.body+" ") || !strings.Contains(shown, test.count) {
			t.Errorf("after %v: got %q", test.after, shown)
		}
		var want time.Time
		if test.next > 0 {
			want = now.Add(test.next)
		}
		if got := stack.GetNextRefresh(); !got.Equal(want) {
			t.Errorf("after %v: next at %v, want %v", test.after, got, want)
		}
	}
}

func TestALongAnimationShowsTheTimePlayedUntilItsLastFrame(t *testing.T) {
	const slide = 2500 * time.Millisecond
	for _, test := range []struct {
		interval time.Duration
		frames   int
		after    time.Duration
		top      string
		next     time.Duration
	}{
		{slide, 3, 0, "── Film ───────────── 0:00 / 0:05 ──╮", time.Second},
		{slide, 3, 999 * time.Millisecond, " 0:00 / 0:05 ", time.Second},
		{slide, 3, 2 * time.Second, " 0:02 / 0:05 ", slide},
		{slide, 3, slide, " 0:02 / 0:05 ", 3 * time.Second},
		{slide, 3, -time.Second, " 0:00 / 0:05 ", time.Second},
		{slide, 3, 2 * slide, "── Film ─────────────────── 4 / 4 ──╮", 0},
		{slide - time.Millisecond, 3, time.Second, "── Film ─────────────────── 2 / 4 ──╮", slide - time.Millisecond},
		{50 * time.Millisecond, 2434, 49 * time.Second, " 0:49 / 2:01 ", 49*time.Second + 50*time.Millisecond},
		{time.Minute, 121, 3725 * time.Second, " 1:02:05 / 2:00:00 ", 3726 * time.Second},
	} {
		panel, stack, surface := panelOverScreen()
		panel.Show("Plan", [][]string{{"plan"}}, 0)
		panel.Show("Film", slices.Repeat([][]string{{"frame"}}, test.frames), test.interval)
		stack.Draw(surface, now, surface.drawBeneath)
		stack.Draw(surface, now.Add(test.after), surface.drawBeneath)
		if shown := style.Strip(surface.frame); !strings.Contains(shown, test.top) {
			t.Errorf("%d frames every %v after %v: got %q, want %q", test.frames, test.interval, test.after, shown, test.top)
		}
		var want time.Time
		if test.next > 0 {
			want = now.Add(test.next)
		}
		if got := stack.GetNextRefresh(); !got.Equal(want) {
			t.Errorf("%d frames every %v after %v: next at %v, want %v", test.frames, test.interval, test.after, got, want)
		}
	}
}

func TestALoopStartsAgainAfterItsLastFrame(t *testing.T) {
	const quick, slow = 100 * time.Millisecond, 2500 * time.Millisecond
	for _, test := range []struct {
		interval time.Duration
		after    time.Duration
		body     string
		progress string
		next     time.Duration
	}{
		{quick, 0, "one", " 2 / 4 ", quick},
		{quick, 2 * quick, "three", " 4 / 4 ", 3 * quick},
		{quick, 3 * quick, "one", " 2 / 4 ", 4 * quick},
		{quick, 3000*quick + quick, "two", " 3 / 4 ", 3000*quick + 2*quick},
		{quick, -time.Second, "one", " 2 / 4 ", quick},
		{slow, slow, "two", " 0:02 / 0:07 ", 3 * time.Second},
		{slow, 7 * time.Second, "three", " 0:07 / 0:07 ", 3 * slow},
		{slow, 3 * slow, "one", " 0:00 / 0:07 ", 3*slow + time.Second},
	} {
		panel, stack, surface := panelOverScreen()
		panel.Show("Before", [][]string{{"before"}}, 0)
		panel.Loop("Film", [][]string{{"one"}, {"two"}, {"three"}}, test.interval)
		stack.Draw(surface, now, surface.drawBeneath)
		stack.Draw(surface, now.Add(test.after), surface.drawBeneath)
		shown := style.Strip(surface.frame)
		if !strings.Contains(shown, "│ "+test.body+" ") || !strings.Contains(shown, test.progress) {
			t.Errorf("every %v after %v: got %q, want %q under %q", test.interval, test.after, shown, test.body, test.progress)
		}
		if got, want := stack.GetNextRefresh(), now.Add(test.next); !got.Equal(want) {
			t.Errorf("every %v after %v: next at %v, want %v", test.interval, test.after, got, want)
		}
	}
}

func TestALoopOfOneFrameIsAStill(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Loop("Plan", [][]string{{"plan"}}, time.Second)
	stack.Draw(surface, now, surface.drawBeneath)
	if !stack.GetNextRefresh().IsZero() {
		t.Error("a single frame asked to be redrawn")
	}
}

func TestResettingThePanelStopsItOnTheLatestFrame(t *testing.T) {
	for name, play := range map[string]func(*layer.Panel, string, [][]string, time.Duration){
		"once": (*layer.Panel).Show,
		"loop": (*layer.Panel).Loop,
	} {
		t.Run(name, func(t *testing.T) {
			panel, stack, surface := panelOverScreen()
			requireFrame := func(body string, border string) {
				t.Helper()

				stack.Draw(surface, now.Add(time.Hour), surface.drawBeneath)
				if shown := style.Strip(surface.frame); !strings.Contains(shown, "│ "+body+" ") || !strings.Contains(shown, border) {
					t.Errorf("got %q, want %q under %q", shown, body, border)
				}
			}
			play(panel, "Film", [][]string{{"one"}, {"two"}, {"three"}}, 2*time.Second)
			stack.Draw(surface, now, surface.drawBeneath)
			stack.Draw(surface, now.Add(2*time.Second), surface.drawBeneath)
			if !stack.ResetPanel() {
				t.Error("the panel left the reset to the turn")
			}
			if !stack.GetNextRefresh().IsZero() {
				t.Error("a stopped animation asked to be redrawn")
			}
			requireFrame("three", "── Film ─────────────────── 3 / 3 ──╮")
			stack.StepPanelFrame(-1)
			stack.StepPanelFrame(-1)
			requireFrame("one", "── Film ─────────────────── 1 / 3 ──╮")
			stack.ResetPanel()
			requireFrame("three", "── Film ─────────────────── 3 / 3 ──╮")
			play(panel, "Film", [][]string{{"four"}, {"five"}}, time.Second)
			requireFrame("four", "── Film ─────────────────── 4 / 5 ──╮")
			if stack.GetNextRefresh().IsZero() {
				t.Error("the next animation did not play")
			}
		})
	}
}

func TestOnlyAPanelInViewTakesAReset(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	requireTaken := func(when string, want bool) {
		t.Helper()

		if got := stack.ResetPanel(); got != want {
			t.Errorf("%s: the reset was taken: %v, want %v", when, got, want)
		}
	}
	requireTaken("before the panel is opened", false)
	panel.Show("panel", [][]string{{"notes"}}, 0)
	requireTaken("over a still", true)
	stack.TogglePanel()
	requireTaken("while hidden", false)
	stack.TogglePanel()
	stack.ConcealPanel(true)
	requireTaken("while a question stands", false)
	stack.ConcealPanel(false)
	stack.Open(&stubContent{}, "")
	requireTaken("under a dialog", false)
	stack.Close(surface)
	requireTaken("once the dialog closes", true)
}

func TestAStepIsTakenButChangesNothingUntilTheAnimationEnds(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Show("Film", slices.Repeat([][]string{{"frame"}}, 11), time.Second)
	for _, test := range []struct {
		after time.Duration
		want  string
	}{
		{0, " 0:00 / 0:10 "},
		{5 * time.Second, " 0:05 / 0:10 "},
		{6 * time.Second, " 0:06 / 0:10 "},
		{10 * time.Second, " 11 / 11 "},
		{11 * time.Second, " 10 / 11 "},
		{12 * time.Second, " 9 / 11 "},
	} {
		if test.after != 10*time.Second {
			for _, distance := range []int{-1, 1, -1} {
				if !stack.StepPanelFrame(distance) {
					t.Errorf("before %v: the step went on to the draft", test.after)
				}
			}
		}
		stack.Draw(surface, now.Add(test.after), surface.drawBeneath)
		if shown := style.Strip(surface.frame); !strings.Contains(shown, test.want) {
			t.Errorf("after %v: got %q, want %q", test.after, shown, test.want)
		}
	}
}

func TestAnAnimationWaitsUntilItCanBeSeen(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	stack.ConcealPanel(true)
	panel.Show("panel", [][]string{{"one"}, {"two"}}, time.Second)
	stack.Draw(surface, now, surface.drawBeneath)
	if !stack.GetNextRefresh().IsZero() {
		t.Error("a concealed animation asked to be redrawn")
	}
	stack.ConcealPanel(false)
	stack.Draw(surface, now.Add(time.Minute), surface.drawBeneath)
	if shown := style.Strip(surface.frame); !strings.Contains(shown, "one") || !stack.GetNextRefresh().Equal(now.Add(time.Minute+time.Second)) {
		t.Errorf("got %q, next at %v", shown, stack.GetNextRefresh())
	}
}

func TestAnAnimationIsPausedWhileItIsOutOfView(t *testing.T) {
	const slide = 2500 * time.Millisecond
	for name, hide := range map[string]func(stack *layer.Stack, isHidden bool){
		"closed":    func(stack *layer.Stack, _ bool) { stack.TogglePanel() },
		"concealed": (*layer.Stack).ConcealPanel,
	} {
		for kind, play := range map[string]func(*layer.Panel, string, [][]string, time.Duration){
			"once": (*layer.Panel).Show,
			"loop": (*layer.Panel).Loop,
		} {
			t.Run(name+" "+kind, func(t *testing.T) {
				panel, stack, surface := panelOverScreen()
				play(panel, "Film", [][]string{{"one"}, {"two"}, {"three"}, {"four"}}, slide)
				stack.Draw(surface, now, surface.drawBeneath)
				const hiddenAfter = 3200 * time.Millisecond
				shownAt := now
				for round := range 2 {
					hide(&stack, true)
					for _, wait := range []time.Duration{hiddenAfter, time.Minute, time.Hour} {
						stack.Draw(surface, shownAt.Add(wait), surface.drawBeneath)
						if !stack.GetNextRefresh().IsZero() {
							t.Errorf("round %d: asked to be redrawn while out of view", round)
						}
					}
					hide(&stack, false)
					shownAt = shownAt.Add(2 * time.Hour)
					stack.Draw(surface, shownAt, surface.drawBeneath)
					want := []string{"two", "three"}[round]
					if shown := style.Strip(surface.frame); !strings.Contains(shown, "│ "+want+" ") {
						t.Errorf("round %d: got %q, want %q", round, shown, want)
					}
					wantNext := []time.Duration{800 * time.Millisecond, 600 * time.Millisecond}[round]
					if got := stack.GetNextRefresh().Sub(shownAt); got != wantNext {
						t.Errorf("round %d: next in %v, want %v", round, got, wantNext)
					}
				}
			})
		}
	}
}

func TestAnAnimationResetToItsLatestFrameStaysThereAfterItIsHidden(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Loop("Film", [][]string{{"one"}, {"two"}, {"three"}}, time.Second)
	stack.Draw(surface, now, surface.drawBeneath)
	stack.TogglePanel()
	stack.Draw(surface, now.Add(time.Second), surface.drawBeneath)
	stack.TogglePanel()
	stack.Draw(surface, now.Add(time.Minute), surface.drawBeneath)
	stack.ResetPanel()
	stack.TogglePanel()
	stack.Draw(surface, now.Add(time.Minute), surface.drawBeneath)
	stack.TogglePanel()
	stack.Draw(surface, now.Add(time.Hour), surface.drawBeneath)
	if shown := style.Strip(surface.frame); !strings.Contains(shown, "three") || !stack.GetNextRefresh().IsZero() {
		t.Errorf("got %q, next at %v", shown, stack.GetNextRefresh())
	}
}

func TestADrawingMadeWhileAnotherIsPausedStartsFromItsFirstFrame(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Show("panel", [][]string{{"one"}, {"two"}, {"three"}}, time.Second)
	stack.Draw(surface, now, surface.drawBeneath)
	stack.TogglePanel()
	stack.Draw(surface, now.Add(time.Second), surface.drawBeneath)
	panel.Show("panel", [][]string{{"four"}, {"five"}}, time.Second)
	stack.Draw(surface, now.Add(time.Minute), surface.drawBeneath)
	if shown := style.Strip(surface.frame); !strings.Contains(shown, "four") || !stack.GetNextRefresh().Equal(now.Add(time.Minute+time.Second)) {
		t.Errorf("got %q, next at %v", shown, stack.GetNextRefresh())
	}
}

func TestAPictureShownDuringAnAnimationReplacesIt(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Show("panel", [][]string{{"one"}, {"two"}}, time.Second)
	stack.Draw(surface, now, surface.drawBeneath)
	panel.Show("panel", [][]string{{"still"}}, 0)
	stack.Draw(surface, now.Add(time.Second), surface.drawBeneath)
	if shown := style.Strip(surface.frame); !strings.Contains(shown, "still") || !stack.GetNextRefresh().IsZero() {
		t.Errorf("got %q, next at %v", shown, stack.GetNextRefresh())
	}
}

func TestSteppingGoesThroughEveryFrameSoFarAndWrapsAtTheEnds(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	requireFrame := func(body string, border string) {
		t.Helper()

		stack.Draw(surface, now, surface.drawBeneath)
		if shown := style.Strip(surface.frame); !strings.Contains(shown, "│ "+body+" ") || !strings.Contains(shown, border) {
			t.Errorf("got %q, want %q under %q", shown, body, border)
		}
	}
	panel.Show("Plan", [][]string{{"plan"}}, 0)
	requireFrame("plan", "── Plan ─────────────────── 1 / 1 ──╮")
	panel.Show("Bird", [][]string{{"egg"}, {"chick"}, {"robin"}}, time.Second)
	stack.Draw(surface, now.Add(-time.Minute), surface.drawBeneath)
	requireFrame("robin", "── Bird ─────────────────── 4 / 4 ──╮")
	stack.StepPanelFrame(1)
	requireFrame("plan", "── Plan ─────────────────── 1 / 4 ──╮")
	stack.StepPanelFrame(-1)
	requireFrame("robin", "── Bird ─────────────────── 4 / 4 ──╮")
	stack.StepPanelFrame(-1)
	requireFrame("chick", "─ 3 / 4 ──╮")
	stack.StepPanelFrame(1)
	stack.StepPanelFrame(1)
	requireFrame("plan", "─ 1 / 4 ──╮")
	panel.Show("Done", [][]string{{"nest"}}, 0)
	requireFrame("nest", "── Done ─────────────────── 5 / 5 ──╮")
}

func TestSteppingByDrawingStopsAtTheFirstFrameOfEachAndTheLastOfAll(t *testing.T) {
	type step struct {
		take     func(distance int) bool
		distance int
		want     string
	}
	panel, stack, surface := panelOverScreen()
	requireFrame := func(want string) {
		t.Helper()

		stack.Draw(surface, now, surface.drawBeneath)
		if shown := style.Strip(surface.frame); !strings.Contains(shown, "│ "+want+" ") {
			t.Errorf("got %q, want %q", shown, want)
		}
	}
	requireSteps := func(steps []step) {
		t.Helper()

		for _, step := range steps {
			step.take(step.distance)
			requireFrame(step.want)
		}
	}
	panel.Show("Plan", [][]string{{"plan"}}, 0)
	stack.StepPanelDrawing(-1)
	requireFrame("plan")
	panel.Show("Bird", [][]string{{"egg"}, {"chick"}, {"robin"}}, time.Second)
	stack.Draw(surface, now.Add(-time.Minute), surface.drawBeneath)
	if !stack.StepPanelDrawing(-1) {
		t.Error("a step during an animation went on to the draft")
	}
	requireFrame("robin")
	requireSteps([]step{
		{stack.StepPanelDrawing, -1, "egg"},
		{stack.StepPanelDrawing, -1, "plan"},
		{stack.StepPanelDrawing, -1, "robin"},
		{stack.StepPanelDrawing, 1, "plan"},
		{stack.StepPanelDrawing, 1, "egg"},
		{stack.StepPanelDrawing, 1, "robin"},
		{stack.StepPanelFrame, -1, "chick"},
		{stack.StepPanelDrawing, 1, "robin"},
		{stack.StepPanelFrame, -1, "chick"},
		{stack.StepPanelDrawing, -1, "egg"},
	})
	panel.Show("Done", [][]string{{"nest"}}, 0)
	requireFrame("nest")
	requireSteps([]step{
		{stack.StepPanelDrawing, -1, "egg"},
		{stack.StepPanelDrawing, -1, "plan"},
		{stack.StepPanelDrawing, -1, "nest"},
		{stack.StepPanelDrawing, 1, "plan"},
		{stack.StepPanelDrawing, 1, "egg"},
		{stack.StepPanelDrawing, 1, "nest"},
		{stack.StepPanelFrame, -1, "robin"},
		{stack.StepPanelDrawing, 1, "nest"},
		{stack.StepPanelFrame, -1, "robin"},
		{stack.StepPanelDrawing, -1, "egg"},
	})
}

func TestOnlyAPanelInViewTakesAStep(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	isTaken := func() bool {
		t.Helper()

		isFrameTaken, isDrawingTaken := stack.StepPanelFrame(1), stack.StepPanelDrawing(1)
		if isFrameTaken != isDrawingTaken {
			t.Errorf("a step by frame was taken: %v, by drawing: %v", isFrameTaken, isDrawingTaken)
		}
		return isFrameTaken
	}
	stack.TogglePanel()
	if isTaken() {
		t.Error("an empty panel took a step")
	}
	panel.Show("panel", [][]string{{"notes"}}, 0)
	stack.TogglePanel()
	if isTaken() {
		t.Error("a hidden panel took a step")
	}
	stack.TogglePanel()
	stack.Open(&stubContent{}, "")
	if isTaken() {
		t.Error("the panel took a step under a dialog")
	}
	stack.Close(surface)
	if !isTaken() {
		t.Error("a panel in view refused a step")
	}
}

func TestTheNextRefreshIsTheSoonerOfTheDialogAndThePanel(t *testing.T) {
	for interval, want := range map[time.Duration]time.Duration{
		100 * time.Millisecond: 100 * time.Millisecond,
		time.Minute:            time.Second,
	} {
		panel, stack, surface := panelOverScreen()
		stack.Open(&stubContent{isLive: true}, "")
		panel.Show("panel", [][]string{{"one"}, {"two"}}, interval)
		stack.Draw(surface, now, surface.drawBeneath)
		if got := stack.GetNextRefresh().Sub(now); got != want {
			t.Errorf("frames every %v: next in %v, want %v", interval, got, want)
		}
	}
}

func TestAStackWithoutAPanelHasNothingToShow(t *testing.T) {
	var stack layer.Stack
	surface := &recordingSurface{columns: 120, lines: 30}
	stack.ConcealPanel(true)
	stack.TogglePanel()
	stack.Draw(surface, now, surface.drawBeneath)
	surface.requireCalls(t, "close", "beneath in 120")
	if stack.StepPanelFrame(1) || stack.ResetPanel() {
		t.Error("a missing panel took a key")
	}
	if stack.GetUpdates() != nil {
		t.Error("a missing panel reported something")
	}
}
