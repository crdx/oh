//go:build oh_grep_test

package umwelt

import (
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/internal/sandbox/testexec"
)

func buildGrepRunner(isUnconfined bool) sandbox.ArgvRunner {
	if isUnconfined {
		return sandbox.BuildUnconfinedArgv()
	}
	return testexec.New()
}
