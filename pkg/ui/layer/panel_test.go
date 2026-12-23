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
	if shown := style.Plain(surface.frame); strings.Index(shown, "notes") > strings.Index(shown, "body") {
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
	<-stack.Updates()
	select {
	case <-stack.Updates():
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
			t.Errorf("%dx%d: cut %v, want %v: %q", test.columns, test.lines, isCut, test.isCut, style.Plain(surface.frame))
		}
		if columns, lines := panel.Size(); columns != 34 || lines != 15 {
			t.Errorf("tools were told %dx%d", columns, lines)
		}
	}
}

func TestAnAnimationFollowsTheClockAndStopsOnItsLastFrame(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Show("panel", [][]string{{"one"}, {"two"}, {"three"}}, time.Second)
	if !stack.NextRefresh().IsZero() {
		t.Error("the animation started before it was drawn")
	}
	for _, test := range []struct {
		after time.Duration
		body  string
		next  time.Duration
	}{
		{0, "one", time.Second},
		{999 * time.Millisecond, "one", time.Second},
		{time.Second, "two", 2 * time.Second},
		{5 * time.Second, "three", 0},
		{time.Second, "two", 2 * time.Second},
		{-time.Second, "one", time.Second},
	} {
		stack.Draw(surface, now.Add(test.after), surface.drawBeneath)
		shown := style.Plain(surface.frame)
		if !strings.Contains(shown, "│ "+test.body+" ") || strings.Contains(shown, "/") {
			t.Errorf("after %v: got %q", test.after, shown)
		}
		var want time.Time
		if test.next > 0 {
			want = now.Add(test.next)
		}
		if got := stack.NextRefresh(); !got.Equal(want) {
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
		bottom   string
		next     time.Duration
	}{
		{slide, 3, 0, "── Film ───────────── 0:00 / 0:05 ──╮", "╰───", time.Second},
		{slide, 3, 999 * time.Millisecond, " 0:00 / 0:05 ", "╰━━━━━━━───", time.Second},
		{slide, 3, 2 * time.Second, " 0:02 / 0:05 ", "╰━━━━━━━━━━━━━━───", slide},
		{slide, 3, slide, " 0:02 / 0:05 ", "╰━━━━━━━━━━━━━━━━━━──", 3 * time.Second},
		{slide, 3, -time.Second, " 0:00 / 0:05 ", "╰───", time.Second},
		{slide, 3, 2 * slide, "── Film ────────────────────────────╮", "╰───", 0},
		{slide - time.Millisecond, 3, time.Second, "── Film ────────────────────────────╮", "╰───", slide - time.Millisecond},
		{50 * time.Millisecond, 2434, 49 * time.Second, " 0:49 / 2:01 ", "╰━━━━━━━━━━━━━━╾──", 49*time.Second + 50*time.Millisecond},
		{time.Minute, 121, 3725 * time.Second, " 1:02:05 / 2:00:00 ", "╰━━━━━━━━━━━━━━━━━━╾──", 3726 * time.Second},
	} {
		panel, stack, surface := panelOverScreen()
		panel.Show("Plan", [][]string{{"plan"}}, 0)
		panel.Show("Film", slices.Repeat([][]string{{"frame"}}, test.frames), test.interval)
		stack.Draw(surface, now, surface.drawBeneath)
		stack.Draw(surface, now.Add(test.after), surface.drawBeneath)
		if shown := style.Plain(surface.frame); !strings.Contains(shown, test.top) || !strings.Contains(shown, test.bottom) {
			t.Errorf("%d frames every %v after %v: got %q, want %q and %q", test.frames, test.interval, test.after, shown, test.top, test.bottom)
		}
		var want time.Time
		if test.next > 0 {
			want = now.Add(test.next)
		}
		if got := stack.NextRefresh(); !got.Equal(want) {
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
		{quick, 0, "one", "", quick},
		{quick, 2 * quick, "three", "", 3 * quick},
		{quick, 3 * quick, "one", "", 4 * quick},
		{quick, 3000*quick + quick, "two", "", 3000*quick + 2*quick},
		{quick, -time.Second, "one", "", quick},
		{slow, slow, "two", " 0:02 / 0:07 ", 3 * time.Second},
		{slow, 7 * time.Second, "three", " 0:07 / 0:07 ", 3 * slow},
		{slow, 3 * slow, "one", " 0:00 / 0:07 ", 3*slow + time.Second},
	} {
		panel, stack, surface := panelOverScreen()
		panel.Show("Before", [][]string{{"before"}}, 0)
		panel.Loop("Film", [][]string{{"one"}, {"two"}, {"three"}}, test.interval)
		stack.Draw(surface, now, surface.drawBeneath)
		stack.Draw(surface, now.Add(test.after), surface.drawBeneath)
		shown := style.Plain(surface.frame)
		if !strings.Contains(shown, "│ "+test.body+" ") || !strings.Contains(shown, test.progress) || test.progress == "" && strings.Contains(shown, "/") {
			t.Errorf("every %v after %v: got %q, want %q under %q", test.interval, test.after, shown, test.body, test.progress)
		}
		if got, want := stack.NextRefresh(), now.Add(test.next); !got.Equal(want) {
			t.Errorf("every %v after %v: next at %v, want %v", test.interval, test.after, got, want)
		}
	}
}

func TestALoopOfOneFrameIsAStill(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Loop("Plan", [][]string{{"plan"}}, time.Second)
	stack.Draw(surface, now, surface.drawBeneath)
	if !stack.NextRefresh().IsZero() {
		t.Error("a single frame asked to be redrawn")
	}
}

func TestStoppingAnAnimationHoldsTheFrameInViewAndLetsItBeStepped(t *testing.T) {
	for name, play := range map[string]func(*layer.Panel, string, [][]string, time.Duration){
		"once": (*layer.Panel).Show,
		"loop": (*layer.Panel).Loop,
	} {
		t.Run(name, func(t *testing.T) {
			panel, stack, surface := panelOverScreen()
			requireFrame := func(body string, border string) {
				t.Helper()

				stack.Draw(surface, now.Add(time.Hour), surface.drawBeneath)
				if shown := style.Plain(surface.frame); !strings.Contains(shown, "│ "+body+" ") || !strings.Contains(shown, border) {
					t.Errorf("got %q, want %q under %q", shown, body, border)
				}
			}
			play(panel, "Film", [][]string{{"one"}, {"two"}, {"three"}}, 2*time.Second)
			stack.Draw(surface, now, surface.drawBeneath)
			stack.Draw(surface, now.Add(2*time.Second), surface.drawBeneath)
			if !stack.StopPanel() {
				t.Error("the panel left the stop to the turn")
			}
			if !stack.NextRefresh().IsZero() {
				t.Error("a stopped animation asked to be redrawn")
			}
			requireFrame("two", "── Film ─────────────────── 2 / 3 ──╮")
			stack.StepPanelFrame(1)
			requireFrame("three", "── Film ────────────────────────────╮")
			play(panel, "Film", [][]string{{"four"}, {"five"}}, time.Second)
			requireFrame("four", "── Film ────────────────────────────╮")
			if stack.NextRefresh().IsZero() {
				t.Error("the next animation did not play")
			}
		})
	}
}

func TestOnlyAPanelInViewTakesAStop(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	requireTaken := func(when string, want bool) {
		t.Helper()

		if got := stack.StopPanel(); got != want {
			t.Errorf("%s: the stop was taken: %v, want %v", when, got, want)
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
		{10 * time.Second, "── Film ───────────────────────────"},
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
		if shown := style.Plain(surface.frame); !strings.Contains(shown, test.want) {
			t.Errorf("after %v: got %q, want %q", test.after, shown, test.want)
		}
	}
}

func TestAnAnimationWaitsUntilItCanBeSeen(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	stack.ConcealPanel(true)
	panel.Show("panel", [][]string{{"one"}, {"two"}}, time.Second)
	stack.Draw(surface, now, surface.drawBeneath)
	if !stack.NextRefresh().IsZero() {
		t.Error("a concealed animation asked to be redrawn")
	}
	stack.ConcealPanel(false)
	stack.Draw(surface, now.Add(time.Minute), surface.drawBeneath)
	if shown := style.Plain(surface.frame); !strings.Contains(shown, "one") || !stack.NextRefresh().Equal(now.Add(time.Minute+time.Second)) {
		t.Errorf("got %q, next at %v", shown, stack.NextRefresh())
	}
}

func TestAPictureShownDuringAnAnimationReplacesIt(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Show("panel", [][]string{{"one"}, {"two"}}, time.Second)
	stack.Draw(surface, now, surface.drawBeneath)
	panel.Show("panel", [][]string{{"still"}}, 0)
	stack.Draw(surface, now.Add(time.Second), surface.drawBeneath)
	if shown := style.Plain(surface.frame); !strings.Contains(shown, "still") || strings.Contains(shown, "/") || !stack.NextRefresh().IsZero() {
		t.Errorf("got %q, next at %v", shown, stack.NextRefresh())
	}
}

func TestSteppingGoesThroughEveryFrameSoFarAndWrapsAtTheEnds(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	requireFrame := func(body string, border string) {
		t.Helper()

		stack.Draw(surface, now, surface.drawBeneath)
		if shown := style.Plain(surface.frame); !strings.Contains(shown, "│ "+body+" ") || !strings.Contains(shown, border) {
			t.Errorf("got %q, want %q under %q", shown, body, border)
		}
	}
	panel.Show("Plan", [][]string{{"plan"}}, 0)
	requireFrame("plan", "── Plan ────────────────────────────╮")
	panel.Show("Bird", [][]string{{"egg"}, {"chick"}, {"robin"}}, time.Second)
	stack.Draw(surface, now.Add(-time.Minute), surface.drawBeneath)
	requireFrame("robin", "── Bird ────────────────────────────╮")
	stack.StepPanelFrame(1)
	requireFrame("plan", "── Plan ─────────────────── 1 / 4 ──╮")
	stack.StepPanelFrame(-1)
	requireFrame("robin", "── Bird ────────────────────────────╮")
	stack.StepPanelFrame(-1)
	requireFrame("chick", "─ 3 / 4 ──╮")
	stack.StepPanelFrame(1)
	stack.StepPanelFrame(1)
	requireFrame("plan", "─ 1 / 4 ──╮")
	panel.Show("Done", [][]string{{"nest"}}, 0)
	requireFrame("nest", "── Done ────────────────────────────╮")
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
		if shown := style.Plain(surface.frame); !strings.Contains(shown, "│ "+want+" ") {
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
		if got := stack.NextRefresh().Sub(now); got != want {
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
	if stack.StepPanelFrame(1) || stack.StopPanel() {
		t.Error("a missing panel took a key")
	}
	if stack.Updates() != nil {
		t.Error("a missing panel reported something")
	}
}
