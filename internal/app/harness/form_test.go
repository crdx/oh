package harness

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

var commitForm = protocol.Form{
	Title: "Commit onto main?",
	Fields: []protocol.FormField{
		{Name: "subject", Kind: protocol.FieldInput, Label: "Subject", Value: "Drop krea"},
		{Name: "body", Kind: protocol.FieldEditor, Label: "Body", Value: "Remove the tool."},
		{Kind: protocol.FieldText, Value: " krea | 61 ---"},
	},
}

type formAnswer struct {
	values map[string]string
	err    error
}

func askForm(t *testing.T, rig *editingRig, form protocol.Form) chan formAnswer {
	t.Helper()

	broker := question.NewBroker()
	t.Cleanup(broker.Open())
	rig.app.question.broker = broker
	answers := make(chan formAnswer, 1)
	go func() {
		values, err := customToolApproval("commit").confirmForm(t.Context(), broker, form, approvalLimit)
		answers <- formAnswer{values, err}
	}()
	<-broker.Changes()
	rig.app.onQuestionChange()
	rig.app.show(rig.input)
	return answers
}

func TestAFormFieldIsEditedInPlaceAndInTheEditor(t *testing.T) {
	rig := newEditingRig(t, terminalEditor, "")
	answers := askForm(t, rig, commitForm)

	rig.press(key.Key{Code: key.Rune, Value: '\t'})
	for _, keypress := range []key.Key{{Code: key.Home}, {Code: key.Delete}, {Code: key.Delete}, {Code: key.Delete}, {Code: key.Delete}} {
		rig.press(keypress)
	}
	rig.typeText("Remove")
	rig.press(key.Key{Code: key.End})
	rig.typeText(" tool")

	rig.press(key.Key{Code: key.Rune, Value: '\t'})
	rig.press(ctrlG)
	start := rig.held.awaitStart(t)
	if content, _ := readDraft(start); content != "Remove the tool." {
		t.Errorf("the editor opened %q", content)
	}
	rig.writeDraft(start, "Remove the tool and its config.\n\nNothing uses it.\n")
	rig.finish(nil)
	rig.requireDraftGone(start)

	if text := style.Plain(strings.Join(rig.app.questionRows(80), "\n")); !strings.Contains(text, "Subject: Remove krea tool") ||
		!strings.Contains(text, "Nothing uses it.") {
		t.Errorf("the form shows\n%s", text)
	}

	rig.press(key.Key{Code: key.Enter})
	answer := <-answers
	want := map[string]string{"subject": "Remove krea tool", "body": "Remove the tool and its config.\n\nNothing uses it."}
	if answer.err != nil || !reflect.DeepEqual(answer.values, want) {
		t.Errorf("got %v, %v, want %v", answer.values, answer.err, want)
	}
}

func TestTheArrowsMoveBetweenTheChoicesUntilAFieldHasTheFocus(t *testing.T) {
	rig := newEditingRig(t, terminalEditor, "")
	answers := askForm(t, rig, commitForm)

	rig.press(key.Key{Code: key.Left})
	rig.press(key.Key{Code: key.Enter})
	if answer := <-answers; answer.err == nil {
		t.Errorf("left and enter on the choices did not refuse: %v", answer.values)
	}
}

func TestTheArrowsMoveTheCaretWhileAFieldHasTheFocus(t *testing.T) {
	rig := newEditingRig(t, terminalEditor, "")
	answers := askForm(t, rig, commitForm)

	rig.press(key.Key{Code: key.Rune, Value: '\t'})
	rig.press(key.Key{Code: key.Left})
	rig.typeText("n")
	rig.press(key.Key{Code: key.Enter})
	answer := <-answers
	if answer.err != nil || answer.values["subject"] != "Drop krena" {
		t.Errorf("got %v, %v", answer.values, answer.err)
	}
}

func TestAFormWithoutEditableFieldsAnswersAsBefore(t *testing.T) {
	rig := newEditingRig(t, terminalEditor, "")
	answers := askForm(t, rig, protocol.Form{Title: "Add to global memory?", Fields: []protocol.FormField{{Kind: protocol.FieldText, Value: "New fact"}}})

	rig.press(key.Key{Code: key.Rune, Value: '\t'})
	rig.press(key.Key{Code: key.Enter})
	answer := <-answers
	if answer.err != nil || len(answer.values) != 0 {
		t.Errorf("got %v, %v", answer.values, answer.err)
	}
}

func readDraft(start editorStart) (string, error) {
	content, err := os.ReadFile(start.paths[0])
	return strings.TrimRight(string(content), "\n"), err
}
