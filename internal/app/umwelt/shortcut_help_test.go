package umwelt

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/experimental"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

func shortcutHelpKey() key.Key {
	return key.Key{Code: key.Rune, Value: '/', Mod: key.Ctrl}
}

func TestShortcutHelpPreservesTheDraftAndNeverSendsIt(t *testing.T) {
	for _, keypress := range []key.Key{
		shortcutHelpKey(),
		{Code: key.Rune, Value: '?', Mod: key.Ctrl},
		{Code: key.Rune, Value: '/', Mod: key.Ctrl | key.Shift},
		{Code: key.Rune, Value: '_', Mod: key.Ctrl},
	} {
		self, _, inputLine, history, _ := undoFixture(t)
		inputLine.SetText("keep this draft")
		before := len(self.recordedEvents)
		self.handleKeypressAndShowInput(inputLine, history, keypress)
		if !self.layers.HandlesKeys() {
			t.Fatalf("%+v did not open shortcut help", keypress)
		}
		self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Enter})
		self.handleKeypressAndShowInput(inputLine, history, undoKey('z'))
		self.handleKeypressAndShowInput(inputLine, history, undoKey('c'))
		if self.layers.HandlesKeys() || inputLine.Text() != "keep this draft" || self.currentTurn.Cancelled() || len(self.recordedEvents) != before {
			t.Fatal("shortcut help changed the draft, turn or conversation")
		}
		self.finish()
	}
}

func TestShortcutHelpDoesNotOpenInsideAPaste(t *testing.T) {
	self, _, inputLine, history, _ := undoFixture(t)
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.PasteStart})
	self.handleKeypressAndShowInput(inputLine, history, shortcutHelpKey())
	if self.layers.HandlesKeys() || !inputLine.IsPasting() {
		t.Fatal("shortcut help took over a paste")
	}
	self.finish()
}

func shortcutReference(self *App) string {
	return style.Plain(strings.Join(document.Content{Body: document.Sections(self.keyboardShortcuts()...)}.Rows(0), "\n"))
}

func shortcutActions(t *testing.T, self *App, keys string) []string {
	t.Helper()
	var actions []string
	for _, section := range self.keyboardShortcuts() {
		matches := false
		for _, row := range section.Rows {
			if label := style.Plain(row[0]); label != "" {
				matches = label == keys
				if matches && len(actions) != 0 {
					t.Fatalf("duplicate shortcut %q", keys)
				}
			}
			if matches {
				actions = append(actions, style.Plain(row[1]))
			}
		}
	}
	return actions
}

func TestShortcutHelpGroupsSharedKeysInEveryContext(t *testing.T) {
	self, _, inputLine, history, _ := undoFixture(t)
	reference := shortcutReference(self)
	for keys, count := range map[string]int{
		"^Z":          2,
		"Enter twice": 2,
		"Esc or ^C":   4,
		"Esc or ^D":   2,
		"Tab":         3,
		"Up, Down":    2,
	} {
		if actions := shortcutActions(t, self, keys); len(actions) != count {
			t.Errorf("expected %d actions for %q, got %q", count, keys, actions)
		}
	}
	self.recordedEvents = append(self.recordedEvents, agent.Event{Kind: agent.ToolCallRequestEvent})
	self.handleKeypressAndShowInput(inputLine, history, shortcutHelpKey())
	self.currentTurn.Interject("queued message")
	if shortcutReference(self) != reference {
		t.Fatal("tool calls or the message queue changed the reference")
	}
	self.currentTurn.TakeInterjections()
	self.finish()
}

func TestShortcutHelpFollowsConfiguredBindings(t *testing.T) {
	self := &App{mode: caps.NewModeWithGroups(caps.Read, "", caps.ToolGroups{"b": {"build"}, "a": {"archive"}})}
	self.mode.Unconfine()
	before := shortcutActions(t, self, "Enter")
	sendNow := shortcutActions(t, self, "Alt+Enter")
	self.experimental = experimental.New(map[string]any{string(experimental.EnterInterrupts): true})
	after := shortcutActions(t, self, "Enter")
	queue := shortcutActions(t, self, "Alt+Enter")
	if len(sendNow) != 1 || len(queue) != 1 || slices.Equal(sendNow, queue) ||
		!slices.Equal(before, queue) || !slices.Equal(after, sendNow) {
		t.Fatalf("draft actions did not swap: %q / %q became %q / %q", before, sendNow, after, queue)
	}
	modes := shortcutActions(t, self, "^X")
	for _, prefix := range []string{"a, b", "w"} {
		if !slices.ContainsFunc(modes, func(action string) bool {
			return strings.HasPrefix(action, prefix+": ")
		}) {
			t.Errorf("missing %q under ^X", prefix)
		}
	}
}

