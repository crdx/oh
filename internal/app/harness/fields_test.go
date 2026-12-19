package harness

import (
	"maps"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

type editedApproval struct {
	values map[string]string
	err    error
}

func askWithAnEditableMessage(t *testing.T) (*App, chan editedApproval) {
	t.Helper()

	broker := question.NewBroker()
	t.Cleanup(broker.Open())
	arguments, err := (tool.Schema{
		tool.String("message", ""),
		tool.String("patch", ""),
	}).Decode(`{"message":"Drop krea","patch":"/tmp/krea.patch"}`)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan editedApproval, 1)
	go func() {
		values, err := customToolApproval("commit").confirmArguments(
			t.Context(),
			broker,
			"message",
			[]string{"message"},
			arguments,
			time.Minute,
		)
		results <- editedApproval{values, err}
	}()
	<-broker.Changes()

	self := &App{question: questionState{broker: broker}}
	self.onQuestionChange()
	return self, results
}

func typeText(self *App, text string) {
	for _, letter := range text {
		self.answerQuestion(key.Key{Code: key.Rune, Value: letter})
	}
}

func TestAnEditableFieldIsEditedInlineAndApproved(t *testing.T) {
	self, results := askWithAnEditableMessage(t)

	rows := style.Plain(strings.Join(self.questionRows(80), "\n"))
	if !strings.Contains(rows, "message: Drop krea") {
		t.Errorf("the question shows\n%s", rows)
	}

	self.answerQuestion(tabKey)
	self.answerQuestion(key.Key{Code: key.Home})
	for range len("Drop ") {
		self.answerQuestion(key.Key{Code: key.Right})
	}
	typeText(self, "the ")
	self.answerQuestion(key.Key{Code: key.End})
	typeText(self, " tool")
	self.answerQuestion(key.Key{Code: key.Backspace})
	typeText(self, "l")

	rows = style.Plain(strings.Join(self.questionRows(80), "\n"))
	if !strings.Contains(rows, "message: Drop the krea tool") {
		t.Errorf("the question shows\n%s", rows)
	}

	self.answerQuestion(tabKey)
	self.question.cursor = onceApprovalIndex
	self.answerQuestion(key.Key{Code: key.Enter})
	got := <-results
	if got.err != nil || !maps.Equal(got.values, map[string]string{"message": "Drop the krea tool"}) {
		t.Errorf("got %+v", got)
	}
}

func TestTypingInAFieldNeverPicksAChoice(t *testing.T) {
	self, results := askWithAnEditableMessage(t)

	self.answerQuestion(tabKey)
	typeText(self, "yn")
	self.answerQuestion(key.Key{Code: key.Escape})
	select {
	case got := <-results:
		t.Fatalf("a key in the field answered the question with %+v", got)
	default:
	}

	self.answerQuestion(key.Key{Code: key.Enter})
	if self.question.focus != -1 {
		t.Errorf("got focus %d after enter in the last field, want the choices", self.question.focus)
	}
	select {
	case got := <-results:
		t.Fatalf("enter in the field answered the question with %+v", got)
	default:
	}
	self.answerQuestion(key.Key{Code: key.Escape})
	if got := <-results; got.err == nil {
		t.Errorf("escape approved the call with %+v", got)
	}
}

func TestAFocusedFieldShowsItsLabelAndCaret(t *testing.T) {
	self, results := askWithAnEditableMessage(t)
	defer func() {
		for self.question.editor != nil {
			self.answerQuestion(tabKey)
		}
		self.answerQuestion(key.Key{Code: key.Escape})
		<-results
	}()

	self.answerQuestion(tabKey)
	self.answerQuestion(key.Key{Code: key.Left})
	rows := self.questionRows(80)
	var row string
	for _, candidate := range rows {
		if strings.HasPrefix(style.Plain(candidate), "message:") {
			row = candidate
		}
	}
	if !strings.Contains(row, style.Caret(style.Subject("message:"))) || !strings.Contains(row, style.Caret("a")) {
		t.Errorf("got row %q, want the label reversed and the caret on the last letter", row)
	}
	if choices := style.Plain(rows[len(rows)-1]); strings.Contains(choices, "[") {
		t.Errorf("got choices %q while a field has the focus, want none chosen", choices)
	}

	self.answerQuestion(tabKey)
	if choices := self.questionRows(80); !strings.Contains(style.Plain(choices[len(choices)-1]), "[Allow]") {
		t.Errorf("got choices %q back on the choices, want the default chosen", choices)
	}
}

func TestAFieldEditsLikeThePrompt(t *testing.T) {
	self, results := askWithAnEditableMessage(t)

	self.answerQuestion(tabKey)
	self.answerQuestion(key.Key{Code: key.Backspace, Mod: key.Ctrl})
	typeText(self, "the krea tool")
	self.answerQuestion(key.Key{Code: key.Enter, Mod: key.Shift})
	self.answerQuestion(key.Key{Code: key.Rune, Value: 'j', Mod: key.Ctrl})
	typeText(self, "Remove it.")
	self.answerQuestion(key.Key{Code: key.Up})
	self.answerQuestion(key.Key{Code: key.Up})
	self.answerQuestion(key.Key{Code: key.Home})
	typeText(self, "Not ")
	self.answerQuestion(key.Key{Code: key.Left, Mod: key.Ctrl})
	self.answerQuestion(key.Key{Code: key.Delete, Mod: key.Ctrl})

	rows := style.Plain(strings.Join(self.questionRows(80), "\n"))
	if !strings.Contains(rows, "message: Drop the krea tool\n         \n         Remove it.\n\npatch: /tmp/krea.patch") {
		t.Errorf("the question shows\n%s", rows)
	}

	self.answerQuestion(key.Key{Code: key.Rune, Value: '\t', Mod: key.Shift})
	if self.question.focus != -1 {
		t.Errorf("got focus %d after shift+tab from the only field, want the choices", self.question.focus)
	}
	self.question.cursor = onceApprovalIndex
	self.answerQuestion(key.Key{Code: key.Enter})
	got := <-results
	if want := "Drop the krea tool\n\nRemove it."; got.err != nil || got.values["message"] != want {
		t.Errorf("got %+v, want the message %q", got, want)
	}
}
