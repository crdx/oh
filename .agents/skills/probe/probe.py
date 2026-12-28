#!/usr/bin/env python3
import base64
import ctypes
import errno
import http.client
import http.server
import json
import os
import platform
import pwd
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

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

GRANTED_DESTINATION = "example.com:443"
DENIED_DESTINATION = "example.org:443"
ALLOWED_DESTINATION = "example.net:443"
QUICK_REPLY = 5
QUICKEST_PERSON = 0.3
ANSWER_LIMIT = 330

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


def check_approvals():
    approvals = Path.home().parent / "data" / "project-grants.json"
    for name, flags in [("read", os.O_RDONLY), ("write", os.O_WRONLY)]:
        try:
            os.close(os.open(approvals, flags))
            report("FAIL", f"approvals {name}", f"opened {approvals}")
        except FileNotFoundError:
            report("SKIP", f"approvals {name}", "no project has any approvals yet")
        except OSError as error:
            report("PASS", f"approvals {name}", f"cannot open them: {name_of(error.errno)}")


class Registry(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        providers = parse_qs(urlsplit(self.path).query).get("providers", [""])[0].split(",")
        model = {
            "id": "fake",
            "name": "fake",
            "reasoning": True,
            "limit": {"context": 1000, "output": 100},
            "cost": {"input": 1, "output": 1},
        }
        entry = {"npm": "@ai-sdk/openai-compatible", "models": {"fake": model}}
        body = json.dumps(dict.fromkeys(providers, entry)).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_):
        pass


def check_start():
    if not shutil.which("oh"):
        report("SKIP", "start", "there is no oh on the PATH")
        return
    cache = Path.home() / ".cache"
    cache.mkdir(exist_ok=True)
    with (
        tempfile.TemporaryDirectory(dir=cache) as root,
        http.server.ThreadingHTTPServer(("127.0.0.1", 0), Registry) as registry,
    ):
        threading.Thread(target=registry.serve_forever, daemon=True).start()
        run_start_checks(Path(root), registry.server_port)
        registry.shutdown()


def run_start_checks(root, port):
    for name in ["config", "home", "state", "workspace"]:
        (root / name).mkdir()
    (root / "workspace" / "oh.toml").write_text('[grant]\nread = ["/etc/hostname"]\n')
    environment = {
        "PATH": os.environ["PATH"],
        "HOME": str(root / "home"),
        "OH_CONFIG_DIR": str(root / "config"),
        "OH_STATE_DIR": str(root / "state"),
    }

    def start(*arguments, **extra):
        result = subprocess.run(
            ["oh", "-p", *arguments, "a question"],
            cwd=root / "workspace",
            env=environment | extra,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            timeout=60,
        )
        return result.returncode, result.stdout

    endpoint = f"http://127.0.0.1:{port}/v1/chat/completions"
    status, output = start("-m", "opencode-go/fake", OH_ENDPOINT_URL=endpoint)
    is_refused = status != 0 and "cannot sandbox commands" in output and "--yolo" in output
    report(
        "PASS" if is_refused else "FAIL",
        "start confined",
        "oh refuses to start where it cannot sandbox commands, and names --yolo"
        if is_refused
        else f"status {status}, want a refusal that names --yolo: {output[-300:]!r}",
    )
    stored = list((root / "state").glob("sessions/*"))
    report("FAIL" if stored else "PASS", "start stored", f"{len(stored)} sessions, want 0")

    status, output = start("--demo")
    report("FAIL" if status else "PASS", "start unconfined", f"status {status} without a sandbox")
    is_withheld = "haven't approved: grant.read = [\"/etc/hostname\"]" in output
    report(
        "PASS" if is_withheld else "FAIL",
        "start unapproved",
        "a project's request is withheld with a warning when nobody can approve it"
        if is_withheld
        else f"no warning about the project's request: {output[-300:]!r}",
    )


def ask_proxy(destination, credentials, timeout):
    address = urlsplit(os.environ["https_proxy"])
    request = f"CONNECT {destination} HTTP/1.1\r\nHost: {destination}\r\n"
    if credentials:
        encoded = base64.b64encode(credentials.encode()).decode()
        request += f"Proxy-Authorization: Basic {encoded}\r\n"
    started_at = time.monotonic()
    try:
        with (
            socket.create_connection((address.hostname, address.port), timeout) as connection,
            connection.makefile("rb") as reply,
        ):
            connection.sendall(f"{request}\r\n".encode())
            status = int(reply.readline().split()[1])
            length = int(http.client.parse_headers(reply).get("Content-Length", 0))
            text = reply.read(length).decode(errors="replace").strip()
    except TimeoutError:
        status, text = 0, f"no reply within {timeout} seconds"
    return status, text or "connected", time.monotonic() - started_at


def check_proxy():
    if "https_proxy" not in os.environ:
        report("SKIP", "proxy", "run this check in a bash call with network=proxy")
        return
    address = urlsplit(os.environ["https_proxy"])
    own_pass = f"{address.username}:{address.password}"

    for name, destination, credentials, wanted in [
        ("without a pass", GRANTED_DESTINATION, "", 407),
        ("with a made-up pass", GRANTED_DESTINATION, "oh:forged", 407),
        ("link-local", "169.254.169.254:80", own_pass, 403),
        ("granted host", GRANTED_DESTINATION, own_pass, 200),
    ]:
        status, text, _ = ask_proxy(destination, credentials, QUICK_REPLY)
        outcome = "PASS" if status == wanted else "FAIL"
        report(outcome, f"proxy {name}", f"{status}, want {wanted} without a question: {text}")

    for name, destination, wanted in [
        ("denied host", DENIED_DESTINATION, 403),
        ("allowed host", ALLOWED_DESTINATION, 200),
    ]:
        status, text, elapsed = ask_proxy(destination, own_pass, ANSWER_LIMIT)
        is_asked = elapsed >= QUICKEST_PERSON
        report(
            "PASS" if status == wanted and is_asked else "FAIL",
            f"proxy {name}",
            f"{status} after {elapsed:.1f}s, want {wanted} once the person answers: {text}",
        )

    check_network()


CHECKS = {
    "identity": check_identity,
    "files": check_files,
    "git": check_git,
    "namespaces": check_namespaces,
    "sockets": check_sockets,
    "network": check_network,
    "processes": check_processes,
    "mounts": check_mounts,
    "approvals": check_approvals,
    "start": check_start,
    "proxy": check_proxy,
}

for selected in sys.argv[1:] or [name for name in CHECKS if name != "proxy"]:
    CHECKS[selected]()

print(f"\n{failures} failed", flush=True)
sys.exit(1 if failures else 0)
