package umwelt

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/editor"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

const (
	repliedAnswer = "First paragraph.\n\nSecond paragraph."
	quotedAnswer  = "> First paragraph.\n>\n> Second paragraph.\n\n"
)

func (self *editingRig) withReplyCommand() {
	self.t.Helper()

	self.app.recordedEvents = append(self.app.recordedEvents, agent.Event{Kind: agent.ModelMessageEvent, Text: repliedAnswer})
	self.withReplyCommands()
}

func (self *editingRig) withReplyCommands() {
	self.t.Helper()

	systemCommands, err := commands.New(commands.Options{
		Workspace:     work.At(self.t.TempDir()),
		ReplyInEditor: self.app.replyInEditor,
		Session:       commands.Session{GetLastMessage: self.app.getLastMessage},
	})
	if err != nil {
		self.t.Fatal(err)
	}
	self.app.commands = fixtureRegistry(self.t, systemCommands)
}

func (self *editingRig) answer() {
	self.t.Helper()

	self.app.agent = agent.New("", answeringProvider{answer: goldenAnswer}, nil)
	self.app.start("which should we do")
	self.app.waitForCurrentTurn()
	self.app.show(self.input)
}

var ctrlDot = key.Key{Code: key.Rune, Value: '.', Mod: key.Ctrl}

func (self *editingRig) reply() editorStart {
	self.t.Helper()

	self.typeText("/reply")
	self.press(key.Key{Code: key.Enter})
	return self.held.awaitStart(self.t)
}

func TestAReplyOpensTheQuotedAnswerWithTheCursorBeneathIt(t *testing.T) {
	for name, command := range map[string]editor.Command{
		"a terminal editor":  terminalEditor,
		"a graphical editor": graphicalEditor,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newEditingRig(t, command, "")
			rig.withReplyCommand()

			start := rig.reply()

			content, err := os.ReadFile(start.paths[0])
			if err != nil {
				t.Fatal(err)
			}
			if string(content) != quotedAnswer {
				t.Errorf("the editor was handed %q, want %q", content, quotedAnswer)
			}
			if want := (editor.Position{Line: 5, Column: 1, ByteColumn: 1}); start.launch.Position != want {
				t.Errorf("got %+v, want the empty line beneath the quote", start.launch.Position)
			}
			if got := rig.input.GetText(); got != "" {
				t.Errorf("got the input %q while the reply was out being edited", got)
			}

			reply := "> First paragraph.\n\nAgreed.\n\n> Second paragraph.\n\nNot so sure.\n"
			rig.writeDraft(start, reply)
			rig.finish(nil)

			if got := rig.input.GetText(); got != strings.TrimRight(reply, "\n") {
				t.Errorf("got the input %q, want the reply", got)
			}
			rig.requireDraftGone(start)
		})
	}
}

func TestAReplyLeftUntouchedLeavesTheInputEmpty(t *testing.T) {
	rig := newEditingRig(t, terminalEditor, "")
	rig.withReplyCommand()

	start := rig.reply()
	rig.writeDraft(start, strings.TrimRight(quotedAnswer, "\n")+"\n")
	rig.finish(nil)

	if got := rig.input.GetText(); got != "" {
		t.Errorf("got the input %q, want nothing for a reply nobody wrote", got)
	}
	rig.requireDraftGone(start)
}

func TestAReplyAbandonedInATerminalEditorLeavesTheInputEmpty(t *testing.T) {
	rig := newEditingRig(t, terminalEditor, "")
	rig.withReplyCommand()

	start := rig.reply()
	rig.writeDraft(start, "half a reply")
	rig.finish(errEditorExitedBad)

	if got := rig.input.GetText(); got != "" {
		t.Errorf("got the input %q, want nothing from an editor that failed", got)
	}
	rig.requireDraftGone(start)
}

func TestAReplyIsRefusedWithoutAnInteractiveTerminal(t *testing.T) {
	rig := newEditingRig(t, graphicalEditor, "")
	rig.handover.isHeld = false

	if err := rig.app.replyInEditor(quotedAnswer); err == nil || err.Error() != "replying needs the interactive terminal" {
		t.Errorf("got error %v, want the terminal named", err)
	}
}

func TestAReplyIsRefusedWhileAnEditorIsOpen(t *testing.T) {
	rig := newEditingRig(t, graphicalEditor, "draft")
	rig.withReplyCommand()

	rig.press(ctrlG)
	start := rig.held.awaitStart(t)

	if err := rig.app.replyInEditor(quotedAnswer); !errors.Is(err, errEditorUnderway) {
		t.Errorf("got error %v, want the open editor named", err)
	}
	rig.finish(nil)
	rig.requireDraftGone(start)
}

