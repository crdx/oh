package protocol_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"crdx.org/oh/pkg/tool/protocol"
)

func TestAHostOpensWithTheArguments(t *testing.T) {
	var sent strings.Builder
	if err := protocol.SendHello(&sent, protocol.Hello{Arguments: map[string]any{"city": "York"}}); err != nil {
		t.Fatal(err)
	}
	if sent.String() != `{"arguments":{"city":"York"},"type":"hello"}`+"\n" {
		t.Errorf("sent %q", sent.String())
	}
	sent.Reset()
	if err := protocol.SendHello(&sent, protocol.Hello{}); err != nil || sent.String() != `{"arguments":{},"type":"hello"}`+"\n" {
		t.Errorf("sent %q, %v", sent.String(), err)
	}
}

func TestAHostRefusesALineThatIsNotAMessage(t *testing.T) {
	outcome := protocol.Follow(strings.NewReader("debugging\n"+`{"type":"goodbye","text":"late"}`+"\n"), nil, protocol.Host{})
	if outcome.Violation == nil || outcome.Violation.Error() != "stdout line is not a message: debugging" || outcome.IsFinished {
		t.Errorf("got %+v", outcome)
	}
}

func TestAHostQuotesOnlyTheStartOfALongLine(t *testing.T) {
	for line, quoted := range map[string]string{
		strings.Repeat("x", 200):       strings.Repeat("x", 64),
		"a" + strings.Repeat("é", 100): "a" + strings.Repeat("é", 31),
	} {
		outcome := protocol.Follow(strings.NewReader(line+"\n"), nil, protocol.Host{})
		want := fmt.Sprintf(protocol.NotAMessage, quoted+protocol.Ellipsis)
		if outcome.Violation == nil || outcome.Violation.Error() != want {
			t.Errorf("got %v, want %q", outcome.Violation, want)
		}
	}
}

func TestAHostKeepsTheFirstFinishAndIgnoresWhatItDoesNotKnow(t *testing.T) {
	outcome := protocol.Follow(strings.NewReader(
		`{"type":"later","anything":1}`+"\n"+`{"type":"goodbye","text":"first","later":{"any":true}}`+"\n"+`{"type":"goodbye","text":"second"}`+"\n",
	), nil, protocol.Host{})
	if outcome.Violation != nil || outcome.Text != "first" {
		t.Errorf("got %+v", outcome)
	}
}

func TestDecodeTakesOnlyAnObject(t *testing.T) {
	for _, line := range []string{"", "[1]", `"text"`, "{"} {
		if _, err := protocol.Decode([]byte(line)); err == nil {
			t.Errorf("decoded %q", line)
		}
	}
	message, err := protocol.Decode([]byte(`{"type":"goodbye","later":{"key":true}}`))
	if err != nil || message.GetType() != "goodbye" {
		t.Errorf("got %v, %v", message, err)
	}
}

func TestAHostWithRoomForFramesOpensWithItsSize(t *testing.T) {
	var sent strings.Builder
	if err := protocol.SendHello(&sent, protocol.Hello{Width: 77, Height: 22}); err != nil {
		t.Fatal(err)
	}
	if sent.String() != `{"arguments":{},"height":22,"type":"hello","width":77}`+"\n" {
		t.Errorf("sent %q", sent.String())
	}
}

func TestAHostHandsOnEachFrame(t *testing.T) {
	var drawn []protocol.Picture
	outcome := protocol.Follow(strings.NewReader(
		`{"type":"frame","text":"(o.o)"}`+"\n"+`{"type":"frame","title":"Cat","text":"/\\_/\\\n(o.o)"}`+"\n"+
			`{"type":"animation","title":"Dog","frames":["a","b"],"interval":250}`+"\n"+`{"type":"goodbye","text":"drew"}`+"\n",
	), nil, protocol.Host{Draw: func(picture protocol.Picture) error {
		drawn = append(drawn, picture)
		return nil
	}})
	if outcome.Violation != nil || outcome.Text != "drew" {
		t.Errorf("got %+v", outcome)
	}
	want := []protocol.Picture{
		{Frames: []string{"(o.o)"}},
		{Title: "Cat", Frames: []string{"/\\_/\\\n(o.o)"}},
		{Title: "Dog", Frames: []string{"a", "b"}, Interval: 250},
	}
	if !reflect.DeepEqual(drawn, want) {
		t.Errorf("drew %+v", drawn)
	}
}

