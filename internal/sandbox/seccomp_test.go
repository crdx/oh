package sandbox

import (
	"errors"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestTheSocketFilterAllowsOnlyNamespacedNetworking(t *testing.T) {
	target, err := resolveArchitecture()
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name               string
		isUnixSocketScoped bool
		unixAction         uint32
	}{
		{name: "before Unix socket isolation", unixAction: actionErrno | uint32(unix.EAFNOSUPPORT)},
		{name: "with Unix socket isolation", isUnixSocketScoped: true, unixAction: actionAllow},
	} {
		t.Run(test.name, func(t *testing.T) {
			filter, err := buildFilter(test.isUnixSocketScoped)
			if err != nil {
				t.Fatal(err)
			}

			for family, want := range map[uint32]uint32{
				unix.AF_INET:    actionAllow,
				unix.AF_INET6:   actionAllow,
				unix.AF_UNIX:    test.unixAction,
				unix.AF_PACKET:  actionErrno | uint32(unix.EAFNOSUPPORT),
				unix.AF_NETLINK: actionErrno | uint32(unix.EAFNOSUPPORT),
			} {
				if got := evaluate(filter, target.audit, target.socket, family); got != want {
					t.Errorf("family %d: got action %#x, want %#x", family, got, want)
				}
			}

			if got := evaluate(filter, target.audit, target.socket+1, unix.AF_UNIX); got != actionAllow {
				t.Errorf("an unrelated syscall got action %#x, want allow", got)
			}
			if got := evaluate(filter, 0, target.socket, unix.AF_INET); got != actionKillProcess {
				t.Errorf("the wrong architecture got action %#x, want kill", got)
			}
			for _, number := range []uint32{x32SyscallBase, x32SyscallBase + target.socket} {
				if got := evaluate(filter, target.audit, number, unix.AF_UNIX); got != actionErrno|uint32(unix.ENOSYS) {
					t.Errorf("an x32 syscall got action %#x, want errno", got)
				}
			}
		})
	}
}

func TestTheSyscallFilterAllowsProcessSessions(t *testing.T) {
	target, err := resolveArchitecture()
	if err != nil {
		t.Fatal(err)
	}

	filter, err := buildFilter(true)
	if err != nil {
		t.Fatal(err)
	}

	for _, number := range []uint32{uint32(unix.SYS_SETPGID), uint32(unix.SYS_SETSID)} {
		if got := evaluate(filter, target.audit, number, 0); got != actionAllow {
			t.Errorf("syscall %d: got action %#x, want allow", number, got)
		}
	}
}

func TestAFilterWithoutUnixSocketIsolationRefusesThemOutright(t *testing.T) {
	if !insideChildProcess() {
		runAgainInChildProcess(t)
		return
	}

	requireNoOuterSocketFilter(t, unix.AF_UNIX)

	if err := applySeccomp(false); err != nil {
		t.Fatalf("could not install the filter: %v", err)
	}

	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		_ = unix.Close(fd)
		t.Fatal("a Unix socket was allowed when landlock could not confine it")
	}
	if !errors.Is(err, unix.EAFNOSUPPORT) {
		t.Errorf("got %v, want the filter's refusal", err)
	}
}

func TestTheFilterLeavesNoNewPrivilegesBehindIt(t *testing.T) {
	if !insideChildProcess() {
		runAgainInChildProcess(t)
		return
	}

	if err := applySeccomp(true); err != nil {
		t.Fatalf("could not install the filter: %v", err)
	}

	set, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	if err != nil {
		t.Fatalf("could not read no_new_privs: %v", err)
	}
	if set != 1 {
		t.Error("a confined command could still gain privileges through a setuid binary")
	}
}

func evaluate(filter []unix.SockFilter, arch uint32, number uint32, arguments ...uint32) uint32 {
	var accumulator uint32

	for at := 0; at < len(filter); {
		instruction := filter[at]

		switch instruction.Code {
		case unix.BPF_LD | unix.BPF_W | unix.BPF_ABS:
			switch instruction.K {
			case offsetArch:
				accumulator = arch
			case offsetNr:
				accumulator = number
			default:
				accumulator = 0
				if index := int(instruction.K-offsetArgZero) / argumentSize; index < len(arguments) {
					accumulator = arguments[index]
				}
			}
			at++
		case unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K:
			if accumulator == instruction.K {
				at += int(instruction.Jt) + 1
			} else {
				at += int(instruction.Jf) + 1
			}
		case unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K:
			if accumulator&instruction.K != 0 {
				at += int(instruction.Jt) + 1
			} else {
				at += int(instruction.Jf) + 1
			}
		case unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K:
			if accumulator >= instruction.K {
				at += int(instruction.Jt) + 1
			} else {
				at += int(instruction.Jf) + 1
			}
		case unix.BPF_RET | unix.BPF_K:
			return instruction.K
		default:
			panic("unknown filter instruction")
		}
	}

	panic("filter did not return")
}

