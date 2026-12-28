package approval

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/ui/key"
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
		screen := output.NewTerminalOfSize(&terminal, 40, 8)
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
		"no reply":   {respond: func(chan key.Key) { time.Sleep(permission.DefaultApprovalTimeout) }, want: Deny},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				screen, choice, err := askWith(t, tallPrompt(), test.respond)
				_, isRefused := errors.AsType[*tool.ExplanationError](err)
				if choice != test.want || isRefused != (test.want == Deny) || !isRefused && err != nil {
					t.Errorf("got answer %v, %v, want %v", choice, err, test.want)
				}
				for _, want := range []string{"Allow this?", "the last row", "denies in 5m", "[Allow]", "state=blocked:kind=permission"} {
					if !strings.Contains(screen, want) {
						t.Errorf("the prompt did not show %q:\n%q", want, screen)
					}
				}
			})
		})
	}
}

func TestATerminalThatClosesLeavesThePromptUnanswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if _, _, err := askWith(t, tallPrompt(), func(keys chan key.Key) { close(keys) }); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("got %v, want the closed terminal to be reported", err)
		}
	})
}
