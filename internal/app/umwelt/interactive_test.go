package umwelt

import (
	"cmp"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"crdx.org/oh/internal/app/backend"
	"crdx.org/oh/internal/app/background"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/ptytest"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/sim"
	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/tty"
)

const (
	interactiveColumns  = 100
	interactiveRows     = 30
	interactiveDeadline = 20 * time.Second
	interactiveQuiet    = 200 * time.Millisecond
	interactiveSettle   = time.Second
	endOfTransmission   = "\x04"
	pressEnter          = "\r"
	pressEscape         = "\x1b"
	clearInput          = "\x15"
	readyBanner         = "ready in "
)

func TestAnInteractiveSessionAnswersWhatIsTypedAndGivesTheTerminalBack(t *testing.T) {
	rig, endpoint := newEndpointRig(t, sim.New(&sim.Scenario{
		Model: "fake",
		Turns: []sim.Turn{
			{Say: "Interactive answer."},
			{Say: "Typed answer."},
		},
	}))
	writeRigConfig(t, rig, spendBar+"\n[debug]\nwire = true\n")

	session := rig.start("--yolo", "-m", "opencode-go/fake", "first question")
	before := session.modes()

	session.waitFor("Interactive answer.")
	session.waitFor("0.0022")
	session.requireShown("$0.0022")
	session.typeText("second question" + pressEnter)
	session.waitFor("Typed answer.")
	session.typeAndSettle("/ctx")
	session.typeText(pressEnter)
	session.waitFor(tr.ContextDialogTitle)
	session.waitToSettle()
	session.requireShown("› " + tr.EnvironmentContextLabel)
	session.typeAndSettle(pressEscape)
	session.typeAndSettle("/grants")
	session.typeText(pressEnter)
	session.waitFor(tr.PathsHeading)
	session.requireHidden("Caps:")
	session.typeAndSettle(pressEscape)
	stored := rig.storedSessions()
	if len(stored) != 1 || stored[0].Meta.ShouldSkipWire {
		t.Fatalf("startup did not preserve the enabled wire recorder: %+v", stored)
	}
	session.typeAndSettle("/fork --from ")
	session.requireShown("› " + stored[0].Name)
	session.typeAndSettle(pressEscape + clearInput)
	session.typeAndSettle("/new -m opencode-go/")
	session.requireShown("› opencode-go/fake@")
	session.typeAndSettle(pressEscape + clearInput)
	session.typeAndSettle("/new -t rea")
	session.requireShown("› read")
	session.typeAndSettle(pressEscape + clearInput)
	session.quit()
	for _, request := range endpoint.Requests() {
		if strings.Contains(request.Instructions, "wire.http.zst") {
			t.Error("startup exposed its internal wire transcript in the model prompt")
		}
	}

	if after := session.modes(); after.Lflag != before.Lflag || after.Iflag != before.Iflag || after.Oflag != before.Oflag {
		t.Errorf("the terminal was left in another mode: got %+v, want %+v", after, before)
	}
	if got := len(rig.storedSessions()); got != 1 {
		t.Errorf("got %d stored sessions, want the one that was answered", got)
	}
}

func TestAConversationChosenFromThePickerResumesWhereItLeftOff(t *testing.T) {
	rig := newInteractiveRig(t, "First answer.", "Resumed answer.")
	runTestBinary(t, rig.binary, rig.workspace, rig.environment, "-p", "--yolo", "-m", "opencode-go/fake", "first question")

	storedSessions := rig.storedSessions()
	if len(storedSessions) != 1 {
		t.Fatalf("got %d stored sessions, want one to choose", len(storedSessions))
	}

	rig.isAnsweringLate = true
	session := rig.start("-r")
	session.waitFor(background.Query)
	session.typeText(rig.backgroundReply + deviceReply)
	session.waitFor(pickedSessionName(storedSessions[0].Name))
	session.typeText(pressEnter)
	session.waitFor("First answer.")
	answersInPreview := session.Count("First answer.")
	previewEnd := session.Len()
	session.typeText(pressEnter)
	if !session.WaitForCount(graphicsProbe, 1, interactiveDeadline) {
		t.Fatal("the selected session did not start its terminal probe")
	}
	if session.Count(background.Query) != 1 {
		t.Fatal("choosing a session restarted terminal detection")
	}
	preparing := session.String()[previewEnd:]
	if strings.Contains(preparing, ansi.LeaveAltScreen) || strings.Contains(preparing, ansi.EraseScreen) {
		t.Fatalf("the preview was removed before startup finished: %q", preparing)
	}
	session.typeText(graphicsAnswer)
	session.waitForCount("First answer.", answersInPreview+1)
	session.waitFor(ansi.ShowCursor + ansi.EndFrame)
	_, replacement, isFrame := strings.Cut(session.String()[previewEnd:], ansi.BeginFrame)
	frame, _, _ := strings.Cut(replacement, ansi.EndFrame)
	if !isFrame || !strings.Contains(frame, ansi.LeaveAltScreen) || !strings.Contains(frame, ansi.EraseScreen) ||
		!strings.Contains(frame, "First answer.") || !strings.HasSuffix(frame, ansi.ShowCursor) {
		t.Fatalf("the preview was not replaced by a complete first frame: %q", replacement)
	}
	session.typeText("second question" + pressEnter)
	session.waitFor("Resumed answer.")
	session.quit()

	if got := len(rig.storedSessions()); got != 1 {
		t.Errorf("got %d stored sessions, want the resumed one alone", got)
	}
}