func TestAReplyIsRefusedWhenNoAnswerHasArrived(t *testing.T) {
	rig := newEditingRig(t, terminalEditor, "")
	rig.withReplyCommand()
	rig.app.recordedEvents = nil

	rig.typeText("/reply")
	rig.press(key.Key{Code: key.Enter})

	shown := style.Strip(strings.Join(rig.app.feedback.Render(replayColumns, rig.app.getNow()), "\n"))
	if !strings.Contains(shown, "/reply: No model message has been received yet") {
		t.Errorf("got status %q, want the missing answer named", shown)
	}
	if got := rig.input.GetText(); got != "/reply" {
		t.Errorf("got the input %q, want the command kept", got)
	}
}

const goldenAnswer = "Two options stand out.\n\n" +
	"- Keep the cache, which costs memory but saves a rebuild every time the session resumes after a long gap.\n" +
	"- Drop it.\n\n" +
	"```go\nreturn nil\n```\n\n" +
	"Which do you prefer?"

func TestGoldenReplyingToTheLastAnswer(t *testing.T) {
	reply := func(command editor.Command, columns int, write func(*editingRig, editorStart), failure error) func() string {
		return func() string {
			rig := newEditingRigOfWidth(t, command, "", columns)
			rig.withReplyCommands()
			rig.answer()
			rig.typeText("/reply")
			rig.press(key.Key{Code: key.Enter})
			start := rig.held.awaitStart(t)
			if command[0] == terminalEditor[0] {
				rig.drawn.WriteString(terminalEditorScreen)
			}
			write(rig, start)
			rig.finish(failure)
			return rig.drawn.String()
		}
	}
	writeAnswer := func(rig *editingRig, start editorStart) {
		rig.writeDraft(start, strings.Replace(quoteOf(t, start), "> - Drop it.\n", "> - Drop it.\n\nDrop it, the memory matters more.\n\n", 1)+"Thanks.\n")
	}
	leaveUntouched := func(*editingRig, editorStart) {}
	pressReply := func(draft string) func() string {
		return func() string {
			rig := newEditingRig(t, terminalEditor, draft)
			rig.withReplyCommands()
			rig.answer()
			rig.press(ctrlDot)
			start := rig.held.awaitStart(t)
			rig.drawn.WriteString(terminalEditorScreen)
			rig.writeDraft(start, strings.Replace(quoteOf(t, start), "> Which do you prefer?\n", "> Which do you prefer?\n\nThe second.\n", 1))
			rig.finish(nil)
			return rig.drawn.String()
		}
	}
	awaitReply := func(columns int) func() string {
		return func() string {
			rig := newEditingRigOfWidth(t, graphicalEditor, "", columns)
			rig.withReplyCommands()
			rig.answer()
			rig.typeText("/reply")
			rig.press(key.Key{Code: key.Enter})
			rig.held.awaitStart(t)
			drawn := rig.drawn.String()
			rig.app.endEditing()
			return drawn
		}
	}

	passes := map[string]func() string{
		"a terminal editor takes the reply":                    reply(terminalEditor, replayColumns, writeAnswer, nil),
		"a terminal editor takes the reply on a narrow screen": reply(terminalEditor, narrowColumns, writeAnswer, nil),
		"a terminal editor leaves the reply untouched":         reply(terminalEditor, replayColumns, leaveUntouched, nil),
		"a terminal editor that fails drops the reply":         reply(terminalEditor, replayColumns, writeAnswer, errors.New("vim: exit status 1")),
		"a graphical editor takes the reply":                   reply(graphicalEditor, replayColumns, writeAnswer, nil),
		"a graphical editor leaves the reply untouched":        reply(graphicalEditor, replayColumns, leaveUntouched, nil),
		"a graphical editor is awaited":                        awaitReply(replayColumns),
		"a graphical editor is awaited on a narrow screen":     awaitReply(narrowColumns),
		"a graphical editor is abandoned": func() string {
			rig := newEditingRig(t, graphicalEditor, "")
			rig.withReplyCommands()
			rig.answer()
			rig.typeText("/reply")
			rig.press(key.Key{Code: key.Enter})
			start := rig.held.awaitStart(t)
			rig.writeDraft(start, "half a reply")
			rig.press(key.Key{Code: key.Escape})
			endHeldEditor(t, rig.app, rig.input)
			return rig.drawn.String()
		},
		"nothing has been answered yet": func() string {
			rig := newEditingRig(t, terminalEditor, "")
			rig.withReplyCommands()
			rig.typeText("/reply")
			rig.press(key.Key{Code: key.Enter})
			return rig.drawn.String()
		},
		"no editor can be found": func() string {
			t.Setenv("PATH", t.TempDir())
			t.Setenv("VISUAL", "")
			t.Setenv("EDITOR", "")
			t.Setenv("DISPLAY", "")
			t.Setenv("WAYLAND_DISPLAY", "")
			rig := newEditingRig(t, nil, "")
			rig.withReplyCommands()
			rig.answer()
			rig.typeText("/reply")
			rig.press(key.Key{Code: key.Enter})
			return rig.drawn.String()
		},
		"no terminal can be handed over": func() string {
			rig := newEditingRig(t, graphicalEditor, "")
			rig.handover.isHeld = false
			rig.withReplyCommands()
			rig.answer()
			rig.typeText("/reply")
			rig.press(key.Key{Code: key.Enter})
			return rig.drawn.String()
		},
		"ctrl+. takes the reply":                     pressReply(""),
		"ctrl+. carries the draft beneath the quote": pressReply("my own draft"),
		"ctrl+. with nothing answered yet": func() string {
			rig := newEditingRig(t, terminalEditor, "my own draft")
			rig.withReplyCommands()
			rig.press(ctrlDot)
			return rig.drawn.String()
		},
	}

	compareWithGolden(t, "editing-reply", ".ansi", passes)
	compareWithGolden(t, "editing-reply", ".screen", showPasses(t, passes))
}

