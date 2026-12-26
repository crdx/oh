package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAnAbsoluteDenyPathInsideAGrantIsMounted(t *testing.T) {
	workspace := t.TempDir()
	secret := filepath.Join(workspace, "auth.json")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := Policy{Deny: []string{secret}, Read: []string{workspace}}
	paths, err := policy.DiscoverDenyPaths()
	if err != nil || !slices.Equal(paths, []string{secret}) {
		t.Errorf("denied %v with error %v, want %s", paths, err, secret)
	}
}

func TestAnAbsoluteDeniedPathOutsideEveryGrantNeedsNoShellMount(t *testing.T) {
	workspace := t.TempDir()
	elsewhere := t.TempDir()
	secret := filepath.Join(elsewhere, "auth.json")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := Policy{Deny: []string{secret}, Read: []string{workspace}}
	paths, err := policy.DiscoverDenyPaths()
	if err != nil || len(paths) != 0 {
		t.Errorf("found denied mounts %v with error %v for an unreachable file", paths, err)
	}
}

func TestAnAbsoluteScratchDenialUsesTheVirtualTmpPath(t *testing.T) {
	scratch := t.TempDir()
	secret := filepath.Join(scratch, "auth.json")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := Policy{Deny: []string{secret}, TmpDir: scratch, Write: []string{TmpDir}}
	paths, err := policy.DiscoverDenyPaths()
	if err != nil || !slices.Equal(paths, []string{filepath.Join(TmpDir, "auth.json")}) {
		t.Errorf("found denied mounts %v with error %v, want the virtual scratch path", paths, err)
	}
}

func TestScratchBeneathAGrantIsDeniedAtBothItsPaths(t *testing.T) {
	farm := t.TempDir()
	scratch := filepath.Join(farm, "session")
	if err := os.Mkdir(scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(scratch, "auth.json")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := Policy{Deny: []string{secret}, Read: []string{farm}, TmpDir: scratch, Write: []string{TmpDir}}
	paths, err := policy.DiscoverDenyPaths()
	if err != nil || len(paths) != 2 || !slices.Contains(paths, secret) || !slices.Contains(paths, filepath.Join(TmpDir, "auth.json")) {
		t.Errorf("denied %v with error %v, want the secret at its host path and beneath %s", paths, err, TmpDir)
	}
}

func TestAnAbsentAbsoluteDenyPathFailsClosed(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "auth.json")
	policy := Policy{Deny: []string{secret}}
	if _, err := policy.DiscoverDenyPaths(); err == nil {
		t.Error("a missing absolute deny path was silently ignored")
	}
}

func TestADeniedSymlinkMountsOverItsTarget(t *testing.T) {
	workspace := t.TempDir()
	secret := filepath.Join(workspace, "auth.json")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(workspace, "alias")
	if err := os.Symlink(secret, alias); err != nil {
		t.Fatal(err)
	}
	policy := Policy{Deny: []string{alias}, Read: []string{workspace}}
	paths, err := policy.DiscoverDenyPaths()
	if err != nil || !slices.Equal(paths, []string{secret}) {
		t.Errorf("denied %v with error %v, want the target %s", paths, err, secret)
	}
}

func TestADeniedDirectoryCoversTheDeniedPathsInsideIt(t *testing.T) {
	workspace := t.TempDir()
	private := filepath.Join(workspace, "private")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(private, "auth.json")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := Policy{Deny: []string{secret, private}, Read: []string{workspace}}
	paths, err := policy.DiscoverDenyPaths()
	if err != nil || !slices.Equal(paths, []string{private}) {
		t.Errorf("denied %v with error %v, want only %s", paths, err, private)
	}
}
