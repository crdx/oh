package harness

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"crdx.org/oh/internal/app/terminal"
)

const (
	resumeTestToken     = "resume-test-token-0123456789"
	resumeTimeWindow    = time.Minute
	resumeSettledMarker = "resume-settled"
)

var resumeReportPattern = regexp.MustCompile(`\x1b\]7577;([^\x1b]*):mac=([0-9a-f]{64})\x1b\\`)

func TestGoldenTheTerminalIsToldHowToResumeTheSession(t *testing.T) {
	compareWithGolden(t, "terminal-resume", ".txt", map[string]func() string{
		"startup, resume, and termination": func() string {
			relocated := newRelocatedResumeRig(t, "First answer.")
			relocatedSession := relocated.start("--yolo", "-m", "opencode-go/fake", "first question")
			relocatedSession.waitFor("First answer.")
			relocatedSession.quit()

			rig := newResumeRig(t, "First answer.", "Second answer.")
			var result strings.Builder
			fmt.Fprintf(&result, "state and config away from their defaults:\n%s\n", resumeReports(t, relocated, relocatedSession))

			untouched := rig.start("--yolo", "-m", "opencode-go/fake")
			untouched.waitFor(readyBanner)
			untouched.quit()
			fmt.Fprintf(&result, "quit before the session is stored:\n%s", resumeReports(t, rig, untouched))

			fresh := rig.start("--yolo", "-m", "opencode-go/fake", "-s", "ui.currency=GBP", "first question")
			fresh.waitFor("First answer.")
			fresh.typeText("/!echo \"[${" + terminal.ResumeTokenVariable + ":-absent}]\"" + pressEnter)
			fresh.waitFor("[absent]")
			fresh.quit()
			fmt.Fprintf(&result, "\nfirst question, a host command, then quit:\n%s", resumeReports(t, rig, fresh))

			stored := rig.storedSessions()
			if len(stored) != 1 {
				t.Fatalf("got %d sessions, want one to resume", len(stored))
			}

			resumed := rig.start(reportedArguments(t, fresh)...)
			resumed.waitFor("First answer.")
			resumed.quit()
			fmt.Fprintf(&result, "\nresumed with the reported command, then quit:\n%s", resumeReports(t, rig, resumed))

			for _, termination := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
				terminated := rig.start(reportedArguments(t, resumed)...)
				terminated.waitFor("First answer.")
				if err := terminated.command.Process.Signal(termination); err != nil {
					t.Fatal(err)
				}
				select {
				case exitError := <-terminated.exited:
					if exitError == nil {
						t.Errorf("oh left cleanly after %s", termination)
					}
				case <-time.After(interactiveDeadline):
					t.Fatalf("oh never left after %s, having drawn:\n%s", termination, terminated.String())
				}
				fmt.Fprintf(&result, "\nresumed, then sent %s:\n%s", unix.SignalName(termination), resumeReports(t, rig, terminated))
			}

			printed := rig.start("-p", "-r", stored[0].Name, "again")
			printed.waitFor("Second answer.")
			printed.waitToExit()
			fmt.Fprintf(&result, "\nprinted on a terminal:\n%s", resumeReports(t, rig, printed))

			return strings.ReplaceAll(result.String(), stored[0].Name, "<session>")
		},
		"switching sessions": func() string {
			var result strings.Builder
			for _, command := range []string{"/new", "/fork"} {
				rig := newResumeRig(t, "First answer.", "Second answer.")
				switching := rig.start("--yolo", "-m", "opencode-go/fake", "first question")
				switching.waitFor("First answer.")
				original := rig.storedSessions()[0].Name
				switching.typeText(command + " -m opencode-go/fake" + pressEnter)
				if !switching.WaitForCount(readyBanner, 2, interactiveDeadline) {
					t.Fatalf("%s never opened the next session, having drawn:\n%s", command, switching.String())
				}
				if command == "/new" {
					switching.typeText("a fresh question" + pressEnter)
				}
				switching.waitFor("Second answer.")
				switching.quit()

				reports := resumeReports(t, rig, switching)
				for _, stored := range rig.storedSessions() {
					if stored.Name != original {
						reports = strings.ReplaceAll(reports, stored.Name, "<next>")
					}
				}
				reports = strings.ReplaceAll(reports, original, "<first>")
				fmt.Fprintf(&result, "%s, then quit:\n%s\n", command, reports)
			}

			return result.String()
		},
	})
}

func newResumeRig(t *testing.T, answers ...string) *interactiveRig {
	t.Helper()

	rig := newRelocatedResumeRig(t, answers...)
	configDirectory := ""
	for _, variable := range rig.environment {
		if value, isConfig := strings.CutPrefix(variable, "XDG_CONFIG_HOME="); isConfig {
			configDirectory = value
		}
	}
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".local"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rig.stateDirectory, filepath.Join(home, ".local", "state")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(configDirectory, filepath.Join(home, ".config")); err != nil {
		t.Fatal(err)
	}
	rig.environment = append(rig.environment, "HOME="+home, "XDG_STATE_HOME=", "XDG_CONFIG_HOME=")
	return rig
}

