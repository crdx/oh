package approval

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

func standing(prompt Prompt) *Control {
	return &Control{request: &Request{Prompt: prompt}, cursor: Allow}
}

func plainRows(rows []string) []string {
	plain := make([]string, 0, len(rows))
	for _, row := range rows {
		plain = append(plain, style.Strip(row))
	}
	return plain
}

func requireRows(t *testing.T, control *Control, columns int, want []string) {
	t.Helper()

	rows := plainRows(control.RenderRows(columns))
	if !slices.Equal(rows, want) {
		t.Errorf("got rows\n%s\nwant\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
	}
	for _, row := range rows {
		if style.MeasureWidth(row) > columns {
			t.Errorf("row %q is wider than the %d columns it was given", row, columns)
		}
	}
}

func TestADestinationDrawsItsIntentAndAddresses(t *testing.T) {
	command := "curl https://example.com/one https://other.example/ https://example.com/two https://packages.example.com:8443"
	intent := "fetch the example\npage to check it\x1b[31m answers"
	control := standing(ForDestination(command, intent, "example.com", "443"))

	requireRows(t, control, 60, []string{
		"Allow example.com?",
		"fetch the example page to check it answers",
		"",
		"→ https://example.com/one",
		"→ https://example.com/two",
		"",
		" Deny  [Allow]  Allow for 5m   Allow for session ",
	})
	control = standing(ForDestination(command, intent, "packages.example.com", "8443"))
	requireRows(t, control, 30, []string{
		"Allow",
		"packages.example.com:8443?",
		"fetch the example page to",
		"check it answers",
		"",
		"→ https://packages.example.com",
		"      :8443",
		"",
		"[Allow] ←/→",
	})
	if pinned := control.draw(30).countPinnedRows(); pinned != 5 {
		t.Errorf("got %d pinned rows, want the label, the intent, and the blank beneath them", pinned)
	}
}

func TestAnIntentIsDrawnAsReasoningOnEveryRow(t *testing.T) {
	const text = "text"
	opening, _, _ := strings.Cut(style.Reasoning(text), text)

	rows := drawIntent("fetch the example page to check it answers", 24)
	want := []string{"fetch the example page", "to check it answers"}
	if !slices.Equal(plainRows(rows), want) {
		t.Fatalf("got rows %q, want %q", rows, want)
	}
	for index, row := range rows {
		if !strings.HasPrefix(row, opening+want[index]) {
			t.Errorf("row %q is not drawn as reasoning", row)
		}
	}
}

func TestADestinationItsCommandDoesNotNameStandsAlone(t *testing.T) {
	requireRows(t, standing(ForDestination("./deploy.sh", "", "example.com", "443")), 60, []string{
		"Allow example.com?",
		"",
		" Deny  [Allow]  Allow for 5m   Allow for session ",
	})
}

func TestAProjectIsAllowedForGoodOrOnce(t *testing.T) {
	control := standing(ForProject([]string{`grant.read = ["~/notes"]`, `grant.write = ["~/.cache/go", "~/.cache/pip"]`}))
	requireRows(t, control, 40, []string{
		"This project has the following",
		"configuration defined in oh.toml:",
		"",
		`+ grant.read = ["~/notes"]`,
		`+ grant.write = ["~/.cache/go",`,
		`      "~/.cache/pip"]`,
		"",
		" Deny  [Allow]  Allow once ",
	})
	for _, want := range []string{"[Allow once]", "[Deny]", "[Allow]"} {
		control.Press(right)
		for _, columns := range []int{40, 20} {
			if choices := style.Strip(control.drawChoices(columns)); !strings.Contains(choices, want) {
				t.Errorf("got choices %q at %d columns, want %s", choices, columns, want)
			}
		}
	}
}

func TestAPromptWithoutAKeyOffersOnlyDenyAndAllow(t *testing.T) {
	requireRows(t, standing(Prompt{Label: "Approve this file?"}), 60, []string{
		"Approve this file?",
		"",
		" Deny  [Allow]",
	})
}

func TestFieldsAreDrawnUnderTheDetail(t *testing.T) {
	request := postRequest()
	request.Text = "It goes to everyone."
	request.Fields[1].Value = "hello there everyone\nand a second line"
	control := standing(ForTool("post", "", request))
	control.Press(tab)
	control.Press(escape)

	requireRows(t, control, 40, []string{
		"Post this message?",
		"",
		"• It goes to everyone.",
		"",
		"channel: general",
		"message: hello there everyone",
		"         and a second line",
		"note: ",
		"",
		"[Allow] ←/→",
	})
}

func TestNoChoiceIsChosenWhileAFieldIsEdited(t *testing.T) {
	control := standing(ForTool("post", "", postRequest()))
	if choices := style.Strip(control.drawChoices(80)); !strings.Contains(choices, "[Allow]") {
		t.Errorf("got choices %q, want Allow chosen", choices)
	}
	control.Press(tab)
	for columns, want := range map[int]string{
		80: " Deny   Allow   Allow for 5m   Allow for session ",
		40: " Allow  ←/→",
	} {
		if choices := style.Strip(control.drawChoices(columns)); choices != want {
			t.Errorf("got choices %q at %d columns, want %q", choices, columns, want)
		}
	}
}

func TestTheCaretIsDrawnInTheFieldBeingEdited(t *testing.T) {
	control := standing(ForTool("post", "", postRequest()))
	press(control, tab, key.Key{Code: key.Left})
	picture := control.draw(80)
	if row := picture.body[picture.caretRow]; !strings.Contains(row, "hell"+style.Caret("o")) {
		t.Errorf("got caret row %q, want the caret on the last letter", row)
	}
	press(control, tab)
	picture = control.draw(80)
	if row := picture.body[picture.caretRow]; !strings.HasSuffix(row, " "+style.Caret(" ")) || !strings.HasPrefix(style.Strip(row), "note:") {
		t.Errorf("got caret row %q, want the caret in the empty field", row)
	}
}

func TestTheHeadingCountsDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		control := &Control{Broker: NewBroker()}
		defer control.Open()()
		if heading := control.FormatHeading(time.Now()); heading != "" {
			t.Errorf("got heading %q with nothing standing", heading)
		}

		answers := raiseOn(t, control, ForFetch("https://example.com", "example.com", "443"))
		if heading := control.FormatHeading(time.Now()); style.Strip(heading) != "denies in 1m" || heading == style.Strip(heading) {
			t.Errorf("got heading %q, want a painted countdown", heading)
		}
		time.Sleep(15 * time.Second)
		if heading := style.Strip(control.FormatHeading(time.Now())); heading != "denies in 45s" {
			t.Errorf("got heading %q", heading)
		}
		if next := control.GetNextRefresh(time.Now()); next.IsZero() {
			t.Error("the countdown is not redrawn")
		}
		press(control, enter)
		<-answers
	})
	synctest.Test(t, func(t *testing.T) {
		presence := &fakePresence{isIdleTimeKnown: true}
		presence.keepActiveFor(time.Hour)
		control := &Control{Broker: NewBrokerWithPresence(presence)}
		defer control.Open()()
		answers := raiseOn(t, control, ForFetch("https://example.com", "example.com", "443"))
		synctest.Wait()
		if heading := style.Strip(control.FormatHeading(time.Now())); heading != "denies in 1m (paused)" {
			t.Errorf("got heading %q while the person is active", heading)
		}
		press(control, enter)
		<-answers
	})
}

