package protocol_test

import (
	"errors"
	"fmt"
	"slices"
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
	outcome := protocol.Follow(strings.NewReader("debugging\n"+`{"type":"goodbye","text":"late"}`+"\n"), nil)
	if outcome.Violation == nil || outcome.Violation.Error() != "stdout line is not a message: debugging" || outcome.IsFinished {
		t.Errorf("got %+v", outcome)
	}
}

func TestAHostQuotesOnlyTheStartOfALongLine(t *testing.T) {
	for line, quoted := range map[string]string{
		strings.Repeat("x", 200):       strings.Repeat("x", 64),
		"a" + strings.Repeat("é", 100): "a" + strings.Repeat("é", 31),
	} {
		outcome := protocol.Follow(strings.NewReader(line+"\n"), nil)
		want := fmt.Sprintf(protocol.NotAMessage, quoted+protocol.Ellipsis)
		if outcome.Violation == nil || outcome.Violation.Error() != want {
			t.Errorf("got %v, want %q", outcome.Violation, want)
		}
	}
}

func TestAHostKeepsTheFirstFinishAndIgnoresWhatItDoesNotKnow(t *testing.T) {
	outcome := protocol.Follow(strings.NewReader(
		`{"type":"later","anything":1}`+"\n"+`{"type":"goodbye","text":"first","later":{"any":true}}`+"\n"+`{"type":"goodbye","text":"second"}`+"\n",
	), nil)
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
	if err != nil || message.Type() != "goodbye" {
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
	var drawn []protocol.Frame
	outcome := protocol.Follow(strings.NewReader(
		`{"type":"frame","text":"(o.o)"}`+"\n"+`{"type":"frame","title":"Cat","text":"/\\_/\\\n(o.o)"}`+"\n"+`{"type":"goodbye","text":"drew"}`+"\n",
	), func(frame protocol.Frame) error {
		drawn = append(drawn, frame)
		return nil
	})
	if outcome.Violation != nil || outcome.Text != "drew" {
		t.Errorf("got %+v", outcome)
	}
	if !slices.Equal(drawn, []protocol.Frame{{Text: "(o.o)"}, {Title: "Cat", Text: "/\\_/\\\n(o.o)"}}) {
		t.Errorf("drew %q", drawn)
	}
}

func TestAFrameTheHostCannotDrawEndsTheCall(t *testing.T) {
	refusal := errors.New("row 1 is too wide")
	tests := map[string]struct {
		line string
		draw func(protocol.Frame) error
		want string
	}{
		"no room":      {`{"type":"frame","text":"x"}`, nil, protocol.NoRoomForFrames},
		"no text":      {`{"type":"frame"}`, func(protocol.Frame) error { return nil }, "frame: no text"},
		"not a string": {`{"type":"frame","text":["x"]}`, func(protocol.Frame) error { return nil }, "frame: json: cannot unmarshal array"},
		"refused":      {`{"type":"frame","text":"xx"}`, func(protocol.Frame) error { return refusal }, "row 1 is too wide"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			outcome := protocol.Follow(strings.NewReader(test.line+"\n"+`{"type":"goodbye","text":"late"}`+"\n"), test.draw)
			if outcome.Violation == nil || !strings.HasPrefix(outcome.Violation.Error(), test.want) || outcome.IsFinished {
				t.Errorf("got %+v, want %q", outcome, test.want)
			}
		})
	}
}
