package shell

import (
	"context"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/internal/util/pathutil"
)

const testProxy = "http://127.0.0.1:3128"

func testAdmit(context.Context, string, string) (string, func()) { return testProxy, func() {} }

type policyRunner struct {
	policy sandbox.Policy
}

func (self *policyRunner) Run(_ context.Context, _ string, _ string, policy sandbox.Policy) (sandbox.Result, error) {
	self.policy = policy
	return sandbox.Result{}, nil
}

func (self *policyRunner) Start(context.Context, string, string, sandbox.Policy, sandbox.Output) (sandbox.Command, error) {
	return nil, errors.New("unexpected Start call")
}

func TestMain(testingMain *testing.M) {
	sandbox.Init()
	os.Exit(testingMain.Run())
}

var everyCap = []caps.Set{
	0,
	caps.Write,
	caps.Git,
	caps.Write | caps.Git,
}

func createTestPolicy(
	t *testing.T,
	workspaceDir string,
	homeDir string,
	tmpDir string,
	extraPaths Paths,
	currentCaps caps.Set,
) (sandbox.Policy, error) {
	t.Helper()

	return createTestPolicyWithOptionalPaths(
		t,
		workspaceDir,
		homeDir,
		tmpDir,
		extraPaths,
		nil,
		currentCaps,
	)
}

func createTestPolicyWithOptionalPaths(
	t *testing.T,
	workspaceDir string,
	homeDir string,
	tmpDir string,
	extraPaths Paths,
	optionalPaths []string,
	currentCaps caps.Set,
) (sandbox.Policy, error) {
	t.Helper()

	return createPolicyWithSupportProbe(
		t.Context(),
		workspaceDir,
		testPlaces(t, homeDir, tmpDir),
		extraPaths,
		optionalPaths,
		currentCaps,
		func(context.Context) error { return nil },
	)
}

func testPlaces(t *testing.T, homeDirectory string, scratchDirectory string) Roots {
	t.Helper()

	places, err := OpenRoots(homeDirectory, scratchDirectory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = places.Close() })
	return places
}

func newTestPathAccess(t *testing.T, files *file.Root, mode *caps.Mode) *PathAccess {
	t.Helper()

	access, err := NewPathAccessForMode(files, mode, Paths{}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(access.Close)
	return access
}

func TestAShellPolicyHasNoTimeLimits(t *testing.T) {
	policy, err := createTestPolicy(t, t.TempDir(), t.TempDir(), t.TempDir(), Paths{}, 0)
	if err != nil {
		t.Fatalf("could not create the policy: %v", err)
	}

	if policy.Timeout != 0 {
		t.Errorf("got a wall timeout of %s", policy.Timeout)
	}
	if policy.MaxCPUTime != 0 {
		t.Errorf("got a processor limit of %s", policy.MaxCPUTime)
	}
}

func TestAWithheldShellIsStillOfferedAndTurnsCommandsAway(t *testing.T) {
	workspaceRoot, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workspaceRoot.Close() }()

	files := file.New(workspaceRoot, func(string) error { return file.ErrReadOnly })
	mode := caps.NewMode(caps.Read)
	pathAccess := newTestPathAccess(t, files, mode)
	shell := New(t.TempDir(), testPlaces(t, t.TempDir(), t.TempDir()), nil, pathAccess, mode, files, false, testAdmit, sandbox.Direct())

	if shell.GetName() != "bash" {
		t.Errorf("expected the shell to be offered as bash, got %q", shell.GetName())
	}

	call, err := shell.Parse(`{"intent":"try it","command":"echo one"}`)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := call.Exec(t.Context()); !errors.Is(err, ErrWithheld) {
		t.Errorf("expected the command to be turned away, got %v", err)
	}
}

func TestASubagentsShellRefusesWithoutPointingAtKeysItCannotPress(t *testing.T) {
	workspaceRoot, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workspaceRoot.Close() }()

	files := file.New(workspaceRoot, func(string) error { return file.ErrReadOnly })
	linked := &Parent{}
	for _, test := range []struct {
		granted   caps.Set
		arguments string
		want      error
	}{
		{caps.Read, `{"intent":"try it","command":"true"}`, ErrSubagentWithheld},
		{caps.Read | caps.Shell, `{"intent":"try it","command":"true","network":"proxy"}`, ErrSubagentNetworkWithheld},
	} {
		mode := caps.NewMode(test.granted)
		shell := New(t.TempDir(), testPlaces(t, t.TempDir(), t.TempDir()), linked, newTestPathAccess(t, files, mode), mode, files, false, nil, sandbox.Direct())
		call, err := shell.Parse(test.arguments)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := call.Exec(t.Context()); !errors.Is(err, test.want) || strings.Contains(err.Error(), "ctrl+x") {
			t.Errorf("%s under %q gave %v, want %v", test.arguments, test.granted.FormatFlags(), err, test.want)
		}
	}
}

func TestTheProxyRequiresItsCapability(t *testing.T) {
	workspaceRoot, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workspaceRoot.Close() }()

	files := file.New(workspaceRoot, func(string) error { return file.ErrReadOnly })
	execute := func(granted caps.Set, admit Admit) (sandbox.Policy, error) {
		mode := caps.NewMode(granted)
		runner := &policyRunner{}
		shell := New(
			t.TempDir(), testPlaces(t, t.TempDir(), t.TempDir()), nil, newTestPathAccess(t, files, mode),
			mode, files, false, admit, runner,
		)
		call, err := shell.Parse(`{"intent":"trying it","command":"true","network":"proxy"}`)
		if err != nil {
			t.Fatal(err)
		}
		_, err = call.Exec(t.Context())
		return runner.policy, err
	}

	for name, test := range map[string]struct {
		granted caps.Set
		admit   Admit
	}{
		"without the network capability": {caps.Read | caps.Shell, testAdmit},
		"without a proxy":                {caps.Read | caps.Shell | caps.Network, nil},
	} {
		if _, err := execute(test.granted, test.admit); !errors.Is(err, ErrNetworkWithheld) {
			t.Errorf("%s got %v, want %v", name, err, ErrNetworkWithheld)
		}
	}

	policy, err := execute(caps.Read|caps.Shell|caps.Network, testAdmit)
	if err != nil {
		t.Fatal(err)
	}
	if got := policy.SetEnv["https_proxy"]; got != testProxy {
		t.Errorf("got https_proxy %q, want %q", got, testProxy)
	}
}

func TestUnavailableOptionalPathsAreOmittedFromAPolicy(t *testing.T) {
	present := t.TempDir()
	absent := filepath.Join(t.TempDir(), "gone")
	paths, optionalPaths := omitUnavailableOptionalPaths(Paths{
		Read:  []string{present, absent},
		Write: []string{absent},
		Exec:  []string{absent},
	}, []string{absent})

	if !slices.Equal(paths.Read, []string{present}) {
		t.Errorf("got read paths %v, want only %s", paths.Read, present)
	}
	if len(paths.Write) != 0 || len(paths.Exec) != 0 || len(optionalPaths) != 0 {
		t.Errorf("unavailable paths survived in %#v and %v", paths, optionalPaths)
	}
}

