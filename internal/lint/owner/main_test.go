package main

import (
	"reflect"
	"testing"

	"crdx.org/oh/internal/lint/runner"
)

func TestAnalyse(t *testing.T) {
	const menuChoice = "package example\n\nvar choose = menu.ChooseIndex\n"
	const approvalChoice = "package example\n\nvar label = tr.DenyOption\n"
	const cut = "package example\n\nvar title = width.Elide(text, room)\n"
	for name, test := range map[string]struct {
		filename string
		source   string
		expected []string
	}{
		"a menu in the setup": {filename: "internal/app/onboarding/onboarding.go", source: menuChoice},
		"a menu elsewhere": {
			filename: "internal/app/umwelt/main.go",
			source:   menuChoice,
			expected: []string{"internal/app/umwelt/main.go:3:14: " + approvalMessage},
		},
		"an approval choice in the prompt": {filename: "internal/app/approval/choice.go", source: approvalChoice},
		"an approval choice elsewhere": {
			filename: "internal/app/umwelt/main.go",
			source:   approvalChoice,
			expected: []string{"internal/app/umwelt/main.go:3:13: " + approvalMessage},
		},
		"a cut in the rules": {filename: "pkg/ui/fit/fit.go", source: cut},
		"a cut elsewhere": {
			filename: "pkg/ui/table/table.go",
			source:   cut,
			expected: []string{"pkg/ui/table/table.go:3:13: " + fitMessage},
		},
		"other text elsewhere": {
			filename: "internal/app/umwelt/main.go",
			source:   "package example\n\nvar label = tr.LookupQuestion\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			diagnostics, err := runner.CheckSource(analyse, test.filename, []byte(test.source))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			var actual []string
			for _, found := range diagnostics {
				actual = append(actual, found.Position.String()+": "+found.Message)
			}
			if !reflect.DeepEqual(actual, test.expected) {
				t.Errorf("got %v, want %v", actual, test.expected)
			}
		})
	}
}
