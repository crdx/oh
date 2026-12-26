package shell

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/internal/util/pathutil"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/bash"
)

const (
	shellFileSize  = 64 << 30
	shellOpenFiles = 1 << 20
	shellProcesses = 8192

	goBuildCacheDir  = "go-build"
	goModuleCacheDir = "go-mod"
	goLintCacheDir   = "golangci-lint"
	goFlags          = "-trimpath"
)

func listExecPaths(workspaceDir string, writableRoots ...string) []string {
	paths := []string{workspaceDir}
	unsafeRoots := append([]string{workspaceDir}, writableRoots...)

	for entry := range strings.SplitSeq(os.Getenv("PATH"), string(os.PathListSeparator)) {
		if entry == "" {
			entry = workspaceDir
		} else if !filepath.IsAbs(entry) {
			entry = filepath.Join(workspaceDir, entry)
		}

		entry = filepath.Clean(entry)
		if isBeneathAnyPath(entry, unsafeRoots) {
			continue
		}

		info, err := os.Stat(entry)
		if err != nil || !info.IsDir() || slices.Contains(paths, entry) {
			continue
		}

		paths = append(paths, entry)
	}

	return paths
}

func isBeneathAnyPath(path string, roots []string) bool {
	cleanPath := filepath.Clean(path)
	canonicalPath := pathutil.Canonicalise(path)
	for _, root := range roots {
		cleanRoot := filepath.Clean(root)
		if _, isBelow := pathutil.ResolveRelativeTo(cleanRoot, cleanPath); isBelow {
			return true
		}
		if _, isBelow := pathutil.ResolveRelativeTo(pathutil.Canonicalise(root), canonicalPath); isBelow {
			return true
		}
	}
	return false
}

func furnish(roots Roots, sources []string, writableRoots []string) ([]string, error) {
	grantedPaths := make([]string, 0, len(sources))

	for _, source := range sources {
		relative, below := ResolveHomeRelativePath(source)
		if !below {
			continue
		}

		target := filepath.Join(roots.HomeDirectory, relative)
		homeSafetyRoots := append(slices.Clone(writableRoots), roots.HomeDirectory)
		if link, redirects := sandbox.FindFirstSymlinkBeneath(filepath.Dir(target), homeSafetyRoots); redirects {
			return nil, fmt.Errorf("the shell home at %s passes through the symbolic link %s", target, link)
		}

		if err := roots.Home.MkdirAll(filepath.Dir(relative), 0o700); err != nil {
			return nil, err
		}

		if err := roots.Home.Remove(relative); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}

		if err := roots.Home.Symlink(source, relative); err != nil {
			return nil, err
		}

		grantedPaths = append(grantedPaths, source)
	}

	return grantedPaths, nil
}

func PrepareHomeMappings(
	workspaceDir string,
	roots Roots,
	paths Paths,
	currentCaps caps.Set,
) error {
	cacheDir := BuildHomeCacheDirectory(roots.HomeDirectory)
	writablePaths := listAllWritablePaths(workspaceDir, roots.HomeDirectory, paths.Write, currentCaps)
	writableRoots := slices.Concat(writablePaths, []string{cacheDir, roots.ScratchDirectory})
	if link, redirects := sandbox.FindFirstSymlinkBeneath(cacheDir, append(slices.Clone(writableRoots), roots.HomeDirectory)); redirects {
		return fmt.Errorf("the shell cache at %s passes through the symbolic link %s", cacheDir, link)
	}
	if err := roots.Home.MkdirAll(homeCacheName, 0o700); err != nil {
		return fmt.Errorf("could not prepare the shared cache: %w", err)
	}
	if _, err := furnish(roots, paths.Home, writableRoots); err != nil {
		return fmt.Errorf("could not furnish the shell home: %w", err)
	}
	return nil
}

type supportProbe func(context.Context) error

func prepareSessionCache(roots Roots, relativePath string, description string, writableRoots []string) error {
	hostPath := filepath.Join(roots.ScratchDirectory, relativePath)
	if link, redirects := sandbox.FindFirstSymlinkBeneath(hostPath, writableRoots); redirects {
		return fmt.Errorf("the shell %s cache at %s passes through the symbolic link %s", description, hostPath, link)
	}
	if err := roots.Scratch.MkdirAll(relativePath, 0o700); err != nil {
		return fmt.Errorf("could not prepare the shell %s cache: %w", description, err)
	}
	return nil
}