func newRelocatedResumeRig(t *testing.T, answers ...string) *interactiveRig {
	t.Helper()

	rig := newInteractiveRig(t, answers...)
	rig.environment = append(
		rig.environment,
		terminal.ResumeTokenVariable+"="+resumeTestToken,
		"SSH_CLIENT=",
		"SSH_TTY=",
		"SSH_CONNECTION=",
	)
	return rig
}

func settledTranscript(t *testing.T, session *interactiveSession) string {
	t.Helper()

	if _, err := session.terminal.WriteString(resumeSettledMarker); err != nil {
		t.Fatal(err)
	}
	if !session.WaitForCount(resumeSettledMarker, 1, interactiveDeadline) {
		t.Fatalf("the transcript never received the marker: %q", session.String())
	}

	return strings.TrimSuffix(session.String(), resumeSettledMarker)
}

func resumeReports(t *testing.T, rig *interactiveRig, session *interactiveSession) string {
	t.Helper()

	output := settledTranscript(t, session)
	if strings.Contains(output, resumeTestToken) {
		t.Errorf("the terminal received the token itself: %q", output)
	}
	var reports strings.Builder
	var previousSeconds int64
	for _, match := range resumeReportPattern.FindAllStringSubmatch(output, -1) {
		body, signature := match[1], match[2]
		digest := sha256.Sum256([]byte(body + ":" + resumeTestToken))
		if hex.EncodeToString(digest[:]) != signature {
			t.Errorf("the report %q carries the wrong mac %s", body, signature)
		}
		previousSeconds = requireReportedProcess(t, session, body, previousSeconds)
		fmt.Fprintf(&reports, "  %s\n", describeResumeBody(t, rig, body))
	}
	if strings.Count(output, "\x1b]7577;") != len(resumeReportPattern.FindAllString(output, -1)) {
		t.Errorf("the output holds a malformed resume report: %q", output)
	}
	if reports.Len() == 0 {
		return "  nothing\n"
	}

	return reports.String()
}

func reportedArguments(t *testing.T, session *interactiveSession) []string {
	t.Helper()

	match := resumeReportPattern.FindStringSubmatch(session.String())
	if match == nil {
		t.Fatalf("the session reported no resume command: %q", session.String())
	}
	for pair := range strings.SplitSeq(match[1], ":") {
		key, value, _ := strings.Cut(pair, "=")
		if key != "argv" {
			continue
		}
		var arguments []string
		for element := range strings.SplitSeq(value, ",") {
			arguments = append(arguments, decodeResumeValue(t, element))
		}
		return arguments[1:]
	}
	t.Fatalf("the report %q holds no argv", match[1])
	return nil
}

func requireReportedProcess(t *testing.T, session *interactiveSession, body string, previousSeconds int64) int64 {
	t.Helper()

	var seconds int64
	for pair := range strings.SplitSeq(body, ":") {
		key, value, _ := strings.Cut(pair, "=")
		switch key {
		case "pid":
			if value != strconv.Itoa(session.command.Process.Pid) {
				t.Errorf("the report %q names pid %s, want %d", body, value, session.command.Process.Pid)
			}
		case "time":
			var err error
			seconds, err = strconv.ParseInt(value, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			if gap := time.Since(time.Unix(seconds, 0)); gap < -resumeTimeWindow || gap > resumeTimeWindow {
				t.Errorf("the report %q was made %s from now", body, gap)
			}
			if seconds < previousSeconds {
				t.Errorf("the report %q is earlier than the one before it", body)
			}
		}
	}

	return seconds
}

func describeResumeBody(t *testing.T, rig *interactiveRig, body string) string {
	t.Helper()

	var fields []string
	for pair := range strings.SplitSeq(body, ":") {
		key, value, _ := strings.Cut(pair, "=")
		switch key {
		case "pid", "time":
			fields = append(fields, key+"=<"+key+">")
		case "argv":
			var arguments []string
			for element := range strings.SplitSeq(value, ",") {
				arguments = append(arguments, decodeResumeValue(t, element))
			}
			if filepath.IsAbs(arguments[0]) {
				arguments[0] = "<binary>"
			} else {
				t.Errorf("the binary started by path was reported as %q", arguments[0])
			}
			fields = append(fields, fmt.Sprintf("argv=%q", arguments))
		case "cwd":
			fields = append(fields, "cwd="+strings.ReplaceAll(decodeResumeValue(t, value), rig.workspace, "<workspace>"))
		default:
			fields = append(fields, pair)
		}
	}

	return strings.Join(fields, " ")
}

func decodeResumeValue(t *testing.T, value string) string {
	t.Helper()

	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}

	return string(decoded)
}