func TestTheSessionPickerUsesTheWorkspaceTheme(t *testing.T) {
	rig := newInteractiveRig(t, "First answer.")
	runTestBinary(t, rig.binary, rig.workspace, rig.environment, "-p", "--yolo", "-m", "opencode-go/fake", "first question")

	storedSessions := rig.storedSessions()
	if len(storedSessions) != 1 {
		t.Fatalf("got %d stored sessions, want one to choose", len(storedSessions))
	}
	if err := os.WriteFile(
		filepath.Join(rig.workspace, "oh.toml"),
		[]byte("[ui.theme.dark]\naccent = \"#010203\"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	session := rig.start("-r")
	session.waitFor(pickedSessionName(storedSessions[0].Name))
	if stream := session.String(); !strings.Contains(stream, "\x1b[38;2;1;2;3m") {
		t.Errorf("session picker did not use the workspace accent: %q", stream)
	}
	session.typeText(pressCtrlC)
	session.waitFor(ansi.LeaveAltScreen)
	session.waitToExit()
	session.requireTerminalModes(pickerModes)
}

const pickerNameCells = 16

func pickedSessionName(name string) string {
	return name[:min(len(name), pickerNameCells)]
}

const (
	whiteBackground = "\x1b]11;rgb:ffff/ffff/ffff\x1b\\"
	lightAccent     = "\x1b[38;2;166;93;46m"
	darkAccent      = "\x1b[38;2;192;128;80m"
)

func TestThePickersAreDrawnForALightTerminal(t *testing.T) {
	rig := newInteractiveRig(t, "First answer.")
	rig.backgroundReply = whiteBackground
	runTestBinary(t, rig.binary, rig.workspace, rig.environment, "-p", "--yolo", "-m", "opencode-go/fake", "first question")

	storedSessions := rig.storedSessions()
	if len(storedSessions) != 1 {
		t.Fatalf("got %d stored sessions, want one to choose", len(storedSessions))
	}

	for _, picker := range []struct {
		name      string
		arguments []string
		shown     string
	}{
		{name: "the session picker", arguments: []string{"-r"}, shown: pickedSessionName(storedSessions[0].Name)},
		{name: "the model picker", arguments: []string{"--yolo", "-m"}, shown: "fake"},
	} {
		session := rig.start(picker.arguments...)
		session.waitFor(picker.shown)
		stream := session.String()
		if !strings.Contains(stream, lightAccent) {
			t.Errorf("%s did not use the light accent: %q", picker.name, stream)
		}
		if strings.Contains(stream, darkAccent) {
			t.Errorf("%s used the dark accent: %q", picker.name, stream)
		}
		session.typeText("\x03")
		session.waitToExit()
	}
}

func TestAModelChosenFromThePickerAnswersTheConversation(t *testing.T) {
	rig := newInteractiveRig(t, "Picked answer.")

	session := rig.start("--yolo", "-m")
	session.waitFor("fake")
	session.typeAndSettle("/opencode")
	session.typeText(pressEnter)
	session.waitFor(readyBanner)
	session.typeText("a question" + pressEnter)
	session.waitFor("Picked answer.")
	session.quit()

	storedSessions := rig.storedSessions()
	if len(storedSessions) != 1 {
		t.Fatalf("got %d stored sessions, want the one that was answered", len(storedSessions))
	}
	if choice := storedSessions[0].Meta.ModelChoice; choice == nil || choice.Provider != "opencode-go" || choice.ID != "fake" {
		t.Errorf("the session holds %+v, want the model that was picked", choice)
	}
}

func TestTheModelPickerStaysVisibleUntilTheSessionIsReady(t *testing.T) {
	for name, arguments := range map[string][]string{
		"explicit": {"--yolo", "-m"},
		"fallback": {"--yolo"},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newInteractiveRig(t)
			rig.graphicsReply = ""
			session := rig.start(arguments...)
			session.waitFor(ansi.EnterAltScreen)
			session.typeAndSettle("/opencode")
			beforeChoice := session.Len()
			session.typeText(pressEnter)
			if !session.WaitForCount(graphicsProbe, 1, interactiveDeadline) {
				t.Fatal("the chosen model did not start its terminal probe")
			}
			opening := session.String()[beforeChoice:]
			beforeProbe, _, _ := strings.Cut(opening, graphicsProbe)
			if strings.Contains(beforeProbe, ansi.LeaveAltScreen) {
				t.Fatalf("the model picker disappeared before startup: %q", opening)
			}
			session.typeText(graphicsAnswer)
			session.waitFor(readyBanner)
			_, firstFrame, isFramed := strings.Cut(session.String()[beforeChoice:], ansi.BeginFrame)
			frame, _, _ := strings.Cut(firstFrame, ansi.EndFrame)
			if !isFramed || !strings.Contains(frame, ansi.LeaveAltScreen) || !strings.Contains(frame, readyBanner) ||
				strings.Contains(frame, ansi.EraseScrollback) || !strings.HasSuffix(frame, ansi.ShowCursor) {
				t.Fatalf("expected one opening frame that preserves the shell scrollback: %q", firstFrame)
			}
			session.quit()
			session.waitForCount(key.Disable, 2)
			session.requireTerminalModes(pickerModes + key.Enable + key.Disable)
		})
	}
}

