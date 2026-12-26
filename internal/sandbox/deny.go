package sandbox

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"crdx.org/oh/internal/util/pathutil"
)

func (self Policy) DiscoverDenyPaths() ([]string, error) {
	if len(self.Deny) == 0 {
		return nil, nil
	}

	var matches []string
	roots := self.denyRoots()
	for _, entry := range self.Deny {
		resolvedPath, err := filepath.EvalSymlinks(entry)
		if err != nil {
			return nil, fmt.Errorf("cannot protect denied path %s: %w", entry, err)
		}
		for _, root := range roots {
			if _, isReachable := pathutil.ResolveRelativeTo(root, resolvedPath); isReachable {
				matches = append(matches, resolvedPath)
				break
			}
		}
		if self.TmpDir != "" {
			if relative, isScratch := pathutil.ResolveRelativeTo(self.TmpDir, resolvedPath); isScratch {
				matches = append(matches, filepath.Join(TmpDir, relative))
			}
		}
	}
	return keepOutermostPaths(matches), nil
}

func (self Policy) denyRoots() []string {
	var roots []string
	for _, grant := range self.listGrants() {
		if grant.isOptional && !pathutil.Exists(grant.path) {
			continue
		}
		if grant.path == SharedMemoryPath || grant.path == processFilesystemPath {
			continue
		}
		if self.TmpDir != "" && grant.path == TmpDir {
			continue
		}
		roots = append(roots, filepath.Clean(grant.path))
		resolvedPath, err := filepath.EvalSymlinks(grant.path)
		if err == nil && resolvedPath != grant.path {
			roots = append(roots, filepath.Clean(resolvedPath))
		}
	}
	return keepOutermostPaths(roots)
}

func keepOutermostPaths(paths []string) []string {
	slices.SortFunc(paths, func(left string, right string) int {
		if difference := len(left) - len(right); difference != 0 {
			return difference
		}
		return strings.Compare(left, right)
	})
	paths = slices.Compact(paths)

	outerPaths := make([]string, 0, len(paths))
	acceptedPaths := make(map[string]struct{}, len(paths))
	for _, name := range paths {
		clean := filepath.Clean(name)
		isCovered := false
		if !filepath.IsAbs(name) {
			for _, earlier := range outerPaths {
				relative, err := filepath.Rel(earlier, name)
				if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
					isCovered = true
					break
				}
			}
		} else {
			for ancestor := clean; ; {
				if _, ok := acceptedPaths[ancestor]; ok {
					isCovered = true
					break
				}
				parent := filepath.Dir(ancestor)
				if parent == ancestor {
					break
				}
				ancestor = parent
			}
		}
		if !isCovered {
			outerPaths = append(outerPaths, name)
			acceptedPaths[clean] = struct{}{}
		}
	}
	return outerPaths
}
