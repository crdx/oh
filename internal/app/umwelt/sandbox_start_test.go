package umwelt

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"crdx.org/oh/internal/sandbox/keeper"
)

func TestSwitchingSessionsClosesTheSandboxOfTheLast(t *testing.T) {
	keeperProcess, err := keeper.Open(t.Context())
	if err != nil {
		t.Skipf("the keeper is unavailable: %v", err)
	}
	if err := keeperProcess.Close(); err != nil {
		t.Fatal(err)
	}

	rig := newInteractiveRig(t)
	session := rig.start("-m", "opencode-go/fake")
	session.waitFor(readyBanner)

	switchSession := func(started int) {
		session.typeText("/new -m opencode-go/fake" + pressEnter)
		session.waitForCount(readyBanner, started)
	}
	switchSession(2)
	opened := session.countSockets()
	switchSession(3)
	switchSession(4)
	if got := session.countSockets(); got > opened {
		t.Errorf("two more sessions left %d sockets open, want no more than %d", got, opened)
	}
	session.quit()
}

func (self *interactiveSession) countSockets() int {
	self.t.Helper()

	descriptors, err := filepath.Glob(filepath.Join("/proc", strconv.Itoa(self.command.Process.Pid), "fd", "*"))
	if err != nil {
		self.t.Fatal(err)
	}
	count := 0
	for _, descriptor := range descriptors {
		if target, err := os.Readlink(descriptor); err == nil && strings.HasPrefix(target, "socket:") {
			count++
		}
	}
	return count
}