func omitUnavailableOptionalPaths(paths Paths, optionalPaths []string) (Paths, []string) {
	var unavailablePaths []string
	optionalPaths = slices.DeleteFunc(slices.Clone(optionalPaths), func(path string) bool {
		isUnavailable := !pathutil.Exists(path)
		if isUnavailable {
			unavailablePaths = append(unavailablePaths, path)
		}
		return isUnavailable
	})
	if len(unavailablePaths) == 0 {
		return paths, optionalPaths
	}

	paths = clonePaths(paths)
	removeUnavailable := func(path string) bool { return slices.Contains(unavailablePaths, path) }
	paths.Read = slices.DeleteFunc(paths.Read, removeUnavailable)
	paths.Write = slices.DeleteFunc(paths.Write, removeUnavailable)
	paths.Exec = slices.DeleteFunc(paths.Exec, removeUnavailable)
	return paths, optionalPaths
}

func createPolicyWithOptionalPaths(
	ctx context.Context,
	workspaceDir string,
	roots Roots,
	extraPaths Paths,
	optionalPaths []string,
	currentCaps caps.Set,
) (sandbox.Policy, error) {
	return createPolicyWithSupportProbe(
		ctx,
		workspaceDir,
		roots,
		extraPaths,
		optionalPaths,
		currentCaps,
		sandbox.CheckSupported,
	)
}

func createPolicyWithSupportProbe(
	ctx context.Context,
	workspaceDir string,
	roots Roots,
	extraPaths Paths,
	optionalPaths []string,
	currentCaps caps.Set,
	supportedProbe supportProbe,
) (sandbox.Policy, error) {
	homeDir, tmpDir := roots.HomeDirectory, roots.ScratchDirectory
	extraPaths, optionalPaths = omitUnavailableOptionalPaths(extraPaths, optionalPaths)
	cacheDir := BuildHomeCacheDirectory(homeDir)
	writablePaths := listAllWritablePaths(workspaceDir, homeDir, extraPaths.Write, currentCaps)
	writableRoots := slices.Concat(writablePaths, []string{cacheDir, tmpDir})

	if link, redirects := sandbox.FindFirstSymlinkBeneath(cacheDir, append(slices.Clone(writableRoots), homeDir)); redirects {
		return sandbox.Policy{}, fmt.Errorf("the shell cache at %s passes through the symbolic link %s", cacheDir, link)
	}
	if err := roots.Home.MkdirAll(homeCacheName, 0o700); err != nil {
		return sandbox.Policy{}, fmt.Errorf("could not prepare the shell cache: %w", err)
	}

	buildCachePath := filepath.Join(".cache", goBuildCacheDir)
	if err := prepareSessionCache(roots, buildCachePath, "build", writableRoots); err != nil {
		return sandbox.Policy{}, err
	}

	lintCachePath := filepath.Join(".cache", goLintCacheDir)
	if err := prepareSessionCache(roots, lintCachePath, "lint", writableRoots); err != nil {
		return sandbox.Policy{}, err
	}

	mappedPaths, err := furnish(roots, extraPaths.Home, writableRoots)
	if err != nil {
		return sandbox.Policy{}, fmt.Errorf("could not furnish the shell home: %w", err)
	}

	readablePaths := slices.Concat(extraPaths.Read, extraPaths.Write, mappedPaths)

	executablePaths := slices.Concat(
		listExecPaths(workspaceDir, extraPaths.Write...),
		extraPaths.Exec,
		extraPaths.Path,
		[]string{homeDir, sandbox.TmpDir},
	)

	policy := sandbox.Policy{
		Deny:          slices.Clone(extraPaths.Deny),
		Read:          readablePaths,
		Write:         []string{cacheDir},
		Sockets:       []string{cacheDir, sandbox.TmpDir},
		Exec:          executablePaths,
		OptionalPaths: slices.Clone(optionalPaths),
		TmpDir:        tmpDir,

		Env: []string{
			"PATH",
			"LANG",
			"TERM",
			"USER",
		},

		SetEnv: map[string]string{
			"GIT_CONFIG_NOSYSTEM":     "1",
			"GOCACHE":                 filepath.Join(sandbox.TmpDir, buildCachePath),
			"GOFLAGS":                 goFlags,
			"GOLANGCI_LINT_CACHE":     filepath.Join(sandbox.TmpDir, lintCachePath),
			"GOMODCACHE":              filepath.Join(cacheDir, goModuleCacheDir),
			"HOME":                    homeDir,
			location.StateDirVariable: location.GetStateDir(),
			"TMPDIR":                  sandbox.TmpDir,
		},

		MaxFileSize:  shellFileSize,
		MaxOpenFiles: shellOpenFiles,
		MaxProcesses: shellProcesses,
	}

	if len(extraPaths.Path) > 0 {
		policy = policy.WithSetEnv("PATH", BuildShellPath(extraPaths.Path))
	}

	policy = policy.WithSetEnv("GOPROXY", "off").WithSetEnv("GOSUMDB", "off")
	modules, err := goModuleCache()
	if err != nil {
		return policy, err
	}
	if modules != "" {
		proxyDir := filepath.Join(modules, "cache", "download")
		proxyURL := (&url.URL{Scheme: "file", Path: proxyDir}).String()
		policy = policy.WithRead(proxyDir).WithSetEnv("GOPROXY", proxyURL)
	}

	if len(writablePaths) == 0 {
		return readOnlySandboxPolicy(ctx, policy, workspaceDir, homeDir, supportedProbe)
	}

	writablePolicy := grantWriteAccess(policy, writablePaths)

	if !currentCaps.Has(caps.Write) {
		writablePolicy = writablePolicy.WithRead(workspaceDir)
	}
	if !slices.Contains(writablePaths, homeDir) {
		writablePolicy = writablePolicy.WithRead(homeDir)
	}

	if !currentCaps.Has(caps.Git) {
		protectRoots := slices.Clone(extraPaths.Write)
		if currentCaps.Has(caps.Write) {
			protectRoots = append([]string{workspaceDir}, protectRoots...)
		}
		var err error
		writablePolicy, err = protectPolicyWithOptionalRoots(
			writablePolicy,
			protectRoots,
			optionalPaths,
		)
		if err != nil {
			return policy, fmt.Errorf("could not find repository metadata to protect: %w", err)
		}
	}

	writablePolicy = writablePolicy.WithWrite(sandbox.TmpDir)
	if err := supportedProbe(ctx); err != nil {
		return sandbox.Policy{}, err
	}

	return writablePolicy, nil
}