func TestFreshPoliciesFollowTemporaryPathAccess(t *testing.T) {
	workspace := t.TempDir()
	workspaceRoot, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workspaceRoot.Close() }()

	mode := caps.NewMode(caps.Read | caps.Write)
	files := file.New(workspaceRoot, caps.RefuseWrite(mode))
	access, err := NewPathAccessForMode(files, mode, Paths{}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer access.Close()

	temporaryDirectory := t.TempDir()
	if _, err := access.Grant(temporaryDirectory, ReadAccess|WriteAccess); err != nil {
		t.Fatal(err)
	}
	extraPaths, optionalPaths := access.getPaths()
	policy, err := createTestPolicyWithOptionalPaths(
		t,
		workspace,
		t.TempDir(),
		t.TempDir(),
		extraPaths,
		optionalPaths,
		mode.GetCurrent(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(policy.Write, temporaryDirectory) {
		t.Errorf("temporary write path is absent from %#v", policy)
	}
	if !slices.Contains(policy.Exec, temporaryDirectory) {
		t.Errorf("temporary executable path is absent from %#v", policy)
	}
	if !slices.Contains(policy.OptionalPaths, temporaryDirectory) {
		t.Errorf("temporary write path is required in %#v", policy)
	}

	access.Revoke(temporaryDirectory)
	extraPaths, optionalPaths = access.getPaths()
	policy, err = createTestPolicyWithOptionalPaths(
		t,
		workspace,
		t.TempDir(),
		t.TempDir(),
		extraPaths,
		optionalPaths,
		mode.GetCurrent(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(policy.Read, temporaryDirectory) ||
		slices.Contains(policy.Write, temporaryDirectory) ||
		slices.Contains(policy.Exec, temporaryDirectory) ||
		slices.Contains(policy.OptionalPaths, temporaryDirectory) {
		t.Errorf("revoked path survived in %#v", policy)
	}
}

func TestASharedSkillRemovedMidSessionDropsOutOfAFreshPolicy(t *testing.T) {
	mode := caps.NewMode(caps.Read | caps.Shell)
	files := configuredPathTestRoot(t, mode)
	configuredDirectory := t.TempDir()
	access, err := NewPathAccessForMode(files, mode, Paths{Exec: []string{configuredDirectory}}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer access.Close()

	skillDirectory := filepath.Join(t.TempDir(), "skill")
	if err := os.Mkdir(skillDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	access.ShareSkills([]string{skillDirectory, configuredDirectory})

	_, optionalPaths := access.getPaths()
	if !slices.Contains(optionalPaths, skillDirectory) {
		t.Errorf("shared skill %s is required in %v", skillDirectory, optionalPaths)
	}
	if slices.Contains(optionalPaths, configuredDirectory) {
		t.Errorf("configured directory %s became optional when shared as a skill", configuredDirectory)
	}

	if err := os.Rename(skillDirectory, skillDirectory+"-renamed"); err != nil {
		t.Fatal(err)
	}
	extraPaths, optionalPaths := access.getPaths()
	policy, err := createTestPolicyWithOptionalPaths(
		t,
		t.TempDir(),
		t.TempDir(),
		t.TempDir(),
		extraPaths,
		optionalPaths,
		mode.GetCurrent(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(policy.Read, skillDirectory) ||
		slices.Contains(policy.Exec, skillDirectory) ||
		slices.Contains(policy.OptionalPaths, skillDirectory) {
		t.Errorf("removed skill survived in %#v", policy)
	}
	if !slices.Contains(policy.Exec, configuredDirectory) || slices.Contains(policy.OptionalPaths, configuredDirectory) {
		t.Errorf("configured directory %s is no longer required in %#v", configuredDirectory, policy)
	}
}

func TestGrantingWriteAccessRemovesExactReadOnlyMounts(t *testing.T) {
	workspace := "/workspace"
	home := "/home"
	readOnlyFile := "/workspace/reference"
	policy := grantWriteAccess(sandbox.Policy{
		Read: []string{workspace, home, readOnlyFile},
	}, []string{workspace, home})

	for _, writableRoot := range []string{workspace, home} {
		if slices.Contains(policy.Read, writableRoot) {
			t.Errorf("writable root %s is also mounted read-only: %#v", writableRoot, policy)
		}
		if !slices.Contains(policy.Write, writableRoot) {
			t.Errorf("writable root %s was not granted write access: %#v", writableRoot, policy)
		}
	}
	if !slices.Contains(policy.Read, readOnlyFile) {
		t.Errorf("nested read-only file lost its protection: %#v", policy)
	}
}

func TestTheShellMayUseItsWorkspaceAndHome(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()

	policy, err := createTestPolicy(t, workspace, home, t.TempDir(), Paths{}, caps.Write)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce a writable policy here: %v", err)
	}

	if !policy.IsWritable() {
		t.Fatal("the policy unexpectedly fell back to read-only")
	}

	for _, path := range []string{workspace, home} {
		if !slices.Contains(policy.Write, path) {
			t.Errorf("expected %s to be writable, got %v", path, policy.Write)
		}
	}

	for _, path := range []string{workspace, home} {
		if !slices.Contains(policy.Exec, path) {
			t.Errorf("expected artefacts in %s to be executable, got %v", path, policy.Exec)
		}
	}

	if policy.SetEnv["HOME"] != home {
		t.Errorf("got HOME %q, want %q", policy.SetEnv["HOME"], home)
	}

	if policy.SetEnv["TMPDIR"] != sandbox.TmpDir {
		t.Errorf("got TMPDIR %q, want %q", policy.SetEnv["TMPDIR"], sandbox.TmpDir)
	}
}

func TestOnlyTheScratchAndTheCacheResolveUnixSockets(t *testing.T) {
	workspace := t.TempDir()
	homeDir := t.TempDir()

	policy, err := createTestPolicy(t, workspace, homeDir, t.TempDir(), Paths{}, caps.Write)
	if err != nil {
		t.Skipf("the sandbox cannot enforce a shell policy here: %v", err)
	}

	if !slices.Contains(policy.Sockets, sandbox.TmpDir) {
		t.Errorf("got socket paths %v, want the scratch among them", policy.Sockets)
	}
	if !slices.Contains(policy.Sockets, filepath.Join(homeDir, ".cache")) {
		t.Errorf("got socket paths %v, want the cache among them", policy.Sockets)
	}
	if slices.Contains(policy.Sockets, workspace) {
		t.Error("the workspace may resolve a socket something outside the sandbox is serving")
	}
	for _, path := range policy.Sockets {
		if !slices.Contains(policy.Write, path) {
			t.Errorf("%s may resolve sockets but is not writable", path)
		}
	}
}

func TestAnUnsupportedWritablePolicyIsRefusedRatherThanQuietlyMadeReadOnly(t *testing.T) {
	workspace := t.TempDir()
	homeDir := t.TempDir()
	unsupported := errors.New("writable policy unsupported")

	policy, err := createPolicyWithSupportProbe(
		t.Context(),
		workspace,
		testPlaces(t, homeDir, t.TempDir()),
		Paths{},
		nil,
		caps.Write,
		func(context.Context) error { return unsupported },
	)
	if !errors.Is(err, unsupported) {
		t.Errorf("got %v, want %v", err, unsupported)
	}
	if len(policy.Write) > 0 {
		t.Errorf("a refused policy still granted %v", policy.Write)
	}
}

func TestAnUnsupportedReadOnlyPolicyIsRejected(t *testing.T) {
	unsupported := errors.New("read-only policy unsupported")

	_, err := createPolicyWithSupportProbe(
		t.Context(),
		t.TempDir(),
		testPlaces(t, t.TempDir(), t.TempDir()),
		Paths{},
		nil,
		0,
		func(context.Context) error { return unsupported },
	)
	if !errors.Is(err, unsupported) {
		t.Errorf("got %v, want %v", err, unsupported)
	}
}

func TestTmpIsAlwaysWritable(t *testing.T) {
	tmp := t.TempDir()
	workspace := t.TempDir()
	home := t.TempDir()

	readOnly, err := createTestPolicy(t, workspace, home, tmp, Paths{}, 0)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce a read-only policy here: %v", err)
	}
	if !slices.Contains(readOnly.Write, sandbox.TmpDir) {
		t.Errorf("expected writable %s, got %v", sandbox.TmpDir, readOnly.Write)
	}

	readWrite, err := createTestPolicy(t, workspace, home, tmp, Paths{}, caps.Write)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce a writable policy here: %v", err)
	}
	if !readWrite.IsWritable() {
		t.Fatal("the policy unexpectedly fell back to read-only")
	}
	if !slices.Contains(readWrite.Write, sandbox.TmpDir) {
		t.Errorf("expected writable %s, got %v", sandbox.TmpDir, readWrite.Write)
	}

	if readWrite.TmpDir != tmp {
		t.Errorf("got tmp dir %q, want %q", readWrite.TmpDir, tmp)
	}
	if !slices.Contains(readWrite.Exec, sandbox.TmpDir) {
		t.Errorf("expected artefacts in %s to be executable, got %v", sandbox.TmpDir, readWrite.Exec)
	}
}

func TestConfiguredPathsReachTheShellPolicy(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	readDirectory := t.TempDir()
	writeDirectory := t.TempDir()
	execDirectory := t.TempDir()
	additional := Paths{
		Read:  []string{readDirectory},
		Write: []string{writeDirectory},
		Exec:  []string{execDirectory},
	}

	withoutWrite, err := createTestPolicy(t, workspace, home, t.TempDir(), additional, 0)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce the configured policy here: %v", err)
	}
	for _, path := range []string{readDirectory, workspace, home} {
		if !slices.Contains(withoutWrite.Read, path) {
			t.Errorf("expected %s to be readable, got %v", path, withoutWrite.Read)
		}
		if slices.Contains(withoutWrite.Write, path) {
			t.Errorf("expected %s to be read-only without write capability, got %v", path, withoutWrite.Write)
		}
	}
	if !slices.Contains(withoutWrite.Exec, execDirectory) {
		t.Errorf("expected %s to be executable, got %v", execDirectory, withoutWrite.Exec)
	}
	if !slices.Contains(withoutWrite.Write, writeDirectory) {
		t.Errorf("configured write path is read-only without write capability: %v", withoutWrite.Write)
	}
	if len(withoutWrite.OptionalPaths) != 0 {
		t.Errorf("configured paths were made optional: %v", withoutWrite.OptionalPaths)
	}

	readWrite, err := createTestPolicy(t, workspace, home, t.TempDir(), additional, caps.Write)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce the configured writable policy here: %v", err)
	}
	if !readWrite.IsWritable() {
		t.Fatal("the policy unexpectedly fell back to read-only")
	}
	if !slices.Contains(readWrite.Write, writeDirectory) {
		t.Errorf("expected %s to be writable, got %v", writeDirectory, readWrite.Write)
	}
	if slices.Contains(readWrite.Read, writeDirectory) {
		t.Errorf("configured write path remained read-only inside its write grant: %v", readWrite.Read)
	}
}

func TestCommandsOnThePathMayBeExecuted(t *testing.T) {
	workspace := t.TempDir()
	installDir := t.TempDir()
	t.Setenv("PATH", installDir)

	if paths := listExecPaths(workspace); !slices.Contains(paths, installDir) {
		t.Errorf("got %v, want it to include %s", paths, installDir)
	}
}

func TestPathEntriesAlreadyExecutableInTheWorkspaceNeedNoGrant(t *testing.T) {
	workspace := t.TempDir()
	installDir := filepath.Join(workspace, ".local", "share", "toolchains", "installs", "codex")
	versionDir := filepath.Join(installDir, "1.0")
	if err := os.MkdirAll(versionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(installDir, "latest")
	if err := os.Symlink("1.0", alias); err != nil {
		t.Fatal(err)
	}

	for _, entry := range []string{"", ".", workspace, versionDir, alias, filepath.Join(".local", "share", "toolchains", "installs", "codex", "latest")} {
		t.Run(entry, func(t *testing.T) {
			t.Setenv("PATH", entry)
			if paths := listExecPaths(workspace); !slices.Equal(paths, []string{workspace}) {
				t.Errorf("got %v, want only the workspace grant", paths)
			}
		})
	}
}

func TestAPathSymlinkInsideTheWorkspaceNeverGrantsItsOutsideTarget(t *testing.T) {
	workspace := filepath.Join(t.TempDir(), "workspace")
	outside := workspace + "-outside"
	for _, directory := range []string{workspace, outside} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(workspace, "latest")
	if err := os.Symlink(outside, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", alias)

	if paths := listExecPaths(workspace); !slices.Equal(paths, []string{workspace}) {
		t.Errorf("got %v, want no grant through the workspace symlink", paths)
	}
}

func TestGoUsesTheSessionBuildCacheAndTheHostModuleCacheAsAProxy(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	temporaryDirectory := t.TempDir()
	hostModules := filepath.Join(t.TempDir(), "pkg", "mod")
	proxyDir := filepath.Join(hostModules, "cache", "download")

	if err := os.MkdirAll(proxyDir, 0o700); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	t.Setenv("GOMODCACHE", hostModules)

	policy, err := createTestPolicy(t, workspace, home, temporaryDirectory, Paths{}, 0)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce the Go cache policy here: %v", err)
	}

	cacheDir := filepath.Join(home, ".cache")
	if slices.Contains(policy.Write, home) {
		t.Errorf("the Go caches made the shell home writable: %v", policy.Write)
	}
	if !slices.Contains(policy.Write, cacheDir) {
		t.Errorf("the shell cache is not writable: %v", policy.Write)
	}
	if !slices.Contains(policy.Read, proxyDir) {
		t.Errorf("got readable paths %v, want %s", policy.Read, proxyDir)
	}

	wantEnvironment := map[string]string{
		"GOCACHE":    filepath.Join(sandbox.TmpDir, ".cache", goBuildCacheDir),
		"GOFLAGS":    "-trimpath",
		"GOMODCACHE": filepath.Join(cacheDir, goModuleCacheDir),
		"GOPROXY":    (&url.URL{Scheme: "file", Path: proxyDir}).String(),
		"GOSUMDB":    "off",
	}
	for name, want := range wantEnvironment {
		if got := policy.SetEnv[name]; got != want {
			t.Errorf("got %s %q, want %q", name, got, want)
		}
	}

	if _, err := os.Stat(filepath.Join(temporaryDirectory, ".cache", goBuildCacheDir)); err != nil {
		t.Errorf("the build cache was not prepared in the session tmp dir: %v", err)
	}
}

func TestTheLinterCacheBelongsToTheSessionRatherThanTheSharedHome(t *testing.T) {
	tmp := t.TempDir()

	policy, err := createTestPolicy(t, t.TempDir(), t.TempDir(), tmp, Paths{}, 0)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce the lint cache policy here: %v", err)
	}

	want := filepath.Join(sandbox.TmpDir, ".cache", goLintCacheDir)
	if got := policy.SetEnv["GOLANGCI_LINT_CACHE"]; got != want {
		t.Errorf("got GOLANGCI_LINT_CACHE %q, want %q", got, want)
	}

	if _, err := os.Stat(filepath.Join(tmp, ".cache", goLintCacheDir)); err != nil {
		t.Errorf("the lint cache was not prepared in the session tmp dir: %v", err)
	}
}

func TestAMalformedGoModuleCacheIsRejected(t *testing.T) {
	t.Setenv("GOMODCACHE", "modules")

	if _, err := goModuleCache(); err == nil {
		t.Error("expected a relative Go module cache to be rejected")
	}
}

func TestTheGoModuleCacheIsFoundWhereGoWouldLook(t *testing.T) {
	root := t.TempDir()
	configured := filepath.Join(root, "configured")
	gopath := filepath.Join(root, "gopath")
	home := filepath.Join(root, "home")
	for _, directory := range []string{configured, filepath.Join(gopath, "pkg", "mod"), filepath.Join(home, "go", "pkg", "mod")} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	for name, testCase := range map[string]struct {
		cache, gopath, home string
		want                string
	}{
		"named outright":         {cache: configured, want: configured},
		"under the first GOPATH": {gopath: gopath + string(os.PathListSeparator) + root, want: filepath.Join(gopath, "pkg", "mod")},
		"under the home":         {home: home, want: filepath.Join(home, "go", "pkg", "mod")},
		"not there yet":          {cache: filepath.Join(root, "missing"), want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GOMODCACHE", testCase.cache)
			t.Setenv("GOPATH", testCase.gopath)
			t.Setenv("HOME", testCase.home)

			got, err := goModuleCache()
			if err != nil || got != testCase.want {
				t.Errorf("got %q, %v; want %q", got, err, testCase.want)
			}
		})
	}
}

func TestAGoModuleCacheThatIsNotADirectoryIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "modules")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOMODCACHE", path)

	if _, err := goModuleCache(); err == nil {
		t.Error("a file was taken as the Go module cache")
	}
}

