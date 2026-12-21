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

func TestAnAbsentAbsoluteDenyPathFailsClosed(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "auth.json")
	policy := Policy{Deny: []string{secret}}
	if _, err := policy.DiscoverDenyPaths(); err == nil {
		t.Error("a missing absolute deny path was silently ignored")
	}
}
