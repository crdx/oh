package shell

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/internal/util/pathutil"
	"crdx.org/oh/pkg/ui/style"
)

type configuredMount struct {
	directory     string
	directoryInfo os.FileInfo
	target        string
	name          string
	isExact       bool
}

type mountedPath struct {
	mount *configuredMount
	root  *file.Root
}

type PathAccess struct {
	files  *file.Root
	mode   *caps.Mode
	isYolo bool

	mutex            sync.RWMutex
	configuredPaths  Paths
	baselineMounts   map[string]mountedPath
	configuredMounts map[string]mountedPath
	temporaryMounts  map[string]mountedPath
	temporaryAccess  map[string]Access
	denials          pathDenials
	roots            []*file.Root
	skillDirectories []string
}

func NewPathAccessForMode(files *file.Root, mode *caps.Mode, paths Paths, isYolo bool) (*PathAccess, error) {
	denials, err := newPathDenials(paths.Deny)
	if err != nil {
		return nil, err
	}
	files.SetAccessRefusal(denials.Refuse)
	files.SetDeniedPaths(paths.Deny)
	files.SetGitWriteAllowed(func() bool { return mode.GetCurrent().Has(caps.Git) })
	files.SetGitOnly(func() bool {
		current := mode.GetCurrent()
		return current.Has(caps.Git) && !current.Has(caps.Write)
	})

	access := &PathAccess{
		files:            files,
		mode:             mode,
		isYolo:           isYolo,
		configuredPaths:  clonePaths(paths),
		baselineMounts:   make(map[string]mountedPath),
		configuredMounts: make(map[string]mountedPath),
		temporaryMounts:  make(map[string]mountedPath),
		temporaryAccess:  make(map[string]Access),
		denials:          denials,
	}
	files.SetWriteGrant(access.doesWorkspaceWriteGrantAllow)

	for _, path := range listImplicitReadablePaths(files.GetName(), paths.Write) {
		baselineMount, err := access.openBaselineMountedPath(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			access.Close()
			return nil, fmt.Errorf("could not mount baseline path %s: %w", path, err)
		}
		baselineMount.root.DeferWrites()
		access.baselineMounts[path] = baselineMount
		access.install(path, baselineMount)
	}

	for _, grant := range paths.ListConfiguredGrants() {
		configuredPathMount, err := access.openMountedPath(grant.Path, grant.Access)
		if err != nil {
			access.Close()
			return nil, fmt.Errorf("could not mount configured path %s: %w", pathutil.Shorten(grant.Path), err)
		}
		access.configuredMounts[grant.Path] = configuredPathMount
		access.install(grant.Path, configuredPathMount)
	}

	return access, nil
}

func (self *PathAccess) ShareSkills(directories []string) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.skillDirectories = nil
	for _, directory := range directories {
		self.skillDirectories = append(self.skillDirectories, pathutil.Canonicalise(directory))
	}
}

func (self *PathAccess) MountHomeMappings(homeDirectory string) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	for _, source := range self.configuredPaths.Home {
		relative, isBelow := ResolveHomeRelativePath(source)
		if !isBelow {
			continue
		}
		if mount, isMounted := self.configuredMounts[filepath.Clean(source)]; isMounted {
			self.install(filepath.Join(homeDirectory, relative), mount)
		}
	}
}

func (self *PathAccess) GetPaths() Paths {
	paths, _ := self.getPaths()
	return paths
}

func (self *PathAccess) IsUnconfined() bool {
	return self.isYolo
}

func (self *PathAccess) Grant(path string, access Access) (bool, error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	path = filepath.Clean(path)
	if !self.isYolo {
		if err := refuseTmpAlias(path); err != nil {
			return false, err
		}
	}
	if err := self.denials.Refuse(path); err != nil {
		return false, err
	}
	if current, exists := self.temporaryAccess[path]; exists && current == access {
		return false, nil
	}

	mountAccess := access
	for _, configuredGrant := range self.configuredPaths.ListConfiguredGrants() {
		if configuredGrant.Path == path {
			mountAccess |= configuredGrant.Access
		}
	}
	temporaryPathMount, err := self.openMountedPath(path, mountAccess)
	if err != nil {
		return false, err
	}
	if err := temporaryPathMount.root.Prepare(); err != nil {
		_ = temporaryPathMount.root.Close()
		return false, err
	}
	self.releaseTemporaryMount(path)
	self.temporaryMounts[path] = temporaryPathMount
	self.temporaryAccess[path] = access
	self.install(path, temporaryPathMount)
	return true, nil
}

