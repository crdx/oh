package sandbox

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	offsetNr      = 0
	offsetArch    = 4
	offsetArgZero = 16
	argumentSize  = 8
)

const newestReviewedSyscall = 472

const (
	unshareAllowedFlags = unix.CLONE_THREAD | unix.CLONE_FS | unix.CLONE_SIGHAND | unix.CLONE_VM | unix.CLONE_FILES |
		unix.CLONE_SYSVSEM | unix.CLONE_NEWNS | unix.CLONE_NEWUTS | unix.CLONE_NEWIPC | unix.CLONE_NEWNET |
		unix.CLONE_NEWUSER | unix.CLONE_NEWPID | unix.CLONE_NEWCGROUP | unix.CLONE_NEWTIME
	openTreeAllowedFlags = unix.OPEN_TREE_CLONE | unix.OPEN_TREE_CLOEXEC | unix.AT_EMPTY_PATH | unix.AT_NO_AUTOMOUNT |
		unix.AT_RECURSIVE | unix.AT_SYMLINK_NOFOLLOW
	fsmountAllowedFlags = unix.FSMOUNT_CLOEXEC
)

type flagLimit struct {
	number       uint32
	argument     uint32
	allowedFlags uint32
}

var unavailableSyscalls = []uint32{
	unix.SYS_CLONE3,
	unix.SYS_IO_URING_SETUP,
	unix.SYS_IO_URING_ENTER,
	unix.SYS_IO_URING_REGISTER,
}

var flagLimits = []flagLimit{
	{number: unix.SYS_UNSHARE, argument: 0, allowedFlags: unshareAllowedFlags},
	{number: unix.SYS_OPEN_TREE, argument: 2, allowedFlags: openTreeAllowedFlags},
	{number: unix.SYS_OPEN_TREE_ATTR, argument: 2, allowedFlags: openTreeAllowedFlags},
	{number: unix.SYS_FSMOUNT, argument: 1, allowedFlags: fsmountAllowedFlags},
}

const (
	actionKillProcess = 0x80000000
	actionErrno       = 0x00050000
	actionAllow       = 0x7fff0000
)

const seccompSetModeFilter = 1

func listBlockedFamilies(isUnixSocketScoped bool) []uint32 {
	families := []uint32{unix.AF_PACKET, unix.AF_NETLINK}
	if !isUnixSocketScoped {
		families = append(families, unix.AF_UNIX)
	}

	return families
}

func applySeccomp(isUnixSocketScoped bool) error {
	filter, err := buildFilter(isUnixSocketScoped)
	if err != nil {
		return err
	}

	program := unix.SockFprog{
		Len:    uint16(len(filter)), //nolint:gosec // the filter is a fixed handful of instructions
		Filter: &filter[0],
	}

	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("could not set no_new_privs: %w", err)
	}

	_, _, errno := unix.Syscall(
		unix.SYS_SECCOMP,
		uintptr(seccompSetModeFilter),
		0,
		uintptr(unsafe.Pointer(&program)), //nolint:gosec // the syscall takes the program by address
	)

	if errno != 0 {
		return fmt.Errorf("could not install the syscall filter: %w", errno)
	}

	return nil
}

func buildFilter(isUnixSocketScoped bool) ([]unix.SockFilter, error) {
	target, err := resolveArchitecture()
	if err != nil {
		return nil, err
	}

	blockedSocketFamilies := listBlockedFamilies(isUnixSocketScoped)
	filter := []unix.SockFilter{
		load(offsetArch),
		jumpIfEqual(target.audit, 1, 0),
		ret(actionKillProcess),
		load(offsetNr),
		jumpIfGreaterOrEqual(newestReviewedSyscall+1, 0, 1),
		ret(actionErrno | uint32(unix.ENOSYS)),
	}

	for _, number := range unavailableSyscalls {
		filter = append(
			filter,
			jumpIfEqual(number, 0, 1),
			ret(actionErrno|uint32(unix.ENOSYS)),
		)
	}

	for _, limit := range flagLimits {
		filter = append(
			filter,
			jumpIfEqual(limit.number, 0, 4),
			load(offsetArgZero+limit.argument*argumentSize),
			jumpIfAnySet(^limit.allowedFlags, 0, 1),
			ret(actionErrno|uint32(unix.EINVAL)),
			ret(actionAllow),
		)
	}

	filter = append(
		filter,
		jumpIfEqual(target.socket, 0, uint8(len(blockedSocketFamilies)+1)), //nolint:gosec // a fixed handful
		load(offsetArgZero),
	)

	for i, family := range blockedSocketFamilies {
		//nolint:gosec // a fixed handful
		filter = append(filter, jumpIfEqual(family, uint8(len(blockedSocketFamilies)-i), 0))
	}

	filter = append(
		filter,
		ret(actionAllow),
		ret(actionErrno|uint32(unix.EAFNOSUPPORT)),
	)

	return filter, nil
}

type target struct {
	audit  uint32
	socket uint32
}

func resolveArchitecture() (target, error) {
	switch runtime.GOARCH {
	case "amd64":
		return target{audit: unix.AUDIT_ARCH_X86_64, socket: 41}, nil
	case "arm64":
		return target{audit: unix.AUDIT_ARCH_AARCH64, socket: 198}, nil
	default:
		return target{}, fmt.Errorf("no syscall filter is defined for %s", runtime.GOARCH)
	}
}

func load(offset uint32) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset}
}

func jumpIfEqual(value uint32, whenTrue uint8, whenFalse uint8) unix.SockFilter {
	return unix.SockFilter{
		Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K,
		Jt:   whenTrue,
		Jf:   whenFalse,
		K:    value,
	}
}

func jumpIfAnySet(flags uint32, whenTrue uint8, whenFalse uint8) unix.SockFilter {
	return unix.SockFilter{
		Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K,
		Jt:   whenTrue,
		Jf:   whenFalse,
		K:    flags,
	}
}

func jumpIfGreaterOrEqual(value uint32, whenTrue uint8, whenFalse uint8) unix.SockFilter {
	return unix.SockFilter{
		Code: unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K,
		Jt:   whenTrue,
		Jf:   whenFalse,
		K:    value,
	}
}

func ret(action uint32) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: action}
}