func TestTheModelPickerRestoresTheShellBeforeAStartupError(t *testing.T) {
	const diagnostic = "Tools not available: absent_tool"
	rig := newInteractiveRig(t)
	session := rig.start("--yolo", "-t", "absent_tool", "-m")
	session.waitFor(ansi.EnterAltScreen)
	session.typeAndSettle("/opencode")
	beforeChoice := session.Len()
	session.typeText(pressEnter)
	session.waitFor(diagnostic)
	session.requireTerminalModes(pickerModes)
	opening := session.String()[beforeChoice:]
	leftPicker := strings.Index(opening, ansi.LeaveAltScreen)
	printedError := strings.Index(opening, diagnostic)
	if leftPicker == -1 || leftPicker >= printedError || strings.Contains(opening, ansi.EraseScrollback) {
		t.Fatalf("startup did not restore the shell before reporting the error: %q", opening)
	}
}

const pickerModes = ansi.EnterAltScreen + key.Enable + key.Disable + ansi.LeaveAltScreen

func (self *interactiveSession) requireTerminalModes(want string) {
	self.t.Helper()

	modes := regexp.MustCompile(`\x1b\[(?:\?1049[hl]|[<>]1?u|\?(?:1004|2004|5522)[hl])`)
	if got := strings.Join(modes.FindAllString(self.String(), -1), ""); got != want {
		self.t.Errorf("terminal modes changed in order %q, want %q", got, want)
	}
}

func TestAModelPickerLeftWithoutAChoiceStartsNothing(t *testing.T) {
	rig := newInteractiveRig(t)

	session := rig.start("-m")
	session.waitFor("fake")
	session.typeText("\x1b[99;5u")
	session.waitFor(ansi.LeaveAltScreen)
	session.waitToExit()
	session.requireTerminalModes(pickerModes)
	if drawn := session.String(); strings.Count(drawn, ansi.LeaveAltScreen) != 1 || strings.Contains(drawn, graphicsProbe) {
		t.Fatalf("cancelling did not restore the shell and stop startup: %q", drawn)
	}

	if got := len(rig.storedSessions()); got != 0 {
		t.Errorf("got %d stored sessions, want none", got)
	}
}

