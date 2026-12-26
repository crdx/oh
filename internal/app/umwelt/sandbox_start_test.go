package umwelt

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"crdx.org/oh/internal/sandbox"
)

func TestAMachineWithoutNamespacesRefusesToStartUnlessUnconfined(t *testing.T) {
	if err := sandbox.CheckAvailable(); err != nil {
		t.Skip(err)
	}

	rig := newInteractiveRig(t, "Unconfined answer.")
	run := func(arguments ...string) (string, error) {
		withoutNamespaces := `echo 0 > /proc/sys/user/max_net_namespaces && exec "$0" "$@"`
		command := exec.CommandContext(t.Context(), "/bin/sh", append([]string{"-c", withoutNamespaces, rig.binary}, arguments...)...) //nolint:gosec // running the binary under test
		command.Env = rig.environment
		command.Dir = rig.workspace
		command.SysProcAttr = &syscall.SysProcAttr{
			Cloneflags:  syscall.CLONE_NEWUSER,
			UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
			GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		}
		output, err := command.CombinedOutput()
		return string(output), err
	}

	output, err := run("-p", "-m", "opencode-go/fake", "a question")
	if err == nil || !strings.Contains(output, "his machine cannot sandbox commands") || !strings.Contains(output, "--yolo") {
		t.Errorf("got %v, want a refusal that says how to go on:\n%s", err, output)
	}
	if stored := rig.storedSessions(); len(stored) != 0 {
		t.Errorf("a refused start stored %d sessions, want none", len(stored))
	}

	output, err = run("-p", "--yolo", "-m", "opencode-go/fake", "a question")
	if err != nil || !strings.Contains(output, "Unconfined answer.") {
		t.Errorf("got %v, want an unconfined session to need no namespaces:\n%s", err, output)
	}
}

func TestSwitchingSessionsClosesTheSandboxOfTheLast(t *testing.T) {
	if err := sandbox.CheckAvailable(); err != nil {
		t.Skip(err)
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
