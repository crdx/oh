package gitStatus

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"crdx.org/oh/internal/app/gitrepo"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/segment/fit"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/internal/util/pathutil"
	"crdx.org/oh/pkg/ui/style"
)

var _ segment.Refresher = &state{}

const (
	defaultRate     = 10 * time.Second
	readingTimeout  = 10 * time.Second
	readingInterval = 100 * time.Millisecond
	treeMark        = "●"
	aheadMark       = "↑"
	behindMark      = "↓"
	conflictedLabel = "conflicted"
	branchHeader    = "# branch.ab "
)

var operations = []struct {
	marker string
	label  string
}{
	{marker: filepath.Join("rebase-apply", "applying"), label: "applying"},
	{marker: "rebase-merge", label: "rebasing"},
	{marker: "rebase-apply", label: "rebasing"},
	{marker: "MERGE_HEAD", label: "merging"},
	{marker: "CHERRY_PICK_HEAD", label: "cherry-picking"},
	{marker: "REVERT_HEAD", label: "reverting"},
}

type tree struct {
	isDirty      bool
	isConflicted bool
	operation    string
	ahead        int
	behind       int
}

type state struct {
	workspaceDir string
	rate         time.Duration
	runner       sandbox.ArgvRunner

	mutex        sync.Mutex
	tree         tree
	isFailed     bool
	readAt       time.Time
	isRead       bool
	isReading    bool
	shouldRedraw bool
}

func New(workspaceDir string, runner sandbox.ArgvRunner) segment.Factory {
	return func(options segment.Options) (segment.Segment, error) {
		var args struct {
			Rate time.Duration `toml:"rate"`
		}

		if err := options.Read(&args); err != nil {
			return nil, err
		}

		if args.Rate < 0 {
			return nil, fmt.Errorf(tr.RateNegative, args.Rate)
		}

		if args.Rate == 0 {
			args.Rate = defaultRate
		}

		return &state{workspaceDir: workspaceDir, rate: args.Rate, runner: runner}, nil
	}
}

func (self *state) GetNextRefresh(phase segment.Phase) time.Time {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	switch {
	case self.shouldRedraw || (!self.isReading && self.readAt.IsZero()):
		return phase.At
	case self.isReading:
		return phase.At.Add(readingInterval)
	default:
		return self.readAt.Add(self.rate)
	}
}

func (self *state) Render(context segment.Context) string {
	return self.BuildLadder(context)[0]
}

func (self *state) BuildLadder(segment.Context) []string {
	gitDir := gitrepo.ResolveDir(self.workspaceDir)
	if gitDir == "" {
		self.mutex.Lock()
		self.tree, self.isFailed, self.isRead = tree{}, false, false
		self.readAt = time.Now()
		self.mutex.Unlock()

		return []string{""}
	}

	self.mutex.Lock()
	shouldRead := !self.isReading && (self.readAt.IsZero() || time.Since(self.readAt) >= self.rate)
	if shouldRead {
		self.isReading = true
	}
	current, isFailed, isRead := self.tree, self.isFailed, self.isRead
	self.shouldRedraw = false
	self.mutex.Unlock()

	if shouldRead {
		go self.read(gitDir)
	}

	switch {
	case isFailed:
		return fit.BuildLadder(style.Dim(tr.GitStatusFailure), "")
	case !isRead:
		return []string{""}
	default:
		return fit.BuildLadder(current.draw(), current.drawMark(), "")
	}
}

func (self *state) read(gitDir string) {
	current, err := readTree(self.runner, self.workspaceDir, gitDir)

	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.tree = current
	self.isFailed = err != nil
	self.readAt = time.Now()
	self.isRead = true
	self.isReading = false
	self.shouldRedraw = true
}

