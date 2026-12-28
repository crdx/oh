package approval

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/ui/key"
)

var (
	enter     = key.Key{Code: key.Enter}
	escape    = key.Key{Code: key.Escape}
	interrupt = key.Key{Code: key.Rune, Value: 'c', Mod: key.Ctrl}
	left      = key.Key{Code: key.Left}
	right     = key.Key{Code: key.Right}
	tab       = key.Key{Code: key.Rune, Value: '\t'}
	shiftTab  = key.Key{Code: key.Rune, Value: '\t', Mod: key.Shift}
	backspace = key.Key{Code: key.Backspace}
	clearLine = key.Key{Code: key.Rune, Value: 'u', Mod: key.Ctrl}
)

type answer struct {
	values map[string]string
	err    error
}

func postRequest() protocol.Approval {
	return protocol.Approval{
		Question: "Post this message?",
		Fields: []protocol.Field{
			{Name: "channel", Value: "general"},
			{Name: "message", Value: "hello", IsEditable: true},
			{Name: "note", Value: "", IsEditable: true},
		},
	}
}

func raise(t *testing.T, prompt Prompt) (*Control, <-chan answer) {
	t.Helper()

	control := &Control{Broker: NewBroker()}
	t.Cleanup(control.Open())
	return control, raiseOn(t, control, prompt)
}

func raiseOn(t *testing.T, control *Control, prompt Prompt) <-chan answer {
	t.Helper()

	answers := make(chan answer, 1)
	go func() {
		values, err := control.Broker.AskForValues(t.Context(), askingForMinute, prompt)
		answers <- answer{values: values, err: err}
	}()
	<-control.GetChanges()
	control.Refresh(true)
	return answers
}

func typeKeys(text string) []key.Key {
	var keys []key.Key
	for _, character := range text {
		keys = append(keys, key.Key{Code: key.Rune, Value: character})
	}
	return keys
}

func press(control *Control, keys ...key.Key) {
	for _, keypress := range keys {
		control.Press(keypress)
	}
}

func TestTheKeysPickAChoice(t *testing.T) {
	for name, test := range map[string]struct {
		keys       []key.Key
		wantReason string
		wantMemory []Choice
	}{
		"enter allows":                   {keys: []key.Key{enter}},
		"escape denies":                  {keys: []key.Key{escape}, wantReason: denied},
		"control-c denies":               {keys: []key.Key{interrupt}, wantReason: denied},
		"up and down do not choose":      {keys: []key.Key{{Code: key.Up}, {Code: key.Down}, enter}},
		"left rests on deny":             {keys: []key.Key{left, enter}, wantReason: denied},
		"right rests on five minutes":    {keys: []key.Key{right, enter}, wantMemory: []Choice{AllowForMinutes}},
		"tab goes the same way as right": {keys: []key.Key{tab, tab, enter}, wantMemory: []Choice{AllowForSession}},
		"the choices go round":           {keys: []key.Key{left, left, enter}, wantMemory: []Choice{AllowForSession}},
		"letters do nothing":             {keys: append(typeKeys("yn"), enter)},
	} {
		t.Run(name, func(t *testing.T) {
			control, answers := raise(t, ForLookup("tides", ""))
			press(control, test.keys...)
			requireRefusal(t, (<-answers).err, test.wantReason)

			var remembered []Choice
			for _, approval := range control.Broker.ListRemembered() {
				remembered = append(remembered, approval.Choice)
			}
			if !slices.Equal(remembered, test.wantMemory) {
				t.Errorf("remembered %v, want %v", remembered, test.wantMemory)
			}
		})
	}
}

func TestEditedFieldsComeBackWithTheApproval(t *testing.T) {
	for name, test := range map[string]struct {
		keys []key.Key
		want map[string]string
	}{
		"untouched": {
			want: map[string]string{"channel": "general", "message": "hello", "note": ""},
		},
		"edited": {
			keys: slices.Concat([]key.Key{tab}, typeKeys(" there"), []key.Key{enter}, typeKeys("a note"), []key.Key{enter}),
			want: map[string]string{"channel": "general", "message": "hello there", "note": "a note"},
		},
		"replaced": {
			keys: slices.Concat([]key.Key{tab, clearLine}, typeKeys("bye"), []key.Key{escape}),
			want: map[string]string{"channel": "general", "message": "bye", "note": ""},
		},
		"on more than one line": {
			keys: slices.Concat([]key.Key{tab, {Code: key.Enter, Mod: key.Shift}}, typeKeys("there"), []key.Key{escape}),
			want: map[string]string{"channel": "general", "message": "hello\nthere", "note": ""},
		},
		"reached backwards": {
			keys: slices.Concat([]key.Key{shiftTab}, typeKeys("x"), []key.Key{shiftTab, backspace, shiftTab}),
			want: map[string]string{"channel": "general", "message": "hell", "note": "x"},
		},
		"pasted": {
			keys: []key.Key{tab, {Code: key.Paste, Text: " a\tb\rc"}, escape},
			want: map[string]string{"channel": "general", "message": "hello a    b\nc", "note": ""},
		},
	} {
		t.Run(name, func(t *testing.T) {
			control, answers := raise(t, ForTool("post", "", postRequest()))
			press(control, test.keys...)
			if control.GetEditor() != nil {
				t.Fatal("a field still takes the keys")
			}
			press(control, enter)
			if got := <-answers; got.err != nil || !maps.Equal(got.values, test.want) {
				t.Errorf("got %q, %v, want %q", got.values, got.err, test.want)
			}
		})
	}
}