func TestWhatIsTypedWhileTheSessionStartsIsKept(t *testing.T) {
	rig := newInteractiveRig(t, "Early answer.")

	session := rig.start("--yolo", "-m", "opencode-go/fake")
	session.typeText("typed early")
	session.waitFor(readyBanner)
	session.typeText(pressEnter)
	session.waitFor("Early answer.")
	session.quit()
}

type interactiveRig struct {
	t               *testing.T
	binary          string
	workspace       string
	stateDirectory  string
	environment     []string
	backgroundReply string
	graphicsReply   string
	isAnsweringLate bool
	columns         int
}

func newInteractiveRig(t *testing.T, answers ...string) *interactiveRig {
	t.Helper()

	turns := make([]sim.Turn, 0, len(answers))
	for _, answer := range answers {
		turns = append(turns, sim.Turn{Say: answer})
	}

	return newScriptedRig(t, turns...)
}

func newScriptedRig(t *testing.T, turns ...sim.Turn) *interactiveRig {
	t.Helper()

	rig, _ := newEndpointRig(t, sim.New(&sim.Scenario{Model: "fake", Turns: turns}))
	return rig
}

func newEndpointRig(t *testing.T, endpoint *sim.Endpoint) (*interactiveRig, *sim.Endpoint) {
	t.Helper()

	return newEndpointRigOn(t, endpoint, sim.Completions)
}

func newEndpointRigOn(t *testing.T, endpoint *sim.Endpoint, dialect string) (*interactiveRig, *sim.Endpoint) {
	t.Helper()

	server := httptest.NewServer(endpoint)
	t.Cleanup(server.Close)

	return newInteractiveRigAt(t, endpoint.Addresses(server.URL)[dialect]), endpoint
}

func newInteractiveRigAt(t *testing.T, address string) *interactiveRig {
	t.Helper()

	stateDirectory := t.TempDir()
	return &interactiveRig{
		t:              t,
		binary:         buildTestBinary(t),
		workspace:      reachableWorkspaceDir(t),
		stateDirectory: stateDirectory,
		environment: append(
			interactiveEnvironment(t, stateDirectory),
			backend.EndpointVariable+"="+address,
			"TERM=xterm-256color",
		),
		graphicsReply: deviceReply,
	}
}

func (self *interactiveRig) start(arguments ...string) *interactiveSession {
	self.t.Helper()

	columns := cmp.Or(self.columns, interactiveColumns)
	controller, terminal := ptytest.OpenSized(self.t, columns, interactiveRows)

	command := exec.CommandContext(self.t.Context(), self.binary, arguments...) //nolint:gosec // running the binary under test
	command.Env = self.environment
	command.Dir = self.workspace
	command.Stdin, command.Stdout, command.Stderr = terminal, terminal, terminal
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}

	session := &interactiveSession{t: self.t, command: command, terminal: terminal, typing: controller, columns: columns}
	session.exited = make(chan error, 1)
	if err := command.Start(); err != nil {
		self.t.Fatal(err)
	}
	self.t.Cleanup(func() { _ = command.Process.Kill() })
	go func() { session.exited <- command.Wait() }()
	session.Transcript = ptytest.Record(controller)
	go func() {
		for asked := 1; session.WaitForCount(tty.CursorQuery, asked, interactiveDeadline); asked++ {
			if _, err := session.typing.WriteString("\x1b[1;1R"); err != nil {
				return
			}
		}
	}()
	if !self.isAnsweringLate {
		answerBackgroundProbes(session, self.backgroundReply)
		if self.graphicsReply != "" {
			answerGraphicsProbes(session, self.graphicsReply)
		}
	}

	return session
}

const deviceReply = "\x1b[?62;4c"

func answerBackgroundProbes(session *interactiveSession, backgroundReply string) {
	go func() {
		for asked := 1; session.WaitForCount(background.Query, asked, interactiveDeadline); asked++ {
			if _, err := session.typing.WriteString(backgroundReply + deviceReply); err != nil {
				return
			}
		}
	}()
}

func (self *interactiveRig) storedSessions() []*store.Session {
	self.t.Helper()

	return storedSessionsIn(self.t, filepath.Join(self.stateDirectory, "org.crdx", "oh", "sessions"))
}