func TestWithdrawingACapabilityStopsOnlyTheTasksThatRelyOnIt(t *testing.T) {
	workspace := "/workspace"
	writing := sandbox.Policy{Write: []string{workspace}}
	reading := sandbox.Policy{}

	for name, testCase := range map[string]struct {
		withdrawn                  caps.Set
		isStopping                 bool
		stopsWriting, stopsReading bool
	}{
		"shell":   {withdrawn: caps.Shell, isStopping: true, stopsWriting: true, stopsReading: true},
		"write":   {withdrawn: caps.Write, isStopping: true, stopsWriting: true},
		"git":     {withdrawn: caps.Git, isStopping: true, stopsWriting: true},
		"network": {withdrawn: caps.Network},
	} {
		t.Run(name, func(t *testing.T) {
			isStopped, isStopping := MatchStoppedBy(testCase.withdrawn, workspace)
			if isStopping != testCase.isStopping {
				t.Fatalf("stopping=%t, want %t", isStopping, testCase.isStopping)
			}
			if !isStopping {
				return
			}
			if got := isStopped(writing); got != testCase.stopsWriting {
				t.Errorf("a task writing the workspace stopped=%t, want %t", got, testCase.stopsWriting)
			}
			if got := isStopped(reading); got != testCase.stopsReading {
				t.Errorf("a task only reading stopped=%t, want %t", got, testCase.stopsReading)
			}
		})
	}
}

