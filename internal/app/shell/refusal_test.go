package shell

import (
	"errors"
	"strings"
	"testing"

	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/ui/style"
)

func TestGoldenTheRefusalOfAMachineThatCannotSandboxMatchesTheGolden(t *testing.T) {
	t.Cleanup(style.Init(&strings.Builder{}))

	drawn := style.FormatError(wrapSandboxRefusal(errors.New("landlock is not available on this kernel"))) + "\n"

	golden.Assert(t, "refusal.txt", drawn)
}

func TestAWaivedSandboxIsNeverRefused(t *testing.T) {
	if err := wrapSandboxRefusal(nil); err != nil {
		t.Errorf("got %v, want a machine that can sandbox to be let through", err)
	}
}