func TestAFieldThatWasOnlyVisitedKeepsItsValue(t *testing.T) {
	const value = "build:\r\n\tgo build"
	request := postRequest()
	request.Fields[1].Value = value
	control, answers := raise(t, ForTool("post", "", request))
	press(control, tab, escape, enter)

	if answer := <-answers; answer.err != nil || answer.values["message"] != value {
		t.Errorf("got %q, %v, want %q", answer.values["message"], answer.err, value)
	}
}

func TestEscapeLeavesAFieldBeforeItDenies(t *testing.T) {
	control, answers := raise(t, ForTool("post", "", postRequest()))
	press(control, tab)
	if control.GetEditor() == nil {
		t.Fatal("tab did not reach the field")
	}
	press(control, escape)
	if control.GetEditor() != nil || control.Broker.GetCurrent() == nil {
		t.Fatal("escape did more than leave the field")
	}
	press(control, escape)
	requireRefusal(t, (<-answers).err, denied)
}

func TestEditsStayOutOfTheRequestThatWasRaised(t *testing.T) {
	request := postRequest()
	control, answers := raise(t, ForTool("post", "", request))
	press(control, slices.Concat([]key.Key{tab}, typeKeys("!"), []key.Key{escape, enter})...)
	<-answers
	if request.Fields[1].Value != "hello" {
		t.Errorf("the caller's own field became %q", request.Fields[1].Value)
	}
}

func TestARememberedApprovalDoesNotRememberEdits(t *testing.T) {
	control, answers := raise(t, ForTool("post", "", postRequest()))
	press(control, slices.Concat([]key.Key{tab}, typeKeys("!"), []key.Key{escape, right, right, enter})...)
	if got := <-answers; got.values["message"] != "hello!" {
		t.Fatalf("got %q, %v", got.values, got.err)
	}

	next := postRequest()
	next.Fields[1].Value = "goodbye"
	values, err := control.Broker.AskForValues(t.Context(), askingForMinute, ForTool("post", "", next))
	if err != nil || values["message"] != "goodbye" {
		t.Errorf("got %q, %v, want the message this call proposed", values, err)
	}
}

func TestTheNextPromptStartsAfresh(t *testing.T) {
	control, first := raise(t, ForTool("post", "", postRequest()))
	press(control, slices.Concat([]key.Key{tab}, typeKeys("!"))...)
	second := make(chan answer, 1)
	go func() {
		values, err := control.Broker.AskForValues(t.Context(), askingForMinute, ForTool("send", "", postRequest()))
		second <- answer{values: values, err: err}
	}()
	<-control.GetChanges()
	control.Broker.GetCurrent().Choose(Deny)
	<-first
	control.Refresh(true)
	if control.GetEditor() != nil {
		t.Fatal("the next prompt opened on a field")
	}
	press(control, enter)
	if got := <-second; got.values["message"] != "hello" {
		t.Errorf("got %q, want none of the edits to the prompt before", got.values)
	}
}

func TestAnUnseenPromptIsAnnouncedOnceAndWithdrawn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var announced []string
		withdrawals := 0
		control := &Control{Broker: NewBroker(), Announce: func(prompt Prompt) func() {
			announced = append(announced, prompt.Label)
			return func() { withdrawals++ }
		}}
		defer control.Open()()

		answers := raiseOn(t, control, ForFetch("https://example.com", "example.com", "443"))
		control.ObserveFocus(false, time.Now())
		control.AnnounceUnseen(time.Now())
		if len(announced) != 0 {
			t.Fatal("announced before the grace was over")
		}
		control.ObserveFocus(true, time.Now())
		time.Sleep(FocusLossGrace)
		control.AnnounceUnseen(time.Now())
		if len(announced) != 0 {
			t.Fatal("announced to somebody who came back")
		}
		control.ObserveFocus(false, time.Now())
		time.Sleep(FocusLossGrace)
		control.AnnounceUnseen(time.Now())
		control.AnnounceUnseen(time.Now())
		if !slices.Equal(announced, []string{fmt.Sprintf(tr.DestinationQuestion, "example.com")}) {
			t.Fatalf("announced %q, want the prompt once", announced)
		}

		press(control, enter)
		<-answers
		control.Refresh(false)
		if withdrawals != 1 || control.IsStanding() {
			t.Errorf("withdrew %d times, standing %t", withdrawals, control.IsStanding())
		}
	})
}

