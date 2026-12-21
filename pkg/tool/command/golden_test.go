package command_test

import (
	"fmt"
	"strings"
	"testing"

	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/tool/command"
)

func TestGoldenAnOversizedCommandNamesItsOmittedOutput(t *testing.T) {
	subject, err := command.New(command.Declaration{
		Name:        "large",
		Description: "emit a large foreground result",
		Command:     []string{writeScript(t, `{ printf '%1048576s' ' ' | tr ' ' x; printf tail; } >&2; exit 1`)},
	}, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	output, err := call(t, subject, `{}`)
	if err == nil {
		t.Fatal("a command that exited 1 succeeded")
	}
	notice, retained, found := strings.Cut(strings.TrimPrefix(output, "exit(1):\n"), "\n")
	if !found {
		t.Fatalf("bounded output has no notice: %q", output)
	}
	if !strings.HasSuffix(retained, "tail") {
		t.Fatal("bounded output did not retain the command's tail")
	}
	body := strings.TrimSuffix(retained, "tail")
	if body != strings.Repeat("x", len(body)) {
		t.Fatal("bounded output changed the retained command bytes")
	}
	summary := fmt.Sprintf("%s\nretained: %d bytes\nsuffix: %s\n", notice, len(retained), retained[len(retained)-len("tail"):])
	golden.Assert(t, "oversized-output.txt", summary)
}
