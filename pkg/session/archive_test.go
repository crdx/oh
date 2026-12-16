package session_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"crdx.org/oh/pkg/session"
)

func archivedSession(t *testing.T) (string, string) {
	t.Helper()

	directory := t.TempDir()
	writer := storedSession(t, directory)
	name := writer.Name()

	if err := writer.CompleteTurn(session.TurnSummary{}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return directory, name
}

func TestAnArchivedSessionIsRestoredWithEverythingItHeld(t *testing.T) {
	directory, name := archivedSession(t)

	nested := filepath.Join(session.Dir(directory, name), "notes")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "chat.md"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	before, err := session.Read(directory, name)
	if err != nil {
		t.Fatal(err)
	}

	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(session.Dir(directory, name)); !os.IsNotExist(err) {
		t.Errorf("expected the session directory to be gone, got %v", err)
	}
	if !session.IsArchived(directory, name) {
		t.Error("expected the session to be reported as archived")
	}

	names, err := session.ArchivedNames(directory)
	if err != nil || len(names) != 1 || names[0] != name {
		t.Fatalf("got archived names %v and %v", names, err)
	}

	if err := session.Restore(directory, name); err != nil {
		t.Fatal(err)
	}
	if session.IsArchived(directory, name) {
		t.Error("expected the archive to be gone once restored")
	}

	after, err := session.Read(directory, name)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Events) != len(before.Events) || after.ID != before.ID {
		t.Errorf("the restored session differs: %d events against %d", len(after.Events), len(before.Events))
	}

	restoredNote, err := os.ReadFile(filepath.Join(nested, "chat.md")) //nolint:gosec // a path below the test directory
	if err != nil || string(restoredNote) != "hello" {
		t.Errorf("got the nested file back as %q and %v", restoredNote, err)
	}
}

func TestAnArchivedSessionIsNoLongerListedButKeepsItsMetadata(t *testing.T) {
	directory, name := archivedSession(t)

	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}

	entries, err := session.Entries(directory)
	if err != nil || len(entries) != 1 || !entries[0].IsArchived {
		t.Fatalf("got entries %v and %v", entries, err)
	}

	storedNames, err := session.StoredNames(directory)
	if err != nil || len(storedNames) != 0 {
		t.Fatalf("got stored names %v and %v", storedNames, err)
	}

	meta, err := session.ArchivedMeta(directory, name)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Name != name || meta.Messages != 1 {
		t.Errorf("got archived metadata %#v", meta)
	}
}

func TestAnArchivedSessionIsReadWhereItLiesButNotWritten(t *testing.T) {
	directory, name := archivedSession(t)

	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}

	storedSession, err := session.Read(directory, name)
	if err != nil {
		t.Fatalf("expected an archived session to be read, got %v", err)
	}
	if storedSession.Name != name || len(storedSession.Events) != 1 {
		t.Errorf("read %#v", storedSession)
	}
	if _, err := session.ReadMeta(directory, name); err != nil {
		t.Errorf("expected the archived listing to be read, got %v", err)
	}

	isInUse, err := session.IsInUse(directory, name)
	if isInUse || err != nil {
		t.Errorf("an archived session reported itself in use: %v, %v", isInUse, err)
	}

	if _, err := session.Open(directory, name); !errors.Is(err, session.ErrArchived) {
		t.Errorf("expected a write to report an archived session, got %v", err)
	}
	if _, err := session.AcquireLock(directory, name); !errors.Is(err, session.ErrArchived) {
		t.Errorf("expected a lock to report an archived session, got %v", err)
	}
	if err := session.Archive(directory, name); !errors.Is(err, session.ErrArchived) {
		t.Errorf("expected a second archiving to be refused, got %v", err)
	}
}

func TestARunningSessionCannotBeArchived(t *testing.T) {
	directory := t.TempDir()
	writer := storedSession(t, directory)
	defer func() { _ = writer.Close() }()

	if err := session.Archive(directory, writer.Name()); !errors.Is(err, session.ErrInUse) {
		t.Errorf("expected the open session to be refused, got %v", err)
	}
	if session.IsArchived(directory, writer.Name()) {
		t.Error("expected nothing to have been archived")
	}
}

