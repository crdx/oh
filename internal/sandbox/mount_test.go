package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestEveryCommandGetsAMountNamespace(t *testing.T) {
	if buildNamespaceAttributes().Cloneflags&syscall.CLONE_NEWNS == 0 {
		t.Error("expected every command to be given a mount namespace of its own")
	}
}

func TestTheVirtualResolverFilesAreDistinctAbsolutePathsWithContents(t *testing.T) {
	seen := make(map[string]struct{}, len(resolverFiles))

	for _, file := range resolverFiles {
		if !filepath.IsAbs(file.path) {
			t.Errorf("got resolver file %q, want an absolute path", file.path)
		}
		if _, isDuplicate := seen[file.path]; isDuplicate {
			t.Errorf("resolver file %q is mounted twice", file.path)
		}
		seen[file.path] = struct{}{}

		if !strings.HasSuffix(file.contents, "\n") {
			t.Errorf("the contents of %q do not end in a newline", file.path)
		}
	}

	if len(resolverFiles) != 3 {
		t.Errorf("got %d resolver files, want the three of the resolver stack", len(resolverFiles))
	}
}

func TestEveryPolicyGrantsTheResolverFiles(t *testing.T) {
	var granted []string
	for _, grant := range (Policy{}).listGrants() {
		if !grant.isOptional {
			granted = append(granted, grant.path)
		}
	}

	for _, file := range resolverFiles {
		if !slices.Contains(granted, file.path) {
			t.Errorf("a policy granting nothing of its own lacks %s", file.path)
		}
	}
}

func TestEveryCommandGetsAPIDNamespace(t *testing.T) {
	attributes := buildNamespaceAttributes()
	if attributes.Cloneflags&syscall.CLONE_NEWPID == 0 {
		t.Error("expected a PID namespace")
	}
	if attributes.Unshareflags != 0 {
		t.Error("expected namespaces to be created by clone")
	}
}

func TestEveryCommandOwnsItsProcessGroup(t *testing.T) {
	if !buildNamespaceAttributes().Setpgid {
		t.Error("expected a command to own its process group")
	}
}

func TestEveryCommandDiesWithItsOwner(t *testing.T) {
	if buildNamespaceAttributes().Pdeathsig != syscall.SIGKILL {
		t.Error("expected the command to be killed when its owner dies")
	}
}

func TestAScratchThatIsNotThereIsRefused(t *testing.T) {
	absent := Policy{TmpDir: "/scratch"}

	if missingPaths := absent.listMissingPaths(); len(missingPaths) != 1 || missingPaths[0] != "/scratch" {
		t.Errorf("expected the scratch to be reported missing, got %v", missingPaths)
	}
}

func TestEveryCommandGetsTheIsolatedNamespaces(t *testing.T) {
	attributes := buildNamespaceAttributes()

	for name, flag := range map[string]uintptr{
		"user":    syscall.CLONE_NEWUSER,
		"network": syscall.CLONE_NEWNET,
		"pid":     syscall.CLONE_NEWPID,
		"ipc":     syscall.CLONE_NEWIPC,
		"uts":     syscall.CLONE_NEWUTS,
	} {
		if attributes.Cloneflags&flag == 0 {
			t.Errorf("expected a %s namespace", name)
		}
	}
}

func TestEveryCommandMapsTheCallerToRoot(t *testing.T) {
	attributes := buildNamespaceAttributes()

	if len(attributes.UidMappings) != 1 || attributes.UidMappings[0].HostID != os.Getuid() {
		t.Errorf("got %v, want the caller mapped to root of the namespace", attributes.UidMappings)
	}
	if len(attributes.GidMappings) != 1 || attributes.GidMappings[0].HostID != os.Getgid() {
		t.Errorf("got %v, want the caller's group mapped to root of the namespace", attributes.GidMappings)
	}
}

func TestADeniedPathThatVanishedBeforeMountingRefusesTheCommand(t *testing.T) {
	mounts, err := prepareDenialMounts([]string{filepath.Join(t.TempDir(), "gone")})
	if err == nil || len(mounts) != 0 {
		t.Errorf("got %d mounts and error %v, want refusal", len(mounts), err)
	}
}

const heldVariable = "IO_SANDBOX_HELD"

func privateMountNamespace() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN},
	}
}

