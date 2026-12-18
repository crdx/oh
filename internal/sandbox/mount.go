package sandbox

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"crdx.org/hereduck"
	"crdx.org/oh/internal/sandbox/testnamespace"
	"crdx.org/oh/internal/util/pathutil"

	"golang.org/x/sys/unix"
)

type mountRefinement struct {
	path       string
	isReadOnly bool
}

func (self Policy) mountRefinements() []mountRefinement {
	isWritable := make(map[string]bool, len(self.Read)+len(self.Write))
	for _, path := range self.Read {
		isWritable[filepath.Clean(path)] = false
	}
	for _, path := range self.writableMountPaths() {
		isWritable[path] = true
	}

	paths := make([]string, 0, len(isWritable))
	for path := range isWritable {
		paths = append(paths, path)
	}
	slices.SortFunc(paths, shortestFirst)

	var refinements []mountRefinement
	for _, path := range paths {
		isReadOnlyWanted := !isWritable[path]
		if isReadOnlyWanted && !self.writeCovers(path) {
			continue
		}

		isCurrentlyReadOnly := true
		for _, refinement := range refinements {
			if _, isBelow := pathutil.RelativeTo(refinement.path, path); isBelow {
				isCurrentlyReadOnly = refinement.isReadOnly
			}
		}

		if isReadOnlyWanted != isCurrentlyReadOnly {
			refinements = append(refinements, mountRefinement{path: path, isReadOnly: isReadOnlyWanted})
		}
	}

	return refinements
}

func shortestFirst(left string, right string) int {
	if difference := len(left) - len(right); difference != 0 {
		return difference
	}
	return strings.Compare(left, right)
}

func (self Policy) writeCovers(path string) bool {
	for _, write := range self.Write {
		if _, isBelow := pathutil.RelativeTo(write, path); isBelow {
			return true
		}
	}
	return false
}

func (self Policy) writableMountPaths() []string {
	paths := make([]string, 0, len(self.Write)+1)
	for _, path := range self.Write {
		paths = append(paths, filepath.Clean(path))
	}

	if self.TmpDir != "" && !self.isScratchShadowed() && slices.Contains(paths, TmpDir) {
		paths = append(paths, filepath.Clean(self.TmpDir))
	}

	return paths
}

const privateNamespaces = uintptr(
	syscall.CLONE_NEWUSER |
		syscall.CLONE_NEWPID |
		syscall.CLONE_NEWNS |
		syscall.CLONE_NEWIPC |
		syscall.CLONE_NEWUTS,
)

const (
	rootPath              = "/"
	processFilesystemPath = "/proc"
	TmpDir                = "/tmp"
	SharedMemoryPath      = "/dev/shm"
)

type virtualFile struct {
	path     string
	contents string
}

var resolvconfContents = hereduck.D(`
	# managed by oh
	nameserver 127.0.0.1
`)

var hostsContents = hereduck.D(`
	127.0.0.1 localhost
	::1 localhost ip6-localhost ip6-loopback
`)

var nssContents = hereduck.D(`
	passwd: files
	group: files
	shadow: files
	hosts: files dns
	networks: files
	protocols: files
	services: files
	ethers: files
	rpc: files
`)

var resolverFiles = []virtualFile{
	{path: "/etc/resolv.conf", contents: resolvconfContents},
	{path: "/etc/hosts", contents: hostsContents},
	{path: "/etc/nsswitch.conf", contents: nssContents},
}

var probedNamespaces sync.Map

func checkNamespaces(ctx context.Context) error {
	isUnmapped := testnamespace.IsUnmapped()

	if _, wasProbed := probedNamespaces.Load(isUnmapped); wasProbed {
		return nil
	}

	if err := probeNamespaces(ctx); err != nil {
		return err
	}

	probedNamespaces.Store(isUnmapped, struct{}{})

	return nil
}

func probeNamespaces(ctx context.Context) error {
	probeContext, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	probe := namespaceProbeCommand(probeContext)
	output, err := probe.CombinedOutput()
	message := strings.TrimSpace(strings.TrimPrefix(string(output), notice))
	if err != nil {
		if message != "" {
			return fmt.Errorf("this machine will not give the sandbox its namespaces: %s", message)
		}
		return fmt.Errorf("this machine will not give the sandbox its namespaces: %w", err)
	}
	if !saysProbeSucceeded(output) {
		return errors.New("the executable did not initialise the sandbox namespace probe")
	}

	return nil
}