func (self *PathAccess) Revoke(path string) bool {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	path = filepath.Clean(path)
	if _, exists := self.temporaryAccess[path]; !exists {
		return false
	}
	delete(self.temporaryAccess, path)
	self.releaseTemporaryMount(path)
	return true
}

func (self *PathAccess) Close() {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	closeRoots(self.roots)
	self.roots = nil
}

func (self *PathAccess) doesWorkspaceWriteGrantAllow(name string) bool {
	if !filepath.IsLocal(name) {
		return false
	}
	requestedPath := pathutil.Canonicalise(filepath.Join(self.files.GetName(), name))

	self.mutex.RLock()
	defer self.mutex.RUnlock()
	for _, path := range self.configuredPaths.Write {
		if _, isCovered := pathutil.ResolveRelativeTo(pathutil.Canonicalise(path), requestedPath); isCovered {
			return true
		}
	}
	for path, access := range self.temporaryAccess {
		if !access.Has(WriteAccess) {
			continue
		}
		if _, isCovered := pathutil.ResolveRelativeTo(pathutil.Canonicalise(path), requestedPath); isCovered {
			return true
		}
	}
	return false
}

func (self *PathAccess) getDenyPaths(policy sandbox.Policy) ([]string, error) {
	return policy.DiscoverDenyPaths()
}

