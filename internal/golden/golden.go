package golden

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var isUpdating = flag.Bool("update", false, "write what was drawn back to the golden files")

func IsUpdating() bool {
	return *isUpdating
}

func Assert(t *testing.T, name string, got string) {
	t.Helper()

	path := filepath.Join("testdata", name)
	if *isUpdating {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}

	want, err := os.ReadFile(path) //nolint:gosec // fixed testdata path
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("output differs from %s\n--- got ---\n%s--- want ---\n%s", path, got, want)
	}
}