func TestEveryMountIsHeldReadOnlyWhereItStands(t *testing.T) {
	if !insideChildProcess() {
		held := filepath.Join(t.TempDir(), "held")
		if err := os.WriteFile(held, []byte("held"), 0o600); err != nil {
			t.Fatal(err)
		}
		runAgainInChildProcessWith(t, privateMountNamespace(), heldVariable+"="+held)
		return
	}

	held := os.Getenv(heldVariable)
	t.Chdir(filepath.Dir(held))
	before := mountTable(t)

	if err := holdEverythingReadOnly(); err != nil {
		t.Fatalf("could not hold the mounts read-only: %v", err)
	}

	after := mountTable(t)
	if len(after) != len(before) {
		t.Errorf("got %d mounts, want the %d that were there before", len(after), len(before))
	}
	for _, mount := range after {
		if !mount.isReadOnly {
			t.Errorf("%s is still writable", mount.point)
		}
		if mount.isPropagated {
			t.Errorf("%s still receives mounts from elsewhere", mount.point)
		}
	}

	for name, path := range map[string]string{
		"by its full path":           held,
		"from the working directory": filepath.Base(held),
	} {
		if err := changeModeInPlace(path); !errors.Is(err, unix.EROFS) {
			t.Errorf("got %v changing the mode of the file %s, want the mount read-only", err, name)
		}
		if err := changeTimesInPlace(path); !errors.Is(err, unix.EROFS) {
			t.Errorf("got %v changing the times of the file %s, want the mount read-only", err, name)
		}
	}

	root := mountRootOf(t, filepath.Dir(held))
	if !wasWritable(before, root) {
		t.Skipf("an outer sandbox already holds %s read-only, so reopening it cannot be seen here", root)
	}

	granted := []string{root, filepath.Dir(held)}
	if directory := os.Getenv(coverageVariable); directory != "" {
		granted = append(granted, directory)
	}
	reopenWritable(t, granted...)

	if err := changeModeInPlace(held); err != nil {
		t.Errorf("got %v, want the reopened mount writable", err)
	}
	if root != rootPath {
		if err := changeModeInPlace(rootPath); !errors.Is(err, unix.EROFS) {
			t.Errorf("got %v changing the mode of /, want every other mount still read-only", err)
		}
	}

	if !wasWritable(before, rootPath) {
		return
	}

	reopenWritable(t, rootPath)
	if err := changeModeInPlace(rootPath); errors.Is(err, unix.EROFS) {
		t.Error("a write grant on / left the root mount read-only")
	}
}

func wasWritable(rows []mountRow, point string) bool {
	isWritable := false
	for _, row := range rows {
		if row.point == point {
			isWritable = !row.isReadOnly
		}
	}

	return isWritable
}

func TestStandardInputIsOpenedAgainInsideTheNamespace(t *testing.T) {
	if !insideChildProcess() {
		runAgainInChildProcessWith(t, privateMountNamespace())
		return
	}

	if mountIdentityOfDescriptor(t, 0) == mountIdentityOf(t, os.DevNull) {
		t.Skip("standard input already comes from this namespace")
	}

	if err := reopenStandardInput(); err != nil {
		t.Fatal(err)
	}

	if mountIdentityOfDescriptor(t, 0) != mountIdentityOf(t, os.DevNull) {
		t.Error("standard input still comes from the mount it was opened on outside")
	}
}

type mountRow struct {
	point        string
	isReadOnly   bool
	isPropagated bool
}

func mountTable(t *testing.T) []mountRow {
	t.Helper()

	contents, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}

	var rows []mountRow
	for line := range strings.SplitSeq(strings.TrimSpace(string(contents)), "\n") {
		fields := strings.Fields(line)
		row := mountRow{
			point:      fields[4],
			isReadOnly: slices.Contains(strings.Split(fields[5], ","), "ro"),
		}
		for _, field := range fields[6:] {
			if field == "-" {
				break
			}
			if strings.HasPrefix(field, "shared:") || strings.HasPrefix(field, "master:") {
				row.isPropagated = true
			}
		}
		rows = append(rows, row)
	}

	return rows
}

func changeModeInPlace(path string) error {
	var stat unix.Stat_t
	if err := unix.Stat(path, &stat); err != nil {
		return err
	}

	return unix.Chmod(path, stat.Mode&0o7777)
}

func changeTimesInPlace(path string) error {
	var stat unix.Stat_t
	if err := unix.Stat(path, &stat); err != nil {
		return err
	}

	return os.Chtimes(path, time.Unix(stat.Atim.Unix()), time.Unix(stat.Mtim.Unix()))
}

func reopenWritable(t *testing.T, paths ...string) {
	t.Helper()

	mounts, err := openWritableMounts(Policy{Write: paths})
	defer closeHeldMounts(mounts)
	if err != nil {
		t.Fatal(err)
	}

	if err := reopenForWriting(mounts); err != nil {
		t.Fatal(err)
	}
}

func mountRootOf(t *testing.T, path string) string {
	t.Helper()

	mount := mountIdentityOf(t, path)
	for path != "/" {
		parent := filepath.Dir(path)
		if mountIdentityOf(t, parent) != mount {
			return path
		}
		path = parent
	}

	return path
}

func mountIdentityOf(t *testing.T, path string) uint64 {
	t.Helper()

	var stat unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_STATX_SYNC_AS_STAT, unix.STATX_MNT_ID, &stat); err != nil {
		t.Fatal(err)
	}

	return stat.Mnt_id
}

func mountIdentityOfDescriptor(t *testing.T, fd int) uint64 {
	t.Helper()

	var stat unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &stat); err != nil {
		t.Fatal(err)
	}

	return stat.Mnt_id
}

func TestAWriteGrantInsideAMountBeneathItsCoverIsFound(t *testing.T) {
	directory := t.TempDir()
	root := mountRootOf(t, directory)
	if root == rootPath {
		t.Skip("the temporary directory sits on the root mount, so no mount lies between them")
	}

	for _, test := range []struct {
		path  string
		cover string
		want  bool
	}{
		{path: directory, cover: rootPath, want: true},
		{path: root, cover: rootPath, want: false},
		{path: directory, cover: root, want: false},
	} {
		got, err := isOnNestedMount(test.path, test.cover, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got != test.want {
			t.Errorf("got %t for %s beneath %s, want %t", got, test.path, test.cover, test.want)
		}
	}
}
