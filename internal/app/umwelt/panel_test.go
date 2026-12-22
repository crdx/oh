package umwelt

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/layer"
)

var controlO = key.Key{Code: key.Rune, Value: 'o', Mod: key.Ctrl}

const (
	panelRigColumns = 120
	panelRigLines   = 28
)

type panelRig struct {
	*editingRig

	panel *layer.Panel
}

func newPanelRig(t *testing.T, draft string) *panelRig {
	t.Helper()

	rig := newEditingRigOfWidth(t, nil, draft, panelRigColumns)
	rig.drawn.Reset()
	rig.app.screen = output.NewTerminalOfSize(rig.drawn, panelRigColumns, panelRigLines)
	for i := range 40 {
		rig.app.screen.Line(fmt.Sprintf("%02d %s %02d", i, strings.Repeat(".", panelRigColumns-6), i))
	}
	panel := layer.NewPanel()
	rig.app.layers = layer.NewStack(panel)
	rig.app.show(rig.input)
	return &panelRig{editingRig: rig, panel: panel}
}

func (self *panelRig) drawPanel(rows ...string) {
	self.panel.Show("panel", rows)
	self.app.show(self.input)
}

func TestGoldenTheSidePanelOverTheConversation(t *testing.T) {
	rig := newPanelRig(t, strings.TrimSpace(strings.Repeat("a long draft ", 8)))
	passes := map[string]func() string{}
	capture := func(name string) {
		t.Helper()
		frame := playScreenOfSize(t, rig.drawn.String(), panelRigColumns, panelRigLines)
		passes[name] = func() string { return strings.Join(trimmedScreenRows(frame.onScreen()), "\n") }
	}
	capture("1. before")
	rig.drawPanel("plan", "", "  [x] read the code", "  [ ] write the panel")
	capture("2. drawn")
	rig.app.screen.Line("New message " + strings.Repeat("beside the panel ", 7))
	capture("3. the conversation moves on")
	rig.press(controlO)
	capture("4. hidden")
	rig.drawPanel("plan", "", "  [x] read the code", "  [x] write the panel")
	capture("5. changed, so shown again")
	rig.app.layers.Open(document.New(document.Content{Title: "Example", Body: document.Text("A dialog goes on top")}), "")
	rig.app.show(rig.input)
	capture("6. under a dialog")
	rig.press(key.Key{Code: key.Escape})
	capture("7. the dialog closes")
	rig = newPanelRig(t, "held draft")
	rig.press(controlO)
	capture("8. opened before anything is drawn")
	const narrowColumns, narrowLines = 50, 9
	rig.app.screen = output.NewTerminalOfSize(rig.drawn, narrowColumns, narrowLines)
	rig.drawn.Reset()
	rig.app.screen.Line("A smaller terminal")
	rig.drawPanel(append([]string{strings.Repeat("=", 34)}, slices.Repeat([]string{"  another row"}, 9)...)...)
	narrow := playScreenOfSize(t, rig.drawn.String(), narrowColumns, narrowLines)
	passes["9. cut to fit a smaller terminal"] = func() string { return strings.Join(trimmedScreenRows(narrow.onScreen()), "\n") }
	compareWithGolden(t, "panel", ".screen", passes)
}

func TestThePanelLeavesNothingBehind(t *testing.T) {
	plain, panelled := newPanelRig(t, "draft"), newPanelRig(t, "draft")
	panelled.drawPanel("first")
	for i := range 30 {
		for _, rig := range []*panelRig{plain, panelled} {
			rig.app.screen.Line(fmt.Sprintf("line %02d %s", i, strings.Repeat("-", 100)))
		}
		switch i % 10 {
		case 3:
			panelled.app.layers.Open(document.New(document.Content{Title: "Example", Body: document.Text("on top")}), "")
			panelled.app.show(panelled.input)
		case 6:
			panelled.press(key.Key{Code: key.Escape})
		case 8:
			panelled.press(controlO)
		}
	}
	panelled.app.layers.ConcealPanel(true)
	panelled.app.screen.CloseOverlay()
	want := strings.Join(playScreenOfSize(t, plain.drawn.String(), panelRigColumns, panelRigLines).text(), "\n")
	got := strings.Join(playScreenOfSize(t, panelled.drawn.String(), panelRigColumns, panelRigLines).text(), "\n")
	if got != want {
		t.Errorf("the panel left something behind:\n%s\nwant\n%s", got, want)
	}
}

func TestThePanelStepsAsideForAQuestion(t *testing.T) {
	rig := newPanelRig(t, "")
	rig.drawPanel("in the way")
	broker := question.NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()
	rig.app.question.broker = broker
	result := make(chan error, 1)
	go func() { result <- question.Confirm(t.Context(), broker, question.Confirmation{Label: "Continue?"}) }()
	<-broker.Changes()
	rig.app.onQuestionChange()
	rig.app.show(rig.input)
	rig.requirePanelScreen("Continue?", "in the way")
	rig.press(controlO)
	rig.requirePanelScreen("Continue?", "in the way")
	rig.press(key.Key{Code: key.Escape})
	if err := <-result; !errors.Is(err, question.ErrDenied) {
		t.Fatalf("got %v", err)
	}
	rig.app.onQuestionChange()
	rig.app.show(rig.input)
	rig.requirePanelScreen("in the way", "Continue?")
}

func (self *panelRig) requirePanelScreen(want string, unwanted string) {
	self.t.Helper()

	shown := strings.Join(playScreenOfSize(self.t, self.drawn.String(), panelRigColumns, panelRigLines).onScreen(), "\n")
	if !strings.Contains(shown, want) || strings.Contains(shown, unwanted) {
		self.t.Errorf("want %q without %q, got:\n%s", want, unwanted, shown)
	}
}

func TestTypingGoesToTheDraftWhileThePanelIsShown(t *testing.T) {
	rig := newPanelRig(t, "")
	rig.drawPanel("notes")
	rig.typeText("quit")
	rig.requireInput("quit")
	rig.requirePanelScreen("notes", "nothing hidden")
}
