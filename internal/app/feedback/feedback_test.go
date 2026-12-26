package feedback

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/style"
)

const testDismissAfter = 4 * time.Second

func TestOnlyCommandConfirmationAndUnknownSettingsCanBeDismissed(t *testing.T) {
	cases := map[Source]bool{
		System:          false,
		Command:         true,
		Config:          false,
		Confirmation:    true,
		UnknownSettings: true,
	}

	for source, want := range cases {
		if got := source.CanBeDismissed(); got != want {
			t.Errorf("%v.CanBeDismissed() = %v, want %v", source, got, want)
		}
	}
}

func TestDismissingReportsWhetherItTookAMessageAway(t *testing.T) {
	var self State

	if self.Dismiss() {
		t.Error("an empty state reported a dismissal")
	}

	self.Show(System, Message{Text: "chat.md recording disabled", Status: agent.ErrorStatus}, time.Now())
	if self.Dismiss() {
		t.Error("a message nothing may dismiss reported a dismissal")
	}
	if self.IsEmpty() {
		t.Error("a message nothing may dismiss was taken away")
	}

	self.Show(Command, Message{Text: "Command not found: /unknown", Status: agent.ErrorStatus}, time.Now())
	if !self.Dismiss() {
		t.Error("a dismissable message reported no dismissal")
	}
	if !self.IsEmpty() {
		t.Error("a dismissable message stayed on screen")
	}
}

func TestAMessageWithNoDismissAfterNeverSchedulesARefresh(t *testing.T) {
	var self State

	self.Show(System, Message{Text: "done", Status: agent.SuccessStatus}, time.Now())

	if got := self.GetNextRefresh(time.Now()); !got.IsZero() {
		t.Errorf("next refresh = %s, want none scheduled", got)
	}
}