func grantWriteAccess(policy sandbox.Policy, paths []string) sandbox.Policy {
	return policy.WithoutRead(paths...).WithWrite(paths...)
}

func readOnlySandboxPolicy(
	ctx context.Context,
	policy sandbox.Policy,
	workspaceDir string,
	homeDir string,
	supportedProbe supportProbe,
) (sandbox.Policy, error) {
	policy = policy.WithRead(workspaceDir, homeDir).WithWrite(sandbox.TmpDir)

	return policy, supportedProbe(ctx)
}

func protectPolicyWithOptionalRoots(
	policy sandbox.Policy,
	roots []string,
	optionalRoots []string,
) (sandbox.Policy, error) {
	var readOnlyPaths []string
	visitedRoots := make(map[string]struct{}, len(roots))

	for _, root := range roots {
		root = filepath.Clean(root)
		if _, wasSeen := visitedRoots[root]; wasSeen {
			continue
		}
		visitedRoots[root] = struct{}{}

		resolvedRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			if slices.Contains(optionalRoots, root) && !pathutil.Exists(root) {
				continue
			}
			return policy, err
		}
		if file.InGitDir(resolvedRoot) {
			if !slices.Contains(policy.Read, root) {
				readOnlyPaths = append(readOnlyPaths, root)
			}
			continue
		}

		err = filepath.WalkDir(resolvedRoot, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				if path != root && entry != nil && entry.IsDir() && errors.Is(err, fs.ErrPermission) {
					if !slices.Contains(policy.Read, path) && !slices.Contains(readOnlyPaths, path) {
						readOnlyPaths = append(readOnlyPaths, path)
					}
					return filepath.SkipDir
				}
				return err
			}
			if entry.Name() != ".git" {
				return nil
			}

			if !slices.Contains(policy.Read, path) && !slices.Contains(readOnlyPaths, path) {
				readOnlyPaths = append(readOnlyPaths, path)
			}
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		})
		if err != nil {
			if slices.Contains(optionalRoots, root) && !pathutil.Exists(root) {
				continue
			}
			return policy, err
		}
	}

	return bash.ProtectPolicy(policy.WithRead(readOnlyPaths...)), nil
}

