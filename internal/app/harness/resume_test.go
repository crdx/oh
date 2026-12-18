package harness

import (
	"errors"
	"testing"
)

func TestTheResumeProgramIsTheNameOrTheExecutableItWasStartedAs(t *testing.T) {
	errMissing := errors.New("missing")
	for name, test := range map[string]struct {
		startedAs  string
		executable string
		err        error
		want       string
		isFound    bool
	}{
		"a name on the path":       {"oh", "/usr/bin/oh", nil, "oh", true},
		"another name":             {"oh-next", "/usr/bin/oh-next", nil, "oh-next", true},
		"a relative path":          {"./oh", "/home/me/build/oh", nil, "/home/me/build/oh", true},
		"an absolute path":         {"/opt/oh/oh", "/opt/oh/oh", nil, "/opt/oh/oh", true},
		"no name":                  {"", "/usr/bin/oh", nil, "/usr/bin/oh", true},
		"a path but no executable": {"./oh", "", errMissing, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			program, isFound := resumeProgram(test.startedAs, func() (string, error) { return test.executable, test.err })
			if program != test.want || isFound != test.isFound {
				t.Errorf("got %q, %v, want %q, %v", program, isFound, test.want, test.isFound)
			}
		})
	}
}
