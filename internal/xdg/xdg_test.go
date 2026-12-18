package xdg_test

import (
	"path/filepath"
	"testing"

	"crdx.org/oh/internal/xdg"
)

func TestStatePathUsesAnAbsoluteXDGStateHome(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", root)

	want := filepath.Join(root, "somewhere", "state")
	if got := xdg.StatePath("somewhere", "state"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestStatePathIgnoresARelativeXDGStateHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join("inside", "workspace"))

	want := filepath.Join(home, ".local", "state", "somewhere")
	if got := xdg.StatePath("somewhere"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestConfigPathUsesAnAbsoluteXDGConfigHome(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)

	want := filepath.Join(root, "somewhere", "SYSTEM.md")
	if got := xdg.ConfigPath("somewhere", "SYSTEM.md"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestConfigPathIgnoresARelativeXDGConfigHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join("inside", "workspace"))

	want := filepath.Join(home, ".config", "somewhere")
	if got := xdg.ConfigPath("somewhere"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheDefaultPathsIgnoreTheXDGVariables(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "/elsewhere/state")
	t.Setenv("XDG_CONFIG_HOME", "/elsewhere/config")

	if got, want := xdg.DefaultStatePath("somewhere"), filepath.Join(home, ".local", "state", "somewhere"); got != want {
		t.Errorf("got state %q, want %q", got, want)
	}
	if got, want := xdg.DefaultConfigPath("somewhere"), filepath.Join(home, ".config", "somewhere"); got != want {
		t.Errorf("got config %q, want %q", got, want)
	}
}