var (
	ErrWithheld                = tool.BuildRefusal("shell access not granted").Guide("The user can grant it with ctrl+x x.")
	ErrNetworkWithheld         = tool.BuildRefusal("network not granted").Guide("The user can grant it with ctrl+x n.")
	ErrSubagentWithheld        = tool.BuildRefusal("subagent has no shell access")
	ErrSubagentNetworkWithheld = tool.BuildRefusal("subagent has no network")
)

func RequireSandbox(ctx context.Context) error {
	return wrapSandboxRefusal(sandbox.CheckSupported(ctx))
}

func wrapSandboxRefusal(err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf(
		"this machine cannot sandbox commands\n"+
			"%w\n"+
			"start a new session with --yolo to run commands directly on your machine",
		err,
	)
}

func BuildYoloPolicy(homeDir string, tmpDir string) sandbox.Policy {
	return sandbox.Policy{
		Yolo: true,

		Env: []string{
			"PATH",
			"LANG",
			"TERM",
			"USER",
		},

		SetEnv: map[string]string{
			"GIT_CONFIG_NOSYSTEM":     "1",
			"GOCACHE":                 filepath.Join(tmpDir, ".cache", goBuildCacheDir),
			"GOFLAGS":                 goFlags,
			"HOME":                    homeDir,
			location.StateDirVariable: location.GetStateDir(),
			"TMPDIR":                  tmpDir,
		},
	}
}

type Parent struct {
	Scratch  string
	Writable func() []string
}

func (self *Parent) explainWithheld(err error) error {
	if self == nil {
		return err
	}
	if errors.Is(err, ErrWithheld) {
		return ErrSubagentWithheld
	}
	if errors.Is(err, ErrNetworkWithheld) {
		return ErrSubagentNetworkWithheld
	}
	return err
}

func (self *Parent) confine(policy sandbox.Policy) sandbox.Policy {
	if self == nil {
		return policy
	}
	policy.ScratchParent = self.Scratch
	if self.Writable != nil {
		policy.ParentWritable = self.Writable()
	}
	return policy
}

type Admit func(ctx context.Context, command string, intent string) (address string, revoke func())

func New(
	workspaceDir string,
	roots Roots,
	parent *Parent,
	pathAccess *PathAccess,
	mode *caps.Mode,
	files *file.Root,
	isYolo bool,
	admit Admit,
	runner sandbox.Runner,
) tool.Tool {
	fresh := func(ctx context.Context) (sandbox.Policy, error) {
		policy, err := buildFreshPolicy(ctx, workspaceDir, roots, pathAccess, mode, isYolo)
		if err == nil && !isYolo {
			policy = parent.confine(policy)
		}
		if err == nil {
			if bound, isBound := ctx.Value(taskPolicyKey{}).(sandbox.Policy); isBound {
				policy = restrictTaskPolicy(policy, bound)
			}
		}
		return policy, parent.explainWithheld(err)
	}
	openProxy := func(ctx context.Context, command string, intent string) (string, func(), error) {
		if !mode.GetCurrent().Has(caps.Network) || admit == nil {
			return "", nil, parent.explainWithheld(ErrNetworkWithheld)
		}

		address, revoke := admit(ctx, command, intent)
		return address, revoke, nil
	}

	return bash.New(files, fresh, openProxy, runner, !isYolo)
}

func MatchStoppedBy(withdrawnCaps caps.Set, workspaceDir string) (func(sandbox.Policy) bool, bool) {
	if withdrawnCaps.Has(caps.Shell) {
		return func(sandbox.Policy) bool { return true }, true
	}

	if withdrawnCaps.Has(caps.Git) {
		return holdsWritesBeyondCaches, true
	}
	if withdrawnCaps.Has(caps.Write) {
		holdsWorkspace := MatchStoppedByWritablePath(workspaceDir)
		return func(policy sandbox.Policy) bool {
			home := policy.SetEnv["HOME"]
			return holdsWorkspace(policy) || home != "" && slices.Contains(policy.Write, home)
		}, true
	}

	return nil, false
}