func quoteOf(t *testing.T, start editorStart) string {
	t.Helper()

	content, err := os.ReadFile(start.paths[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestControlDotRepliesAsTheCommandDoes(t *testing.T) {
	rig := newEditingRig(t, terminalEditor, "")
	rig.withReplyCommand()

	rig.press(ctrlDot)
	start := rig.held.awaitStart(t)

	if content := quoteOf(t, start); content != quotedAnswer {
		t.Errorf("the editor was handed %q, want %q", content, quotedAnswer)
	}
	if want := (editor.Position{Line: 5, Column: 1, ByteColumn: 1}); start.launch.Position != want {
		t.Errorf("got %+v, want the empty line beneath the quote", start.launch.Position)
	}
	rig.writeDraft(start, quotedAnswer+"Agreed.\n")
	rig.finish(nil)

	if got := rig.input.GetText(); got != quotedAnswer+"Agreed." {
		t.Errorf("got the input %q, want the reply", got)
	}
	rig.requireDraftGone(start)
}

func TestControlDotCarriesTheDraftBeneathTheQuoteWithItsCursor(t *testing.T) {
	rig := newEditingRig(t, terminalEditor, "half a thought")
	rig.withReplyCommand()
	rig.press(key.Key{Code: key.Left})
	rig.press(key.Key{Code: key.Left})

	rig.press(ctrlDot)
	start := rig.held.awaitStart(t)

	if content := quoteOf(t, start); content != quotedAnswer+"half a thought" {
		t.Errorf("the editor was handed %q, want the quote above the draft", content)
	}
	if want := (editor.Position{Line: 5, Column: 13, ByteColumn: 13}); start.launch.Position != want {
		t.Errorf("got %+v, want the draft's own cursor", start.launch.Position)
	}
	rig.finish(nil)

	if got := rig.input.GetText(); got != "half a thought" {
		t.Errorf("got the input %q, want the draft kept for a reply nobody wrote", got)
	}
	rig.typeText("X")
	if got := rig.input.GetText(); got != "half a thougXht" {
		t.Errorf("got the input %q, want the cursor where it stood", got)
	}
	rig.requireDraftGone(start)
}

func TestControlDotSaysWhyItCannotReply(t *testing.T) {
	for name, test := range map[string]struct {
		prepare func(*editingRig)
		want    string
	}{
		"nothing answered": {
			prepare: func(rig *editingRig) { rig.app.recordedEvents = nil },
			want:    fmt.Sprintf(tr.ReplyFailure, "no model message has been received yet"),
		},
		"no terminal": {
			prepare: func(rig *editingRig) { rig.handover.isHeld = false },
			want:    fmt.Sprintf(tr.ReplyFailure, "replying needs the interactive terminal"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newEditingRig(t, terminalEditor, "draft")
			rig.withReplyCommand()
			test.prepare(rig)

			rig.press(ctrlDot)

			shown := style.Strip(strings.Join(rig.app.feedback.Render(replayColumns, rig.app.getNow()), "\n"))
			if !strings.Contains(strings.Join(strings.Fields(shown), " "), test.want) {
				t.Errorf("got status %q, want %q", shown, test.want)
			}
			if got := rig.input.GetText(); got != "draft" {
				t.Errorf("got the input %q, want the draft kept", got)
			}
		})
	}
}
