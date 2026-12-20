package browser

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenReportsWhenNoBrowserLauncherExists(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := Open("https://example.test"); err == nil {
		t.Fatal("expected the missing browser launcher to be reported")
	}
}

func TestOpenReportsWhenTheBrowserLauncherFails(t *testing.T) {
	installLauncher(t, "exit 3")
	if err := Open("https://example.test"); err == nil {
		t.Fatal("expected the failing browser launcher to be reported")
	}
}

func TestOpenDoesNotWaitForALauncherThatKeepsRunning(t *testing.T) {
	installLauncher(t, "exec /bin/sleep 30")

	started := time.Now()
	if err := Open("https://example.test"); err != nil {
		t.Fatalf("expected the running browser launcher to be left alone, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("expected Open to return without waiting for the launcher, took %s", elapsed)
	}
}

func installLauncher(t *testing.T, body string) {
	t.Helper()

	directory := t.TempDir()
	script := "#!/bin/sh\n" + body + "\n"
	//nolint:gosec // the launcher must be executable
	if err := os.WriteFile(filepath.Join(directory, "xdg-open"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
}
