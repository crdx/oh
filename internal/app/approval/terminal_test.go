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

func askWith(t *testing.T, respond func(keys chan key.Key)) (string, error) {
	t.Helper()

	var terminal bytes.Buffer
	keys := make(chan key.Key)
	answers := make(chan error, 1)
	go func() {
		screen := output.NewTerminalOfSize(&terminal, 40, 8)
		prompt := Prompt{Label: "Allow this?", Detail: strings.Repeat("a row\n", 20) + "the last row"}
		answers <- answerFrom(t.Context(), keys, nil, screen, prompt)
	}()
	synctest.Wait()
	respond(keys)
	err := <-answers
	return terminal.String(), err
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
		respond   func(chan key.Key)
		isRefused bool
	}{
		"allow":    {respond: press(enter)},
		"deny":     {respond: press(left, enter), isRefused: true},
		"cancel":   {respond: press(key.Key{Code: key.Escape}), isRefused: true},
		"paste":    {respond: press(key.Key{Code: key.Paste, Text: "\r"}, left, enter), isRefused: true},
		"no reply": {respond: func(chan key.Key) { time.Sleep(permission.DefaultApprovalTimeout) }, isRefused: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				screen, err := askWith(t, test.respond)
				if _, isRefused := errors.AsType[*tool.ExplanationError](err); isRefused != test.isRefused ||
					!test.isRefused && err != nil {
					t.Errorf("got answer %v, want it refused: %t", err, test.isRefused)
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
		if _, err := askWith(t, func(keys chan key.Key) { close(keys) }); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("got %v, want the closed terminal to be reported", err)
		}
	})
}
