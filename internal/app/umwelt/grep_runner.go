//go:build !oh_grep_test

package umwelt

import "crdx.org/oh/internal/sandbox"

func buildGrepRunner(isUnconfined bool) sandbox.ArgvRunner {
	return sandbox.ChooseArgv(isUnconfined)
}
