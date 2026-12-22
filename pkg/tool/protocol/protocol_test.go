package protocol_test

import (
	"fmt"
	"strings"
	"testing"

	"crdx.org/oh/pkg/tool/protocol"
)

func TestAHostOpensWithTheArguments(t *testing.T) {
	var sent strings.Builder
	if err := protocol.SendHello(&sent, map[string]any{"city": "York"}); err != nil {
		t.Fatal(err)
	}
	if sent.String() != `{"arguments":{"city":"York"},"type":"hello"}`+"\n" {
		t.Errorf("sent %q", sent.String())
	}
	sent.Reset()
	if err := protocol.SendHello(&sent, nil); err != nil || sent.String() != `{"arguments":{},"type":"hello"}`+"\n" {
		t.Errorf("sent %q, %v", sent.String(), err)
	}
}

func TestAHostRefusesALineThatIsNotAMessage(t *testing.T) {
	outcome := protocol.Follow(strings.NewReader("debugging\n" + `{"type":"goodbye","text":"late"}` + "\n"))
	if outcome.Violation == nil || outcome.Violation.Error() != "stdout line is not a message: debugging" || outcome.IsFinished {
		t.Errorf("got %+v", outcome)
	}
}

func TestAHostQuotesOnlyTheStartOfALongLine(t *testing.T) {
	for line, quoted := range map[string]string{
		strings.Repeat("x", 200):       strings.Repeat("x", 64),
		"a" + strings.Repeat("é", 100): "a" + strings.Repeat("é", 31),
	} {
		outcome := protocol.Follow(strings.NewReader(line + "\n"))
		want := fmt.Sprintf(protocol.NotAMessage, quoted+protocol.Ellipsis)
		if outcome.Violation == nil || outcome.Violation.Error() != want {
			t.Errorf("got %v, want %q", outcome.Violation, want)
		}
	}
}

func TestAHostKeepsTheFirstFinishAndIgnoresWhatItDoesNotKnow(t *testing.T) {
	outcome := protocol.Follow(strings.NewReader(
		`{"type":"later","anything":1}` + "\n" + `{"type":"goodbye","text":"first","later":{"any":true}}` + "\n" + `{"type":"goodbye","text":"second"}` + "\n",
	))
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