func saysProbeSucceeded(output []byte) bool {
	for line := range strings.SplitSeq(string(output), "\n") {
		if strings.TrimSpace(strings.TrimPrefix(line, notice)) == probeSucceeded {
			return true
		}
	}

	return false
}

func namespaceProbeCommand(ctx context.Context) *exec.Cmd {
	probe := exec.CommandContext(ctx, executable, "-test.run=^$")
	probe.Args = []string{probeName, "-test.run=^$"}
	probe.Env = append([]string{envProbe + "=1"}, testnamespace.Environment()...)
	probe.SysProcAttr = namespaceAttributes()
	return probe
}

func applyMounts(policy Policy) error {
	if testnamespace.IsUnmapped() {
		return nil
	}

	directory, err := unix.Getwd()
	if err != nil {
		return fmt.Errorf("could not find the working directory: %w", err)
	}

	if err := mountProcessFilesystem(); err != nil {
		return err
	}

	if err := mountPseudoterminals(); err != nil {
		return err
	}

	if err := mountSharedMemory(); err != nil {
		return err
	}

	if !policy.Network {
		for _, file := range resolverFiles {
			if err := mountReadOnlyTextFile(file.path, file.contents); err != nil {
				return err
			}
		}
	}

	if policy.TmpDir != "" {
		if err := attachProtected(policy.TmpDir, TmpDir, nil, policy.untrustedRoots()); err != nil {
			return err
		}
	}

	if err := applyRefinements(policy); err != nil {
		return err
	}

	writableMounts, err := openWritableMounts(policy)
	defer closeHeldMounts(writableMounts)
	if err != nil {
		return err
	}

	if err := applyDenials(policy.DenyPaths); err != nil {
		return err
	}

	if err := holdEverythingReadOnly(); err != nil {
		return err
	}

	if err := reopenForWriting(writableMounts); err != nil {
		return err
	}

	target := policy.sandboxPathOf(directory)
	if err := unix.Chdir(target); err != nil {
		return fmt.Errorf("could not enter the working directory %s: %w", target, err)
	}

	return reopenStandardInput()
}

func reopenStandardInput() error {
	fd, err := unix.Open(os.DevNull, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("could not open %s: %w", os.DevNull, err)
	}
	defer func() { _ = unix.Close(fd) }()

	if err := unix.Dup3(fd, 0, 0); err != nil {
		return fmt.Errorf("could not replace standard input: %w", err)
	}

	return nil
}

type heldMount struct {
	path string
	fd   int
}

func applyRefinements(policy Policy) error {
	for _, refinement := range policy.mountRefinements() {
		isOptional := slices.Contains(policy.OptionalPaths, refinement.path)
		if isOptional && !pathutil.Exists(refinement.path) {
			continue
		}

		if err := mountWithAccess(refinement, policy.untrustedRoots()); err != nil {
			if isOptional && !pathutil.Exists(refinement.path) {
				continue
			}
			return err
		}
	}

	return bindNestedWriteGrants(policy)
}

func bindNestedWriteGrants(policy Policy) error {
	paths := policy.writableMountPaths()
	slices.SortFunc(paths, shortestFirst)

	for _, path := range paths {
		cover, isCovered := coveringPath(paths, path)
		isOptional := slices.Contains(policy.OptionalPaths, path)
		if !isCovered || isOptional && !pathutil.Exists(path) {
			continue
		}

		isNested, err := isOnNestedMount(path, cover, policy.untrustedRoots())
		if err == nil && isNested {
			err = mountWithAccess(mountRefinement{path: path}, policy.untrustedRoots())
		}
		if err != nil {
			if isOptional && !pathutil.Exists(path) {
				continue
			}
			return err
		}
	}

	return nil
}

func coveringPath(paths []string, path string) (string, bool) {
	cover := ""
	for _, candidate := range paths {
		if candidate == path || len(candidate) <= len(cover) {
			continue
		}
		if _, isBeneath := pathutil.RelativeTo(candidate, path); isBeneath {
			cover = candidate
		}
	}

	return cover, cover != ""
}

