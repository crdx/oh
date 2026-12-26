package session_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"crdx.org/oh/pkg/session"
)

func listingFixture(t *testing.T) string {
	t.Helper()

	directory := t.TempDir()
	for _, name := range []string{"zany-zebra", "able-ant", "Not-A-Name", "odd-owl.tgz"} {
		if err := os.Mkdir(filepath.Join(directory, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"tidy-tiger.tgz", "bold-bee.tgz", "Bad-Name.tgz", "loose-file", "calm-cat.tar"} {
		if err := os.WriteFile(filepath.Join(directory, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return directory
}

func TestOnlySessionDirectoriesAreListed(t *testing.T) {
	directory := listingFixture(t)

	stored, err := session.ListStoredNames(directory)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"able-ant", "zany-zebra"}; !slices.Equal(stored, want) {
		t.Errorf("got stored %v, want %v", stored, want)
	}
}

func TestAMissingSessionsDirectoryListsNothing(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "absent")

	names, err := session.ListStoredNames(directory)
	if err != nil || len(names) != 0 {
		t.Errorf("got %v and %v, want nothing", names, err)
	}

	entries, err := session.ListEntries(directory)
	if err != nil || len(entries) != 0 {
		t.Errorf("entries: got %v and %v, want nothing", entries, err)
	}
}

func TestASessionsPathThatIsAFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := session.ListStoredNames(path); err == nil {
		t.Error("expected an error listing a file")
	}
	if _, err := session.ListEntries(path); err == nil {
		t.Error("entries: expected an error listing a file")
	}
}
