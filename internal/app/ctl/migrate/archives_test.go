package migrate

import (
	"archive/tar"
	"compress/gzip"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/ctl/console"
	"crdx.org/oh/pkg/session"
)

type archiveEntry struct {
	name string
	body string
	kind byte
}

func packArchive(t *testing.T, directory string, name string) {
	t.Helper()

	sessionDir := session.BuildDir(directory, name)
	var entries []archiveEntry
	err := filepath.WalkDir(sessionDir, func(candidate string, entry fs.DirEntry, err error) error {
		if err != nil || candidate == sessionDir {
			return err
		}
		relativePath, err := filepath.Rel(sessionDir, candidate)
		if err != nil {
			return err
		}
		storedName := path.Join(name, filepath.ToSlash(relativePath))
		if entry.IsDir() {
			entries = append(entries, archiveEntry{name: storedName + "/", kind: tar.TypeDir})
			return nil
		}
		body, err := os.ReadFile(candidate) //nolint:gosec // a path walked below the test's own session
		if err != nil {
			return err
		}
		entries = append(entries, archiveEntry{name: storedName, body: string(body), kind: tar.TypeReg})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	writeArchive(t, directory, name, entries)
	if err := os.WriteFile(filepath.Join(directory, name+archiveMetaCacheSuffix), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(sessionDir); err != nil {
		t.Fatal(err)
	}
}

func writeArchive(t *testing.T, directory string, name string, entries []archiveEntry) {
	t.Helper()

	file, err := os.Create(filepath.Join(directory, name+archiveSuffix)) //nolint:gosec // the test's own path
	if err != nil {
		t.Fatal(err)
	}
	compressor := gzip.NewWriter(file)
	archive := tar.NewWriter(compressor)
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Mode: 0o600, Size: int64(len(entry.body)), Typeflag: entry.kind}
		if entry.kind == tar.TypeDir {
			header.Mode = 0o700
		}
		if err := archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressor.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func unpackOutput() (console.Output, *strings.Builder) {
	var screen, failure strings.Builder
	return console.Output{Screen: &screen, Failure: &failure}, &failure
}

func TestAnUnpackedSessionHoldsEverythingItsArchiveHeld(t *testing.T) {
	directory := t.TempDir()
	writeArchive(t, directory, "tame-impala", []archiveEntry{
		{name: "tame-impala/session.jsonl", body: "journal\n", kind: tar.TypeReg},
		{name: "tame-impala/subagents/", kind: tar.TypeDir},
		{name: "tame-impala/subagents/tame-otter/", kind: tar.TypeDir},
		{name: "tame-impala/subagents/tame-otter/session.jsonl", body: "child\n", kind: tar.TypeReg},
		{name: "tame-impala/drops/picture.png", body: "picture", kind: tar.TypeReg},
	})
	backupDirectory := filepath.Join(t.TempDir(), "kept")
	output, failure := unpackOutput()

	if _, err := unpackArchives(directory, backupDirectory, false, output); err != nil {
		t.Fatalf("unpacking failed: %v\n%s", err, failure)
	}

	for relativePath, want := range map[string]string{
		"session.jsonl":                      "journal\n",
		"subagents/tame-otter/session.jsonl": "child\n",
		"drops/picture.png":                  "picture",
	} {
		got, err := os.ReadFile(filepath.Join(directory, "tame-impala", relativePath)) //nolint:gosec // the test's own path
		if err != nil || string(got) != want {
			t.Errorf("%s holds %q and %v, want %q", relativePath, got, err, want)
		}
	}
	info, err := os.Stat(filepath.Join(directory, "tame-impala"))
	if err != nil || info.Mode().Perm() != unpackedDirMode {
		t.Errorf("the session directory is %v and %v, want mode %v", info, err, os.FileMode(unpackedDirMode))
	}
	if _, err := os.Lstat(filepath.Join(directory, "tame-impala"+archiveSuffix)); !os.IsNotExist(err) {
		t.Errorf("expected the archive to leave the sessions directory, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(backupDirectory, "tame-impala"+archiveSuffix)); err != nil {
		t.Errorf("expected the archive to be kept, got %v", err)
	}
}

func TestAnArchiveCannotWriteOutsideTheSessionDirectory(t *testing.T) {
	directory := t.TempDir()
	writeArchive(t, directory, "tame-impala", []archiveEntry{
		{name: "tame-impala/../escaped.txt", body: "x", kind: tar.TypeReg},
	})
	backupDirectory := filepath.Join(t.TempDir(), "kept")
	output, failure := unpackOutput()

	if _, err := unpackArchives(directory, backupDirectory, false, output); err == nil {
		t.Fatal("expected the escaping entry to be refused")
	}
	if !strings.Contains(failure.String(), "tame-impala") {
		t.Errorf("expected the failure to name the session, got %q", failure)
	}
	if _, err := os.Stat(filepath.Join(directory, "escaped.txt")); !os.IsNotExist(err) {
		t.Errorf("expected nothing to have been written outside the session, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, "tame-impala"+archiveSuffix)); err != nil {
		t.Errorf("expected the archive to stay, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(backupDirectory, "tame-impala"+archiveSuffix)); !os.IsNotExist(err) {
		t.Errorf("expected no copy of an archive that was not unpacked, got %v", err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 {
		t.Errorf("expected the archive alone to be left, got %v and %v", entries, err)
	}
}

func TestAStoredSessionInTheWayOfItsArchiveIsLeftAlone(t *testing.T) {
	directory := t.TempDir()
	writeArchive(t, directory, "tame-impala", []archiveEntry{
		{name: "tame-impala/session.jsonl", body: "archived\n", kind: tar.TypeReg},
	})
	if err := os.MkdirAll(filepath.Join(directory, "tame-impala"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "tame-impala", "session.jsonl"), []byte("stored\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output, _ := unpackOutput()

	if _, err := unpackArchives(directory, filepath.Join(t.TempDir(), "kept"), false, output); err == nil {
		t.Fatal("expected the collision to be reported")
	}
	got, err := os.ReadFile(filepath.Join(directory, "tame-impala", "session.jsonl")) //nolint:gosec // the test's own path
	if err != nil || string(got) != "stored\n" {
		t.Errorf("the stored session was changed: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(directory, "tame-impala"+archiveSuffix)); err != nil {
		t.Errorf("expected the archive to stay, got %v", err)
	}
}

func TestOnlyArchivesNamedLikeSessionsAreUnpacked(t *testing.T) {
	directory := t.TempDir()
	for _, name := range []string{"Bad-Name.tgz", "calm-cat.tar", "loose-file"} {
		if err := os.WriteFile(filepath.Join(directory, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(directory, "odd-owl.tgz"), 0o700); err != nil {
		t.Fatal(err)
	}

	names, err := listArchivedNames(directory)
	if err != nil || len(names) != 0 {
		t.Errorf("got archived names %v and %v, want none", names, err)
	}
	if names, err := listArchivedNames(filepath.Join(directory, "absent")); err != nil || len(names) != 0 {
		t.Errorf("a missing directory gave %v and %v", names, err)
	}
}
