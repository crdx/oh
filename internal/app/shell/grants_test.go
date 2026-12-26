package shell

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/sandbox"
)

func TestPermanentGrantsFollowLiveWorkspaceCapabilities(t *testing.T) {
	workspaceDirectory := t.TempDir()
	homeDirectory := t.TempDir()

	readOnly := ListPermanentGrants(workspaceDirectory, homeDirectory, Paths{}, caps.Read, false)
	assertScopedGrant(t, readOnly, WorkspaceGrant, workspaceDirectory, ReadAccess)
	assertScopedGrant(t, readOnly, PrivateHomeGrant, homeDirectory, ReadAccess)
	assertScopedGrant(t, readOnly, TemporaryDirectoryGrant, sandbox.TmpDir, ReadAccess|WriteAccess)

	writable := ListPermanentGrants(
		workspaceDirectory,
		homeDirectory,
		Paths{},
		caps.Read|caps.Shell|caps.Write,
		false,
	)
	assertScopedGrant(t, writable, WorkspaceGrant, workspaceDirectory, ReadAccess|ExecAccess|WriteAccess)
	assertScopedGrant(t, writable, PrivateHomeGrant, homeDirectory, ReadAccess|ExecAccess|WriteAccess)
	assertScopedGrant(
		t,
		writable,
		TemporaryDirectoryGrant,
		sandbox.TmpDir,
		ReadAccess|ExecAccess|WriteAccess,
	)
	assertScopedGrant(t, writable, RuntimeGrant, "/proc", ReadAccess)
	assertScopedGrant(t, writable, RuntimeGrant, "/dev/pts", ReadAccess|WriteAccess)
	assertScopedGrant(t, writable, RuntimeGrant, sandbox.SharedMemoryPath, ReadAccess|WriteAccess)
}

func TestPermanentGrantsShowRepositoryMetadataAccess(t *testing.T) {
	workspaceDirectory := t.TempDir()
	grants := ListPermanentGrants(workspaceDirectory, t.TempDir(), Paths{}, caps.Read|caps.Git, false)
	assertScopedGrant(
		t,
		grants,
		RepositoryMetadataGrant,
		filepath.Join(workspaceDirectory, "**", ".git"),
		ReadAccess|WriteAccess,
	)
}

func TestPermanentGrantsLabelConfiguredAndUnconfinedShellAccess(t *testing.T) {
	workspaceDirectory := t.TempDir()
	homeDirectory := t.TempDir()
	configuredDirectory := t.TempDir()
	grants := ListPermanentGrants(
		workspaceDirectory,
		homeDirectory,
		Paths{Exec: []string{configuredDirectory}},
		caps.Read|caps.Shell,
		true,
	)

	assertScopedGrant(t, grants, ConfiguredGrant, configuredDirectory, ReadAccess|ExecAccess)
	assertScopedGrant(
		t,
		grants,
		UnconfinedShellGrant,
		"/",
		ReadAccess|ExecAccess|WriteAccess,
	)
}

func assertScopedGrant(
	t *testing.T,
	grants []ScopedPathGrant,
	kind GrantKind,
	path string,
	access Access,
) {
	t.Helper()
	for _, grant := range grants {
		if grant.Kind == kind && grant.Path == path {
			if grant.Access != access {
				t.Errorf("%s grant for %s has %s, want %s", kind, path, grant.Access.FormatFlags(), access.FormatFlags())
			}
			return
		}
	}
	t.Errorf("no %s grant for %s in %#v", kind, path, grants)
}

func TestOnlyASharedSkillIsExecutableByTheShell(t *testing.T) {
	sharedDirectory := t.TempDir()
	projectDirectory := t.TempDir()
	enabledDirectories := []string{projectDirectory, sharedDirectory}
	sharedDirectories := []string{sharedDirectory}

	withShell := ListSkillGrants(enabledDirectories, sharedDirectories, caps.Read|caps.Shell)
	assertScopedGrant(t, withShell, GlobalSkillGrant, sharedDirectory, ReadAccess|ExecAccess)
	assertScopedGrant(t, withShell, GlobalSkillGrant, projectDirectory, ReadAccess)

	withoutShell := ListSkillGrants(enabledDirectories, sharedDirectories, caps.Read)
	assertScopedGrant(t, withoutShell, GlobalSkillGrant, sharedDirectory, ReadAccess)
}

func TestASharedSkillIsListedWhereTheShellReachesIt(t *testing.T) {
	realDirectory := t.TempDir()
	linkedDirectory := filepath.Join(t.TempDir(), "skills")
	if err := os.Symlink(realDirectory, linkedDirectory); err != nil {
		t.Fatal(err)
	}
	mode := caps.NewMode(caps.Read | caps.Shell)
	access, err := NewPathAccessForMode(configuredPathTestRoot(t, mode), mode, Paths{}, false)
	if err != nil {
		t.Fatal(err)
	}
	access.ShareSkills([]string{linkedDirectory})

	grants := ListSkillGrants([]string{linkedDirectory}, []string{linkedDirectory}, caps.Read|caps.Shell)
	assertScopedGrant(t, grants, GlobalSkillGrant, realDirectory, ReadAccess|ExecAccess)
	if paths := access.GetPaths(); !slices.Contains(paths.Exec, realDirectory) {
		t.Errorf("the shell executes under %q, want %s", paths.Exec, realDirectory)
	}
}