func (self *PathAccess) getPaths() (Paths, []string) {
	self.mutex.RLock()
	defer self.mutex.RUnlock()

	paths := clonePaths(self.configuredPaths)
	var optionalPaths []string
	for _, directory := range self.skillDirectories {
		if !slices.Contains(paths.Read, directory) {
			paths.Read = append(paths.Read, directory)
		}
		if !slices.Contains(paths.Exec, directory) {
			paths.Exec = append(paths.Exec, directory)
		}
		if !doPathsContain(self.configuredPaths, directory) {
			optionalPaths = append(optionalPaths, directory)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(self.temporaryAccess)) {
		access := self.temporaryAccess[path]
		switch {
		case access.Has(WriteAccess):
			paths.Write = append(paths.Write, path)
		default:
			paths.Read = append(paths.Read, path)
		}
		paths.Exec = append(paths.Exec, path)
		if !doPathsContain(self.configuredPaths, path) && !slices.Contains(optionalPaths, path) {
			optionalPaths = append(optionalPaths, path)
		}
	}
	return paths, optionalPaths
}

func (self *PathAccess) releaseTemporaryMount(path string) {
	temporaryPathMount, exists := self.temporaryMounts[path]
	if !exists {
		return
	}
	delete(self.temporaryMounts, path)

	if configuredPathMount, exists := self.configuredMounts[path]; exists {
		self.install(path, configuredPathMount)
	} else if baselineMount, exists := self.baselineMounts[path]; exists {
		self.install(path, baselineMount)
	} else {
		self.files.Unmount(path)
	}
	_ = temporaryPathMount.root.Close()
}

func (self *PathAccess) openMountedPath(path string, access Access) (mountedPath, error) {
	mount, err := findConfiguredMount(path, self.isYolo)
	if err != nil {
		return mountedPath{}, err
	}
	return self.mountLazily(mount, access), nil
}

func (self *PathAccess) mountLazily(mount configuredMount, access Access) mountedPath {
	root := newMountedRoot(self.mode, mount, access)
	self.roots = append(self.roots, root)
	return mountedPath{mount: &mount, root: root}
}

func (self *PathAccess) openBaselineMountedPath(path string) (mountedPath, error) {
	mount, err := findConfiguredMount(path, self.isYolo)
	if err != nil {
		return mountedPath{}, err
	}
	if !mount.isExact {
		return self.mountLazily(mount, ReadAccess), nil
	}

	directoryError := probeOpening(mount.directory)
	if directoryError == nil {
		return self.mountLazily(mount, ReadAccess), nil
	}
	if !errors.Is(directoryError, fs.ErrPermission) {
		return mountedPath{}, directoryError
	}

	if err := probeOpening(mount.target); err != nil {
		return mountedPath{}, err
	}
	root := file.NewExactFile(mount.target, func(string) error { return file.ErrReadOnly })
	return mountedPath{mount: &mount, root: root}, nil
}

func (self *PathAccess) install(path string, pathMount mountedPath) {
	if pathMount.mount.isExact {
		self.files.MountFile(path, pathMount.root, pathMount.mount.name)
	} else {
		self.files.Mount(path, pathMount.root)
	}
}

func clonePaths(paths Paths) Paths {
	return Paths{
		Deny:  slices.Clone(paths.Deny),
		Read:  slices.Clone(paths.Read),
		Write: slices.Clone(paths.Write),
		Exec:  slices.Clone(paths.Exec),
		Path:  slices.Clone(paths.Path),
		Home:  slices.Clone(paths.Home),
	}
}

func doPathsContain(paths Paths, path string) bool {
	return slices.Contains(paths.Read, path) ||
		slices.Contains(paths.Write, path) ||
		slices.Contains(paths.Exec, path) ||
		slices.Contains(paths.Path, path) ||
		slices.Contains(paths.Home, path)
}

func warnAboutCoveredPaths(paths Paths, warnings io.Writer) {
	coveringLists := []struct {
		name  string
		paths []string
	}{
		{"grant.write", paths.Write},
		{"grant.exec", paths.Exec},
		{"grant.path", paths.Path},
	}

	for _, path := range paths.Read {
		for _, coveringList := range coveringLists {
			if !slices.Contains(coveringList.paths, path) {
				continue
			}

			style.WriteWarningf(
				warnings,
				"configured path %s is redundant in grant.read due to %s",
				pathutil.Shorten(path),
				coveringList.name,
			)
		}
	}

	warnAboutContainedPaths(paths, warnings)
}

type containment struct {
	outer  []string
	inner  []string
	clause string
	source string
}

func warnAboutContainedPaths(paths Paths, warnings io.Writer) {
	for _, pair := range []containment{
		{paths.Write, paths.Read, "is writable but holds the read-only", "grant.read"},
		{paths.Exec, paths.Read, "is executable but holds the read-only", "grant.read"},
		{paths.Path, paths.Read, "is executable but holds the read-only", "grant.read"},
	} {
		reportContainment(warnings, pair)
	}
}

func reportContainment(warnings io.Writer, pair containment) {
	for _, above := range pair.outer {
		for _, below := range pair.inner {
			if above == below {
				continue
			}
			if _, isBelow := pathutil.ResolveRelativeTo(above, below); !isBelow {
				continue
			}

			style.WriteWarningf(
				warnings,
				"configured path %s %s %s from [%s]",
				pathutil.Shorten(above),
				pair.clause,
				pathutil.Shorten(below),
				pair.source,
			)
		}
	}
}

func PreparePathsForMode(paths Paths, warnings io.Writer, isYolo bool) (Paths, error) {
	denials, err := newPathDenials(paths.Deny)
	if err != nil {
		return Paths{}, err
	}

	filteredPaths := Paths{Deny: slices.Clone(denials.paths)}
	lists := []struct {
		source  []string
		target  *[]string
		isGrant bool
	}{
		{paths.Read, &filteredPaths.Read, true},
		{paths.Write, &filteredPaths.Write, true},
		{paths.Exec, &filteredPaths.Exec, true},
		{paths.Path, &filteredPaths.Path, true},
		{paths.Home, &filteredPaths.Home, false},
	}

	for _, list := range lists {
		for _, path := range list.source {
			if !isYolo {
				if err := RefuseHostTmpPath(path); err != nil {
					return Paths{}, err
				}
			}
			_, err := os.Stat(path)
			if errors.Is(err, fs.ErrNotExist) {
				if err := os.MkdirAll(path, 0o700); err != nil {
					style.WriteWarningf(
						warnings,
						"could not create configured path %s: %v",
						pathutil.Shorten(path),
						err,
					)
					continue
				}
			} else if err != nil {
				return Paths{}, fmt.Errorf(
					"could not mount configured path %s: %w",
					pathutil.Shorten(path),
					err,
				)
			}
			if list.isGrant {
				path = pathutil.Canonicalise(path)
			}
			*list.target = append(*list.target, path)
		}
	}

	warnAboutCoveredPaths(filteredPaths, warnings)

	return filteredPaths, nil
}

func listImplicitReadablePaths(workspaceDir string, writableRoots []string) []string {
	workspaceRoot := pathutil.Canonicalise(workspaceDir)
	seen := make(map[string]struct{})
	var paths []string

	for _, path := range slices.Concat(sandbox.ListBaselineReadablePaths(), listExecPaths(workspaceDir, writableRoots...)) {
		canonicalPath := pathutil.Canonicalise(path)
		if _, isWorkspacePath := pathutil.ResolveRelativeTo(workspaceRoot, canonicalPath); isWorkspacePath {
			continue
		}
		if _, wasSeen := seen[canonicalPath]; wasSeen {
			continue
		}
		seen[canonicalPath] = struct{}{}
		paths = append(paths, path)
	}

	return paths
}

func (self Paths) ListConfiguredGrants() []PathGrant {
	accessByPath := make(map[string]Access, len(self.Read)+len(self.Write)+len(self.Exec))
	for _, list := range []struct {
		paths  []string
		access Access
	}{
		{self.Read, ReadAccess},
		{self.Write, ReadAccess | WriteAccess},
		{self.Exec, ReadAccess | ExecAccess},
		{self.Path, ReadAccess | ExecAccess},
		{self.Home, ReadAccess},
	} {
		for _, path := range list.paths {
			accessByPath[filepath.Clean(path)] |= list.access
		}
	}

	names := slices.Sorted(maps.Keys(accessByPath))
	grants := make([]PathGrant, 0, len(names))
	for _, path := range names {
		grants = append(grants, PathGrant{Path: path, Access: accessByPath[path]})
	}
	return grants
}

func newMountedRoot(mode *caps.Mode, mount configuredMount, access Access) *file.Root {
	refuseWrite := func(string) error { return file.ErrReadOnly }
	if access.Has(WriteAccess) {
		currentRefusal := caps.RefuseGitWrite(mode)
		refuseWrite = func(name string) error {
			if mount.isExact {
				return currentRefusal(mount.target)
			}
			return currentRefusal(filepath.Join(mount.target, name))
		}
	}
	return file.NewLazyWithIdentity(mount.directory, mount.directoryInfo, refuseWrite)
}

func RefuseHostTmpPath(path string) error {
	resolvedPath := pathutil.Canonicalise(path)
	_, isSpellingInTmp := pathutil.ResolveRelativeTo(sandbox.TmpDir, path)
	_, isTargetInTmp := pathutil.ResolveRelativeTo(sandbox.TmpDir, resolvedPath)
	if !isSpellingInTmp && !isTargetInTmp {
		return nil
	}
	if resolvedPath != filepath.Clean(path) {
		return fmt.Errorf("path %s resolves to %s across the session /tmp boundary", pathutil.Shorten(path), pathutil.Shorten(resolvedPath))
	}
	return fmt.Errorf("host %s path %s is shadowed by session scratch", sandbox.TmpDir, pathutil.Shorten(path))
}

func refuseTmpAlias(path string) error {
	if pathutil.Canonicalise(path) == filepath.Clean(path) {
		return nil
	}
	return RefuseHostTmpPath(path)
}

func findConfiguredMount(path string, isYolo bool) (configuredMount, error) {
	if !isYolo {
		if err := refuseTmpAlias(path); err != nil {
			return configuredMount{}, err
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return configuredMount{}, err
	}

	if info.IsDir() {
		return configuredMount{directory: path, directoryInfo: info, target: path, name: "."}, nil
	}

	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return configuredMount{}, err
	}
	directory := filepath.Dir(target)
	directoryInfo, err := os.Stat(directory)
	if err != nil {
		return configuredMount{}, err
	}
	return configuredMount{
		directory:     directory,
		directoryInfo: directoryInfo,
		target:        target,
		name:          filepath.Base(target),
		isExact:       true,
	}, nil
}

func probeOpening(path string) error {
	handle, err := os.Open(path) //nolint:gosec // a path the sandbox policy names
	if err != nil {
		return err
	}

	return handle.Close()
}

func closeRoots(roots []*file.Root) {
	for _, root := range roots {
		_ = root.Close()
	}
}
