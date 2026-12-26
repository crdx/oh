package read_test

import (
	"fmt"
	"strings"
	"testing"

	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/tool/middleware/truncate"
	"crdx.org/oh/pkg/toolbox/read"
)

func TestGoldenATruncatedReadNamesWhereToContinue(t *testing.T) {
	const outputLimit = 14

	tests := []struct {
		name      string
		content   string
		arguments string
		isSaved   bool
	}{
		{
			name:      "a whole multiline file",
			content:   "alpha\nbravo\ncharlie\ndelta\necho\n",
			arguments: `{"path":"notes.txt"}`,
		},
		{
			name:      "a range beginning after the first line",
			content:   "alpha\nbravo\ncharlie\ndelta\necho\n",
			arguments: `{"path":"notes.txt","offset":3}`,
		},
		{
			name:      "a line too long to return whole",
			content:   strings.Repeat("x", 20) + "\nshort\n",
			arguments: `{"path":"notes.txt"}`,
			isSaved:   true,
		},
	}

	var drawn strings.Builder
	for _, test := range tests {
		root := testRoot(t, "notes.txt", test.content)
		limit := truncate.NewLimit(outputLimit)
		savedOutputs := 0
		save := func(string) (string, error) {
			savedOutputs++
			return "/state/sessions/tame-impala/drops/output.txt", nil
		}

		subject := truncate.WrapTool(read.New(root, file.NewSnapshots()), limit, save)
		call, err := subject.Parse(test.arguments)
		if err != nil {
			t.Fatal(err)
		}
		result, err := call.Exec(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if wasSaved := savedOutputs > 0; wasSaved != test.isSaved {
			t.Errorf("%s: saved output is %t, want %t", test.name, wasSaved, test.isSaved)
		}

		fmt.Fprintf(&drawn, "=== %s ===\n%s\n\n", test.name, result.Output)
	}

	golden.Assert(t, "truncated.txt", strings.TrimRight(drawn.String(), "\n")+"\n")
}