func TestGitWithdrawalStopsEveryTaskWithWritesBeyondItsPrivateCaches(t *testing.T) {
	workspace := "/workspace"
	home := "/session-home"
	cache := filepath.Join(home, ".cache")
	stops, doesStop := MatchStoppedBy(caps.Git, workspace)
	if !doesStop {
		t.Fatal("withdrawing g did not stop any tasks")
	}
	for _, testCase := range []struct {
		name       string
		writes     []string
		shouldStop bool
	}{
		{"metadata alone", []string{filepath.Join(workspace, ".git"), cache, sandbox.TmpDir}, true},
		{"configured write", []string{"/reference", cache, sandbox.TmpDir}, true},
		{"workspace and home", []string{workspace, home, cache, sandbox.TmpDir}, true},
		{"private caches", []string{cache, sandbox.TmpDir}, false},
		{"read-only", nil, false},
	} {
		policy := sandbox.Policy{Write: testCase.writes, SetEnv: map[string]string{"HOME": home}}
		if got := stops(policy); got != testCase.shouldStop {
			t.Errorf("%s stopped=%t, want %t", testCase.name, got, testCase.shouldStop)
		}
	}
}

func TestWriteWithdrawalStopsHomeWritersButKeepsConfiguredWrites(t *testing.T) {
	home := "/session-home"
	stops, doesStop := MatchStoppedBy(caps.Write, "/workspace")
	if !doesStop {
		t.Fatal("withdrawing w did not stop any tasks")
	}
	if !stops(sandbox.Policy{Write: []string{home}, SetEnv: map[string]string{"HOME": home}}) {
		t.Error("a task writing the shell home kept running after w was withdrawn")
	}
	if stops(sandbox.Policy{Write: []string{"/reference"}, SetEnv: map[string]string{"HOME": home}}) {
		t.Error("a configured write path was lost when w was withdrawn")
	}
}

func TestNoPolicyGrantsMoreThanItsCapsAskFor(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	metadata := filepath.Join(workspace, ".git")

	if err := os.MkdirAll(metadata, 0o700); err != nil {
		t.Fatal(err)
	}

	for _, currentCaps := range everyCap {
		granted := listWritablePaths(workspace, home, currentCaps)

		if !currentCaps.Has(caps.Write) && slices.Contains(granted, workspace) {
			t.Errorf("%s: the tree is writable without w, got %v", currentCaps.FormatFlags(), granted)
		}

		if !currentCaps.Has(caps.Write) && !currentCaps.Has(caps.Git) && len(granted) > 0 {
			t.Errorf("%s: something is writable without w or g, got %v", currentCaps.FormatFlags(), granted)
		}

		if !currentCaps.Has(caps.Git) && slices.Contains(granted, metadata) {
			t.Errorf("%s: the metadata is writable without g, got %v", currentCaps.FormatFlags(), granted)
		}

		if currentCaps.Has(caps.Write) && !slices.Contains(granted, workspace) {
			t.Errorf("%s: the tree is not writable with w, got %v", currentCaps.FormatFlags(), granted)
		}
	}
}