type mountPlace struct {
	identity uint64
	isRoot   bool
}

func isOnNestedMount(path string, cover string, untrustedRoots []string) (bool, error) {
	place, err := mountPlaceOf(path, untrustedRoots)
	if err != nil || place.isRoot {
		return false, err
	}

	coverPlace, err := mountPlaceOf(cover, untrustedRoots)
	if err != nil {
		return false, err
	}

	return place.identity != coverPlace.identity, nil
}

func mountPlaceOf(path string, untrustedRoots []string) (mountPlace, error) {
	fd, err := openProtected(path, untrustedRoots)
	if err != nil {
		return mountPlace{}, err
	}
	defer func() { _ = unix.Close(fd) }()

	var stat unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &stat); err != nil {
		return mountPlace{}, fmt.Errorf("could not inspect %s: %w", path, err)
	}

	return mountPlace{identity: stat.Mnt_id, isRoot: stat.Attributes&unix.STATX_ATTR_MOUNT_ROOT != 0}, nil
}

func openWritableMounts(policy Policy) ([]heldMount, error) {
	var mounts []heldMount
	for _, path := range policy.writableMountPaths() {
		isOptional := slices.Contains(policy.OptionalPaths, path)
		if isOptional && !pathutil.Exists(path) {
			continue
		}

		fd, err := openProtected(path, policy.untrustedRoots())
		if err != nil {
			if isOptional && !pathutil.Exists(path) {
				continue
			}
			return mounts, err
		}
		mounts = append(mounts, heldMount{path: path, fd: fd})
	}

	return mounts, nil
}

func closeHeldMounts(mounts []heldMount) {
	for _, mount := range mounts {
		_ = unix.Close(mount.fd)
	}
}

func applyDenials(paths []string) error {
	denialMounts, err := prepareDenialMounts(paths)
	if err != nil {
		return err
	}
	defer closeDenialMounts(denialMounts)
	return installDenialMounts(denialMounts)
}

func holdEverythingReadOnly() error {
	attributes := &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY, Propagation: unix.MS_PRIVATE}
	if err := unix.MountSetattr(unix.AT_FDCWD, rootPath, unix.AT_RECURSIVE, attributes); err != nil {
		return fmt.Errorf("could not make every mount read-only: %w", err)
	}

	return nil
}

func reopenForWriting(writableMounts []heldMount) error {
	for _, grant := range privateDeviceGrants {
		if grant.isOptional && !pathutil.Exists(grant.path) {
			continue
		}

		fd, err := unix.Open(grant.path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			return fmt.Errorf("could not open %s: %w", grant.path, err)
		}
		err = clearReadOnly(heldMount{path: grant.path, fd: fd})
		_ = unix.Close(fd)
		if err != nil {
			return err
		}
	}

	for _, mount := range writableMounts {
		if err := clearReadOnly(mount); err != nil {
			return err
		}
	}

	return nil
}

func clearReadOnly(mount heldMount) error {
	attributes := &unix.MountAttr{Attr_clr: unix.MOUNT_ATTR_RDONLY}
	err := unix.MountSetattr(mount.fd, "", unix.AT_EMPTY_PATH, attributes)
	if err == nil || errors.Is(err, unix.EPERM) || errors.Is(err, unix.EINVAL) {
		return nil
	}

	return fmt.Errorf("could not make %s writable: %w", mount.path, err)
}

func (self Policy) isScratchShadowed() bool {
	_, isShadowed := pathutil.RelativeTo(TmpDir, self.TmpDir)
	return isShadowed
}

func (self Policy) sandboxPathOf(path string) string {
	if self.TmpDir == "" || !self.isScratchShadowed() {
		return path
	}

	relative, isScratch := pathutil.RelativeTo(self.TmpDir, path)
	if !isScratch {
		return path
	}

	return filepath.Join(TmpDir, relative)
}

type denialMount struct {
	path        string
	backingPath string
	fd          int
}

