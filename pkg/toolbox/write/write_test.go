package write_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/toolbox/write"
)

func testRoot(t *testing.T) (*file.Root, string) {
	t.Helper()

	directory := t.TempDir()

	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	t.Cleanup(func() { _ = root.Close() })

	return file.New(root, allowAll), directory
}

func exec(t *testing.T, root *file.Root, arguments string) (string, error) {
	t.Helper()

	var args write.Args
	if err := json.Unmarshal([]byte(arguments), &args); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	snapshots := file.NewSnapshots()
	resolvedRoot, name, resolveErr := root.Resolve(args.Path)
	if resolveErr == nil {
		if content, err := resolvedRoot.ReadFile(name); err == nil {
			snapshots.Record(resolvedRoot, name, content)
		}
	}

	call, err := write.New(root, snapshots).Parse(arguments)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	result, err := call.Exec(t.Context())
	return result.Output, err
}

func TestACancelledWriteChangesNothing(t *testing.T) {
	root, directory := testRoot(t)
	call, err := write.New(root, file.NewSnapshots()).Parse(`{"path":"deep/a.txt","content":"hello\n"}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("the user pressed escape"))

	_, err = call.Exec(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want a cancellation", err)
	}
	if want := "The tool call did not run because the user pressed escape"; err.Error() != want {
		t.Errorf("got %q, want %q", err, want)
	}
	if _, err := os.Stat(filepath.Join(directory, "deep")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got %v, want no directory created", err)
	}
}

func TestAFileIsWrittenWithItsParentDirectories(t *testing.T) {
	root, directory := testRoot(t)

	if _, err := exec(t, root, `{"path":"deep/inner/a.txt","content":"hello\n"}`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	contents, err := os.ReadFile(filepath.Join(directory, "deep/inner/a.txt")) //nolint:gosec // a path this test made itself
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if string(contents) != "hello\n" {
		t.Errorf("expected the content, got %q", contents)
	}
}

func TestWriteSizesUseCompactBytes(t *testing.T) {
	content := strings.Repeat("x", 1536)
	rendering := write.Describe(write.Args{Path: "result.txt", Content: content})
	path, size := rendering.Subject, rendering.Qualifier
	if path != "result.txt" || size != "1.5K" {
		t.Errorf("got path %q and size %q, want result.txt and 1.5K", path, size)
	}

	root, _ := testRoot(t)
	result, err := exec(t, root, `{"path":"result.txt","content":"`+content+`"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != "wrote 1.5K" {
		t.Errorf("got %q, want compact write result", result)
	}
}

func TestAnExistingFileIsOverwritten(t *testing.T) {
	root, directory := testRoot(t)

	if err := os.WriteFile(filepath.Join(directory, "a.txt"), []byte("old\n"), 0o600); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := exec(t, root, `{"path":"a.txt","content":"new\n"}`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	contents, err := os.ReadFile(filepath.Join(directory, "a.txt")) //nolint:gosec // a path this test made itself
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if string(contents) != "new\n" {
		t.Errorf("expected the file to be replaced, got %q", contents)
	}
}

func TestWritingInsideAGitDirectoryIsRefused(t *testing.T) {
	root, _ := gitGuardedRoot(t)

	_, err := exec(t, root, `{"path":".git/config","content":"hello\n"}`)
	if err == nil {
		t.Fatal("expected a write inside .git to be refused")
	}

	if !strings.Contains(err.Error(), ".git") {
		t.Errorf("expected the refusal to name .git, got %q", err)
	}
}

func TestAWriteOutsideTheRootIsRefused(t *testing.T) {
	root, _ := testRoot(t)

	if _, err := exec(t, root, `{"path":"../escaped.txt","content":"hello\n"}`); err == nil {
		t.Error("expected a write outside the root to be refused")
	}
}

func TestAMountedRootFollowsItsWriteMode(t *testing.T) {
	root, _ := testRoot(t)
	isWritable := false
	tmp, directory := switchableRoot(t, &isWritable)
	root.Mount("/tmp", tmp)

	if _, err := exec(t, root, `{"path":"/tmp/result.txt","content":"answer\n"}`); !errors.Is(err, file.ErrReadOnly) {
		t.Errorf("expected the write to be refused, got %v", err)
	}

	isWritable = true
	if _, err := exec(t, root, `{"path":"/tmp/result.txt","content":"answer\n"}`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	contents, err := os.ReadFile(filepath.Join(directory, "result.txt")) //nolint:gosec // a path this test made itself
	if err != nil || string(contents) != "answer\n" {
		t.Errorf("got %q and %v", contents, err)
	}
}

func TestAWriteWithNoPathIsRefused(t *testing.T) {
	root, _ := testRoot(t)

	_, err := write.New(root, file.NewSnapshots()).Parse(`{"content":"hello\n"}`)
	if err == nil || !strings.Contains(err.Error(), "path is required") {
		t.Errorf("got %v, want a write with no path to be refused", err)
	}
}

func allowAll(string) error { return nil }

func gitGuardedRoot(t *testing.T) (*file.Root, string) {
	t.Helper()

	directory := t.TempDir()

	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	t.Cleanup(func() { _ = root.Close() })

	return file.New(root, caps.RefuseGitWrite(caps.NewMode(caps.Read))), directory
}

func switchableRoot(t *testing.T, writable *bool) (*file.Root, string) {
	t.Helper()

	directory := t.TempDir()

	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	t.Cleanup(func() { _ = root.Close() })

	return file.New(root, func(string) error {
		if *writable {
			return nil
		}

		return file.ErrReadOnly
	}), directory
}

func TestWritingIsRefusedWhileTheTreeIsReadOnly(t *testing.T) {
	isWritable := false
	root, directory := switchableRoot(t, &isWritable)

	if _, err := exec(t, root, `{"path":"made.txt","content":"x"}`); !errors.Is(err, file.ErrReadOnly) {
		t.Errorf("expected the write to be refused, got %v", err)
	}

	if _, err := os.Stat(filepath.Join(directory, "made.txt")); err == nil {
		t.Error("expected no file to have been made")
	}
}

func TestTheToolSaysItWritesEvenOverAReadOnlyTree(t *testing.T) {
	isWritable := false
	root, _ := switchableRoot(t, &isWritable)

	if write.New(root, file.NewSnapshots()).ReadOnly() {
		t.Error("expected a write tool to say it writes whatever the tree of the moment allows")
	}
}