func TestAMessageWithItsOwnStyleIsNotOverpainted(t *testing.T) {
	var self State
	text := "\x1b[31mred\x1b[0m plain"
	self.Show(Command, Message{Text: text, Status: agent.InfoStatus, HasOwnStyle: true}, time.Now())

	got := strutil.ShowEscapes(renderedText(self.Render(80, time.Now()))) + "\n"
	want, err := os.ReadFile(filepath.Join("testdata", "own-style.ansi"))
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAContinuationIndentAlignsWrappedRows(t *testing.T) {
	var self State
	self.Show(Command, Message{
		Text:               "one two three",
		HasOwnStyle:        true,
		ContinuationIndent: 4,
	}, time.Now())

	got := strings.Join(self.Render(10, time.Now()), "\n") + "\n"
	want, err := os.ReadFile(filepath.Join("testdata", "continuation-indent.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAListingElidesEachItemToOneRow(t *testing.T) {
	var self State
	text := "Background tasks:\n" +
		"  docs: running for 30s  " + style.Shell("$") + " " + style.Subject("python3") + " -m http.server 8080 --bind localhost\n" +
		"  build: failed after 2s with exit(1)  " + style.Shell("$") + " " + style.Subject("just") + " build"
	self.Show(Command, Message{Text: text, Status: agent.InfoStatus, IsListing: true}, time.Now())

	got := strutil.ShowEscapes(renderedText(self.Render(60, time.Now()))) + "\n"
	want, err := os.ReadFile(filepath.Join("testdata", "listing.ansi"))
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAMessageWithNoDismissAfterCarriesNoCountdown(t *testing.T) {
	var self State

	self.Show(System, Message{Text: "done", Status: agent.SuccessStatus}, time.Now())

	if got := renderedText(self.Render(80, time.Now())); strings.Contains(got, "dismissing") {
		t.Errorf("rendered = %q, want no countdown", got)
	}
}

func TestAMessageClearsItselfOnceItsDismissAfterElapses(t *testing.T) {
	var self State

	base := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)
	self.Show(Confirmation, Message{Text: "done", Status: agent.SuccessStatus, DismissAfter: testDismissAfter}, base)

	dismissingAt := base.Add(testDismissAfter)

	self.ClearExpired(dismissingAt.Add(-time.Nanosecond))
	if self.IsEmpty() {
		t.Error("feedback was cleared before its delay elapsed")
	}

	self.ClearExpired(dismissingAt)
	if !self.IsEmpty() {
		t.Error("feedback was not cleared once its delay elapsed")
	}
}

func TestAMessageTicksOnceASecondUntilItDismisses(t *testing.T) {
	var self State

	base := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)
	self.Show(Confirmation, Message{Text: "done", Status: agent.SuccessStatus, DismissAfter: testDismissAfter}, base)

	dismissingAt := base.Add(testDismissAfter)

	if got, want := self.GetNextRefresh(base), base.Add(time.Second); !got.Equal(want) {
		t.Errorf("next refresh = %s, want the next countdown tick %s", got, want)
	}

	if got := self.GetNextRefresh(dismissingAt.Add(-500 * time.Millisecond)); !got.Equal(dismissingAt) {
		t.Errorf("next refresh = %s, want the dismissal time once within the last second", got)
	}
}

func TestAMessageCountsDownInWholeSeconds(t *testing.T) {
	var self State

	base := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)
	self.Show(Confirmation, Message{Text: "done", Status: agent.SuccessStatus, DismissAfter: testDismissAfter}, base)

	if got, want := renderedText(self.Render(80, base)), fmt.Sprintf(tr.DismissCountdown, 4); !strings.Contains(got, want) {
		t.Errorf("rendered = %q, want it to contain %q", got, want)
	}

	afterThreeAndAHalfSeconds := base.Add(3500 * time.Millisecond)
	if got, want := renderedText(self.Render(80, afterThreeAndAHalfSeconds)), fmt.Sprintf(tr.DismissCountdown, 1); !strings.Contains(got, want) {
		t.Errorf("rendered = %q, want it to contain %q", got, want)
	}
}

func renderedText(rows []string) string {
	return strings.Join(rows, "\n")
}

func TestCountdownFollowsItsOwnStartRatherThanTheWallClock(t *testing.T) {
	var self State
	base := time.Date(2024, time.January, 1, 0, 0, 0, 750*int(time.Millisecond), time.UTC)
	self.Show(Command, Message{Text: "redrawn", DismissAfter: 2 * time.Second}, base)

	for _, test := range []struct {
		after       time.Duration
		wantCount   string
		wantRefresh time.Time
	}{
		{0, "in 2s", base.Add(time.Second)},
		{time.Second - time.Nanosecond, "in 2s", base.Add(time.Second)},
		{time.Second, "in 1s", base.Add(2 * time.Second)},
		{2*time.Second - time.Nanosecond, "in 1s", base.Add(2 * time.Second)},
		{2 * time.Second, "", time.Time{}},
	} {
		at := base.Add(test.after)
		got := renderedText(self.Render(80, at))
		if test.wantCount == "" {
			if strings.Contains(got, "dismissing") {
				t.Errorf("after %s, rendered an expired countdown: %q", test.after, got)
			}
		} else if !strings.Contains(got, test.wantCount) {
			t.Errorf("after %s, rendered %q, want %q", test.after, got, test.wantCount)
		}
		if got := self.GetNextRefresh(at); !got.Equal(test.wantRefresh) {
			t.Errorf("after %s, next refresh = %s, want %s", test.after, got, test.wantRefresh)
		}
	}
	self.ClearExpired(base.Add(2 * time.Second))
	if !self.IsEmpty() {
		t.Error("feedback remained after its two seconds")
	}
}

func TestNoMessageDrawsNoRows(t *testing.T) {
	var self State

	if rows := self.Render(40, time.Now()); len(rows) != 0 {
		t.Errorf("drew %q with no message standing", rows)
	}
}
