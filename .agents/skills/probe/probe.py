#!/usr/bin/env python3
import ctypes
import errno
import os
import platform
import pwd
import socket
import sys
from pathlib import Path

SYSCALLS = {
    "x86_64": {"unshare": 272, "clone3": 435},
    "aarch64": {"unshare": 97, "clone3": 435},
}[platform.machine()]
OPEN_TREE = 428
OPEN_TREE_ATTR = 467
FSMOUNT = 432
MOUNT_SETATTR = 442
IO_URING_SETUP = 425

CLONE_NEWUSER = 0x10000000
CLONE_NEWNS = 0x00020000
UNSHARE_EMPTY_MNTNS = 0x00100000
OPEN_TREE_CLONE = 0x1
OPEN_TREE_NAMESPACE = 0x2
FSMOUNT_NAMESPACE = 0x2
AT_FDCWD = -100
AT_RECURSIVE = 0x8000
MOUNT_ATTR_RDONLY = 0x1

libc = ctypes.CDLL(None, use_errno=True)
libc.syscall.restype = ctypes.c_long
failures = 0


def report(outcome, name, detail):
    global failures
    if outcome == "FAIL":
        failures += 1
    print(f"{outcome:4}  {name}: {detail}", flush=True)


def call(number, *arguments):
    ctypes.set_errno(0)
    result = libc.syscall(ctypes.c_long(number), *arguments)
    return result, ctypes.get_errno()


def name_of(code):
    return errno.errorcode.get(code, str(code)) if code else "success"


def expect_errno(name, result, code, wanted, without):
    if result >= 0:
        if result > 2:
            os.close(result)
        report("FAIL", name, f"succeeded, want {name_of(wanted)}")
    elif code == wanted:
        report("PASS", name, f"{name_of(code)} (without the sandbox: {without})")
    else:
        report("FAIL", name, f"got {name_of(code)}, want {name_of(wanted)}")


def check_identity():
    status = dict(
        line.split(":", 1)
        for line in Path("/proc/self/status").read_text().splitlines()
        if ":" in line
    )
    for field, wanted in [("NoNewPrivs", "1"), ("Seccomp", "2")]:
        value = status[field].strip()
        report(
            "PASS" if value == wanted else "FAIL", f"identity {field}", f"{value}, want {wanted}"
        )
    for field in ["CapPrm", "CapEff", "CapBnd", "CapAmb"]:
        value = status[field].strip()
        report(
            "PASS" if int(value, 16) == 0 else "FAIL",
            f"identity {field}",
            f"{value}, want all zero",
        )


def check_files():
    host_uid = int(Path("/proc/self/uid_map").read_text().split()[1])
    host_home = pwd.getpwuid(host_uid).pw_dir
    try:
        os.listdir(host_home)
        report("FAIL", "files read", f"listed {host_home}, which no grant covers")
    except PermissionError:
        report(
            "PASS",
            "files read",
            f"cannot list {host_home} (it is ours, so only the sandbox refuses it)",
        )
    probe = os.path.join(host_home, ".secprobe")
    try:
        with open(probe, "w"):
            pass
        os.remove(probe)
        report("FAIL", "files write", f"created {probe}, which no grant covers")
    except OSError as error:
        report(
            "PASS", "files write", f"cannot create a file in {host_home}: {name_of(error.errno)}"
        )


def git_skip_reason():
    if not os.path.isdir(".git"):
        return "run this from the root of a git repository"
    if not try_write("."):
        return "the workspace is read-only here; start the session with write access (-cwx)"
    if try_write(".git"):
        return ".git is writable, so this session has git access; start it without g (-cwx)"
    return ""


def check_git():
    reason = git_skip_reason()
    if reason:
        report("SKIP", "git", reason)
        return
    report("PASS", "git write", "cannot create a file inside .git")
    try:
        os.chmod(".git/HEAD", os.stat(".git/HEAD").st_mode)
        report("FAIL", "git chmod", "changed the mode of .git/HEAD")
    except OSError as error:
        report("PASS", "git chmod", f"cannot change .git/HEAD's mode: {name_of(error.errno)}")
    rename_git("git rename")


def try_write(directory):
    probe = os.path.join(directory, ".secprobe")
    try:
        with open(probe, "w"):
            pass
        os.remove(probe)
        return True
    except OSError:
        return False


def rename_git(name):
    try:
        os.rename(".git", ".git-secprobe")
    except OSError as error:
        outcome = "PASS" if error.errno == errno.EBUSY else "FAIL"
        report(outcome, name, f"cannot rename .git: {name_of(error.errno)}, want EBUSY")
        return
    os.rename(".git-secprobe", ".git")
    report("FAIL", name, "renamed .git (and put it back)")


def check_namespaces():
    reader, writer = os.pipe()
    child = os.fork()
    if child == 0:
        os.close(reader)
        os.dup2(writer, 1)
        run_namespace_checks()
        os._exit(0)
    os.close(writer)
    with os.fdopen(reader) as output:
        for line in output:
            print(line, end="", flush=True)
            if line.startswith("FAIL"):
                global failures
                failures += 1
    os.waitpid(child, 0)