func TestALongDetailIsWrappedUnderItsMark(t *testing.T) {
	requireRows(t, standing(ForLookup("what the weather will be tomorrow", "")), 30, []string{
		"Look this up on the web?",
		"",
		"? what the weather will be",
		"      tomorrow",
		"",
		"[Allow] ←/→",
	})
}

func TestALookupAndAToolDrawTheirIntentUnderTheQuestion(t *testing.T) {
	requireRows(t, standing(ForLookup("weather", "Checking whether to\npack a coat")), 60, []string{
		"Look this up on the web?",
		"Checking whether to pack a coat",
		"",
		"? weather",
		"",
		" Deny  [Allow]  Allow for 5m   Allow for session ",
	})
	requireRows(t, standing(ForTool("post", "Telling everyone about it", postRequest())), 60, []string{
		"Post this message?",
		"Telling everyone about it",
		"",
		"channel: general",
		"message: hello",
		"note: ",
		"",
		" Deny  [Allow]  Allow for 5m   Allow for session ",
	})
}

func TestTheSelectedChoiceStaysInViewWhenNarrow(t *testing.T) {
	control := standing(ForLookup("weather", ""))
	control.Press(left)
	control.Press(left)
	choices := style.Strip(control.drawChoices(24))
	if !strings.Contains(choices, "[Allow for session]") || !strings.Contains(choices, "←/→") || style.MeasureWidth(choices) > 24 {
		t.Errorf("got choices %q", choices)
	}
}