func holdsWritesBeyondCaches(policy sandbox.Policy) bool {
	home := policy.SetEnv["HOME"]
	return slices.ContainsFunc(policy.Write, func(path string) bool {
		if _, isScratch := pathutil.ResolveRelativeTo(sandbox.TmpDir, path); isScratch {
			return false
		}
		if home != "" {
			if _, isCache := pathutil.ResolveRelativeTo(filepath.Join(home, ".cache"), path); isCache {
				return false
			}
		}
		return true
	})
}

func MatchStoppedByWritablePath(path string) func(sandbox.Policy) bool {
	return func(policy sandbox.Policy) bool {
		return slices.Contains(policy.Write, path)
	}
}

func MatchStoppedByPath(path string) func(sandbox.Policy) bool {
	return func(policy sandbox.Policy) bool {
		return slices.Contains(policy.Read, path) ||
			slices.Contains(policy.Write, path) ||
			slices.Contains(policy.Exec, path)
	}
}

type taskPolicyKey struct{}

func BindTaskPolicy(ctx context.Context, policy sandbox.Policy) context.Context {
	return context.WithValue(ctx, taskPolicyKey{}, policy.Clone())
}

func restrictTaskPolicy(current sandbox.Policy, initial sandbox.Policy) sandbox.Policy {
	if current.Yolo {
		return current
	}
	current.Read = slices.DeleteFunc(current.Read, func(path string) bool { return !slices.Contains(initial.Read, path) })
	current.Write = slices.DeleteFunc(current.Write, func(path string) bool { return !slices.Contains(initial.Write, path) })
	current.Exec = slices.DeleteFunc(current.Exec, func(path string) bool { return !slices.Contains(initial.Exec, path) })
	current.Sockets = slices.DeleteFunc(current.Sockets, func(path string) bool { return !slices.Contains(initial.Sockets, path) })
	current.OptionalPaths = slices.DeleteFunc(current.OptionalPaths, func(path string) bool {
		return !slices.Contains(initial.OptionalPaths, path)
	})
	current.ParentWritable = slices.DeleteFunc(current.ParentWritable, func(path string) bool {
		return !slices.Contains(initial.ParentWritable, path)
	})
	return current
}

func BuildTaskPolicy(
	workspaceDir string,
	roots Roots,
	pathAccess *PathAccess,
	mode *caps.Mode,
	isYolo bool,
) func(context.Context) (sandbox.Policy, error) {
	return func(ctx context.Context) (sandbox.Policy, error) {
		return buildFreshPolicy(ctx, workspaceDir, roots, pathAccess, mode, isYolo)
	}
}

func buildFreshPolicy(
	ctx context.Context,
	workspaceDir string,
	roots Roots,
	pathAccess *PathAccess,
	mode *caps.Mode,
	isYolo bool,
) (sandbox.Policy, error) {
	currentCaps := mode.GetCurrent()

	if !currentCaps.Has(caps.Shell) {
		return sandbox.Policy{}, ErrWithheld
	}

	if isYolo {
		return BuildYoloPolicy(roots.HomeDirectory, roots.ScratchDirectory), nil
	}

	extraPaths, optionalPaths := pathAccess.getPaths()
	policy, err := createPolicyWithOptionalPaths(
		ctx,
		workspaceDir,
		roots,
		extraPaths,
		optionalPaths,
		currentCaps,
	)
	if err != nil {
		if ctx.Err() != nil {
			return policy, ctx.Err()
		}

		return policy, fmt.Errorf("the shell cannot be confined: %w", err)
	}

	policy.DenyPaths, err = pathAccess.getDenyPaths(policy)
	if err != nil {
		return policy, fmt.Errorf("the shell cannot resolve sandbox denials: %w", err)
	}
	return policy, nil
}

func listAllWritablePaths(workspaceDir string, homeDir string, extraPaths []string, currentCaps caps.Set) []string {
	return slices.Concat(listWritablePaths(workspaceDir, homeDir, currentCaps), extraPaths)
}

func listWritablePaths(workspaceDir string, homeDir string, currentCaps caps.Set) []string {
	switch {
	case currentCaps.Has(caps.Write):
		return []string{workspaceDir, homeDir}
	case currentCaps.Has(caps.Git):
		metadata := filepath.Join(workspaceDir, ".git")
		if info, err := os.Lstat(metadata); err == nil && info.IsDir() {
			return []string{metadata}
		}
	}

	return nil
}