func prepareDenialMounts(paths []string) ([]denialMount, error) {
	mounts := make([]denialMount, 0, len(paths))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			closeDenialMounts(mounts)
			return nil, fmt.Errorf("could not inspect denied path %s: %w", path, err)
		}

		backingPath, err := makeDenialBacking(info.IsDir())
		if err != nil {
			closeDenialMounts(mounts)
			return nil, fmt.Errorf("could not prepare denied path %s: %w", path, err)
		}
		fd, openErr := unix.OpenTree(unix.AT_FDCWD, backingPath, unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
		if openErr != nil {
			_ = os.Remove(backingPath)
			closeDenialMounts(mounts)
			return nil, fmt.Errorf("could not prepare denied path %s: %w", path, openErr)
		}
		mounts = append(mounts, denialMount{path: path, backingPath: backingPath, fd: fd})
	}
	return mounts, nil
}

func makeDenialBacking(isDirectory bool) (string, error) {
	if isDirectory {
		path, err := os.MkdirTemp("", "sandbox-deny-")
		if err != nil {
			return "", err
		}
		if err := os.Chmod(path, 0); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}

	file, err := os.CreateTemp("", "sandbox-deny-")
	if err != nil {
		return "", err
	}
	path := file.Name()
	if err := file.Chmod(0); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func installDenialMounts(mounts []denialMount) error {
	for _, mount := range mounts {
		if !pathutil.Exists(mount.path) {
			return fmt.Errorf("denied path %s disappeared before it could be protected", mount.path)
		}
		if err := unix.MoveMount(mount.fd, "", unix.AT_FDCWD, mount.path, unix.MOVE_MOUNT_F_EMPTY_PATH); err != nil {
			return fmt.Errorf("could not deny access to %s: %w", mount.path, err)
		}
	}
	return nil
}

func closeDenialMounts(mounts []denialMount) {
	for _, mount := range mounts {
		_ = unix.Close(mount.fd)
		_ = os.Remove(mount.backingPath)
	}
}

func mountReadOnlyTextFile(path string, contents string) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("could not resolve %s: %w", path, err)
	}

	backingFile, err := writeTemporaryFile(contents)
	if err != nil {
		return fmt.Errorf("could not prepare the contents of %s: %w", path, err)
	}

	mountErr := attach(backingFile, target, &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY})
	removeErr := os.Remove(backingFile)

	if mountErr != nil {
		return fmt.Errorf("could not put the prepared contents at %s: %w", path, mountErr)
	}
	if removeErr != nil {
		return fmt.Errorf("could not discard the contents prepared for %s: %w", path, removeErr)
	}

	return nil
}

func writeTemporaryFile(contents string) (string, error) {
	file, err := os.CreateTemp("", "sandbox-virtual-file-")
	if err != nil {
		return "", err
	}

	if _, err := file.WriteString(contents); err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return "", err
	}

	if err := file.Close(); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}

	return file.Name(), nil
}

func mountWithAccess(refinement mountRefinement, untrustedRoots []string) error {
	if refinement.path == rootPath {
		return nil
	}

	target, err := openProtected(refinement.path, untrustedRoots)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(target) }()

	fd, err := cloneAt(target, refinement.path)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()

	var attributes *unix.MountAttr
	if refinement.isReadOnly {
		attributes = &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY}
	}

	return moveTree(fd, refinement.path, target, "", attributes)
}

func mountProcessFilesystem() error {
	flags := uintptr(unix.MS_RDONLY | unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC)
	if err := unix.Mount("proc", processFilesystemPath, "proc", flags, ""); err != nil {
		return fmt.Errorf("could not mount the private process filesystem: %w", err)
	}

	return nil
}

func mountPseudoterminals() error {
	flags := uintptr(unix.MS_NOSUID | unix.MS_NOEXEC)
	options := "newinstance,ptmxmode=0666,mode=0620,gid=0"
	if err := unix.Mount("devpts", "/dev/pts", "devpts", flags, options); err != nil {
		return fmt.Errorf("could not mount private pseudoterminals: %w", err)
	}
	if err := unix.Mount("/dev/pts/ptmx", "/dev/ptmx", "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("could not attach the pseudoterminal multiplexer: %w", err)
	}
	return nil
}

