package session_test

import (
	"errors"
	"os"
	"testing"

	"crdx.org/oh/pkg/session"
)

func closedSession(t *testing.T) (string, string) {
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

func TestDeletingASessionTakesTheWholeDirectory(t *testing.T) {
	directory, name := closedSession(t)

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