func interactiveEnvironment(t *testing.T, stateDirectory string) []string {
	t.Helper()

	configDirectory := t.TempDir()
	configPath := filepath.Join(configDirectory, "org.crdx", "oh", "config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	writeInteractiveConfig(t, configDirectory, "[ui]\nview = []\n")

	environment := testBinaryEnvironment(t, stateDirectory)
	return append(environment, "XDG_CONFIG_HOME="+configDirectory, "OH_STATE_DIR=", "KITTY_WINDOW_ID=")
}

func writeInteractiveConfig(t *testing.T, configDirectory string, body string) {
	t.Helper()

	configPath := filepath.Join(configDirectory, "org.crdx", "oh", "config.toml")
	if err := os.WriteFile(configPath, fmt.Appendf(nil, "version = %d\n%s", config.Format, body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (self *interactiveRig) useConfig(body string) {
	self.t.Helper()

	for _, setting := range slices.Backward(self.environment) {
		if configDirectory, isConfig := strings.CutPrefix(setting, "XDG_CONFIG_HOME="); isConfig {
			writeInteractiveConfig(self.t, configDirectory, body)
			return
		}
	}
	self.t.Fatal("the rig has no config directory")
}

type interactiveSession struct {
	*ptytest.Transcript

	t        *testing.T
	command  *exec.Cmd
	terminal *os.File
	exited   chan error
	typing   *os.File
	columns  int
}

func (self *interactiveSession) modes() unix.Termios {
	self.t.Helper()

	modes, err := unix.IoctlGetTermios(int(self.terminal.Fd()), unix.TCGETS)
	if err != nil {
		self.t.Fatal(err)
	}

	return *modes
}

func (self *interactiveSession) typeText(text string) {
	self.t.Helper()

	if _, err := self.typing.WriteString(text); err != nil {
		self.t.Fatal(err)
	}
}

func (self *interactiveSession) typeAndSettle(text string) {
	self.t.Helper()

	drawn := self.Len()
	self.typeText(text)
	if !self.WaitForGrowth(drawn, interactiveDeadline) {
		self.t.Fatalf("typing %q drew nothing, having drawn:\n%s", text, self.String())
	}
	self.waitToSettle()
}

func (self *interactiveSession) waitFor(text string) {
	self.t.Helper()

	self.waitForCount(text, 1)
}

func (self *interactiveSession) waitForCount(text string, count int) {
	self.t.Helper()

	if !self.WaitForCount(text, count, interactiveDeadline) {
		self.t.Fatalf("%q was never drawn, having drawn:\n%s", text, self.String())
	}
	self.waitToSettle()
}

func (self *interactiveSession) waitForDrawn(text string, count int) {
	self.t.Helper()

	if !self.WaitForCount(text, count, interactiveDeadline) {
		self.t.Fatalf("%q was never drawn %d times, having drawn:\n%s", text, count, self.String())
	}
}

func (self *interactiveSession) waitForShown(text string) {
	self.t.Helper()

	giveUpAt := time.Now().Add(interactiveDeadline)
	for {
		shown := strings.Join(self.screen(), "\n")
		if strings.Contains(shown, text) {
			return
		}
		if time.Now().After(giveUpAt) {
			self.t.Fatalf("%q never showed on the screen, which shows:\n%s", text, shown)
		}
		time.Sleep(interactiveQuiet / 4)
	}
}

func (self *interactiveSession) waitToSettle() {
	self.t.Helper()

	if !self.WaitToSettle(interactiveQuiet, interactiveSettle) {
		self.t.Errorf("the screen kept drawing for %v, so wait on drawn text instead of a settle; the screen shows:\n%s", interactiveSettle, strings.Join(self.screen(), "\n"))
	}
}

func (self *interactiveSession) waitToExit() {
	self.t.Helper()

	select {
	case err := <-self.exited:
		if err != nil {
			self.t.Fatalf("oh left with %v, having drawn:\n%s", err, self.String())
		}
	case <-time.After(interactiveDeadline):
		self.t.Fatalf("oh never left, having drawn:\n%s", self.String())
	}
}

func (self *interactiveSession) quit() {
	self.t.Helper()

	self.typeText(endOfTransmission)
	self.waitToExit()
}

var terminalQueries = regexp.MustCompile(`\x1b\]11;\?\x1b\\|\x1b_G[^\x1b]*\x1b\\|\x1b\[c|\x1b\[[<>]1?u|\x1b\[\?(1004|2004|5522)[hl]|\x1b\[2[23];0t|\x1b\[\d? q|\x1b\](2|7);[^\x07\x1b]*(\x07|\x1b\\)`)

func (self *interactiveSession) requireShown(text string) {
	self.t.Helper()

	shown := strings.Join(self.screen(), "\n")
	if !strings.Contains(shown, text) {
		self.t.Errorf("%q is not on the screen, which shows:\n%s", text, shown)
	}
}

func (self *interactiveSession) requireHidden(text string) {
	self.t.Helper()

	shown := strings.Join(self.screen(), "\n")
	if strings.Contains(shown, text) {
		self.t.Errorf("%q is on the screen, which shows:\n%s", text, shown)
	}
}

func (self *interactiveSession) screen() []string {
	self.t.Helper()

	drawn := terminalQueries.ReplaceAllString(self.String(), "")
	return playScreenOfSize(self.t, drawn, cmp.Or(self.columns, interactiveColumns), interactiveRows).text()
}

func TestStartingASessionAsksTheTerminalAboutGraphicsOnce(t *testing.T) {
	rig := newInteractiveRig(t)

	session := rig.start("--yolo", "-m", "opencode-go/fake")
	session.waitFor(readyBanner)

	if asked := session.Count(graphicsProbe); asked != 1 {
		t.Errorf("startup asked the terminal about graphics %d times, want once", asked)
	}

	session.quit()
}

func TestASessionIsDrawnForTheBackgroundTheTerminalReports(t *testing.T) {
	const (
		black     = "\x1b]11;rgb:0000/0000/0000\x07"
		darkGrey  = "\x1b]11;rgb:5050/5050/5050\x1b\\"
		lightGrey = "\x1b]11;rgb:a0/a0/a0\x07"

		greyDarkAccent  = "\x1b[38;2;255;196;154m"
		greyLightAccent = "\x1b[38;2;106;50;16m"
	)
	accents := []string{darkAccent, greyDarkAccent, greyLightAccent, lightAccent}

	for name, test := range map[string]struct {
		reply      string
		appearance string
		want       string
	}{
		"a dark terminal":                            {reply: black, want: darkAccent},
		"a dark grey terminal":                       {reply: darkGrey, want: greyDarkAccent},
		"a light grey terminal":                      {reply: lightGrey, want: greyLightAccent},
		"a light terminal":                           {reply: whiteBackground, want: lightAccent},
		"a terminal that keeps its colour to itself": {want: darkAccent},
		"a light terminal told to be dark":           {reply: whiteBackground, appearance: "dark", want: darkAccent},
		"a dark terminal told to be grey-dark":       {reply: black, appearance: "grey-dark", want: greyDarkAccent},
		"a dark terminal told to be grey-light":      {reply: black, appearance: "grey-light", want: greyLightAccent},
		"a dark terminal told to be light":           {reply: black, appearance: "light", want: lightAccent},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newInteractiveRig(t)
			rig.backgroundReply = test.reply
			if test.appearance != "" {
				if err := os.WriteFile(
					filepath.Join(rig.workspace, "oh.toml"),
					[]byte("[ui.theme]\nappearance = \""+test.appearance+"\"\n"),
					0o600,
				); err != nil {
					t.Fatal(err)
				}
			}

			session := rig.start("--yolo", "-m", "opencode-go/fake")
			session.waitFor(readyBanner)
			if asked := session.Count(background.Query); asked != 1 {
				t.Errorf("startup asked the terminal about its background %d times, want once", asked)
			}
			stream := session.String()
			for _, accent := range accents {
				if isDrawn := strings.Contains(stream, accent); isDrawn != (accent == test.want) {
					t.Errorf("drawing the accent %q is %t, want only %q: %q", accent, isDrawn, test.want, stream)
				}
			}

			session.quit()
		})
	}
}

func TestWhatIsTypedWhileTheTerminalIsAskedAboutItsBackgroundIsKept(t *testing.T) {
	rig := newInteractiveRig(t, "Early answer.")
	rig.isAnsweringLate = true

	session := rig.start("--yolo", "-m", "opencode-go/fake")
	if !session.WaitForCount(background.Query, 1, interactiveDeadline) {
		t.Fatal("the terminal was never asked about its background")
	}
	session.typeText("typed early")
	session.typeText(whiteBackground + deviceReply)
	session.waitFor(readyBanner)
	session.requireShown("typed early")
	if stream := session.String(); !strings.Contains(stream, lightAccent) {
		t.Errorf("the session did not use the light accent: %q", stream)
	}
	session.typeText(pressEnter)
	session.waitFor("Early answer.")
	session.quit()
}

func TestATerminalThatAnswersNothingIsDrawnDarkOnceItStopsWaiting(t *testing.T) {
	rig := newInteractiveRig(t)
	rig.isAnsweringLate = true

	session := rig.start("--yolo", "-m", "opencode-go/fake")
	session.waitFor(readyBanner)
	if stream := session.String(); !strings.Contains(stream, darkAccent) || strings.Contains(stream, lightAccent) {
		t.Errorf("a silent terminal was not drawn in the dark palette: %q", stream)
	}
	session.quit()
}

func TestNothingAsksAboutTheBackgroundWhenNothingWillBeColoured(t *testing.T) {
	for name, test := range map[string]struct {
		environment []string
		arguments   []string
		shown       string
	}{
		"colour turned off": {
			environment: []string{"NO_COLOR=1"},
			arguments:   []string{"--yolo", "-m", "opencode-go/fake"},
			shown:       readyBanner,
		},
		"the version asked for": {arguments: []string{"--version"}},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newInteractiveRig(t)
			rig.environment = append(rig.environment, test.environment...)

			session := rig.start(test.arguments...)
			if test.shown != "" {
				session.waitFor(test.shown)
				session.quit()
			} else {
				session.waitToExit()
			}

			if asked := session.Count(background.Query); asked != 0 {
				t.Errorf("the terminal was asked about its background %d times, want never", asked)
			}
		})
	}
}

