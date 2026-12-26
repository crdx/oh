package migrate

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"crdx.org/oh/internal/app/ctl/console"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/ui/style"
)

const (
	archiveSuffix          = ".tgz"
	archiveMetaCacheSuffix = ".meta-cache"
	unpackedFileMode       = 0o600
	unpackedDirMode        = 0o700
)

func unpackArchives(directory string, backupDirectory string, isDryRun bool, output console.Output) (int, error) {
	names, err := listArchivedNames(directory)
	if err != nil || len(names) == 0 {
		return 0, err
	}

	if isDryRun {
		_, _ = fmt.Fprintf(output.Screen, "%s %s\n", style.Subtle("would unpack"), util.Pluralise(len(names), "archived session"))
		return len(names), nil
	}

	_, _ = fmt.Fprintln(output.Screen, style.Subtle("archives kept in ")+backupDirectory)

	failures := 0
	for _, name := range names {
		if err := unpackArchivedSession(directory, backupDirectory, name); err != nil {
			failures++
			_, _ = fmt.Fprintln(output.Failure, style.Failure(name+": "+err.Error()))
		}
	}

	if unpackedCount := len(names) - failures; unpackedCount > 0 {
		_, _ = fmt.Fprintf(output.Screen, "%s %s\n", style.Subtle("unpacked"), util.Pluralise(unpackedCount, "archived session"))
	}
	if failures > 0 {
		return len(names), fmt.Errorf("%d of %d archived sessions could not be unpacked", failures, len(names))
	}

	return len(names), nil
}

func listArchivedNames(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var names []string
	for _, entry := range entries {
		name, isArchive := strings.CutSuffix(entry.Name(), archiveSuffix)
		if isArchive && entry.Type().IsRegular() && session.IsName(name) {
			names = append(names, name)
		}
	}

	return names, nil
}

func unpackArchivedSession(directory string, backupDirectory string, name string) error {
	archivePath := filepath.Join(directory, name+archiveSuffix)
	sessionDir := session.BuildDir(directory, name)
	if _, err := os.Lstat(sessionDir); err == nil {
		return fmt.Errorf("%s is in the way of its archive: move one aside first", sessionDir)
	}

	keptArchive := filepath.Join(backupDirectory, name+archiveSuffix)
	if err := keepLinked(archivePath, keptArchive); err != nil {
		return err
	}

	if err := unpackInto(archivePath, directory, name); err != nil {
		return errors.Join(err, os.Remove(keptArchive))
	}

	if err := os.Remove(archivePath); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(directory, name+archiveMetaCacheSuffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	return nil
}

func unpackInto(archivePath string, directory string, name string) error {
	unpackedDir, err := os.MkdirTemp(directory, name+"-*")
	if err != nil {
		return err
	}

	if err := unpackArchive(archivePath, unpackedDir, name); err != nil {
		return errors.Join(err, os.RemoveAll(unpackedDir))
	}
	if err := os.Rename(unpackedDir, session.BuildDir(directory, name)); err != nil {
		return errors.Join(err, os.RemoveAll(unpackedDir))
	}

	return nil
}

func unpackArchive(archivePath string, unpackedDir string, name string) error {
	file, err := os.Open(archivePath) //nolint:gosec // a path built from a validated session name
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	reader, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()

	archive := tar.NewReader(reader)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}

		unpackedPath, err := resolveUnpackedName(header.Name, unpackedDir, name)
		if err != nil {
			return err
		}
		if err := unpackEntry(archive, header, unpackedPath); err != nil {
			return err
		}
	}
}

func resolveUnpackedName(storedName string, unpackedDir string, name string) (string, error) {
	relativePath, isBelow := strings.CutPrefix(path.Clean(storedName), name+"/")
	if !isBelow || relativePath == "" {
		return "", fmt.Errorf("the archive holds %q, which is not part of the session", storedName)
	}

	unpackedPath := filepath.Join(unpackedDir, filepath.FromSlash(relativePath))
	if !strings.HasPrefix(unpackedPath, unpackedDir+string(os.PathSeparator)) {
		return "", fmt.Errorf("the archive holds %q, which leaves the session directory", storedName)
	}

	return unpackedPath, nil
}

func unpackEntry(archive io.Reader, header *tar.Header, unpackedPath string) error {
	switch header.Typeflag {
	case tar.TypeDir:
		return os.MkdirAll(unpackedPath, unpackedDirMode)
	case tar.TypeReg:
		if err := os.MkdirAll(filepath.Dir(unpackedPath), unpackedDirMode); err != nil {
			return err
		}
		return writeUnpackedFile(archive, unpackedPath)
	default:
		return nil
	}
}

func writeUnpackedFile(archive io.Reader, unpackedPath string) error {
	file, err := os.OpenFile(unpackedPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, unpackedFileMode) //nolint:gosec // a path checked to sit below the unpacked directory
	if err != nil {
		return err
	}

	if _, err := io.Copy(file, archive); err != nil {
		return errors.Join(err, file.Close())
	}

	return file.Close()
}
