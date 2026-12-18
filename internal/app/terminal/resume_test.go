package terminal

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/ptytest"
	"crdx.org/oh/internal/app/work"
)

const (
	specificationToken     = "dummy-token-replace-me" //nolint:gosec // the public example token of the specification
	specificationProcessID = 74877
)

var specificationTime = time.Unix(1795543200, 0)

func TestAResumeReportMatchesTheSpecificationExample(t *testing.T) {
	report, isValid := resumeReport(
		specificationToken,
		specificationProcessID,
		specificationTime,
		[]string{"lazygit"},
		"/home/user/src/project",
	)
	want := "\x1b]7577;pid=74877:time=1795543200:argv=bGF6eWdpdA==:cwd=L2hvbWUvdXNlci9zcmMvcHJvamVjdA==" +
		":mac=35cb909805c380336efd3689a125acc774a9dec8422a1d21492ebec06ca758e1\x1b\\"
	if !isValid || report != want {
		t.Errorf("got report %q, want %q", report, want)
	}
}

func TestAResumeClearMatchesTheSpecificationExample(t *testing.T) {
	want := "\x1b]7577;pid=74877:time=1795543200:clear=1" +
		":mac=c30603369f98fef581a4098be889175b0c74f0641e49f8b25f4326cb38f97c93\x1b\\"
	if report := resumeClear(specificationToken, specificationProcessID, specificationTime); report != want {
		t.Errorf("got clear %q, want %q", report, want)
	}
}

func TestAResumeReportRefusesACommandTheSpecificationForbids(t *testing.T) {
	for name, test := range map[string]struct {
		command   []string
		directory string
	}{
		"no command":            {nil, "/workspace"},
		"relative program":      {[]string{"./oh"}, "/workspace"},
		"program like a flag":   {[]string{"-oh"}, "/workspace"},
		"empty program":         {[]string{""}, "/workspace"},
		"control in argument":   {[]string{"oh", "-r", "a\nb"}, "/workspace"},
		"invalid text":          {[]string{"oh", "\xff"}, "/workspace"},
		"relative directory":    {[]string{"oh"}, "workspace"},
		"control in directory":  {[]string{"oh"}, "/work\x1bspace"},
		"too many arguments":    {append([]string{"oh"}, make([]string, maximumArguments)...), "/workspace"},
		"report beyond maximum": {[]string{"oh", strings.Repeat("a", maximumReportLength)}, "/workspace"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, isValid := resumeReport(specificationToken, specificationProcessID, specificationTime, test.command, test.directory); isValid {
				t.Errorf("a report of %q in %q was allowed", test.command, test.directory)
			}
		})
	}
}

func TestAResumeReportAllowsAnAbsoluteProgramAndAnEmptyArgument(t *testing.T) {
	if _, isValid := resumeReport(specificationToken, specificationProcessID, specificationTime, []string{"/usr/bin/oh", ""}, "/workspace"); !isValid {
		t.Error("an absolute program with an empty argument was refused")
	}
}

func TestTheResumeTokenIsTakenOutOfTheEnvironment(t *testing.T) {
	for token, want := range map[string]string{
		"abcdefghijklmnopqrstuv":                  "abcdefghijklmnopqrstuv",
		"A-_09" + strings.Repeat("x", 59):         "A-_09" + strings.Repeat("x", 59),
		"too-short":                               "",
		strings.Repeat("x", maximumTokenLength+1): "",
		"abcdefghijklmnopqrstu:":                  "",
		"":                                        "",
	} {
		t.Run(token, func(t *testing.T) {
			t.Setenv(ResumeTokenVariable, token)
			if got := TakeResumeToken(); got != want {
				t.Errorf("got token %q, want %q", got, want)
			}
			if _, isSet := os.LookupEnv(ResumeTokenVariable); isSet {
				t.Error("the token is still in the environment")
			}
		})
	}
}

const settledMarker = "settled"

func TestTheTerminalReportsItsResumeCommandOnceAndClearsIt(t *testing.T) {
	controller, pseudoTerminal := ptytest.Open(t)
	screen := ptytest.Record(controller)
	managedTerminal := New(pseudoTerminal, work.At("/workspace"))
	managedTerminal.OfferResume(specificationToken, []string{"oh", "-r", "able-dolphin"})
	managedTerminal.resume.processID = specificationProcessID
	managedTerminal.resume.getNow = func() time.Time { return specificationTime }

	if !managedTerminal.IsResumeOwed() {
		t.Error("an offered resume is not owed")
	}
	managedTerminal.ReportResume()
	if managedTerminal.IsResumeOwed() {
		t.Error("a reported resume is still owed")
	}
	managedTerminal.ReportResume()
	managedTerminal.ClearResume()
	if managedTerminal.IsResumeOwed() {
		t.Error("a cleared resume is owed again")
	}
	managedTerminal.ReportResume()
	managedTerminal.ClearResume()

	report, _ := resumeReport(specificationToken, specificationProcessID, specificationTime, []string{"oh", "-r", "able-dolphin"}, "/workspace")
	want := report + resumeClear(specificationToken, specificationProcessID, specificationTime)
	if drawn := settle(t, screen, pseudoTerminal); drawn != want {
		t.Errorf("got %q, want %q", drawn, want)
	}
}

func TestTheTerminalClearsNothingItNeverReported(t *testing.T) {
	controller, pseudoTerminal := ptytest.Open(t)
	screen := ptytest.Record(controller)
	managedTerminal := New(pseudoTerminal, work.At("/workspace"))
	managedTerminal.OfferResume(specificationToken, []string{"oh", "-r", "able-dolphin"})
	managedTerminal.ClearResume()
	managedTerminal.OfferResume(specificationToken, []string{"./oh"})
	managedTerminal.ReportResume()
	managedTerminal.ClearResume()

	if drawn := settle(t, screen, pseudoTerminal); drawn != "" {
		t.Errorf("the terminal received %q", drawn)
	}
}

func TestTheTerminalReportsNoResumeWithoutATokenOrToRedirectedOutput(t *testing.T) {
	var output bytes.Buffer
	redirectedTerminal := New(&output, work.At("/workspace"))
	redirectedTerminal.OfferResume(specificationToken, []string{"oh", "-r", "able-dolphin"})
	redirectedTerminal.ReportResume()
	redirectedTerminal.ClearResume()
	if output.Len() != 0 {
		t.Errorf("redirected output received %q", output.String())
	}

	controller, pseudoTerminal := ptytest.Open(t)
	screen := ptytest.Record(controller)
	terminalWithoutToken := New(pseudoTerminal, work.At("/workspace"))
	terminalWithoutToken.OfferResume("", []string{"oh", "-r", "able-dolphin"})
	terminalWithoutToken.ReportResume()
	terminalWithoutToken.ClearResume()
	if drawn := settle(t, screen, pseudoTerminal); drawn != "" {
		t.Errorf("a terminal without a token received %q", drawn)
	}
}

func settle(t *testing.T, screen *ptytest.Transcript, pseudoTerminal *os.File) string {
	t.Helper()

	if _, err := pseudoTerminal.WriteString(settledMarker); err != nil {
		t.Fatal(err)
	}
	if !screen.WaitForCount(settledMarker, 1, time.Second) {
		t.Fatalf("the terminal never received the marker: %q", screen.String())
	}

	return strings.TrimSuffix(screen.String(), settledMarker)
}
