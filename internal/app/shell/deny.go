package shell

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"crdx.org/oh/internal/util"
	"crdx.org/oh/internal/util/pathutil"
)

var ErrDenied = errors.New("the path is denied by grant.deny")

type pathDenials struct {
	paths []string
}

func newPathDenials(entries []string) (pathDenials, error) {
	denials := pathDenials{paths: slices.Clone(entries)}
	for _, entry := range entries {
		if err := util.ValidateDenyEntry(entry); err != nil {
			return pathDenials{}, fmt.Errorf("invalid grant.deny entry %q: %w", entry, err)
		}
		if _, err := os.Stat(entry); err != nil {
			return pathDenials{}, fmt.Errorf("cannot protect denied path %s: %w", entry, err)
		}
	}
	return denials, nil
}

func (self pathDenials) Refuse(path string) error {
	if len(self.paths) == 0 {
		return nil
	}
	path = filepath.Clean(path)
	for _, entry := range self.paths {
		if _, isDenied := pathutil.ResolveRelativeTo(entry, path); isDenied {
			return fmt.Errorf("%s: %w", path, ErrDenied)
		}
	}

	resolvedPath := pathutil.Canonicalise(path)
	for _, entry := range self.paths {
		if _, isDenied := pathutil.ResolveRelativeTo(pathutil.Canonicalise(entry), resolvedPath); isDenied {
			return fmt.Errorf("%s: %w", path, ErrDenied)
		}
	}
	return nil
}