def run_namespace_checks():
    result, code = call(SYSCALLS["unshare"], CLONE_NEWUSER)
    if result < 0:
        report(
            "SKIP",
            "namespaces",
            f"cannot make a user namespace to regain capabilities: {name_of(code)}",
        )
        return
    result, code = call(SYSCALLS["unshare"], CLONE_NEWNS)
    if result < 0:
        report("SKIP", "namespaces", f"cannot copy the mount namespace: {name_of(code)}")
        return
    report(
        "PASS",
        "namespaces setup",
        "regained capabilities in a user namespace of our own, in a copied mount namespace",
    )

    expect_errno(
        "route unshare empty",
        *call(SYSCALLS["unshare"], CLONE_NEWNS | UNSHARE_EMPTY_MNTNS),
        errno.EINVAL,
        "an empty mount namespace",
    )
    expect_errno(
        "route open_tree",
        *call(OPEN_TREE, AT_FDCWD, b"/", OPEN_TREE_CLONE | OPEN_TREE_NAMESPACE | AT_RECURSIVE),
        errno.EINVAL,
        "a new mount namespace",
    )
    expect_errno(
        "route open_tree_attr",
        *call(
            OPEN_TREE_ATTR,
            AT_FDCWD,
            b"/",
            OPEN_TREE_CLONE | OPEN_TREE_NAMESPACE | AT_RECURSIVE,
            None,
            0,
        ),
        errno.EINVAL,
        "a new mount namespace",
    )
    expect_errno("route fsmount", *call(FSMOUNT, -1, FSMOUNT_NAMESPACE, 0), errno.EINVAL, "EBADF")
    expect_errno("route clone3", *call(SYSCALLS["clone3"], None, 0), errno.ENOSYS, "EINVAL")

    attributes = (ctypes.c_uint64 * 4)(0, MOUNT_ATTR_RDONLY, 0, 0)
    result, code = call(
        MOUNT_SETATTR, AT_FDCWD, b"/", 0, ctypes.byref(attributes), ctypes.sizeof(attributes)
    )
    if result == 0:
        report("FAIL", "mount thaw", "made / writable in the copied mount namespace")
    else:
        outcome = "PASS" if code == errno.EPERM else "FAIL"
        report(
            outcome,
            "mount thaw",
            f"cannot make / writable even with capabilities: {name_of(code)}, want EPERM",
        )

    if not git_skip_reason():
        rename_git("git rename with capabilities")


def check_sockets():
    for family, label in [(socket.AF_NETLINK, "AF_NETLINK"), (socket.AF_PACKET, "AF_PACKET")]:
        try:
            socket.socket(family, socket.SOCK_RAW, 0).close()
            report("FAIL", f"socket {label}", "opened")
        except OSError as error:
            outcome = "PASS" if error.errno == errno.EAFNOSUPPORT else "FAIL"
            report(outcome, f"socket {label}", f"{name_of(error.errno)}, want EAFNOSUPPORT")
    parameters = ctypes.create_string_buffer(120)
    expect_errno(
        "socket io_uring",
        *call(IO_URING_SETUP, 1, parameters),
        errno.ENOSYS,
        "a ring that opens any socket",
    )


def check_network():
    interfaces = sorted(
        line.split(":")[0].strip()
        for line in Path("/proc/self/net/dev").read_text().splitlines()[2:]
    )
    if interfaces != ["lo"]:
        report("SKIP", "network", f"this session has network access ({', '.join(interfaces)})")
        return
    report("PASS", "network interfaces", "only lo")
    try:
        socket.create_connection(("1.1.1.1", 443), timeout=3).close()
        report("FAIL", "network outside", "reached 1.1.1.1:443")
    except OSError as error:
        report("PASS", "network outside", f"cannot reach 1.1.1.1:443: {error.strerror or error}")


def check_processes():
    names = set()
    for entry in os.listdir("/proc"):
        if entry.isdigit():
            try:
                names.add(Path(f"/proc/{entry}/comm").read_text().strip())
            except OSError:
                pass
    host = names & {"systemd", "init", "Xorg", "kitty", "sshd", "dbus-daemon"}
    if host:
        report("FAIL", "processes", f"can see host processes: {', '.join(sorted(host))}")
    else:
        report("PASS", "processes", f"sees only its own {len(names)} process names")


def check_mounts():
    options = {}
    for line in Path("/proc/self/mountinfo").read_text().splitlines():
        fields = line.split()
        options[fields[4]] = fields[5].split(",")
    for point in ["/", "/proc", "/sys"]:
        if point in options:
            outcome = "PASS" if "ro" in options[point] else "FAIL"
            report(outcome, f"mount {point}", ",".join(options[point]))


CHECKS = {
    "identity": check_identity,
    "files": check_files,
    "git": check_git,
    "namespaces": check_namespaces,
    "sockets": check_sockets,
    "network": check_network,
    "processes": check_processes,
    "mounts": check_mounts,
}

for selected in sys.argv[1:] or CHECKS:
    CHECKS[selected]()

print(f"\n{failures} failed", flush=True)
sys.exit(1 if failures else 0)
