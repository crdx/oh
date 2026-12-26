package shell

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/file"
)

func TestAnAbsoluteDenyPathProtectsAHomeWorkspace(t *testing.T) {
	workspace := t.TempDir()
	secret := filepath.Join(workspace, "auth.json")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(workspace, "alias")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	files := file.New(root, func(string) error { return nil })
	access, err := NewPathAccessForMode(files, caps.NewMode(caps.GetAll()), Paths{Deny: []string{secret}}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer access.Close()

	for _, name := range []string{"auth.json", "alias"} {
		if _, err := files.ReadFile(name); !errors.Is(err, ErrDenied) {
			t.Errorf("reading %s: %v", name, err)
		}
		if err := files.WriteFile(name, []byte("changed"), 0o600); !errors.Is(err, ErrDenied) {
			t.Errorf("writing %s: %v", name, err)
		}
	}
	if changed, err := access.Grant(secret, ReadAccess); changed || !errors.Is(err, ErrDenied) {
		t.Errorf("grant changed=%t and err=%v, want denial", changed, err)
	}
	if entries, err := files.ReadDir("."); err != nil {
		t.Fatal(err)
	} else {
		for _, entry := range entries {
			if entry.Name() == "auth.json" || entry.Name() == "alias" {
				t.Errorf("listed denied path %s", entry.Name())
			}
		}
	}
}

func TestAnAbsentAbsoluteDenyPathRefusesStartup(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "auth.json")
	if _, err := newPathDenials([]string{secret}); err == nil {
		t.Error("a missing denied path was accepted")
	}
}

func TestADeniedDirectoryCoversItsContents(t *testing.T) {
	root := t.TempDir()
	private := filepath.Join(root, "private")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}

	denials, err := newPathDenials([]string{private})
	if err != nil {
		t.Fatal(err)
	}
	if err := denials.Refuse(filepath.Join(private, "secret")); !errors.Is(err, ErrDenied) {
		t.Errorf("got %v, want a denial", err)
	}
	if err := denials.Refuse(filepath.Join(root, "public")); err != nil {
		t.Errorf("public path was refused: %v", err)
	}
}

func TestANamePatternIsNoLongerADenyEntry(t *testing.T) {
	for _, entry := range []string{"", "*.env", "auth.json", "directory/name"} {
		if _, err := newPathDenials([]string{entry}); err == nil {
			t.Errorf("entry %q was accepted", entry)
		}
	}
}

func TestPathToolsCannotReadDeniedPathsOrGrantThem(t *testing.T) {
	workspace := t.TempDir()
	secret := filepath.Join(workspace, ".env")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(workspace, "alias")); err != nil {
		t.Fatal(err)
	}
	workspaceRoot, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workspaceRoot.Close() }()

	files := file.New(workspaceRoot, func(string) error { return nil })
	access, err := NewPathAccessForMode(files, caps.NewMode(caps.GetAll()), Paths{
		Deny: []string{secret},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer access.Close()

	if _, err := files.ReadFile(".env"); !errors.Is(err, ErrDenied) {
		t.Errorf("read got %v, want a denial", err)
	}
	if _, err := files.GetFS().Open(".env"); !errors.Is(err, ErrDenied) {
		t.Errorf("filesystem open got %v, want a denial", err)
	}
	if _, err := files.ReadFile("alias"); !errors.Is(err, ErrDenied) {
		t.Errorf("symlink read got %v, want a denial", err)
	}
	if _, err := files.Stat(".env"); !errors.Is(err, ErrDenied) {
		t.Errorf("stat got %v, want a denial", err)
	}
	if err := files.WriteFile(".env", []byte("changed"), 0o600); !errors.Is(err, ErrDenied) {
		t.Errorf("write got %v, want a denial", err)
	}
	entries, err := files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == ".env" || entry.Name() == "alias" {
			t.Errorf("listing disclosed denied entry %s", entry.Name())
		}
	}
	if changed, err := access.Grant(secret, ReadAccess); changed || !errors.Is(err, ErrDenied) {
		t.Errorf("grant changed=%t, err=%v, want a denial", changed, err)
	}
}

func TestADanglingSymlinkCannotWriteIntoADeniedDirectory(t *testing.T) {
	workspace := t.TempDir()
	private := filepath.Join(workspace, "private")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("private/newfile", filepath.Join(workspace, "alias")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	files := file.New(root, func(string) error { return nil })
	access, err := NewPathAccessForMode(files, caps.NewMode(caps.GetAll()), Paths{Deny: []string{private}}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer access.Close()

	if err := files.WriteFile("alias", []byte("blocked"), 0o600); !errors.Is(err, ErrDenied) {
		t.Errorf("write through a dangling alias: %v", err)
	}
	if _, err := os.Stat(filepath.Join(private, "newfile")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a denied file was created: %v", err)
	}
}