func TestRestoringSomethingNeverArchivedIsRefused(t *testing.T) {
	directory, name := archivedSession(t)

	if err := session.Restore(directory, name); !errors.Is(err, session.ErrNotArchived) {
		t.Errorf("expected the restore to be refused, got %v", err)
	}

	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(session.Dir(directory, name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := session.Restore(directory, name); !errors.Is(err, session.ErrAlreadyStored) {
		t.Errorf("expected a restore over a stored session to be refused, got %v", err)
	}
}

func TestAnArchiveCannotWriteOutsideTheSessionDirectory(t *testing.T) {
	directory := t.TempDir()
	name := "wiry-turtle"

	var packed bytes.Buffer
	compressor := gzip.NewWriter(&packed)
	archive := tar.NewWriter(compressor)
	header := &tar.Header{Name: "../escaped.txt", Mode: 0o600, Size: 1, Typeflag: tar.TypeReg}
	if err := archive.WriteHeader(header); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressor.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(session.ArchivePath(directory, name), packed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := session.Restore(directory, name); err == nil {
		t.Error("expected the escaping entry to be refused")
	}
	if _, err := os.Stat(filepath.Join(directory, "escaped.txt")); !os.IsNotExist(err) {
		t.Errorf("expected nothing to have been written outside the session, got %v", err)
	}
}

func TestTheCompressionLevelFollowsTheSizeOfTheSession(t *testing.T) {
	tests := map[int64]int{
		0:         gzip.BestCompression,
		63 << 20:  gzip.BestCompression,
		64 << 20:  gzip.DefaultCompression,
		511 << 20: gzip.DefaultCompression,
		512 << 20: gzip.BestSpeed,
		4 << 30:   gzip.BestSpeed,
	}

	for storedBytes, wanted := range tests {
		if got := session.CompressionLevel(storedBytes); got != wanted {
			t.Errorf("a session of %d bytes compresses at level %d, want %d", storedBytes, got, wanted)
		}
	}
}

func TestDeletingASessionTakesTheWholeDirectory(t *testing.T) {
	directory, name := archivedSession(t)

	if err := session.Delete(directory, name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(session.Dir(directory, name)); !os.IsNotExist(err) {
		t.Errorf("expected the session directory to be gone, got %v", err)
	}
	if _, err := session.Read(directory, name); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("expected the session to be reported missing, got %v", err)
	}
}

func TestDeletingAnArchivedSessionTakesTheArchive(t *testing.T) {
	directory, name := archivedSession(t)

	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}
	if err := session.Delete(directory, name); err != nil {
		t.Fatal(err)
	}

	if session.IsArchived(directory, name) {
		t.Error("expected the archive to be gone")
	}
	names, err := session.ArchivedNames(directory)
	if err != nil || len(names) != 0 {
		t.Errorf("got archived names %v and %v", names, err)
	}
}

func TestARunningSessionCannotBeDeleted(t *testing.T) {
	directory := t.TempDir()
	writer := storedSession(t, directory)
	defer func() { _ = writer.Close() }()

	if err := session.Delete(directory, writer.Name()); !errors.Is(err, session.ErrInUse) {
		t.Errorf("expected the open session to be refused, got %v", err)
	}
	if _, err := os.Stat(session.Dir(directory, writer.Name())); err != nil {
		t.Errorf("expected the session to still be there, got %v", err)
	}
}

func TestDeletingRefusesAPathLikeName(t *testing.T) {
	if err := session.Delete(t.TempDir(), "../elsewhere"); err == nil {
		t.Error("expected a path-like name to be refused")
	}
}

func TestArchivedMetadataIsCachedAndInvalidatedWithTheArchive(t *testing.T) {
	directory, name := archivedSession(t)
	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(directory, name+".meta-cache")
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("archive did not keep its metadata beside it: %v", err)
	}

	if err := os.WriteFile(cachePath, []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	meta, err := session.ArchivedMeta(directory, name)
	if err != nil || meta.Name != name {
		t.Fatalf("corrupt cache was not rebuilt: %#v, %v", meta, err)
	}

	archivePath := session.ArchivePath(directory, name)
	info, err := os.Stat(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	later := info.ModTime().Add(time.Second)
	if err := os.Chtimes(archivePath, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := session.ArchivedMeta(directory, name); err != nil {
		t.Fatalf("archive metadata could not be reread after the archive changed: %v", err)
	}

	if err := session.Restore(directory, name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("restoring left the archive cache behind: %v", err)
	}
}

func TestAnArchivedJournalHeadIsListedFromTheCacheWhileTheArchiveIsUnchanged(t *testing.T) {
	directory, name := archivedSession(t)
	want, err := session.HeadSummary(directory, name)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}

	archivePath := session.ArchivePath(directory, name)
	info, err := os.Stat(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, make([]byte, info.Size()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(archivePath, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}

	entries, err := session.Entries(directory)
	if err != nil || len(entries) != 1 {
		t.Fatalf("got entries %v and %v", entries, err)
	}
	if entries[0].ID != want.ID || !entries[0].StartedAt.Equal(want.Time) || entries[0].Format != session.JournalFormat {
		t.Errorf("listed %#v from the cache, want the head %#v", entries[0], want)
	}
	if meta, err := session.ReadMeta(directory, name); err != nil || meta.Name != name {
		t.Errorf("read the listing as %#v and %v, want it from the cache", meta, err)
	}

	later := info.ModTime().Add(time.Second)
	if err := os.Chtimes(archivePath, later, later); err != nil {
		t.Fatal(err)
	}
	if entries, err := session.Entries(directory); err != nil || len(entries) != 0 {
		t.Errorf("expected the changed archive to be read again and skipped, got %v and %v", entries, err)
	}
}

func TestReadingAnArchivedJournalHeadCachesTheListingBesideIt(t *testing.T) {
	directory, name := archivedSession(t)
	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(directory, name+".meta-cache")
	if err := os.Remove(cachePath); err != nil {
		t.Fatal(err)
	}

	head, err := session.HeadSummary(directory, name)
	if err != nil || head.Kind != session.Head || head.Version != session.JournalFormat {
		t.Fatalf("read the archived head as %#v and %v", head, err)
	}

	cached, err := os.ReadFile(cachePath) //nolint:gosec // a path below the test directory
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"meta":`, `"head":`, head.ID} {
		if !bytes.Contains(cached, []byte(field)) {
			t.Errorf("the cache lacks %s: %s", field, cached)
		}
	}
}

func TestDeletingAnArchiveRemovesItsMetadataCache(t *testing.T) {
	directory, name := archivedSession(t)
	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}
	if err := session.Delete(directory, name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, name+".meta-cache")); !os.IsNotExist(err) {
		t.Fatalf("deletion left the archive cache behind: %v", err)
	}
}
