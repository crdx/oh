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

	drawn := style.FormatError(WrapSandboxRefusal(errors.New("landlock is not available on this kernel"))) + "\n"

	golden.Assert(t, "refusal.txt", drawn)
}