func TestAPrintedAnswerIsDrawnForTheBackgroundTheTerminalReports(t *testing.T) {
	rig := newInteractiveRig(t, "Use `paint` here.")
	rig.backgroundReply = whiteBackground

	session := rig.start("-p", "--yolo", "-m", "opencode-go/fake", "which function?")
	session.waitToExit()

	stream := session.String()
	if asked := session.Count(background.Query); asked != 1 {
		t.Errorf("print mode asked the terminal about its background %d times, want once", asked)
	}
	if !strings.Contains(stream, lightAccent+"paint") {
		t.Errorf("the printed answer did not use the light accent: %q", stream)
	}
}

func TestASessionIsDrawnInTheWorkspaceTheme(t *testing.T) {
	rig := newInteractiveRig(t)
	if err := os.WriteFile(
		filepath.Join(rig.workspace, "oh.toml"),
		[]byte("[ui.theme.dark]\naccent = \"#010203\"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	session := rig.start("--yolo", "-m", "opencode-go/fake")
	session.waitFor(readyBanner)
	if stream := session.String(); !strings.Contains(stream, "\x1b[38;2;1;2;3m") {
		t.Errorf("the session did not use the workspace accent: %q", stream)
	}

	session.quit()
}

func TestAnInteractiveApprovalReservesCountdownSpaceAndRestoresTheBar(t *testing.T) {
	rig := newScriptedRig(t,
		sim.Turn{Calls: []sim.Call{{Name: "fetch", Arguments: `{"url":"http://127.0.0.1/weather","type":"text"}`}}},
		sim.Turn{Say: "The approval has ended."},
	)
	writeRigConfig(t, rig, `
[tool.fetch]
permission = { rule = "ask", timeout = "1m" }
[bar.top]
left = [{ segment = "local-time", format = "ordinary-left-with-detail-that-can-yield" }]
center = [{ segment = "local-time", format = "ordinary-centre" }]
right = [{ segment = "local-time", format = "ordinary-right-with-detail-that-can-yield" }]
`)
	session := rig.start("--yolo", "-m", "opencode-go/fake", "Ask for the weather.")
	session.waitFor(tr.ApprovalLapse + " in")
	session.requireShown(tr.ApprovalLapse + " in")
	session.requireHidden("ordinary-left-with-detail-that-can-yield")
	session.typeText(pressEnter)
	session.waitFor("The approval has ended.")
	session.requireShown("ordinary-left-with-detail-that-can-yield")
	session.requireHidden(tr.ApprovalLapse + " in")
	session.quit()
}

func TestSwitchingSessionsKeepsTheOldViewUntilTheNextFrame(t *testing.T) {
	for _, command := range []string{"/new", "/fork"} {
		t.Run(command, func(t *testing.T) {
			const firstAnswer = "The first session answered."
			const nextAnswer = "The next session answered."
			rig := newInteractiveRig(t, firstAnswer, nextAnswer)
			rig.isAnsweringLate = true
			session := rig.start("--yolo", "-m", "opencode-go/fake", "first question")
			session.waitFor(background.Query)
			session.typeText(rig.backgroundReply + deviceReply)
			if !session.WaitForCount(graphicsProbe, 1, interactiveDeadline) {
				t.Fatal("the first session did not start its terminal probe")
			}
			session.typeText(graphicsAnswer)
			session.waitFor(firstAnswer)
			stored := rig.storedSessions()
			if len(stored) != 1 {
				t.Fatalf("expected only the original session, got %d", len(stored))
			}
			original := stored[0].Name

			beforeTransition := session.Len()
			session.typeText(command + " -m opencode-go/fake -t read" + pressEnter)
			if !session.WaitForCount(graphicsProbe, 2, interactiveDeadline) {
				t.Fatal("the replacement session did not start its terminal probe")
			}
			if session.Count(background.Query) != 1 {
				t.Fatal("switching sessions restarted terminal detection")
			}
			if preparing := session.String()[beforeTransition:]; strings.Contains(preparing, ansi.EraseScreen) {
				t.Fatalf("the old view was cleared before the new session was ready: %q", preparing)
			}
			session.typeText(graphicsAnswer)
			if !session.WaitForCount(readyBanner, 2, interactiveDeadline) {
				t.Fatal("the new session did not draw its banner")
			}
			session.waitFor(ansi.EraseScreen)
			beforeClear, fromClear, _ := strings.Cut(session.String()[beforeTransition:], ansi.EraseScreen)
			opening, _, _ := strings.Cut(fromClear, ansi.EndFrame)
			if strings.LastIndex(beforeClear, ansi.BeginFrame) <= strings.LastIndex(beforeClear, ansi.EndFrame) ||
				!strings.Contains(opening, readyBanner) || !strings.HasSuffix(opening, ansi.ShowCursor) {
				t.Fatalf("the old view was not replaced by a complete frame: %q", beforeClear+fromClear)
			}
			if command == "/new" {
				session.typeText("a fresh question" + pressEnter)
			}
			session.waitFor(nextAnswer)
			session.quit()

			stored = rig.storedSessions()
			if len(stored) != 2 {
				t.Fatalf("expected two distinct sessions, got %d", len(stored))
			}
			next := stored[0]
			if next.Name == original {
				next = stored[1]
			}
			if next.Name == original || next.Meta.Model != "fake" || !slices.Contains(next.Meta.Tools, "read") || !next.Meta.Yolo {
				t.Fatalf("the next session used the wrong options: %+v", next.Meta)
			}
			if command == "/fork" {
				forkDirectory := filepath.Join(rig.stateDirectory, "org.crdx", "oh", "sessions", next.Name)
				root, err := os.OpenRoot(forkDirectory)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = root.Close() }()
				transcript, err := root.ReadFile(filepath.Join("drops", original+".chat.md"))
				if err != nil || !strings.Contains(string(transcript), "first question") {
					t.Fatalf("the fork did not copy its source transcript: %s, %v", transcript, err)
				}
			}
		})
	}
}

func TestControlTOpensTheToolsAndTSwitchesToTheTasks(t *testing.T) {
	rig, _ := newEndpointRig(t, sim.New(&sim.Scenario{
		Model: "fake",
		Turns: []sim.Turn{
			{Calls: []sim.Call{{Name: "read", Arguments: `{"path":"notes.txt"}`}}},
			{Say: "Read the notes."},
		},
	}))
	if err := os.WriteFile(filepath.Join(rig.workspace, "notes.txt"), []byte("first note\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	session := rig.start("--yolo", "-m", "opencode-go/fake", "read the notes")
	session.waitFor("Read the notes.")
	session.waitToSettle()
	session.typeAndSettle("\x14")
	session.waitFor(tr.ToolsDialogTitle)
	session.requireShown("› read notes.txt")
	session.requireShown("first note")
	session.typeAndSettle("t")
	session.requireShown(tr.TasksDialogTitle)
	session.requireHidden("› read notes.txt")
	session.typeAndSettle(pressEscape)
	session.quit()
}
