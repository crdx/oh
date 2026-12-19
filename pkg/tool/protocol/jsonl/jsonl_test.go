package jsonl_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/tool/protocol/jsonl"
	"crdx.org/oh/pkg/tool/protocol/jsonl/jsonltest"
)

func TestACallCarriesItsArguments(t *testing.T) {
	var arguments struct {
		Name   string   `json:"name"`
		Count  int      `json:"count"`
		IsDry  bool     `json:"dry_run"`
		Tags   []string `json:"tag"`
		Absent *string  `json:"absent"`
	}
	result := jsonltest.Run(t.Context(), func(_ context.Context, call *jsonl.Call) (string, error) {
		return "done", call.Arguments(&arguments)
	}, jsonltest.Call{Arguments: map[string]any{"name": "live", "count": 3, "dry_run": true, "tag": []string{"a", "b"}}})
	if result.Failure != nil || !result.IsFinished || result.Text != "done" || result.Outcome.Failure != "" {
		t.Fatalf("got %+v", result)
	}
	if arguments.Name != "live" || arguments.Count != 3 || !arguments.IsDry ||
		!reflect.DeepEqual(arguments.Tags, []string{"a", "b"}) || arguments.Absent != nil {
		t.Errorf("got arguments %+v", arguments)
	}
}

func TestAFailureFinishesWithItsError(t *testing.T) {
	result := jsonltest.Run(t.Context(), func(context.Context, *jsonl.Call) (string, error) {
		return "checked", errors.New("patch does not apply")
	}, jsonltest.Call{})
	if !result.IsFinished || result.Text != "checked" || result.Outcome.Failure != "patch does not apply" {
		t.Errorf("got %+v", result)
	}
}

func TestAnApprovedAskCarriesOn(t *testing.T) {
	result := jsonltest.Run(t.Context(), func(ctx context.Context, call *jsonl.Call) (string, error) {
		if err := call.Ask(ctx, "Commit?", "f | 2 +-"); err != nil {
			return "", err
		}
		return "committed", nil
	}, jsonltest.Call{Answer: jsonltest.Approve})
	want := []jsonl.Form{{Title: "Commit?", Fields: []jsonl.Field{{Kind: jsonl.FieldText, Value: "f | 2 +-"}}}}
	if result.Text != "committed" || result.Refusal != nil || !reflect.DeepEqual(result.Forms, want) {
		t.Errorf("got %+v", result)
	}
}

func TestAFormReturnsWhatTheUserEdited(t *testing.T) {
	form := jsonl.Form{
		Title: "Commit onto main?",
		Fields: []jsonl.Field{
			{Name: "subject", Kind: jsonl.FieldInput, Label: "Subject", Value: "Drop krea"},
			{Name: "body", Kind: jsonl.FieldEditor, Label: "Body", Value: "Remove the tool."},
			{Kind: jsonl.FieldText, Value: " krea | 61 ---"},
		},
	}
	var values map[string]string
	result := jsonltest.Run(t.Context(), func(ctx context.Context, call *jsonl.Call) (string, error) {
		var err error
		values, err = call.Form(ctx, form)
		return values["subject"], err
	}, jsonltest.Call{Answer: jsonltest.Edit(map[string]string{"subject": "Drop the krea tool"})})
	want := map[string]string{"subject": "Drop the krea tool", "body": "Remove the tool."}
	if result.Text != "Drop the krea tool" || !reflect.DeepEqual(values, want) || !reflect.DeepEqual(result.Forms, []jsonl.Form{form}) {
		t.Errorf("got %+v and values %v", result, values)
	}
}

func TestAnApprovedCallGetsTheFormsOwnValues(t *testing.T) {
	result := jsonltest.Run(t.Context(), func(ctx context.Context, call *jsonl.Call) (string, error) {
		values, err := call.Form(ctx, jsonl.Form{Title: "Commit?", Fields: []jsonl.Field{
			{Name: "subject", Kind: jsonl.FieldInput, Value: "Drop krea"},
		}})
		return values["subject"], err
	}, jsonltest.Call{IsApproved: true})
	if result.Text != "Drop krea" || len(result.Forms) != 0 {
		t.Errorf("got %+v", result)
	}
}

func TestARefusalEndsTheCall(t *testing.T) {
	var askError error
	result := jsonltest.Run(t.Context(), func(ctx context.Context, call *jsonl.Call) (string, error) {
		askError = call.Ask(ctx, "Commit?", "")
		return "", askError
	}, jsonltest.Call{Answer: jsonltest.Refuse("denied")})
	if result.Refusal == nil || result.Refusal.Error() != "denied" {
		t.Errorf("got refusal %v", result.Refusal)
	}
	if askError == nil {
		t.Error("the tool's ask succeeded after a refusal")
	}
}