func TestNoPolicyReachesTheProjectApprovals(t *testing.T) {
	t.Setenv(location.StateDirVariable, t.TempDir())
	homeDir, tmpDir := location.GetShellHomeDir(), location.GetTmpDir("wiry-turtle")
	for _, directory := range []string{homeDir, tmpDir} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	for _, currentCaps := range everyCap {
		policy, err := createTestPolicy(t, t.TempDir(), homeDir, tmpDir, Paths{}, currentCaps)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range slices.Concat(policy.Read, policy.Write, policy.Exec) {
			if path == sandbox.TmpDir {
				continue
			}
			if _, isReached := pathutil.ResolveRelativeTo(path, location.GetProjectGrantsPath()); isReached {
				t.Errorf("with %s, %s reaches the approvals", currentCaps.FormatFlags(), path)
			}
		}
	}
}

func TestAReadOnlyShellMayChangeOnlyItsCache(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	cacheDir := filepath.Join(home, ".cache")

	policy, err := createTestPolicy(t, workspace, home, t.TempDir(), Paths{}, 0)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce the shell cache policy here: %v", err)
	}

	if !slices.Equal(policy.Write, []string{cacheDir, sandbox.TmpDir}) {
		t.Errorf("got writable paths %v, want only the shell cache and scratch", policy.Write)
	}
	if !slices.Contains(policy.Read, home) {
		t.Errorf("got readable paths %v, want the shell home", policy.Read)
	}
}

func TestACommitOnlyShellMayChangeTheHistoryAlone(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	metadata := filepath.Join(workspace, ".git")

	if err := os.MkdirAll(metadata, 0o700); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	policy, err := createTestPolicy(t, workspace, home, t.TempDir(), Paths{}, caps.Git)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce a writable policy here: %v", err)
	}

	if !slices.Contains(policy.Write, metadata) {
		t.Errorf("expected the metadata to be writable, got %v", policy.Write)
	}

	if slices.Contains(policy.Write, workspace) {
		t.Errorf("expected the tree itself to be read-only, got %v", policy.Write)
	}
	if slices.Contains(policy.Write, home) || !slices.Contains(policy.Read, home) {
		t.Errorf("g alone made the shell home writable: read %v, write %v", policy.Read, policy.Write)
	}
	if !slices.Contains(policy.Write, filepath.Join(home, ".cache")) {
		t.Errorf("g alone lost the writable private cache: %v", policy.Write)
	}

	if !slices.Contains(policy.Read, workspace) {
		t.Errorf("expected the tree to be readable, got %v", policy.Read)
	}
}

func TestGitAloneDoesNotWriteThroughASymlinkedMetadataDirectory(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(workspace, "elsewhere"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere", filepath.Join(workspace, ".git")); err != nil {
		t.Fatal(err)
	}
	policy, err := createTestPolicy(t, workspace, home, t.TempDir(), Paths{}, caps.Git)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{workspace, home, filepath.Join(workspace, ".git")} {
		if slices.Contains(policy.Write, path) {
			t.Errorf("g alone made %s writable: %v", path, policy.Write)
		}
	}
}

