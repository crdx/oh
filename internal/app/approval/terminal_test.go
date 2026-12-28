package approval

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/ptytest"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/vt"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/key"
)

const (
	terminalColumns = 40
	terminalLines   = 8
)

func askWith(t *testing.T, prompt Prompt, respond func(keys chan key.Key)) (string, Choice, error) {
	t.Helper()

	var terminal bytes.Buffer
	keys := make(chan key.Key)
	type answer struct {
		choice Choice
		err    error
	}
	answers := make(chan answer, 1)
	go func() {
		screen := output.NewTerminalOfSize(&terminal, terminalColumns, terminalLines)
		choice, err := answerFrom(t.Context(), keys, nil, screen, prompt)
		answers <- answer{choice: choice, err: err}
	}()
	synctest.Wait()
	respond(keys)
	settled := <-answers
	return terminal.String(), settled.choice, settled.err
}

func tallPrompt() Prompt {
	prompt := ForProject(nil)
	prompt.Label = "Allow this?"
	prompt.Detail = strings.Repeat("a row\n", 20) + "the last row"
	prompt.kind = textDetail
	return prompt
}

func TestATerminalWithoutASessionAnswersThroughTheSamePrompt(t *testing.T) {
	press := func(keypresses ...key.Key) func(chan key.Key) {
		return func(keys chan key.Key) {
			for _, keypress := range keypresses {
				keys <- keypress
				synctest.Wait()
			}
		}
	}
	for name, test := range map[string]struct {
		respond func(chan key.Key)
		want    Choice
	}{
		"allow":      {respond: press(enter), want: Allow},
		"allow once": {respond: press(right, enter), want: AllowOnce},
		"deny":       {respond: press(left, enter), want: Deny},
		"cancel":     {respond: press(key.Key{Code: key.Escape}), want: Deny},
		"paste":      {respond: press(key.Key{Code: key.Paste, Text: "\r"}, left, enter), want: Deny},
		"late reply": {respond: func(keys chan key.Key) { time.Sleep(24 * time.Hour); press(enter)(keys) }, want: Allow},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				screen, choice, err := askWith(t, tallPrompt(), test.respond)
				if choice != test.want || err != nil {
					t.Errorf("got answer %v, %v, want %v", choice, err, test.want)
				}
				for _, want := range []string{"Allow this?", "the last row", "[Allow]", "state=blocked:kind=permission"} {
					if !strings.Contains(screen, want) {
						t.Errorf("the prompt did not show %q:\n%q", want, screen)
					}
				}
				if countdown, _, _ := strings.Cut(tr.Countdown, "%s"); strings.Contains(screen, countdown) {
					t.Errorf("the prompt counted down:\n%q", screen)
				}
			})
		})
	}
}

func TestGoldenAProjectQuestionDrawsEveryFrame(t *testing.T) {
	const columns, narrowColumns, lines = 72, 24, 9
	up, down := key.Key{Code: key.Up}, key.Key{Code: key.Down}
	short := []string{`grant.read = ["~/notes"]`, `grant.host = ["example.com"]`}
	long := make([]string, 0, 12)
	for number := range 12 {
		long = append(long, fmt.Sprintf(`tool.step%d.command = "./step.sh %d"`, number+1, number+1))
	}

	var drawn strings.Builder
	for _, test := range []struct {
		name     string
		settings []string
		presses  []key.Key
		want     Choice
	}{
		{name: "allow", settings: short, presses: []key.Key{enter}, want: Allow},
		{name: "allow once", settings: short, presses: []key.Key{right, enter}, want: AllowOnce},
		{name: "deny", settings: short, presses: []key.Key{left, enter}, want: Deny},
		{name: "round to deny", settings: short, presses: []key.Key{right, tab, enter}, want: Deny},
		{name: "escape", settings: short, presses: []key.Key{escape}, want: Deny},
		{name: "interrupt", settings: short, presses: []key.Key{interrupt}, want: Deny},
		{name: "scroll", settings: long, presses: []key.Key{up, up, down, enter}, want: Allow},
	} {
		var terminal bytes.Buffer
		keys := make(chan key.Key, len(test.presses))
		for _, press := range test.presses {
			keys <- press
		}
		screen := output.NewTerminalOfSize(&terminal, columns, lines)
		choice, err := answerFrom(t.Context(), keys, nil, screen, ForProject(test.settings))
		if choice != test.want || err != nil {
			t.Errorf("%s: got answer %v, %v, want %v", test.name, choice, err, test.want)
		}
		drawn.WriteString(formatFrames(t, test.name, terminal.String(), columns, lines))
	}

	controller, terminal := ptytest.OpenSized(t, narrowColumns, lines)
	transcript := ptytest.Record(controller)
	keys, resizes := make(chan key.Key), make(chan os.Signal)
	answered := make(chan error, 1)
	go func() {
		_, err := answerFrom(t.Context(), keys, resizes, output.New(terminal), ForProject(short[:1]))
		answered <- err
	}()
	if !transcript.WaitForCount(ansi.EndFrame, 1, time.Minute) {
		t.Fatal("the question was not drawn")
	}
	ptytest.Resize(t, terminal, columns, lines)
	resizes <- syscall.SIGWINCH
	keys <- enter
	if err := <-answered; err != nil {
		t.Error(err)
	}
	if !transcript.WaitForCount(ansi.EndFrame, 2, time.Minute) {
		t.Fatal("the question was not drawn again at its new width")
	}
	drawn.WriteString(formatFrames(t, "widen", transcript.String(), columns, lines))

	golden.Assert(t, "project-question.screen", drawn.String())
}

func formatFrames(t *testing.T, name string, stream string, columns int, lines int) string {
	t.Helper()

	var frames strings.Builder
	screen := vt.New(columns, lines)
	shown := ""
	for frame := range strings.SplitAfterSeq(stream, ansi.EndFrame) {
		if err := screen.Play(frame); err != nil {
			t.Fatal(err)
		}
		rows := strings.TrimRight(strings.Join(screen.OnScreen(), "\n"), "\n")
		if rows != shown {
			fmt.Fprintf(&frames, "--- %s ---\n%s\n", name, rows)
		}
		shown = rows
	}
	return frames.String()
}

func TestACancelledStartLeavesThePromptUnanswered(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	screen := output.NewTerminalOfSize(io.Discard, terminalColumns, terminalLines)
	if choice, err := answerFrom(ctx, nil, nil, screen, tallPrompt()); choice != Deny || !errors.Is(err, context.Canceled) {
		t.Errorf("got answer %v, %v, want the cancelled start to be reported", choice, err)
	}
}

func TestATerminalThatClosesLeavesThePromptUnanswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if _, _, err := askWith(t, tallPrompt(), func(keys chan key.Key) { close(keys) }); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("got %v, want the closed terminal to be reported", err)
		}
	})
}