func mountSharedMemory() error {
	if !pathutil.Exists(SharedMemoryPath) {
		return nil
	}
	flags := uintptr(unix.MS_NOSUID | unix.MS_NODEV)
	if err := unix.Mount("tmpfs", SharedMemoryPath, "tmpfs", flags, "mode=1777"); err != nil {
		return fmt.Errorf("could not mount private shared memory: %w", err)
	}
	return nil
}

const treeCopy = unix.OPEN_TREE_CLONE | unix.OPEN_TREE_CLOEXEC | unix.AT_RECURSIVE

func attach(source string, target string, attributes *unix.MountAttr) error {
	fd, err := unix.OpenTree(unix.AT_FDCWD, source, treeCopy)
	if err != nil {
		return fmt.Errorf("could not copy the mount at %s: %w", source, err)
	}
	defer func() { _ = unix.Close(fd) }()
	return moveTree(fd, source, unix.AT_FDCWD, target, attributes)
}

func attachProtected(source string, target string, attributes *unix.MountAttr, untrustedRoots []string) error {
	fd, err := cloneProtected(source, untrustedRoots)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	return moveTree(fd, source, unix.AT_FDCWD, target, attributes)
}

func cloneProtected(source string, untrustedRoots []string) (int, error) {
	pathDescriptor, err := openProtected(source, untrustedRoots)
	if err != nil {
		return -1, err
	}
	defer func() { _ = unix.Close(pathDescriptor) }()
	return cloneAt(pathDescriptor, source)
}

func openProtected(path string, untrustedRoots []string) (int, error) {
	if !slices.ContainsFunc(untrustedRoots, func(root string) bool {
		_, isBeneath := pathutil.RelativeTo(root, path)
		return isBeneath
	}) {
		fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			return -1, fmt.Errorf("could not open %s: %w", path, err)
		}
		return fd, nil
	}

	fd, err := openGrantPath(path, untrustedRoots)
	if err != nil {
		return -1, fmt.Errorf("could not open protected path %s: %w", path, err)
	}
	return fd, nil
}

func cloneAt(pathDescriptor int, source string) (int, error) {
	fd, err := unix.OpenTree(pathDescriptor, "", treeCopy|unix.AT_EMPTY_PATH)
	if err != nil {
		return -1, fmt.Errorf("could not copy the mount at %s: %w", source, err)
	}
	return fd, nil
}

func moveTree(fd int, source string, targetDirectory int, target string, attributes *unix.MountAttr) error {
	if attributes != nil {
		if err := unix.MountSetattr(fd, "", unix.AT_EMPTY_PATH, attributes); err != nil {
			return fmt.Errorf("could not set the attributes of %s: %w", source, err)
		}
	}

	flags := unix.MOVE_MOUNT_F_EMPTY_PATH
	if target == "" {
		flags |= unix.MOVE_MOUNT_T_EMPTY_PATH
	}
	if err := unix.MoveMount(fd, "", targetDirectory, target, flags); err != nil {
		return fmt.Errorf("could not put %s at %s: %w", source, cmp.Or(target, source), err)
	}

	return nil
}

const lastCapability = 63

func dropCapabilities() error {
	if testnamespace.IsUnmapped() {
		return nil
	}

	for capability := range lastCapability + 1 {
		err := unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(capability), 0, 0, 0)
		if err != nil && !errors.Is(err, unix.EINVAL) {
			return fmt.Errorf("could not drop capability %d: %w", capability, err)
		}
	}

	return nil
}

func namespaceAttributes() *syscall.SysProcAttr {
	return namespaceAttributesFor(privateNamespaces | syscall.CLONE_NEWNET)
}

func hostNetworkAttributes() *syscall.SysProcAttr {
	return namespaceAttributesFor(privateNamespaces)
}

func namespaceAttributesFor(flags uintptr) *syscall.SysProcAttr {
	if testnamespace.IsUnmapped() {
		return &syscall.SysProcAttr{
			Setpgid:    true,
			Pdeathsig:  syscall.SIGKILL,
			Cloneflags: flags,
		}
	}

	return &syscall.SysProcAttr{
		Setpgid:     true,
		Pdeathsig:   syscall.SIGKILL,
		Cloneflags:  flags,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
}