func TestTheFilterMakesIOUringUnavailable(t *testing.T) {
	target, err := resolveArchitecture()
	if err != nil {
		t.Fatal(err)
	}

	filter, err := buildFilter(true)
	if err != nil {
		t.Fatal(err)
	}

	for _, number := range []uint32{unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER} {
		if got := evaluate(filter, target.audit, number); got != actionErrno|uint32(unix.ENOSYS) {
			t.Errorf("syscall %d: got action %#x, want ENOSYS", number, got)
		}
	}
}

func TestAnInstalledFilterMakesIOUringUnavailable(t *testing.T) {
	if !insideChildProcess() {
		runAgainInChildProcess(t)
		return
	}

	if err := applySeccomp(true); err != nil {
		t.Fatalf("could not install the filter: %v", err)
	}

	var parameters [ioUringParametersSize]byte
	descriptor, _, errno := unix.Syscall(
		unix.SYS_IO_URING_SETUP,
		1,
		uintptr(unsafe.Pointer(&parameters)), //nolint:gosec // the syscall takes the parameters by address
		0,
	)
	if errno == 0 {
		_ = unix.Close(int(descriptor))
	}
	if errno != unix.ENOSYS {
		t.Errorf("io_uring_setup got fd %d and %v, want ENOSYS", descriptor, errno)
	}
}

func TestAnInstalledFilterRefusesTheX32ABI(t *testing.T) {
	if !insideChildProcess() {
		runAgainInChildProcess(t)
		return
	}

	if err := applySeccomp(false); err != nil {
		t.Fatalf("could not install the filter: %v", err)
	}

	fd, _, errno := unix.Syscall(
		uintptr(unix.SYS_SOCKET)+x32SyscallBase,
		uintptr(unix.AF_UNIX),
		uintptr(unix.SOCK_STREAM),
		0,
	)
	if errno == 0 {
		_ = unix.Close(int(fd))
	}
	if errno != unix.ENOSYS {
		t.Errorf("an x32 syscall got fd %d and %v, want the filter's refusal", fd, errno)
	}
}

func requireNoOuterSocketFilter(t *testing.T, families ...int) {
	t.Helper()

	for _, family := range families {
		descriptor, err := unix.Socket(family, unix.SOCK_DGRAM, 0)
		if err == nil {
			_ = unix.Close(descriptor)
			continue
		}

		if errors.Is(err, unix.EAFNOSUPPORT) {
			t.Skipf(
				"family %d is already refused before this test installs anything, "+
					"so an outer filter has decided it and a stacked one can only narrow further",
				family,
			)
		}
	}
}

func TestTheFilterRefusesOnlyMountNamespacesThatCanLeaveAMountBehind(t *testing.T) {
	target, err := resolveArchitecture()
	if err != nil {
		t.Fatal(err)
	}

	filter, err := buildFilter(true)
	if err != nil {
		t.Fatal(err)
	}

	refused := actionErrno | uint32(unix.EINVAL)
	for _, test := range []struct {
		name      string
		number    uint32
		arguments []uint32
		want      uint32
	}{
		{"an empty mount namespace", unix.SYS_UNSHARE, []uint32{unshareEmptyMountNamespace | unix.CLONE_NEWNS}, refused},
		{"a copied mount namespace", unix.SYS_UNSHARE, []uint32{unix.CLONE_NEWUSER | unix.CLONE_NEWNS}, actionAllow},
		{"a tree in a new namespace", unix.SYS_OPEN_TREE, []uint32{0, 0, openTreeNamespace | unix.OPEN_TREE_CLONE}, refused},
		{"a detached tree", unix.SYS_OPEN_TREE, []uint32{0, 0, unix.OPEN_TREE_CLONE}, actionAllow},
		{"a tree with attributes in a new namespace", unix.SYS_OPEN_TREE_ATTR, []uint32{0, 0, openTreeNamespace}, refused},
		{"a detached tree with attributes", unix.SYS_OPEN_TREE_ATTR, []uint32{0, 0, unix.OPEN_TREE_CLONE}, actionAllow},
		{"a new filesystem in a new namespace", unix.SYS_FSMOUNT, []uint32{0, fsmountNamespace}, refused},
		{"a detached new filesystem", unix.SYS_FSMOUNT, []uint32{0, unix.FSMOUNT_CLOEXEC}, actionAllow},
		{"clone3, whose flags the filter cannot read", unix.SYS_CLONE3, nil, actionErrno | uint32(unix.ENOSYS)},
		{"clone with a copied mount namespace", unix.SYS_CLONE, []uint32{unix.CLONE_NEWUSER | unix.CLONE_NEWNS}, actionAllow},
	} {
		if got := evaluate(filter, target.audit, test.number, test.arguments...); got != test.want {
			t.Errorf("%s: got action %#x, want %#x", test.name, got, test.want)
		}
	}
}

