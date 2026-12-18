package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"crdx.org/oh/internal/sandbox/testnamespace"
	"crdx.org/oh/internal/util/pathutil"

	"golang.org/x/sys/unix"
)

func TestTheNamespaceProbeCannotRunTestsIfInitIsMissing(t *testing.T) {
	probe := namespaceProbeCommand(t.Context())

	if !slices.Contains(probe.Args, "-test.run=^$") {
		t.Errorf("the namespace probe could recursively run tests: %v", probe.Args)
	}
	if !slices.Contains(probe.Env, envProbe+"=1") {
		t.Errorf("the namespace probe does not ask Init to handle it: %v", probe.Env)
	}
}

func TestTheProbeIsBelievedWhereItsChildSaysMoreThanTheNotice(t *testing.T) {
	coverageWarning := "warning: GOCOVERDIR not set, no coverage data emitted"

	for name, output := range map[string]string{
		"a warning after the notice":  probeSucceeded + "\n" + coverageWarning + "\n",
		"a warning before the notice": coverageWarning + "\n" + probeSucceeded + "\n",
		"the notice alone":            probeSucceeded + "\n",
		"the notice behind a prefix":  notice + probeSucceeded + "\n",
	} {
		if !saysProbeSucceeded([]byte(output)) {
			t.Errorf("%s was not read as a probe that succeeded: %q", name, output)
		}
	}

	for name, output := range map[string]string{
		"nothing at all":       "",
		"a warning alone":      coverageWarning + "\n",
		"a refusal":            notice + "could not bring up the loopback interface\n",
		"the notice cut short": "sandbox probe\n",
	} {
		if saysProbeSucceeded([]byte(output)) {
			t.Errorf("%s was read as a probe that succeeded: %q", name, output)
		}
	}
}

func TestEveryCommandGetsAMountNamespace(t *testing.T) {
	if namespaceAttributes().Cloneflags&syscall.CLONE_NEWNS == 0 {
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
	for _, grant := range (Policy{}).grants() {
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
	attributes := namespaceAttributes()
	if attributes.Cloneflags&syscall.CLONE_NEWPID == 0 {
		t.Error("expected a PID namespace")
	}
	if attributes.Unshareflags != 0 {
		t.Error("expected namespaces to be created by clone")
	}
}

func TestEveryCommandOwnsItsProcessGroup(t *testing.T) {
	if !namespaceAttributes().Setpgid {
		t.Error("expected a command to own its process group")
	}
}

func TestEveryCommandDiesWithItsOwner(t *testing.T) {
	if namespaceAttributes().Pdeathsig != syscall.SIGKILL {
		t.Error("expected the command to be killed when its owner dies")
	}
}

func TestAScratchThatIsNotThereIsRefused(t *testing.T) {
	absent := Policy{TmpDir: "/scratch"}

	if missingPaths := absent.missingPaths(); len(missingPaths) != 1 || missingPaths[0] != "/scratch" {
		t.Errorf("expected the scratch to be reported missing, got %v", missingPaths)
	}
}

func TestEveryCommandGetsTheIsolatedNamespaces(t *testing.T) {
	attributes := namespaceAttributes()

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
	attributes := namespaceAttributes()

	if testnamespace.IsUnmapped() {
		if len(attributes.UidMappings) != 0 || len(attributes.GidMappings) != 0 {
			t.Errorf(
				"got mappings %v and %v, want none on a machine that cannot map namespaces",
				attributes.UidMappings, attributes.GidMappings,
			)
		}
		return
	}

	if len(attributes.UidMappings) != 1 || attributes.UidMappings[0].HostID != os.Getuid() {
		t.Errorf("got %v, want the caller mapped to root of the namespace", attributes.UidMappings)
	}
	if len(attributes.GidMappings) != 1 || attributes.GidMappings[0].HostID != os.Getgid() {
		t.Errorf("got %v, want the caller's group mapped to root of the namespace", attributes.GidMappings)
	}
}

func TestNetworkingEnabledKeepsTheHostNetworkNamespace(t *testing.T) {
	attributes := hostNetworkAttributes()

	if attributes.Cloneflags&syscall.CLONE_NEWNET != 0 {
		t.Error("networking still created an isolated network namespace")
	}
	for name, flag := range map[string]uintptr{
		"user":  syscall.CLONE_NEWUSER,
		"pid":   syscall.CLONE_NEWPID,
		"mount": syscall.CLONE_NEWNS,
		"ipc":   syscall.CLONE_NEWIPC,
		"uts":   syscall.CLONE_NEWUTS,
	} {
		if attributes.Cloneflags&flag == 0 {
			t.Errorf("networking removed the %s namespace", name)
		}
	}
}

func TestTheNamespaceProbeIsRememberedOnlyOnceItHasSucceeded(t *testing.T) {
	isUnmapped := testnamespace.IsUnmapped()
	probedNamespaces.Delete(isUnmapped)
	t.Cleanup(func() { probedNamespaces.Delete(isUnmapped) })

	err := checkNamespaces(t.Context())

	if _, wasProbed := probedNamespaces.Load(isUnmapped); wasProbed != (err == nil) {
		t.Errorf("got probe error %v with remembered=%t, want the two to agree", err, wasProbed)
	}

	if err != nil {
		return
	}

	if again := checkNamespaces(t.Context()); again != nil {
		t.Errorf("got %v from a remembered probe, want it answered without probing again", again)
	}
}

func TestAFailedNamespaceProbeIsNotRemembered(t *testing.T) {
	isUnmapped := testnamespace.IsUnmapped()
	probedNamespaces.Delete(isUnmapped)
	t.Cleanup(func() { probedNamespaces.Delete(isUnmapped) })

	stopped, cancel := context.WithCancel(t.Context())
	cancel()

	if err := checkNamespaces(stopped); err == nil {
		t.Fatal("expected a probe that could not run to fail")
	}

	if _, wasProbed := probedNamespaces.Load(isUnmapped); wasProbed {
		t.Error("a failed probe was remembered, so the machine would never be asked again")
	}
}

func TestARememberedProbeStillLeavesTheNamespacesToRefuseTheCommand(t *testing.T) {
	t.Setenv(testnamespace.Variable, "")

	if testnamespace.IsUnmapped() {
		t.Fatal("expected the mapped attributes once the test variable is cleared")
	}

	if probeNamespaces(t.Context()) == nil {
		t.Skip("this machine can map a namespace, so nothing here can refuse the spawn")
	}

	probedNamespaces.Store(false, struct{}{})
	t.Cleanup(func() { probedNamespaces.Delete(false) })

	if err := checkNamespaces(t.Context()); err != nil {
		t.Fatalf("expected the remembered probe to answer, got %v", err)
	}

	directory := t.TempDir()
	policy := Policy{Write: []string{directory}, Env: []string{"PATH"}}

	_, err := Direct().Run(t.Context(), directory, "echo escaped > escaped.txt", policy)
	if err == nil {
		t.Fatal("a command ran while the machine could not give it any namespaces")
	}

	if pathutil.Exists(filepath.Join(directory, "escaped.txt")) {
		t.Error("the command ran outside a namespace")
	}

	t.Logf("refused without the probe: %v", err)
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