func TestAnExactMetadataWritePathIsProtectedFromTheShell(t *testing.T) {
	repository := t.TempDir()
	target := filepath.Join(repository, ".git", "config")
	if err := os.Mkdir(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "shared")
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{target, alias} {
		policy, err := protectPolicyWithOptionalRoots(sandbox.Policy{Write: []string{path}}, []string{path}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(policy.Read, path) {
			t.Errorf("expected %s to be protected, got %v", path, policy.Read)
		}
	}
}

func TestEveryExistingRepositoryIsProtectedFromTheShell(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	additional := t.TempDir()
	metadataPaths := []string{
		filepath.Join(workspace, ".git"),
		filepath.Join(workspace, "nested", ".git"),
		filepath.Join(additional, "nested", ".git"),
	}
	for _, metadata := range metadataPaths {
		if err := os.MkdirAll(metadata, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	policy, err := createTestPolicy(t, workspace, home, t.TempDir(), Paths{
		Write: []string{additional},
	}, caps.Write)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce a writable policy here: %v", err)
	}

	for _, metadata := range metadataPaths {
		if !slices.Contains(policy.Read, metadata) {
			t.Errorf("expected %s to be protected, got %v", metadata, policy.Read)
		}
	}
}

func TestAConfiguredRepositoryIsProtectedWithoutWriteCapability(t *testing.T) {
	workspace := t.TempDir()
	additional := t.TempDir()
	metadata := filepath.Join(additional, ".git")
	if err := os.MkdirAll(metadata, 0o700); err != nil {
		t.Fatal(err)
	}

	policy, err := createTestPolicy(t, workspace, t.TempDir(), t.TempDir(), Paths{
		Write: []string{additional},
	}, 0)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce a writable policy here: %v", err)
	}

	if !slices.Contains(policy.Write, additional) {
		t.Errorf("expected %s to be writable, got %v", additional, policy.Write)
	}
	if !slices.Contains(policy.Read, metadata) {
		t.Errorf("expected %s to be protected, got %v", metadata, policy.Read)
	}
}

func makeUnreadable(t *testing.T, directory string, mode os.FileMode) {
	t.Helper()

	if err := os.Chmod(directory, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(directory, 0o700); err != nil { //nolint:gosec // the test restores directory access
			t.Error(err)
		}
	})

	if _, err := os.ReadDir(directory); err == nil {
		t.Skip("this process can read directories regardless of their permissions")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
}

func TestUnreadableSubtreesAreHeldReadOnly(t *testing.T) {
	for _, mode := range []os.FileMode{0, 0o300} {
		for _, isAdditional := range []bool{false, true} {
			t.Run(strconv.FormatUint(uint64(mode), 8)+"/additional="+strconv.FormatBool(isAdditional), func(t *testing.T) {
				workspace := t.TempDir()
				additional := t.TempDir()
				root := workspace
				if isAdditional {
					root = additional
				}
				unreadable := filepath.Join(root, "forge", "data", "ssh")
				metadataPaths := []string{
					filepath.Join(root, ".git"),
					filepath.Join(root, "a", ".git"),
					filepath.Join(root, "z", ".git"),
				}
				for _, metadata := range append(slices.Clone(metadataPaths), filepath.Join(unreadable, "hidden", ".git")) {
					if err := os.MkdirAll(metadata, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				makeUnreadable(t, unreadable, mode)

				policy, err := createTestPolicy(t, workspace, t.TempDir(), t.TempDir(), Paths{
					Write: []string{additional},
				}, caps.Write)
				if err != nil {
					t.Fatalf("an unreadable nested directory blocked the shell policy: %v", err)
				}
				for _, path := range append(metadataPaths, unreadable) {
					if !slices.Contains(policy.Read, path) {
						t.Errorf("expected %s to be held read-only, got %v", path, policy.Read)
					}
				}
				if !slices.Contains(policy.Write, root) || slices.Contains(policy.Read, root) {
					t.Errorf("the rest of the tree lost write access: %#v", policy)
				}
			})
		}
	}
}

func TestAnUnreadableProtectionRootIsStillRefused(t *testing.T) {
	root := t.TempDir()
	makeUnreadable(t, root, 0)

	if _, err := protectPolicyWithOptionalRoots(sandbox.Policy{}, []string{root}, nil); !errors.Is(err, os.ErrPermission) {
		t.Errorf("got %v, want the unreadable root to be refused", err)
	}
}

func TestAMissingProtectionRootIsStillRefused(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	if _, err := protectPolicyWithOptionalRoots(sandbox.Policy{}, []string{root}, nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got %v, want the missing root to be refused", err)
	}
}

func TestACommitOnlyShellWithNoRepositoryMayChangeOnlyItsCache(t *testing.T) {
	workspace := t.TempDir()
	homeDir := t.TempDir()
	cacheDir := filepath.Join(homeDir, ".cache")

	policy, err := createTestPolicy(t, workspace, homeDir, t.TempDir(), Paths{}, caps.Git)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(policy.Write, []string{cacheDir, sandbox.TmpDir}) {
		t.Errorf("got writable paths %v, want only the shell cache and scratch", policy.Write)
	}
}

func userHomeFile(t *testing.T, relative string, content string) string {
	t.Helper()

	t.Setenv("HOME", t.TempDir())

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(home, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestAMappedPathIsReadableAtTheSamePlaceInTheShellHome(t *testing.T) {
	source := userHomeFile(t, filepath.Join(".config", "git", "ignore"), "*.tmp\n")
	shellHome := t.TempDir()

	granted, err := furnish(testPlaces(t, shellHome, t.TempDir()), []string{source}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(granted, []string{source}) {
		t.Errorf("got granted paths %v, want %v", granted, []string{source})
	}

	link := filepath.Join(shellHome, ".config", "git", "ignore")
	content, err := os.ReadFile(link) //nolint:gosec // a link this test made
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "*.tmp\n" {
		t.Errorf("got %q through %s, want %q", content, link, "*.tmp\n")
	}
}

func TestAShellHomeSwappedForALinkAfterItWasOpenedIsNeverWrittenThrough(t *testing.T) {
	source := userHomeFile(t, filepath.Join(".config", "git", "ignore"), "*.tmp\n")
	base := t.TempDir()
	shellHome := filepath.Join(base, "home")
	shellScratch := filepath.Join(base, "scratch")
	for _, directory := range []string{shellHome, shellScratch} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	places := testPlaces(t, shellHome, shellScratch)

	outside := t.TempDir()
	precious := filepath.Join(outside, ".config", "git", "ignore")
	if err := os.MkdirAll(filepath.Dir(precious), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(precious, []byte("precious\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, swapped := range []string{shellHome, shellScratch} {
		if err := os.Rename(swapped, swapped+".opened"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, swapped); err != nil {
			t.Fatal(err)
		}
	}

	if err := PrepareHomeMappings(t.TempDir(), places, Paths{Home: []string{source}}, caps.Read); err != nil {
		t.Fatal(err)
	}
	if err := prepareSessionCache(places, filepath.Join(".cache", goBuildCacheDir), "build", nil); err != nil {
		t.Fatal(err)
	}

	content, err := os.ReadFile(precious) //nolint:gosec // a file this test made
	if err != nil || string(content) != "precious\n" {
		t.Errorf("a file outside the shell home became %q, %v", content, err)
	}
	if _, err := os.Lstat(filepath.Join(outside, ".cache")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a cache was created outside the shell home and scratch: %v", err)
	}
	link, err := os.Readlink(filepath.Join(shellHome+".opened", ".config", "git", "ignore"))
	if err != nil || link != source {
		t.Errorf("the opened shell home links %q, %v; want %q", link, err, source)
	}
	if _, err := os.Stat(filepath.Join(shellScratch+".opened", ".cache", goBuildCacheDir)); err != nil {
		t.Errorf("the opened scratch has no build cache: %v", err)
	}
}

func TestNothingMappedLeavesTheShellHomeAlone(t *testing.T) {
	shellHome := t.TempDir()

	granted, err := furnish(testPlaces(t, shellHome, t.TempDir()), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(granted) > 0 {
		t.Errorf("granted %v while nothing was mapped", granted)
	}

	entries, err := os.ReadDir(shellHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > 0 {
		t.Errorf("the shell home gained %d entries", len(entries))
	}
}

func TestAStaleLinkInTheShellHomeIsReplaced(t *testing.T) {
	source := userHomeFile(t, ".gitconfig", "[user]\n")
	shellHome := t.TempDir()

	link := filepath.Join(shellHome, ".gitconfig")
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), link); err != nil {
		t.Fatal(err)
	}

	if _, err := furnish(testPlaces(t, shellHome, t.TempDir()), []string{source}, nil); err != nil {
		t.Fatal(err)
	}

	target, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if target != source {
		t.Errorf("the stale link still points at %q, want %q", target, source)
	}
}

func TestAMappedPathReachesTheShellPolicy(t *testing.T) {
	source := userHomeFile(t, ".gitconfig", "[user]\n")

	policy, err := createTestPolicy(
		t,
		t.TempDir(),
		t.TempDir(),
		t.TempDir(),
		Paths{Home: []string{source}},
		caps.Read,
	)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce a policy here: %v", err)
	}

	if !slices.Contains(policy.Read, source) {
		t.Errorf("expected %s to be readable, got %v", source, policy.Read)
	}
}

func TestASymlinkedCacheRefusesTheShellPolicyAtEveryWriteState(t *testing.T) {
	for name, currentCaps := range map[string]caps.Set{
		"read-only": caps.Read,
		"writable":  caps.Write,
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			planted := filepath.Join(home, ".cache")
			if err := os.Symlink(t.TempDir(), planted); err != nil {
				t.Fatal(err)
			}

			_, err := createTestPolicy(t, t.TempDir(), home, t.TempDir(), Paths{}, currentCaps)
			if err == nil || !strings.Contains(err.Error(), planted) {
				t.Errorf("got %v, want the planted cache link named", err)
			}
		})
	}
}

func TestASymlinkedSessionCacheRefusesTheShellPolicy(t *testing.T) {
	tmp := t.TempDir()
	victim := t.TempDir()
	planted := filepath.Join(tmp, ".cache")
	if err := os.Symlink(victim, planted); err != nil {
		t.Fatal(err)
	}

	_, err := createTestPolicy(t, t.TempDir(), t.TempDir(), tmp, Paths{}, caps.Read)
	if err == nil || !strings.Contains(err.Error(), planted) {
		t.Errorf("got %v, want the planted session cache link named", err)
	}
}

func TestAFurnishedHomeThroughAModelSymlinkIsRefusedAtEveryWriteState(t *testing.T) {
	for name, currentCaps := range map[string]caps.Set{
		"read-only": caps.Read,
		"writable":  caps.Write,
	} {
		t.Run(name, func(t *testing.T) {
			source := userHomeFile(t, filepath.Join(".config", "git", "ignore"), "*.tmp\n")
			home := t.TempDir()
			planted := filepath.Join(home, ".config")
			if err := os.Symlink(t.TempDir(), planted); err != nil {
				t.Fatal(err)
			}

			_, err := createTestPolicy(
				t,
				t.TempDir(),
				home,
				t.TempDir(),
				Paths{Home: []string{source}},
				currentCaps,
			)
			if err == nil || !strings.Contains(err.Error(), planted) {
				t.Errorf("got %v, want the planted home link named", err)
			}
		})
	}
}

func TestASymlinkedCacheIsReportedToWhoeverAskedForTheCommand(t *testing.T) {
	workspace := t.TempDir()
	workspaceRoot, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workspaceRoot.Close() }()

	home := t.TempDir()
	planted := filepath.Join(home, ".cache")
	if err := os.Symlink(t.TempDir(), planted); err != nil {
		t.Fatal(err)
	}

	files := file.New(workspaceRoot, func(string) error { return file.ErrReadOnly })
	mode := caps.NewMode(caps.Write | caps.Shell)
	pathAccess := newTestPathAccess(t, files, mode)
	shell := New(workspace, testPlaces(t, home, t.TempDir()), nil, pathAccess, mode, files, false, testAdmit, sandbox.Direct())

	call, err := shell.Parse(`{"intent":"try it","command":"echo one"}`)
	if err != nil {
		t.Fatal(err)
	}

	_, err = call.Exec(t.Context())
	if err == nil {
		t.Fatal("expected the command to be refused")
	}
	if !strings.Contains(err.Error(), "the shell cannot be confined") {
		t.Errorf("expected the refusal to say the shell could not be confined, got %v", err)
	}
	if !strings.Contains(err.Error(), planted) {
		t.Errorf("expected the planted link to be named, got %v", err)
	}
}

func TestAWaivedSandboxStillWithholdsAnUngrantedShell(t *testing.T) {
	workspaceRoot, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workspaceRoot.Close() }()

	files := file.New(workspaceRoot, func(string) error { return file.ErrReadOnly })
	mode := caps.NewMode(caps.Read)
	shell := New(t.TempDir(), testPlaces(t, t.TempDir(), t.TempDir()), nil, newTestPathAccess(t, files, mode), mode, files, true, testAdmit, sandbox.Direct())

	call, err := shell.Parse(`{"intent":"try it","command":"echo one"}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call.Exec(t.Context()); !errors.Is(err, ErrWithheld) {
		t.Errorf("expected the command to be turned away, got %v", err)
	}
}

func TestAWaivedSandboxRunsACommandWhereTheSandboxCouldNot(t *testing.T) {
	workspace := t.TempDir()
	workspaceRoot, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workspaceRoot.Close() }()

	home := t.TempDir()
	tmp := t.TempDir()

	files := file.New(workspaceRoot, func(string) error { return file.ErrReadOnly })
	mode := caps.NewMode(caps.Read | caps.Shell)
	shell := New(workspace, testPlaces(t, home, tmp), nil, newTestPathAccess(t, files, mode), mode, files, true, testAdmit, sandbox.Direct())

	call, err := shell.Parse(`{"intent":"try it","command":"printf %s \"$HOME:$TMPDIR\""}`)
	if err != nil {
		t.Fatal(err)
	}

	result, err := call.Exec(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := home + ":" + tmp; result.Output != want {
		t.Errorf("got %q, want %q", result.Output, want)
	}
}

func TestAWaivedSandboxHasNoResourceBounds(t *testing.T) {
	policy := BuildYoloPolicy(t.TempDir(), t.TempDir())

	if !policy.Yolo {
		t.Error("expected the policy to say the sandbox has been waived")
	}
	if policy.Timeout != 0 {
		t.Errorf("got a wall timeout of %s", policy.Timeout)
	}
	for name, bound := range map[string]int64{
		"file size":  policy.MaxFileSize,
		"open files": policy.MaxOpenFiles,
		"processes":  policy.MaxProcesses,
	} {
		if bound != 0 {
			t.Errorf("expected no %s limit, got %d", name, bound)
		}
	}
	if policy.MaxCPUTime != 0 {
		t.Errorf("expected no processor limit, got %s", policy.MaxCPUTime)
	}
	for name, granted := range map[string][]string{
		"read":  policy.Read,
		"write": policy.Write,
		"exec":  policy.Exec,
	} {
		if len(granted) != 0 {
			t.Errorf("expected nothing named as %s, got %v", name, granted)
		}
	}
}

func TestTheProcessLimitClearsAConcurrentBuild(t *testing.T) {
	const observedPeakTasks = 687

	policy, err := createTestPolicy(t, t.TempDir(), t.TempDir(), t.TempDir(), Paths{}, caps.Shell)
	if err != nil {
		t.Fatal(err)
	}
	if policy.MaxProcesses < 2*observedPeakTasks {
		t.Errorf(
			"a limit of %d tasks leaves no room above the %d a concurrent build was measured to reach, "+
				"and a build that runs out of them reports no failing test at all",
			policy.MaxProcesses, observedPeakTasks,
		)
	}
}

func TestWithdrawingWriteLeavesAReadOnlyTaskAlone(t *testing.T) {
	holds, doesStop := MatchStoppedBy(caps.Write, "/workspace")
	if !doesStop {
		t.Fatal("withdrawing write stopped nothing at all")
	}

	readOnly := sandbox.Policy{Read: []string{"/workspace"}, Write: []string{"/state/home/.cache"}}
	if holds(readOnly) {
		t.Error("a read-only task was stopped by a write withdrawal")
	}

	writable := sandbox.Policy{Write: []string{"/workspace", "/state/home/.cache"}}
	if !holds(writable) {
		t.Error("a task holding the writable workspace was not stopped")
	}
}

func TestAConfiguredPathDirectoryIsExecutableAndReachesThePath(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	toolbox := t.TempDir()
	hostPath := t.TempDir()
	t.Setenv("PATH", hostPath)

	policy, err := createTestPolicy(t, workspace, home, t.TempDir(), Paths{Path: []string{toolbox}}, 0)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce the configured policy here: %v", err)
	}

	if !slices.Contains(policy.Exec, toolbox) {
		t.Errorf("expected %s to be executable, got %v", toolbox, policy.Exec)
	}

	want := hostPath + string(os.PathListSeparator) + toolbox
	if got := policy.SetEnv["PATH"]; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestThePathIsLeftAloneWithoutAConfiguredPathDirectory(t *testing.T) {
	policy, err := createTestPolicy(t, t.TempDir(), t.TempDir(), t.TempDir(), Paths{}, 0)
	if err != nil {
		t.Fatalf("the sandbox cannot enforce the configured policy here: %v", err)
	}

	if _, isOverridden := policy.SetEnv["PATH"]; isOverridden {
		t.Errorf("PATH was overridden with no grant.path configured: %q", policy.SetEnv["PATH"])
	}
	if !slices.Contains(policy.Env, "PATH") {
		t.Errorf("expected PATH to pass through, got %v", policy.Env)
	}
}

func TestPreparingHomeMappingsRefusesASymlinkedCache(t *testing.T) {
	home := t.TempDir()
	planted := filepath.Join(home, ".cache")
	if err := os.Symlink(t.TempDir(), planted); err != nil {
		t.Fatal(err)
	}

	err := PrepareHomeMappings(t.TempDir(), testPlaces(t, home, t.TempDir()), Paths{}, caps.Read)
	if err == nil || !strings.Contains(err.Error(), planted) {
		t.Errorf("got %v, want the planted cache link named", err)
	}
}

func TestPathEntriesInsideConfiguredWritableRootsNeedAnExplicitExecGrant(t *testing.T) {
	workspace := t.TempDir()
	writableRoot := t.TempDir()
	entry := filepath.Join(writableRoot, "bin")
	if err := os.Mkdir(entry, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "bin")
	if err := os.Symlink(entry, alias); err != nil {
		t.Fatal(err)
	}

	for name, path := range map[string]string{
		"direct":        entry,
		"symbolic link": alias,
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PATH", path)
			if paths := listExecPaths(workspace, writableRoot); !slices.Equal(paths, []string{workspace}) {
				t.Errorf("got %v, want no implicit executable grant inside %s", paths, writableRoot)
			}
		})
	}
}

func TestPreparingHomeMappingsRefusesAStaleSymlinkAtEveryWriteState(t *testing.T) {
	for name, currentCaps := range map[string]caps.Set{
		"read-only": caps.Read,
		"writable":  caps.Write,
	} {
		t.Run(name, func(t *testing.T) {
			source := userHomeFile(t, filepath.Join(".config", "git", "ignore"), "*.tmp\n")
			home := t.TempDir()
			planted := filepath.Join(home, ".config")
			if err := os.Symlink(t.TempDir(), planted); err != nil {
				t.Fatal(err)
			}

			err := PrepareHomeMappings(
				t.TempDir(), testPlaces(t, home, t.TempDir()), Paths{Home: []string{source}}, currentCaps,
			)
			if err == nil || !strings.Contains(err.Error(), planted) {
				t.Errorf("got %v, want the planted home link named", err)
			}
		})
	}
}

func TestEveryShellBuildsGoWithoutNamingItsWorkspace(t *testing.T) {
	for _, currentCaps := range everyCap {
		policy, err := createTestPolicy(t, t.TempDir(), t.TempDir(), t.TempDir(), Paths{}, currentCaps)
		if err != nil {
			t.Fatalf("%s: the sandbox cannot enforce the policy here: %v", currentCaps.FormatFlags(), err)
		}
		if got := policy.SetEnv["GOFLAGS"]; got != "-trimpath" {
			t.Errorf("%s: got GOFLAGS %q, want -trimpath", currentCaps.FormatFlags(), got)
		}
	}

	temporaryDirectory := t.TempDir()
	waivedPolicy := BuildYoloPolicy(t.TempDir(), temporaryDirectory)
	if got := waivedPolicy.SetEnv["GOFLAGS"]; got != "-trimpath" {
		t.Errorf("a waived sandbox got GOFLAGS %q, want -trimpath", got)
	}
	if got, want := waivedPolicy.SetEnv["GOCACHE"], filepath.Join(temporaryDirectory, ".cache", goBuildCacheDir); got != want {
		t.Errorf("a waived sandbox got GOCACHE %q, want %q", got, want)
	}
}

func TestCleaningOneSessionGoBuildCacheLeavesAnotherAlone(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go toolchain to build with")
	}

	workspace := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":      "module example.test/separate\n\ngo 1.21\n",
		"separate.go": "package separate\n\nfunc Answer() int { return 42 }\n",
	} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	home := t.TempDir()
	build := func(temporaryDirectory string) string {
		t.Helper()

		policy := BuildYoloPolicy(home, temporaryDirectory)
		cache := policy.SetEnv["GOCACHE"]
		command := exec.CommandContext(t.Context(), "go", "build", "./...")
		command.Dir = workspace
		command.Env = append(os.Environ(),
			"GOCACHE="+cache,
			"GOFLAGS="+policy.SetEnv["GOFLAGS"],
			"GOTOOLCHAIN=local",
		)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("go build failed: %v\n%s", err, output)
		}
		if entries := cacheEntries(t, cache); entries == 0 {
			t.Fatalf("go build left no entries in %s", cache)
		}
		return cache
	}

	firstCache := build(t.TempDir())
	secondCache := build(t.TempDir())
	if firstCache == secondCache {
		t.Fatalf("two sessions share the build cache %s", firstCache)
	}

	command := exec.CommandContext(t.Context(), "go", "clean", "-cache")
	command.Env = append(os.Environ(), "GOCACHE="+firstCache)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("go clean -cache failed: %v\n%s", err, output)
	}

	if entries := cacheEntries(t, firstCache); entries != 0 {
		t.Errorf("the cleaned session kept %d build cache entries", entries)
	}
	if entries := cacheEntries(t, secondCache); entries == 0 {
		t.Error("cleaning one session removed the other session's build cache entries")
	}
}

func cacheEntries(t *testing.T, cache string) int {
	t.Helper()

	count := 0
	err := filepath.WalkDir(cache, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() && filepath.Base(filepath.Dir(path)) != filepath.Base(cache) {
			count++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return count
}

func TestASubagentShellDistrustsEveryPathItsParentCanWrite(t *testing.T) {
	parentWritable := []string{"/parent/workspace", "/parent/home", "/parent/scratch", "/parent/granted"}
	parent := &Parent{Scratch: "/parent/scratch", Writable: func() []string { return parentWritable }}

	first := parent.confine(sandbox.Policy{Write: []string{"/parent/scratch/subagents/tame-otter"}})
	if first.ScratchParent != "/parent/scratch" || !slices.Equal(first.ParentWritable, parentWritable) {
		t.Errorf("the child trusted what its parent can write: %+v", first)
	}
	parentWritable = append(parentWritable, "/parent/granted-later")
	if second := parent.confine(sandbox.Policy{}); !slices.Contains(second.ParentWritable, "/parent/granted-later") {
		t.Errorf("a grant the parent gained later was trusted: %v", second.ParentWritable)
	}
	if session := (*Parent)(nil).confine(sandbox.Policy{}); session.ScratchParent != "" || len(session.ParentWritable) != 0 {
		t.Errorf("a session with no parent distrusted %+v", session)
	}
}

func TestASymlinkedWorkspaceStillProtectsNestedMetadata(t *testing.T) {
	workspace := t.TempDir()
	metadata := filepath.Join(workspace, "nested", ".git")
	if err := os.MkdirAll(metadata, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "workspace")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatal(err)
	}

	policy, err := protectPolicyWithOptionalRoots(sandbox.Policy{Write: []string{alias}}, []string{alias}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(policy.Read, metadata) {
		t.Errorf("metadata under symlinked workspace is writable: %v", policy.Read)
	}
}

func TestABoundBashTaskCannotGainAQueuedWorkspaceGrant(t *testing.T) {
	initial := sandbox.Policy{
		Read:    []string{"/workspace", "/existing"},
		Write:   []string{"/scratch"},
		Exec:    []string{"/bin"},
		Sockets: []string{"/run/existing.sock"},
	}
	current := sandbox.Policy{
		Read:    []string{"/workspace", "/existing", "/new"},
		Write:   []string{"/scratch", "/workspace"},
		Exec:    []string{"/bin", "/new/bin"},
		Sockets: []string{"/run/existing.sock", "/run/new.sock"},
	}
	bounded := restrictTaskPolicy(current, initial)
	if !slices.Equal(bounded.Read, initial.Read) || !slices.Equal(bounded.Write, initial.Write) ||
		!slices.Equal(bounded.Exec, initial.Exec) || !slices.Equal(bounded.Sockets, initial.Sockets) {
		t.Errorf("a queued task gained new access: %+v", bounded)
	}
	if got := BindTaskPolicy(t.Context(), initial).Value(taskPolicyKey{}); got == nil {
		t.Error("the bound policy was not carried into tool execution")
	}
}