func readTree(runner sandbox.ArgvRunner, workspaceDir string, gitDir string) (tree, error) {
	readingContext, stop := context.WithTimeout(context.Background(), readingTimeout)
	defer stop()

	binary, err := exec.LookPath("git")
	if err != nil {
		return tree{}, fmt.Errorf("git is unavailable: %w", err)
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return tree{}, err
	}

	policy := sandbox.Policy{
		Read:    append(listReadablePaths(workspaceDir, gitDir), listUserConfigPaths()...),
		Exec:    []string{binary},
		Env:     []string{"LANG", "HOME", "XDG_CONFIG_HOME", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM"},
		Timeout: readingTimeout,
	}
	arguments := []string{binary, "--no-optional-locks", "status", "--porcelain=v2", "--branch"}

	result, err := runner.RunArgv(readingContext, workspaceDir, arguments, policy)
	if err != nil {
		return tree{}, fmt.Errorf("git status failed: %w", err)
	}
	if result.ExitCode != 0 {
		return tree{}, fmt.Errorf("git status failed with exit code %d", result.ExitCode)
	}

	current := parseStatus([]byte(result.Output))
	current.operation = detectOperation(gitDir)

	return current, nil
}

func listReadablePaths(workspaceDir string, gitDir string) []string {
	paths := []string{filepath.Clean(workspaceDir)}
	for _, path := range []string{gitDir, resolveCommonDir(gitDir)} {
		if path == "" || !filepath.IsAbs(path) {
			continue
		}
		path = filepath.Clean(path)
		if _, err := os.Stat(path); err != nil || slices.ContainsFunc(paths, func(root string) bool {
			_, isBeneath := pathutil.ResolveRelativeTo(root, path)
			return isBeneath
		}) {
			continue
		}
		paths = append(paths, path)
	}
	return paths
}

func listUserConfigPaths() []string {
	var candidates []string
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".gitconfig"))
		if !filepath.IsAbs(configHome) {
			configHome = filepath.Join(home, ".config")
		}
	}
	if filepath.IsAbs(configHome) {
		for _, name := range []string{"config", "ignore", "attributes"} {
			candidates = append(candidates, filepath.Join(configHome, "git", name))
		}
	}
	if global := os.Getenv("GIT_CONFIG_GLOBAL"); filepath.IsAbs(global) {
		candidates = append(candidates, global)
	}

	var paths []string
	for _, path := range candidates {
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		for _, readable := range []string{filepath.Clean(path), target} {
			if !slices.Contains(paths, readable) {
				paths = append(paths, readable)
			}
		}
	}
	return paths
}

func resolveCommonDir(gitDir string) string {
	pointer, err := os.ReadFile(filepath.Join(gitDir, "commondir")) //nolint:gosec // the repository's own metadata
	if err != nil {
		return ""
	}
	common := strings.TrimSpace(string(pointer))
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitDir, common)
	}
	return common
}

func parseStatus(output []byte) tree {
	var current tree

	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		line := scanner.Text()

		if counts, ok := strings.CutPrefix(line, branchHeader); ok {
			current.ahead, current.behind = parseDivergence(counts)

			continue
		}

		switch {
		case strings.HasPrefix(line, "u "):
			current.isConflicted = true
			current.isDirty = true
		case strings.HasPrefix(line, "1 "), strings.HasPrefix(line, "2 "), strings.HasPrefix(line, "? "):
			current.isDirty = true
		}
	}

	return current
}

func parseDivergence(counts string) (int, int) {
	fields := strings.Fields(counts)
	if len(fields) != 2 {
		return 0, 0
	}

	ahead, _ := strconv.Atoi(strings.TrimPrefix(fields[0], "+"))
	behind, _ := strconv.Atoi(strings.TrimPrefix(fields[1], "-"))

	return ahead, behind
}

func detectOperation(gitDir string) string {
	for _, operation := range operations {
		if _, err := os.Stat(filepath.Join(gitDir, operation.marker)); err == nil {
			return operation.label
		}
	}

	return ""
}

func (self tree) isTroubled() bool {
	return self.isConflicted || self.operation != ""
}

func (self tree) drawMark() string {
	switch {
	case self.isTroubled():
		return style.TroubledTree(treeMark)
	case self.isDirty:
		return style.DirtyTree(treeMark)
	default:
		return style.CleanTree(treeMark)
	}
}

func (self tree) draw() string {
	parts := []string{self.drawMark()}

	switch {
	case self.operation != "":
		parts = append(parts, style.TroubledTree(self.operation))
	case self.isConflicted:
		parts = append(parts, style.TroubledTree(conflictedLabel))
	}

	if self.ahead > 0 {
		parts = append(parts, style.Divergence(aheadMark+strconv.Itoa(self.ahead)))
	}

	if self.behind > 0 {
		parts = append(parts, style.Divergence(behindMark+strconv.Itoa(self.behind)))
	}

	return strings.Join(parts, " ")
}