func TestShortcutHelpDoesNotAnswerTheQuestionBeneathIt(t *testing.T) {
	self, _, inputLine, history, _ := undoFixture(t)
	broker := question.NewBroker()
	closeBroker := broker.Open()
	defer closeBroker()
	result := make(chan error, 1)
	go func() { result <- question.Confirm(t.Context(), broker, question.Confirmation{Label: "Continue?"}) }()
	<-broker.Changes()
	self.question.broker = broker
	self.onQuestionChange()
	self.handleKeypressAndShowInput(inputLine, history, shortcutHelpKey())
	self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Enter})
	self.handleKeypressAndShowInput(inputLine, history, undoKey('c'))
	select {
	case err := <-result:
		t.Fatalf("shortcut help answered the question: %v", err)
	default:
	}
	self.handleKeypressAndShowInput(inputLine, history, undoKey('c'))
	if err := <-result; !errors.Is(err, question.ErrDenied) {
		t.Fatalf("the question was not available after closing help: %v", err)
	}
	self.finish()
}

func TestGoldenShortcutHelpFitsAndScrollsWithoutChangingTheDraft(t *testing.T) {
	passes := map[string]func() string{}
	screens := map[string]func() string{}
	for _, scenario := range []struct {
		name    string
		columns int
		rows    int
		context string
	}{
		{name: "all shortcuts", columns: 100, rows: 106},
		{name: "short terminal", columns: 38, rows: 14},
		{name: "scrolled to end", columns: 38, rows: 14, context: "end"},
		{name: "one step down", columns: 38, rows: 14, context: "down"},
		{name: "history search", columns: 70, rows: 24, context: "search"},
		{name: "mode prefix", columns: 70, rows: 24, context: "mode"},
		{name: "approval", columns: 70, rows: 24, context: "question"},
		{name: "gated approval", columns: 70, rows: 24, context: "gate"},
		{name: "external editor", columns: 70, rows: 24, context: "editor"},
		{name: "running turn", columns: 70, rows: 24, context: "running"},
	} {
		name := fmt.Sprintf("%s / %d columns", scenario.name, scenario.columns)
		passes[name] = func() string {
			self, _, inputLine, history, drawn := undoFixtureAtWidth(t, scenario.columns)
			if scenario.context != "running" {
				self.finish()
			}
			reference := shortcutReference(self)
			drawn.Reset()
			self.screen = output.NewTerminalOfSize(drawn, scenario.columns, scenario.rows)
			switch scenario.context {
			case "search":
				self.handleKeypressAndShowInput(inputLine, history, undoKey('r'))
			case "mode":
				self.handleKeypressAndShowInput(inputLine, history, undoKey('x'))
			case "question":
				self.question.request = &question.Request{Question: question.Confirmation{Label: "Continue?"}.Question()}
			case "gate":
				self.question.request = &question.Request{Question: fetchApproval.question("https://example.com")}
			case "editor":
				self.externalEdit.isAwaited = true
			}
			self.handleKeypressAndShowInput(inputLine, history, shortcutHelpKey())
			if !self.layers.HandlesKeys() || shortcutReference(self) != reference {
				t.Fatalf("%s changed the keyboard reference", name)
			}
			switch scenario.context {
			case "end":
				self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.End})
			case "down":
				self.handleKeypressAndShowInput(inputLine, history, key.Key{Code: key.Down})
			}
			result := drawn.String()
			if scenario.context == "running" {
				self.finish()
			}
			return result
		}
		screens[name] = func() string { return shown(t, passes[name](), scenario.columns) }
	}
	compareWithGolden(t, "shortcut-help", ".ansi", passes)
	compareWithGolden(t, "shortcut-help", ".screen", screens)
}

func TestShortcutHelpThroughTheBinaryAcceptsBothSlashAndQuestionMark(t *testing.T) {
	rig := newInteractiveRig(t)
	conversation := rig.start("--yolo", "-m", "opencode-go/fake")
	conversation.waitFor(readyBanner)
	conversation.typeAndSettle("keep this draft")
	for _, sequence := range []string{"\x1f", "\x1b[47;5u", "\x1b[63;5u", "\x1b[47;6u"} {
		before := conversation.Count(tr.ShortcutHelpTitle)
		conversation.typeText(sequence)
		conversation.waitForCount(tr.ShortcutHelpTitle, before+1)
		conversation.requireShown(tr.KeyboardShortcuts(true, "")[0].Heading)
		conversation.typeAndSettle(pressEnter + "\x1f")
		conversation.requireShown("keep this draft")
	}
	if sessions := rig.storedSessions(); len(sessions) != 0 {
		t.Fatal("opening shortcut help or pressing enter sent the draft")
	}
	conversation.typeText(clearInput)
	conversation.quit()
}

func TestShortcutHelpBreaksTheEmptyEnterSequence(t *testing.T) {
	self, _, inputLine, history, _ := undoFixture(t)
	self.finish()
	inputLine.TakeTimeFrom(func() time.Time { return time.Unix(100, 0) })
	inputLine.Apply(key.Key{Code: key.Enter}, false)
	self.handleKeypressAndShowInput(inputLine, history, shortcutHelpKey())
	self.handleKeypressAndShowInput(inputLine, history, undoKey('c'))
	if action := inputLine.Apply(key.Key{Code: key.Enter}, false); action != edit.DrawInput {
		t.Fatalf("shortcut help preserved an old empty enter: %v", action)
	}
}
