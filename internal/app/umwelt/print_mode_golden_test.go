package umwelt

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"crdx.org/oh/internal/app/ptytest"
	"crdx.org/oh/internal/sim"
)

const printModeSnippet = "[snippet.ask]\nprompt = \"Answer without making changes: {{.Arg}}\"\narguments = \"required\"\n"

var printModeMessages = []string{
	"an ordinary question",
	"/help",
	"/!ls",
	"/nosuchcommand",
	"//help",
	"//ask why the sky is blue",
	"//ask",
	"//nosuchsnippet",
	" /help",
	" //ask why the sky is blue",
	"/tmp/notes.txt",
}

func TestGoldenPrintModeRunsOnlySnippetsThatSendAPrompt(t *testing.T) {
	compareWithGolden(t, "print-mode", ".txt", map[string]func() string{
		"every message with -p": func() string {
			return printModeTranscript(t, "-p")
		},
		"every message without a terminal": func() string {
			return printModeTranscript(t)
		},
		"no message without a terminal": func() string {
			run := newStartupRun(t, printModeSnippet)
			output := run.run(t, "--yolo", "-m", "opencode-go/fake")
			return output + fmt.Sprintf("model requests: %d\n", len(run.endpoint.GetRequests()))
		},
		"a terminal keyboard with piped output answers once": func() string {
			return pipedOutputTranscript(t)
		},
	})
}

func printModeTranscript(t *testing.T, flags ...string) string {
	t.Helper()

	answers := make([]string, len(printModeMessages))
	for index := range answers {
		answers[index] = "Answered."
	}
	run := newStartupRun(t, printModeSnippet, answers...)
	var transcript strings.Builder
	for _, message := range printModeMessages {
		before := len(run.endpoint.GetRequests())
		arguments := append(append([]string{}, flags...), "--yolo", "-m", "opencode-go/fake", message)
		transcript.WriteString(run.run(t, arguments...))
		transcript.WriteString(modelReceived(run.endpoint.GetRequests()[before:]))
	}
	return transcript.String()
}

func modelReceived(requests []sim.Request) string {
	if len(requests) == 0 {
		return "model received: nothing\n\n"
	}
	var received strings.Builder
	for _, request := range requests {
		for _, entry := range request.Input {
			if entry.Role == "user" {
				fmt.Fprintf(&received, "model received: %q\n", entry.Content)
			}
		}
	}
	return received.String() + "\n"
}

func pipedOutputTranscript(t *testing.T) string {
	t.Helper()

	run := newStartupRun(t, printModeSnippet, "Answered.", "Answered again.")
	controller, terminal := ptytest.OpenSized(t, interactiveColumns, interactiveRows)
	command := exec.CommandContext( //nolint:gosec // running the binary under test
		t.Context(), run.rig.binary, "--yolo", "-m", "opencode-go/fake", "an ordinary question",
	)
	command.Env = run.rig.environment
	command.Dir = run.rig.workspace
	var output bytes.Buffer
	command.Stdin = terminal
	command.Stdout = &output
	command.Stderr = &output
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, controller) }()
	if _, err := controller.WriteString("a typed line\n"); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()

	status := "exit 0"
	select {
	case err := <-exited:
		if exitError, isExit := errors.AsType[*exec.ExitError](err); isExit {
			status = fmt.Sprintf("exit %d", exitError.ExitCode())
		} else if err != nil {
			t.Fatal(err)
		}
	case <-time.After(interactiveDeadline):
		_ = command.Process.Kill()
		t.Fatalf("oh waited for typed lines, having printed %q", output.String())
	}

	transcript := fmt.Sprintf("$ oh --yolo -m opencode-go/fake an ordinary question > pipe\n%s[%s]\n", output.String(), status)
	return scrubStartup(transcript) + modelReceived(run.endpoint.GetRequests())
}