func TestTheFilterRefusesFlagsItHasNotReviewed(t *testing.T) {
	target, err := resolveArchitecture()
	if err != nil {
		t.Fatal(err)
	}

	filter, err := buildFilter(true)
	if err != nil {
		t.Fatal(err)
	}

	refused := actionErrno | uint32(unix.EINVAL)
	for _, test := range []struct {
		name      string
		number    uint32
		arguments []uint32
		want      uint32
	}{
		{"every reviewed unshare flag", unix.SYS_UNSHARE, []uint32{unshareAllowedFlags}, actionAllow},
		{"an unshare flag outside the review", unix.SYS_UNSHARE, []uint32{unix.CLONE_NEWNS | unix.CLONE_IO}, refused},
		{"every reviewed open_tree flag", unix.SYS_OPEN_TREE, []uint32{0, 0, openTreeAllowedFlags}, actionAllow},
		{"an open_tree flag outside the review", unix.SYS_OPEN_TREE, []uint32{0, 0, unix.OPEN_TREE_CLONE | unreviewedFlag}, refused},
		{"every reviewed open_tree_attr flag", unix.SYS_OPEN_TREE_ATTR, []uint32{0, 0, openTreeAllowedFlags}, actionAllow},
		{"an open_tree_attr flag outside the review", unix.SYS_OPEN_TREE_ATTR, []uint32{0, 0, unreviewedFlag}, refused},
		{"every reviewed fsmount flag", unix.SYS_FSMOUNT, []uint32{0, fsmountAllowedFlags}, actionAllow},
		{"an fsmount flag outside the review", unix.SYS_FSMOUNT, []uint32{0, unreviewedFlag}, refused},
	} {
		if got := evaluate(filter, target.audit, test.number, test.arguments...); got != test.want {
			t.Errorf("%s: got action %#x, want %#x", test.name, got, test.want)
		}
	}
}

func TestTheFilterRefusesSyscallsNewerThanItHasReviewed(t *testing.T) {
	target, err := resolveArchitecture()
	if err != nil {
		t.Fatal(err)
	}

	filter, err := buildFilter(true)
	if err != nil {
		t.Fatal(err)
	}

	for number, want := range map[uint32]uint32{
		unix.SYS_OPEN_TREE_ATTR:   actionAllow,
		newestReviewedSyscall:     actionAllow,
		newestReviewedSyscall + 1: actionErrno | uint32(unix.ENOSYS),
		x32SyscallBase - 1:        actionErrno | uint32(unix.ENOSYS),
	} {
		if got := evaluate(filter, target.audit, number); got != want {
			t.Errorf("syscall %d: got action %#x, want %#x", number, got, want)
		}
	}
}

func TestAnInstalledFilterRefusesAMountNamespaceThatCanLeaveAMountBehind(t *testing.T) {
	if !insideChildProcess() {
		runAgainInChildProcessWith(t, privateMountNamespace())
		return
	}

	runtime.LockOSThread()

	if err := applySeccomp(true); err != nil {
		t.Fatalf("could not install the filter: %v", err)
	}

	for _, test := range []struct {
		name      string
		number    uintptr
		arguments [3]uintptr
		want      unix.Errno
	}{
		{"an empty mount namespace", unix.SYS_UNSHARE, [3]uintptr{unshareEmptyMountNamespace | unix.CLONE_NEWNS}, unix.EINVAL},
		{"a copied mount namespace", unix.SYS_UNSHARE, [3]uintptr{unix.CLONE_NEWNS}, 0},
		{"a tree in a new namespace", unix.SYS_OPEN_TREE, [3]uintptr{badDescriptor, emptyNameAddress(), unix.AT_EMPTY_PATH | openTreeNamespace}, unix.EINVAL},
		{"a detached tree", unix.SYS_OPEN_TREE, [3]uintptr{badDescriptor, emptyNameAddress(), unix.AT_EMPTY_PATH | unix.OPEN_TREE_CLONE}, unix.EBADF},
		{"a tree with attributes in a new namespace", unix.SYS_OPEN_TREE_ATTR, [3]uintptr{badDescriptor, emptyNameAddress(), unix.AT_EMPTY_PATH | openTreeNamespace}, unix.EINVAL},
		{"a detached tree with attributes", unix.SYS_OPEN_TREE_ATTR, [3]uintptr{badDescriptor, emptyNameAddress(), unix.AT_EMPTY_PATH | unix.OPEN_TREE_CLONE}, unix.EBADF},
		{"a new filesystem in a new namespace", unix.SYS_FSMOUNT, [3]uintptr{badDescriptor, fsmountNamespace}, unix.EINVAL},
		{"a detached new filesystem", unix.SYS_FSMOUNT, [3]uintptr{badDescriptor, 0}, unix.EBADF},
		{"clone3", unix.SYS_CLONE3, [3]uintptr{}, unix.ENOSYS},
	} {
		if _, _, errno := unix.RawSyscall(test.number, test.arguments[0], test.arguments[1], test.arguments[2]); errno != test.want {
			t.Errorf("%s: got %v, want %v", test.name, errno, test.want)
		}
	}
}

const badDescriptor = ^uintptr(0)

const x32SyscallBase = 0x40000000

const ioUringParametersSize = 120

const (
	unshareEmptyMountNamespace = 0x00100000
	openTreeNamespace          = 1 << 1
	fsmountNamespace           = 1 << 1
	unreviewedFlag             = 1 << 30
)

var emptyName [1]byte

func emptyNameAddress() uintptr {
	return uintptr(unsafe.Pointer(&emptyName)) //nolint:gosec // the syscall reads the name by address
}
