package layer_test

import (
	"slices"
	"strings"
	"testing"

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
	panel.Show("panel", []string{"notes"})
	stack.Draw(surface, now, surface.drawBeneath)
	surface.requireCalls(t, "begin", "beneath in 81", "overlay beside the cursor", "end")
	if stack.HandlesKeys() {
		t.Error("the panel took the keys")
	}
}

func TestADialogOverThePanelIsDrawnAfterIt(t *testing.T) {
	panel, stack, surface := panelOverScreen()
	panel.Show("panel", []string{"notes"})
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
	panel.Show("panel", []string{"notes"})
	requireShown(true)
	stack.TogglePanel()
	panel.Show("panel", []string{"changed"})
	requireShown(true)

	stack.ConcealPanel(true)
	requireShown(false)
	stack.TogglePanel()
	panel.Show("panel", []string{"in the way"})
	requireShown(false)
	stack.ConcealPanel(false)
	requireShown(true)
}

func TestShowingAPictureNeverWaitsAndReportsOneUpdate(t *testing.T) {
	panel, stack, _ := panelOverScreen()
	for range 3 {
		panel.Show("panel", []string{"notes"})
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
	panel.Show("panel", slices.Repeat([]string{strings.Repeat("=", 34)}, 15))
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

func TestAStackWithoutAPanelHasNothingToShow(t *testing.T) {
	var stack layer.Stack
	surface := &recordingSurface{columns: 120, lines: 30}
	stack.ConcealPanel(true)
	stack.TogglePanel()
	stack.Draw(surface, now, surface.drawBeneath)
	surface.requireCalls(t, "close", "beneath in 120")
	if stack.Updates() != nil {
		t.Error("a missing panel reported something")
	}
}