func TestACallApprovedBeforeItStartsIsNotAskedAgain(t *testing.T) {
	result := jsonltest.Run(t.Context(), func(ctx context.Context, call *jsonl.Call) (string, error) {
		return "committed", call.Ask(ctx, "Commit?", "")
	}, jsonltest.Call{IsApproved: true, Answer: jsonltest.Refuse("asked twice")})
	if result.Text != "committed" || result.Refusal != nil || len(result.Forms) != 0 {
		t.Errorf("got %+v", result)
	}
}

func TestAnAskWithNobodyToAnswerIsRefused(t *testing.T) {
	result := jsonltest.Run(t.Context(), func(ctx context.Context, call *jsonl.Call) (string, error) {
		return "", call.Ask(ctx, "Commit?", "")
	}, jsonltest.Call{})
	if result.Refusal == nil || result.Refusal.Error() != "nobody to ask" {
		t.Errorf("got %+v", result)
	}
}

func TestAnUnknownRequestGetsAnError(t *testing.T) {
	result := jsonltest.Run(t.Context(), func(ctx context.Context, call *jsonl.Call) (string, error) {
		_, err := call.Request(ctx, "choose", map[string]any{"choices": []string{"red"}})
		if err == nil || err.Error() != `"choose" not supported` {
			t.Errorf("got %v", err)
		}
		return "fell back", nil
	}, jsonltest.Call{})
	if result.Text != "fell back" {
		t.Errorf("got %+v", result)
	}
}

func TestAClosedInputCancelsTheCall(t *testing.T) {
	input := strings.NewReader(`{"type":"start","arguments":{}}` + "\n")
	var output strings.Builder
	err := jsonl.Serve(t.Context(), input, &output, func(ctx context.Context, _ *jsonl.Call) (string, error) {
		select {
		case <-ctx.Done():
			return "", errors.New("stopped")
		case <-time.After(5 * time.Second):
			return "not stopped", nil
		}
	})
	if err != nil || !strings.Contains(output.String(), `"error":"stopped"`) {
		t.Errorf("got %q, %v", output.String(), err)
	}
}

func TestTheFirstMessageMustBeAStart(t *testing.T) {
	handler := func(context.Context, *jsonl.Call) (string, error) { return "", nil }
	for input, want := range map[string]string{
		"":                        "nothing sent",
		`{"type":"reply"}` + "\n": `first message must be a start, not "reply"`,
		"text\n":                  "unreadable message: text",
	} {
		err := jsonl.Serve(t.Context(), strings.NewReader(input), &strings.Builder{}, handler)
		if err == nil || err.Error() != want {
			t.Errorf("Serve(%q) = %v, want %q", input, err, want)
		}
	}
}

func TestAHostRefusesALineThatIsNotAMessage(t *testing.T) {
	var sent strings.Builder
	conversation, err := jsonl.Host{}.Begin(&sent, nil)
	if err != nil {
		t.Fatal(err)
	}
	outcome := conversation.Follow(t.Context(), strings.NewReader("debugging\n"+`{"type":"finish","text":"late"}`+"\n"))
	if outcome.Violation == nil || outcome.Violation.Error() != "stdout line is not a message: debugging" || outcome.IsFinished {
		t.Errorf("got %+v", outcome)
	}
	if sent.String() != `{"arguments":{},"type":"start"}`+"\n" {
		t.Errorf("sent %q", sent.String())
	}
}

func TestAHostKeepsTheFirstFinishAndIgnoresUnknownNotices(t *testing.T) {
	conversation, err := jsonl.Host{}.Begin(&strings.Builder{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	outcome := conversation.Follow(t.Context(), strings.NewReader(
		`{"type":"later","anything":1}`+"\n"+`{"type":"finish","text":"first"}`+"\n"+`{"type":"finish","text":"second"}`+"\n",
	))
	if outcome.Violation != nil || outcome.Text != "first" {
		t.Errorf("got %+v", outcome)
	}
}

func TestDecodeTakesOnlyAnObject(t *testing.T) {
	for _, line := range []string{"", "[1]", `"text"`, "{"} {
		if _, err := jsonl.Decode([]byte(line)); err == nil {
			t.Errorf("decoded %q", line)
		}
	}
	message, err := jsonl.Decode([]byte(`{"type":"form","id":"7","later":{"key":true}}`))
	if err != nil || message.Type() != "form" || message.ID() != "7" {
		t.Errorf("got %v, %v", message, err)
	}
}