func TestTheCountdownIsRedrawnEverySecondUntilTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		control, answers := raise(t, ForLookup("tides", ""))
		defer func() {
			control.Press(escape)
			<-answers
		}()

		start := time.Now()
		if got, want := control.GetNextRefresh(start), start.Add(time.Second); !got.Equal(want) {
			t.Errorf("got the next refresh at %v, want %v", got, want)
		}
		control.ObserveFocus(false, start)
		at := start.Add(FocusLossGrace - time.Second/2)
		if got, want := control.GetNextRefresh(at), start.Add(FocusLossGrace); !got.Equal(want) {
			t.Errorf("got the next refresh at %v, want the announcement at %v", got, want)
		}
		control.ObserveFocus(true, at)
		if got := control.GetNextRefresh(start.Add(time.Minute)); !got.IsZero() {
			t.Errorf("got another refresh at %v after the deadline", got)
		}
	})
}

func TestEachPromptIsRememberedUnderItsOwnKey(t *testing.T) {
	for _, test := range []struct {
		prompt Prompt
		want   string
	}{
		{prompt: ForLookup("tides", ""), want: "tool:lookup"},
		{prompt: ForTool("post", "", postRequest()), want: "tool:post"},
		{prompt: ForFetch("https://example.com/tides", "example.com", "443"), want: "proxy:example.com"},
		{prompt: ForDestination("curl example.com", "", "example.com", "443"), want: "proxy:example.com"},
	} {
		if test.prompt.Key != test.want {
			t.Errorf("got %q remembered as %q, want %q", test.prompt.Label, test.prompt.Key, test.want)
		}
	}
}

func TestADestinationIsNamedByItsDomain(t *testing.T) {
	for name, test := range map[string]struct {
		host string
		port string
		want string
	}{
		"a domain":                            {host: "github.com", want: "github.com"},
		"a subdomain":                         {host: "api.github.com", want: "github.com"},
		"a deep subdomain":                    {host: "one.two.github.com", want: "github.com"},
		"another port":                        {host: "api.github.com", port: "8443", want: "github.com:8443"},
		"a suffix of two labels":              {host: "www.example.co.uk", want: "example.co.uk"},
		"a site under a shared domain":        {host: "tuna.github.io", want: "tuna.github.io"},
		"a page of a site on a shared domain": {host: "www.tuna.github.io", want: "tuna.github.io"},
		"a shared domain itself":              {host: "github.io", want: "github.io"},
		"a domain posing as another":          {host: "github.com.evil.example.com", want: "example.com"},
		"the user's machine":                  {host: "host.oh.internal", want: "host.oh.internal"},
		"a port of the user's machine":        {host: "host.oh.internal", port: "8080", want: "host.oh.internal:8080"},
		"an unlisted suffix":                  {host: "wiki.reef.lan", want: "wiki.reef.lan"},
		"a single label":                      {host: "localhost", want: "localhost"},
		"a trailing dot":                      {host: "api.github.com.", want: "api.github.com."},
		"an IPv4 address":                     {host: "192.0.2.14", want: "192.0.2.14"},
		"a short IPv4 address":                {host: "192.0.14", want: "192.0.14"},
		"an IPv6 address":                     {host: "2001:db8::1", want: "2001:db8::1"},
		"a port of an IPv6 address":           {host: "2001:db8::1", port: "80", want: "[2001:db8::1]:80"},
	} {
		t.Run(name, func(t *testing.T) {
			got := ForDestination("", "", test.host, cmp.Or(test.port, "443"))
			if want := fmt.Sprintf(tr.DestinationQuestion, test.want); got.Label != want {
				t.Errorf("got the question %q, want %q", got.Label, want)
			}
			if want := "proxy:" + test.want; got.Key != want {
				t.Errorf("got the key %q, want %q", got.Key, want)
			}
			if want := denied + " " + test.want; got.Denial != want {
				t.Errorf("got the denial %q, want %q", got.Denial, want)
			}
		})
	}
}

func TestAToolAsksItsOwnQuestionOrToRun(t *testing.T) {
	for question, want := range map[string]string{
		"":                           "Run the post tool?",
		"Post this message?":         "Post this message?",
		"Post\nthis\x1b[31m message": "Post this message",
		"\x1b[31m":                   "Run the post tool?",
	} {
		if got := ForTool("post", "", protocol.Approval{Question: question}).Label; got != want {
			t.Errorf("got %q for %q, want %q", got, question, want)
		}
	}
	if detail := ForTool("post", "", protocol.Approval{Text: "\none\x1b[31m\ntwo\n"}).Detail; strings.ContainsRune(detail, '\x1b') || !strings.HasPrefix(detail, "one") {
		t.Errorf("got detail %q, want it printable", detail)
	}
}