func TestAFrameTheHostCannotDrawEndsTheCall(t *testing.T) {
	refusal := errors.New("row 1 is too wide")
	tests := map[string]struct {
		line string
		draw func(protocol.Picture) error
		want string
	}{
		"no room":      {`{"type":"frame","text":"x"}`, nil, protocol.NoRoomForFrames},
		"no text":      {`{"type":"frame"}`, func(protocol.Picture) error { return nil }, "frame: no text"},
		"not a string": {`{"type":"frame","text":["x"]}`, func(protocol.Picture) error { return nil }, "frame: json: cannot unmarshal array"},
		"refused":      {`{"type":"frame","text":"xx"}`, func(protocol.Picture) error { return refusal }, "row 1 is too wide"},
		"no frames":    {`{"type":"animation","interval":250}`, func(protocol.Picture) error { return nil }, "animation: no frames"},
		"no interval":  {`{"type":"animation","frames":["a"]}`, func(protocol.Picture) error { return nil }, "animation: no interval"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			outcome := protocol.Follow(strings.NewReader(test.line+"\n"+`{"type":"goodbye","text":"late"}`+"\n"), nil, protocol.Host{Draw: test.draw})
			if outcome.Violation == nil || !strings.HasPrefix(outcome.Violation.Error(), test.want) || outcome.IsFinished {
				t.Errorf("got %+v, want %q", outcome, test.want)
			}
		})
	}
}

func TestAnApprovalIsAnsweredWithTheValuesItCameBackWith(t *testing.T) {
	var asked []protocol.Approval
	var replied strings.Builder
	outcome := protocol.Follow(strings.NewReader(
		`{"type":"approval","question":"Post it?","text":"To everyone","fields":[{"name":"channel","value":"general"},{"name":"message","value":"hello","editable":true,"markdown":true}]}`+"\n"+
			`{"type":"approval","question":"Sure?"}`+"\n"+`{"type":"goodbye","text":"posted"}`+"\n",
	), &replied, protocol.Host{Approve: func(request protocol.Approval) (map[string]string, error) {
		asked = append(asked, request)
		values := map[string]string{}
		for _, field := range request.Fields {
			values[field.Name] = strings.ToUpper(field.Value)
		}
		return values, nil
	}})
	if outcome.Violation != nil || outcome.Refusal != nil || outcome.Text != "posted" {
		t.Errorf("got %+v", outcome)
	}
	want := []protocol.Approval{
		{Question: "Post it?", Text: "To everyone", Fields: []protocol.Field{
			{Name: "channel", Value: "general"},
			{Name: "message", Value: "hello", IsEditable: true, IsMarkdown: true},
		}},
		{Question: "Sure?"},
	}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %+v, want %+v", asked, want)
	}
	if got := replied.String(); got != `{"type":"approval","values":{"channel":"GENERAL","message":"HELLO"}}`+"\n"+`{"type":"approval","values":{}}`+"\n" {
		t.Errorf("replied %s", got)
	}
}

func TestARefusedApprovalEndsTheCallWithoutAReply(t *testing.T) {
	refusal := errors.New("the user said no")
	for name, test := range map[string]struct {
		approve func(protocol.Approval) (map[string]string, error)
		want    string
	}{
		"refused":       {func(protocol.Approval) (map[string]string, error) { return nil, refusal }, refusal.Error()},
		"nobody to ask": {nil, protocol.NobodyToAsk},
	} {
		t.Run(name, func(t *testing.T) {
			var replied strings.Builder
			outcome := protocol.Follow(strings.NewReader(
				`{"type":"approval","question":"Post it?"}`+"\n"+`{"type":"goodbye","text":"posted anyway"}`+"\n",
			), &replied, protocol.Host{Approve: test.approve})
			if outcome.Refusal == nil || outcome.Refusal.Error() != test.want || outcome.IsFinished || replied.String() != "" {
				t.Errorf("got %+v after replying %q", outcome, replied.String())
			}
		})
	}
}

func TestAnApprovalThatCannotBeReadEndsTheCall(t *testing.T) {
	for line, want := range map[string]string{
		`{"type":"approval"}`: "approval: no question",
		`{"type":"approval","question":"Post it?","fields":{"message":"hello"}}`:                     "approval: json: cannot unmarshal",
		`{"type":"approval","question":"Post it?","fields":[{"value":"hello"}]}`:                     "approval: a field has no name",
		`{"type":"approval","question":"Post it?","fields":[{"name":"message"},{"name":"message"}]}`: "approval: message is repeated",
	} {
		outcome := protocol.Follow(strings.NewReader(line+"\n"), nil, protocol.Host{
			Approve: func(protocol.Approval) (map[string]string, error) {
				t.Errorf("asked about %s", line)
				return map[string]string{}, nil
			},
		})
		if outcome.Violation == nil || !strings.HasPrefix(outcome.Violation.Error(), want) {
			t.Errorf("got %+v, want %q", outcome, want)
		}
	}
}
