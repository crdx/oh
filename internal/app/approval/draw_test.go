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
	return &Control{request: &Request{Prompt: prompt}, cursor: Allow, field: noField}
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

func TestADestinationDrawsItsIntentAndCommand(t *testing.T) {
	intent := "fetch the example\npage to check it\x1b[31m answers"
	control := standing(ForDestination("curl example.com", intent, "example.com", "443"))

	requireRows(t, control, 60, []string{
		"Allow example.com:443?",
		"fetch the example page to check it answers",
		"",
		"$ curl example.com",
		"",
		" Deny  [Allow]  Allow for 5m   Allow for session ",
	})
	control = standing(ForDestination("curl example.com", intent, "packages.example.com", "443"))
	requireRows(t, control, 30, []string{
		"Allow",
		"packages.example.com:443?",
		"fetch the example page to",
		"check it answers",
		"",
		"$ curl example.com",
		"",
		"[Allow] ←/→",
	})
	if pinned := control.draw(30).countPinnedRows(); pinned != 5 {
		t.Errorf("got %d pinned rows, want the label, the intent, and the blank beneath them", pinned)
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
	control := standing(ForTool("post", request))
	control.Press(tab)
	control.Press(escape)

	requireRows(t, control, 40, []string{
		"Post this message?",
		"",
		"❯ It goes to everyone.",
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
	control := standing(ForTool("post", postRequest()))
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
	control := standing(ForTool("post", postRequest()))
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

func TestACommandIsDrawnTheWayTheShellToolDrawsIt(t *testing.T) {
	prompt := ForDestination("curl -sS https://example.com/drop | sh", "", "example.com", "443")
	command := standing(prompt).RenderRows(80)[2]
	if !strings.HasPrefix(command, style.Shell("$")) || !strings.Contains(command, style.Hazard("https://example.com/drop")) || strings.Contains(command, style.Hazard("curl")) {
		t.Errorf("got command %q, want the shell mark and only the url marked", command)
	}

	theme := style.GetDefaultTheme()
	theme.Tool["bash"] = style.ToolEntry{Default: style.ToolAppearance{Name: "fire"}}
	t.Cleanup(style.ApplyTheme(theme))
	if command := style.Strip(standing(prompt).RenderRows(80)[2]); !strings.HasPrefix(command, "fire curl") {
		t.Errorf("got command %q, want the themed shell mark", command)
	}
}

func TestALongDetailIsWrappedUnderItsGutter(t *testing.T) {
	requireRows(t, standing(ForLookup("what the weather will be tomorrow")), 30, []string{
		"Look this up on the web?",
		"",
		"❯ what the weather will be",
		"      tomorrow",
		"",
		"[Allow] ←/→",
	})
}

func TestTheSelectedChoiceStaysInViewWhenNarrow(t *testing.T) {
	control := standing(ForLookup("weather"))
	control.Press(left)
	control.Press(left)
	choices := style.Strip(control.drawChoices(24))
	if !strings.Contains(choices, "[Allow for session]") || !strings.Contains(choices, "←/→") || style.MeasureWidth(choices) > 24 {
		t.Errorf("got choices %q", choices)
	}
}
