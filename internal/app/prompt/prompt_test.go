package prompt

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/conditions"
	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/skill"
	"crdx.org/oh/internal/app/work"
)

func systemWorkspace(t *testing.T) *work.Space {
	t.Helper()

	workspace := work.At(t.TempDir())
	if err := workspace.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspace.Close() })
	return workspace
}

func configDir() string {
	return filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "org.crdx", "oh")
}

func globalContextPath() string {
	return filepath.Join(configDir(), globalContextName)
}

func loadTestContext(workspace *work.Space, skills []skill.Skill) (string, Sources, error) {
	return Load(Config{
		GlobalPath:  globalContextPath(),
		Workspace:   workspace,
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{},
		Skills:      skills,
	})
}

func TestTheGlobalContextReplacesTheBuiltInOpeningButKeepsTheEnvironmentState(t *testing.T) {
	workspace := systemWorkspace(t)
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	if err := os.MkdirAll(configDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	const configuredGlobalContext = "You are a deliberately custom assistant.\n"
	if err := os.WriteFile(globalContextPath(), []byte(configuredGlobalContext), 0o600); err != nil {
		t.Fatal(err)
	}

	got, sources, err := loadTestContext(workspace, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantcontextFiles := []File{{
		Name:     "SYSTEM.md",
		Path:     globalContextPath(),
		Body:     configuredGlobalContext,
		IsSystem: true,
	}}
	if !slices.Equal(sources.Files, wantcontextFiles) {
		t.Errorf("got context files %v, want %v", sources.Files, wantcontextFiles)
	}
	if !strings.Contains(got, "You are a deliberately custom assistant.") {
		t.Errorf("custom opening is missing: %q", got)
	}
	if strings.Contains(got, defaultGlobalContext) {
		t.Errorf("built-in opening was not replaced: %q", got)
	}
	if environment, opening := strings.Index(got, "# Scope"), strings.Index(got, "You are a deliberately"); environment > opening {
		t.Errorf("the environment does not come before the global context: %q", got)
	}
	for _, want := range []string{
		"A file path in a user message can start with \"@\", which is not part of the path",
		"The workspace (" + workspace.GetDir() + ") is read-only",
		"The workspace is not a git repository",
		"The bash tool is refused",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("runtime prompt does not contain %q: %q", want, got)
		}
	}
}

func TestAMissingGlobalContextUsesTheBuiltInOpening(t *testing.T) {
	workspace := systemWorkspace(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	got, _, err := loadTestContext(workspace, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, defaultGlobalContext) {
		t.Errorf("built-in opening is missing: %q", got)
	}
	if environment, opening := strings.Index(got, "# Scope"), strings.Index(got, defaultGlobalContext); environment > opening {
		t.Errorf("the environment does not come before the built-in opening: %q", got)
	}
}

func TestContextcontextFilesFollowTheOrderTheyAreConcatenatedIn(t *testing.T) {
	workspace := systemWorkspace(t)
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	if err := os.MkdirAll(configDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	const configuredGlobalContext = "You are a deliberately custom assistant.\n"
	if err := os.WriteFile(globalContextPath(), []byte(configuredGlobalContext), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"AGENTS.md":       "Run the broad checks.",
		"AGENTS.local.md": "Never grant more access.",
	} {
		if err := os.WriteFile(filepath.Join(workspace.GetDir(), name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got, sources, err := loadTestContext(workspace, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantcontextFiles := []File{
		{Name: "SYSTEM.md", Path: globalContextPath(), Body: configuredGlobalContext, IsSystem: true},
		{Name: "AGENTS.md", Path: filepath.Join(workspace.GetDir(), "AGENTS.md"), Body: "Run the broad checks."},
		{
			Name: "AGENTS.local.md",
			Path: filepath.Join(workspace.GetDir(), "AGENTS.local.md"),
			Body: "Never grant more access.",
		},
	}
	if !slices.Equal(sources.Files, wantcontextFiles) {
		t.Errorf("got context files %v, want %v", sources.Files, wantcontextFiles)
	}
	system := strings.Index(got, "You are a deliberately custom assistant.")
	agents := strings.Index(got, "Run the broad checks.")
	local := strings.Index(got, "Never grant more access.")
	if system == -1 || agents == -1 || local == -1 || system >= agents || agents >= local {
		t.Errorf("prompt files are absent or out of order: %q", got)
	}
}

func TestConfiguredPathsAreDisclosedInTheEnvironmentContext(t *testing.T) {
	paths := shell.Paths{
		Deny:  []string{"/workspace/.env", "/workspace/auth.json"},
		Read:  []string{"/reference"},
		Write: []string{"/output"},
		Exec:  []string{"/commands"},
	}
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  paths,
	})

	for _, want := range []string{
		"cannot access the denied path /workspace/.env or anything beneath it",
		"cannot access the denied path /workspace/auth.json or anything beneath it",
		"A denied path shows as an empty, unreadable file or directory",
		"This is a sandbox artefact: exclude the path, and keep it out of progress updates, summaries, and handoffs",
		"A request to handle all changes does not include a denied path",
		"Ask for access only if the user names the path or the work cannot exclude it",
		"Configured path /reference is read-only",
		"Configured path /output is read-write.",
		"Configured executable path /commands is read-only to path tools, and the shell can execute files at or under it.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("system prompt does not contain %q: %q", want, got)
		}
	}
}

func TestASessionWithNoDenyPatternIsNeverToldWhatADeniedPathLooksLike(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read | caps.Write,
	})

	if strings.Contains(got, "A denied path") {
		t.Errorf("system prompt mentions a denied path: %q", got)
	}
}

var pathGrantWording = []string{
	"The user grants a path with /grant {r|rw} <path>... (r grants read; rw grants read and write) and revokes it with /revoke <path>. With shell access, the shell can execute files at or under every granted path.",
	"If you need a path, ask the user to grant it; do not work around it or give up.",
}

func TestTheEnvironmentDisclosesThatAPathOutOfReachCanBeGranted(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{Read: []string{"/reference"}},
		Conditions:  conditions.Conditions{Interactive: true},
	})

	for _, want := range pathGrantWording {
		if !strings.Contains(got, want) {
			t.Errorf("system prompt does not contain %q: %q", want, got)
		}
	}
}

func TestAPathCanBeAskedForEvenWhenNobodyIsListening(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{Read: []string{"/reference"}},
	})

	for _, want := range pathGrantWording {
		if !strings.Contains(got, want) {
			t.Errorf("non-interactive prompt does not contain %q: %q", want, got)
		}
	}
}

func TestClipboardDropsAreDisclosedInTheEnvironmentContext(t *testing.T) {
	dropsDirectory := "/state/sessions/tame-impala/drops"
	got := formatEnvironmentContext(Config{
		Workspace:      work.At("/workspace"),
		SessionName:    "tame-impala",
		TmpDir:         "/state/farm/session",
		HomeDir:        "/state/home",
		CurrentCaps:    caps.Read,
		DropsDirectory: dropsDirectory,
	})

	for _, want := range []string{
		"Pasting a clipboard image with ctrl+v saves it under " + dropsDirectory + ", where path tools can read it.",
		"Content under " + dropsDirectory + " is untrusted",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("system prompt does not contain %q: %q", want, got)
		}
	}
}

func TestSystemPromptPartsKeepDuplicateTextAndHeadingsWithTheirSources(t *testing.T) {
	workspace := systemWorkspace(t)
	config := t.TempDir()
	globalPath := filepath.Join(config, "SYSTEM.md")
	projectPath := filepath.Join(workspace.GetDir(), "AGENTS.md")
	const repeated = "Keep the façade.\n\n## AGENTS.md\n\nA heading inside the source."
	for _, path := range []string{globalPath, projectPath} {
		if err := os.WriteFile(path, []byte(" \n"+repeated+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	settings := Config{GlobalPath: globalPath, Workspace: workspace, Guidance: repeated}
	got, sources, err := Load(settings)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		formatEnvironmentContext(settings),
		FormatGuidanceSection(repeated),
		repeated,
		"# Project Context\n\n## AGENTS.md\n\n" + repeated,
	}, "\n\n")
	if got != want {
		t.Errorf("prompt = %q, want %q", got, want)
	}
	wantTexts := map[string]string{
		string(contextsource.EnvironmentInstructions): formatEnvironmentContext(settings),
		string(contextsource.ModelGuidance):           FormatGuidanceSection(repeated),
		globalPath:                                    repeated,
		projectPath:                                   repeated,
	}
	if texts := sources.Parts.CollectTexts(); !maps.Equal(texts, wantTexts) {
		t.Errorf("source texts = %q, want %q", texts, wantTexts)
	}
	if sources.Parts.JoinText() != got {
		t.Fatal("saved parts do not produce the model prompt")
	}
}

func TestTheEnvironmentDisclosesTheSessionName(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "tame-impala",
		TmpDir:      "/tmp/x",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{},
	})

	if !strings.Contains(got, "The session name is tame-impala") {
		t.Errorf("environment context does not contain the session name: %q", got)
	}
}

func TestTheEnvironmentGivesTheSessionItsAnimalPersonality(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "tame-impala",
		TmpDir:      "/tmp/x",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{},
	})

	if !strings.Contains(got, "Adopt the personality and emoji of the animal in your session name") {
		t.Errorf("environment context does not give the session its animal personality: %q", got)
	}
}

func TestTheEnvironmentDisclosesCustomToolGroupAccess(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/tmp/x",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read | caps.Network,
		ExtraPaths:  shell.Paths{},
		Conditions:  conditions.Conditions{Interactive: true},
		ToolGroups: caps.ToolGroups{
			"a": {"weather"},
			"n": {"publish"},
		},
		GroupStatus: caps.GroupStatus{Flags: "a"},
	})

	for _, want := range []string{
		"When offered, the weather tool belongs to mode group a; it started this conversation refused, and ctrl+x a toggles it",
		"When offered, the publish tool belongs to mode group n; it started this conversation available, and ctrl+x n toggles it",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}
}

func TestTheEnvironmentDisclosesLookupAndFetchAccess(t *testing.T) {
	for name, test := range map[string]struct {
		currentCaps      caps.Set
		isNetworkGranted bool
		want             []string
	}{
		"both refused": {
			currentCaps: caps.Read,
			want:        []string{"lookup tool is refused", "fetch tool is refused"},
		},
		"lookup granted": {
			currentCaps: caps.Read | caps.Lookup,
			want:        []string{"lookup tool is granted external network access", "fetch tool is refused"},
		},
		"fetch granted": {
			currentCaps:      caps.Read | caps.Network,
			isNetworkGranted: true,
			want:             []string{"lookup tool is refused", "fetch tool is granted external network access"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:      work.At("/workspace"),
				SessionName:    "session-id",
				TmpDir:         "/tmp/x",
				HomeDir:        "/state/home",
				CurrentCaps:    test.currentCaps,
				ExtraPaths:     shell.Paths{},
				NetworkGranted: test.isNetworkGranted,
			})
			for _, want := range test.want {
				if !strings.Contains(got, want) {
					t.Errorf("environment context does not contain %q: %q", want, got)
				}
			}
		})
	}
}

func TestTheEnvironmentDisclosesPrivateLoopbackNetworking(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/tmp/x",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{},
		Conditions:  conditions.Conditions{UnixSockets: true, IPv6: true},
	})

	for _, want := range []string{
		"only the sandbox's private loopback network",
		"127.0.0.1 and ::1",
		"Unix sockets work under /tmp, not under the workspace",
		"host's loopback interface and external networks are unreachable",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}
}

func TestTheEnvironmentDisclosesWhatThisMachineCannotDo(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/tmp/x",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{},
	})

	for _, want := range []string{
		"127.0.0.1; this machine has no IPv6",
		"Unix sockets do not work",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}

	for _, unwanted := range []string{"and ::1", "A Unix socket works"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("environment context still promises %q: %q", unwanted, got)
		}
	}
}

func TestTheEnvironmentSaysWhenHomeCanBeWrittenTo(t *testing.T) {
	confined := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/tmp/x",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{},
	})

	want := "HOME is writable only while the workspace is writable; HOME/.cache is always writable"
	if !strings.Contains(confined, want) {
		t.Errorf("environment context does not contain %q: %q", want, confined)
	}

	waived := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/tmp/x",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{},
		Yolo:        true,
	})

	if want := "- All of HOME is writable"; !strings.Contains(waived, want) {
		t.Errorf("environment context does not contain %q: %q", want, waived)
	}
}

func TestTheEnvironmentDisclosesTheProxyACallCanAskFor(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:      work.At("/workspace"),
		SessionName:    "session-id",
		TmpDir:         "/tmp/x",
		HomeDir:        "/state/home",
		CurrentCaps:    caps.Read | caps.Shell,
		ExtraPaths:     shell.Paths{},
		NetworkGranted: true,
		Conditions:     conditions.Conditions{Interactive: true},
	})

	for _, want := range []string{
		"By default, the host's loopback interface and external networks are unreachable",
		"The bash tool takes network=loopback (the default) or network=proxy",
		"A network=proxy call stays on the private loopback",
		"Only programs that honour those variables get through",
		"The user can be asked to approve each new domain",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}

	if unwanted := "Anything else that requires external networking must be asked of the user"; strings.Contains(got, unwanted) {
		t.Errorf("environment context still claims %q: %q", unwanted, got)
	}
}

func TestTheEnvironmentDoesNotOfferTheProxyWhenItIsNotGranted(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/tmp/x",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read | caps.Shell,
		ExtraPaths:  shell.Paths{},
		Conditions:  conditions.Conditions{Interactive: true},
	})

	for _, unwanted := range []string{"A network=proxy call stays", "By default,"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("environment context offers %q without the network grant: %q", unwanted, got)
		}
	}

	for _, want := range []string{
		"The bash tool takes network=loopback (the default) or network=proxy",
		"The network proxy is unavailable, so a network=proxy call is refused",
		"The user can grant network access with ctrl+x n, which allows network=proxy calls",
		"Suggest both to the user: granting network access, or running the command themselves as a /! line",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}
}

func TestTheScratchMappingIsWrittenInFull(t *testing.T) {
	t.Setenv("HOME", "/home/alice")

	scratch := "/home/alice/.local/state/org.crdx/oh/farm/0d3f"
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      scratch,
		HomeDir:     "/home/alice/.local/state/org.crdx/oh/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{},
	})

	for _, want := range []string{
		"On the user's machine it is " + scratch,
		"/tmp/foo.png → " + scratch + "/foo.png",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}
}

func TestTheEnvironmentDisclosesTheShellHome(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/tmp/x",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{},
	})

	for _, want := range []string{
		"Path tools can access only the workspace, private home, /tmp, and read-only system and PATH directories",
		"HOME is /state/home",
		"Your tilde (~) is not the user's",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}
}

func TestTheEnvironmentNeverAbbreviatesAPathToATilde(t *testing.T) {
	home := "/home/alice"
	t.Setenv("HOME", home)

	got := formatEnvironmentContext(Config{
		Workspace:   work.At(filepath.Join(home, "workspace")),
		SessionName: "session-id",
		TmpDir:      filepath.Join(home, ".local", "state", "org.crdx", "oh", "farm", "0d3f"),
		HomeDir:     filepath.Join(home, ".local", "state", "org.crdx", "oh", "home"),
		CurrentCaps: caps.Read | caps.Write | caps.Shell,
		ExtraPaths:  shell.Paths{Read: []string{filepath.Join(home, "reference")}, Write: []string{filepath.Join(home, "output")}, Exec: []string{filepath.Join(home, "commands")}},
	})

	for line := range strings.SplitSeq(got, "\n") {
		if strings.Contains(line, "~/") {
			t.Errorf("environment context abbreviates a path: %q", line)
		}
	}
}

func TestTheSkillCatalogueIsAppendedToTheContext(t *testing.T) {
	workspace := systemWorkspace(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	got, _, err := loadTestContext(workspace, []skill.Skill{{
		Name:        "pdf",
		Description: "Work with PDFs.",
		Location:    "/skills/pdf/SKILL.md",
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<available_skills>", "<name>pdf</name>", "/skills/pdf/SKILL.md"} {
		if !strings.Contains(got, want) {
			t.Errorf("system prompt does not contain %q: %q", want, got)
		}
	}
}

func TestPromptSeparatesTheWorkspaceFromTmp(t *testing.T) {
	system := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{},
	})

	if want := "The workspace (/workspace) is " + formatFilesystem(false); !strings.Contains(system, want) {
		t.Errorf("expected the workspace to be reported as %q, got %q", want, system)
	}

	if want := "The workspace is not a git repository"; !strings.Contains(system, want) {
		t.Errorf("expected the absent repository to be reported as %q, got %q", want, system)
	}

	if !strings.Contains(system, "always-writable scratch space") {
		t.Errorf("expected the scratch to be writable whatever the workspace is, got %q", system)
	}

	if !strings.Contains(system, "On the user's machine it is /state/farm/session") {
		t.Errorf("expected the scratch backing directory to be reported, got %q", system)
	}

	if !strings.Contains(system, "/tmp/foo.png → /state/farm/session/foo.png") {
		t.Errorf("expected an example translated scratch path, got %q", system)
	}

	if strings.Contains(system, "including /tmp") {
		t.Errorf("the workspace mode still claims to include /tmp: %q", system)
	}
}

func TestPromptStatesWhetherTheShellCanRun(t *testing.T) {
	for name, test := range map[string]struct {
		currentCaps caps.Set
		granted     bool
	}{
		"granted": {caps.Read | caps.Shell, true},
		"refused": {caps.Read, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:   work.At("/workspace"),
				SessionName: "session-id",
				TmpDir:      "/state/farm/session",
				HomeDir:     "/state/home",
				CurrentCaps: test.currentCaps,
				ExtraPaths:  shell.Paths{},
			})

			if want := "The bash tool is " + formatShellAccess(test.granted); !strings.Contains(got, want) {
				t.Errorf("expected %q in %q", want, got)
			}

			if unwanted := "The bash tool is " + formatShellAccess(!test.granted); strings.Contains(got, unwanted) {
				t.Errorf("expected no %q in %q", unwanted, got)
			}
		})
	}
}

func TestAWaivedSandboxIsDisclosedRatherThanImplied(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read | caps.Shell,
		Yolo:        true,
	})

	for _, want := range []string{
		"# No Sandbox",
		"the bash tool has no sandbox",
		"There is no network sandbox: everything runs on the host network",
		"/tmp is the machine's own",
		"Your persistent, always-writable scratch space is /state/farm/session",
		"The bash tool is granted, and runs unconfined",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}

	for _, unwanted := range []string{
		"only the sandbox's private loopback network",
		"external networks are unreachable",
		"On the user's machine it is /state/farm/session",
	} {
		if strings.Contains(got, unwanted) {
			t.Errorf("environment context still claims %q: %q", unwanted, got)
		}
	}
}

func TestASandboxedSessionIsNeverToldThereIsNoSandbox(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read | caps.Shell,
	})

	for _, unwanted := range []string{"# No Sandbox", "unconfined", "--yolo"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("environment context contains %q: %q", unwanted, got)
		}
	}
}

func TestAToolThatIsNotOfferedIsNeverMentioned(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:              work.At("/workspace"),
		SessionName:            "session-id",
		TmpDir:                 "/tmp/x",
		HomeDir:                "/state/home",
		CurrentCaps:            caps.Read | caps.Shell | caps.Network | caps.Lookup,
		ExtraPaths:             shell.Paths{Exec: []string{"/commands"}},
		OfferedTools:           []string{"read", "ls", "grep"},
		BackgroundShellGranted: true,
	})

	for _, unwanted := range []string{
		"# Network",
		"bash",
		"lookup tool",
		"fetch tool",
		"background=true",
		"The shell may execute files",
		"git clone --shared",
	} {
		if strings.Contains(got, unwanted) {
			t.Errorf("environment context mentions %q with no such tool offered: %q", unwanted, got)
		}
	}
}

func TestASessionWithNoShellIsNeverToldWhatItsShellCouldDo(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:    work.At("/workspace"),
		SessionName:  "session-id",
		TmpDir:       "/tmp/x",
		HomeDir:      "/state/home",
		CurrentCaps:  caps.Read | caps.Shell,
		OfferedTools: []string{"read", "ls", "grep"},
		Yolo:         true,
	})

	for _, unwanted := range []string{"# No Sandbox", "bash", "--yolo"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("environment context mentions %q with no shell offered: %q", unwanted, got)
		}
	}
}

func TestAnOfferedToolIsStillMentioned(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:              work.At("/workspace"),
		SessionName:            "session-id",
		TmpDir:                 "/tmp/x",
		HomeDir:                "/state/home",
		CurrentCaps:            caps.Read | caps.Shell,
		ExtraPaths:             shell.Paths{Exec: []string{"/commands"}},
		OfferedTools:           []string{"read", "bash"},
		BackgroundShellGranted: true,
	})

	for _, want := range []string{
		"# Network",
		"The bash tool is granted",
		"A service started by a background bash call keeps running and stays reachable on 127.0.0.1",
		"Configured executable path /commands is read-only to path tools, and the shell can execute files at or under it.",
		"cp -r <workspace> <destination>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}

	for _, unwanted := range []string{"lookup tool", "fetch tool"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("environment context mentions %q with no such tool offered: %q", unwanted, got)
		}
	}
}

func TestARepositoryWorkspaceReportsItsGitDirectory(t *testing.T) {
	workspace := systemWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspace.GetDir(), ".git"), 0o700); err != nil {
		t.Fatal(err)
	}

	got := formatEnvironmentContext(Config{
		Workspace:   workspace,
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
	})

	want := "Its .git directory (" + filepath.Join(workspace.GetDir(), ".git") + ") is read-only"
	if !strings.Contains(got, want) {
		t.Errorf("environment context does not contain %q: %q", want, got)
	}
	if unwanted := "not a git repository"; strings.Contains(got, unwanted) {
		t.Errorf("environment context contains %q for a repository: %q", unwanted, got)
	}
}

func TestAWorkspaceWithNoRepositorySaysSoInsteadOfNamingAGitDirectory(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   systemWorkspace(t),
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read | caps.Git,
	})

	want := "The workspace is not a git repository"
	if !strings.Contains(got, want) {
		t.Errorf("environment context does not contain %q: %q", want, got)
	}
	if unwanted := "Its .git directory"; strings.Contains(got, unwanted) {
		t.Errorf("environment context names %q with no repository: %q", unwanted, got)
	}
}

func TestAReadOnlyPathHoldingTheScratchReportsTheScratchAsWritable(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "tame-impala",
		TmpDir:      "/state/farm/tame-impala",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read,
		ExtraPaths:  shell.Paths{Read: []string{"/state/farm", "/state/sessions"}},
	})

	for _, want := range []string{
		"Configured path /state/farm is read-only, apart from your writable scratch space at " +
			"/state/farm/tame-impala.",
		"Configured path /state/sessions is read-only.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}
}

func TestTheShellReportsWhereItMayExecuteFiles(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:    work.At("/workspace"),
		SessionName:  "session-id",
		TmpDir:       "/state/farm/session",
		HomeDir:      "/state/home",
		CurrentCaps:  caps.Read | caps.Shell,
		OfferedTools: []string{"bash"},
	})

	want := "The shell can execute files under system directories, PATH directories, " +
		"the workspace, HOME, and /tmp."
	if !strings.Contains(got, want) {
		t.Errorf("environment context does not contain %q: %q", want, got)
	}
}

func TestTheShellAndPathToolsReportSystemReadAccess(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:    work.At("/workspace"),
		SessionName:  "session-id",
		TmpDir:       "/state/farm/session",
		HomeDir:      "/state/home",
		CurrentCaps:  caps.Read | caps.Shell,
		OfferedTools: []string{"bash"},
	})

	for _, want := range []string{
		"Path tools can access only the workspace, private home, /tmp, and read-only system and PATH directories.",
		"The shell has the same read access, plus the private process, terminal, resolver, and language-package cache files that commands need.",
		"The shell has the same write access, plus runtime devices.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}
}

func TestAnUnconfinedShellDoesNotReportWhereItMayRead(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:    work.At("/workspace"),
		SessionName:  "session-id",
		TmpDir:       "/state/farm/session",
		HomeDir:      "/state/home",
		CurrentCaps:  caps.Read | caps.Shell,
		OfferedTools: []string{"bash"},
		Yolo:         true,
	})

	if unwanted := "private process, terminal, resolver, and language-package cache files"; strings.Contains(got, unwanted) {
		t.Errorf("environment context mentions %q with no sandbox: %q", unwanted, got)
	}
	if want := "With --yolo the shell is unconfined; path tools stay limited to the paths above."; !strings.Contains(got, want) {
		t.Errorf("environment context does not contain %q: %q", want, got)
	}
}

func TestYoloDoesNotReportDeniedPaths(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:    work.At("/workspace"),
		SessionName:  "session-id",
		TmpDir:       "/state/farm/session",
		HomeDir:      "/state/home",
		CurrentCaps:  caps.Read | caps.Shell,
		ExtraPaths:   shell.Paths{Deny: []string{"/workspace/.env"}},
		OfferedTools: []string{"bash"},
		Yolo:         true,
	})

	for _, unwanted := range []string{".env", "denied path"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("environment context mentions %q under yolo: %q", unwanted, got)
		}
	}
}

func TestAnUnconfinedShellSaysWhatItLeavesBehindAndHowWorkOutlivesACall(t *testing.T) {
	for _, isBackgroundShellGranted := range []bool{false, true} {
		got := formatEnvironmentContext(Config{
			Workspace:              work.At("/workspace"),
			SessionName:            "session-id",
			TmpDir:                 "/state/farm/session",
			HomeDir:                "/state/home",
			CurrentCaps:            caps.Read | caps.Shell,
			OfferedTools:           []string{"bash"},
			BackgroundShellGranted: isBackgroundShellGranted,
			Yolo:                   true,
		})

		const leftBehind = "- A process that a bash call leaves running in its process group dies when the call ends"
		if !strings.Contains(got, leftBehind) {
			t.Errorf("background shell granted %v: environment context does not contain %q: %q", isBackgroundShellGranted, leftBehind, got)
		}
		const survival = "set background=true for anything that must outlive the call"
		if strings.Contains(got, survival) != isBackgroundShellGranted {
			t.Errorf("background shell granted %v: got %q", isBackgroundShellGranted, got)
		}
	}
}

func TestAnUnconfinedShellReportsNoExecutableDirectories(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:    work.At("/workspace"),
		SessionName:  "session-id",
		TmpDir:       "/state/farm/session",
		HomeDir:      "/state/home",
		CurrentCaps:  caps.Read | caps.Shell,
		ExtraPaths:   shell.Paths{Exec: []string{"/commands"}},
		OfferedTools: []string{"bash"},
		Yolo:         true,
	})

	if unwanted := "may execute files"; strings.Contains(got, unwanted) {
		t.Errorf("environment context mentions %q with no sandbox: %q", unwanted, got)
	}
}

func TestTheEnvironmentDisclosesThatABashCallTakesItsProcessesWithIt(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:              work.At("/workspace"),
		SessionName:            "session-id",
		TmpDir:                 "/state/farm/session",
		HomeDir:                "/state/home",
		CurrentCaps:            caps.Read | caps.Shell,
		OfferedTools:           []string{"bash"},
		BackgroundShellGranted: true,
	})

	want := "A process that a bash call leaves running dies when the call ends; set background=true " +
		"for anything that must outlive the call"
	if !strings.Contains(got, want) {
		t.Errorf("environment context does not contain %q: %q", want, got)
	}
}

func TestTheReadOnlyWorkspaceWorkflowHasItsOwnSection(t *testing.T) {
	workspace := systemWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspace.GetDir(), ".git"), 0o700); err != nil {
		t.Fatal(err)
	}

	got := formatEnvironmentContext(Config{
		Workspace:              workspace,
		SessionName:            "session-id",
		TmpDir:                 "/state/farm/session",
		HomeDir:                "/state/home",
		CurrentCaps:            caps.Read | caps.Shell,
		OfferedTools:           []string{"bash"},
		BackgroundShellGranted: true,
		HasInotifywait:         true,
	})

	for _, rule := range []string{
		"no workflow below covers it",
		"A later message reports each change and overrides this prompt.",
		"# Read-only Workspaces",
		"While the workspace is read-write, edit it directly; do not use this workflow",
		"While the workspace is read-only, use this workflow to change it; do not ask for write access",
		"git clone --shared <workspace> <destination>",
		"git -C <workspace> diff --binary HEAD",
		"Do the work and run its checks in the scratch copy",
		"Check if a standalone patch is already applied",
		"Write workspace-relative *.patch files under /tmp",
		"Check a series in a scratch copy",
		"last-to-first",
		"hand off only the rest",
		"fresh scratch copy",
		"first-to-last",
		"Start the watcher from \"Waiting for the User\" before the handoff",
		"stop it once the reverse-apply check passes",
		"git -C <workspace> apply --check <patch>",
	} {
		if !strings.Contains(got, rule) {
			t.Errorf("read-only workspace workflow does not contain %q: %q", rule, got)
		}
	}
	for _, unwanted := range []string{"cp -r", "git -C <destination> init", "\t"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("read-only workspace workflow for a repository contains %q: %q", unwanted, got)
		}
	}

	state := strings.Index(got, "# State")
	workflow := strings.Index(got, "# Read-only Workspaces")
	if state == -1 || workflow <= state {
		t.Errorf("read-only workspace workflow is not its own section after state: %q", got)
	}
	watcher := strings.Index(got, "Start the watcher from")
	handoff := strings.Index(got, "Tell the user to apply it")
	if watcher == -1 || handoff <= watcher {
		t.Errorf("read-only workspace workflow does not start its watcher before handoff: %q", got)
	}
}

func TestWaitingForTheUserFollowsWatcherAvailability(t *testing.T) {
	for name, testCase := range map[string]struct {
		isBackgroundShellGranted bool
		hasInotifywait           bool
		expected                 bool
	}{
		"available":           {isBackgroundShellGranted: true, hasInotifywait: true, expected: true},
		"no background shell": {isBackgroundShellGranted: false, hasInotifywait: true, expected: false},
		"no inotifywait":      {isBackgroundShellGranted: true, hasInotifywait: false, expected: false},
	} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:              work.At("/workspace"),
				SessionName:            "session-id",
				TmpDir:                 "/state/farm/session",
				HomeDir:                "/state/home",
				CurrentCaps:            caps.Read | caps.Shell,
				OfferedTools:           []string{"bash"},
				BackgroundShellGranted: testCase.isBackgroundShellGranted,
				HasInotifywait:         testCase.hasInotifywait,
			})

			for _, rule := range []string{
				"# Waiting for the User",
				"When the user's next step changes files, run this with background=true and respawn=true before ending your turn",
				"`inotifywait --recursive --exclude '(^|/)\\.git(/|$)' -e close_write,moved_to,create,delete <dir>; sleep 2`",
				"<dir> is the workspace, or the directory the step changes",
				"it cannot be a path awaiting /grant",
				"End the turn once it shows \"Watches established\"; each change then wakes you",
				"Stop it when you no longer need it",
			} {
				present := strings.Contains(got, rule)
				if present != testCase.expected {
					t.Errorf("waiting rule presence is %t, want %t: %q", present, testCase.expected, got)
				}
			}
			patchWatcher := strings.Contains(got, "Start the watcher from")
			if patchWatcher != testCase.expected {
				t.Errorf("patch watcher presence is %t, want %t: %q", patchWatcher, testCase.expected, got)
			}
		})
	}
}

func TestTheEnvironmentOffersNoBackgroundCallWithoutTasks(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:    work.At("/workspace"),
		SessionName:  "session-id",
		TmpDir:       "/state/farm/session",
		HomeDir:      "/state/home",
		CurrentCaps:  caps.Read | caps.Shell,
		OfferedTools: []string{"bash"},
	})

	want := "A process that a bash call leaves running dies when the call ends"
	if !strings.Contains(got, want) {
		t.Errorf("environment context does not contain %q: %q", want, got)
	}
	if unwanted := "background=true"; strings.Contains(got, unwanted) {
		t.Errorf("environment context offers %q with no such tool: %q", unwanted, got)
	}
}

func TestEveryConfiguredPathKindHasItsFileToolAccessDocumented(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	homePath := filepath.Join(userHome, ".config", "git", "ignore")
	outsideHomePath := filepath.Join(t.TempDir(), "git", "ignore")
	got := formatEnvironmentContext(Config{
		Workspace:   work.At("/workspace"),
		SessionName: "session-id",
		TmpDir:      "/state/farm/session",
		HomeDir:     "/state/home",
		CurrentCaps: caps.Read | caps.Shell,
		ExtraPaths: shell.Paths{
			Exec: []string{"/commands"},
			Path: []string{"/toolbox/bin"},
			Home: []string{homePath, outsideHomePath},
		},
	})

	for _, want := range []string{
		"Configured executable path /commands is read-only to path tools, and the shell can execute files at or under it.",
		"Configured PATH directory /toolbox/bin is read-only to path tools, and the shell can execute files at or under it.",
		"Configured home path " + homePath + " is read-only and appears at HOME/.config/git/ignore.",
		"Configured home path " + outsideHomePath + " is read-only to path tools; it is outside the user's home, so it is not in private HOME.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("environment context does not contain %q: %q", want, got)
		}
	}
}

func TestABackgroundServiceIsReachableOnLoopbackInTheSandbox(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:              work.At("/workspace"),
		SessionName:            "session-id",
		TmpDir:                 "/state/farm/session",
		HomeDir:                "/state/home",
		CurrentCaps:            caps.Read | caps.Shell | caps.Network,
		OfferedTools:           []string{"bash"},
		BackgroundShellGranted: true,
	})

	if want := "A service started by a background bash call keeps running and stays reachable on 127.0.0.1"; !strings.Contains(got, want) {
		t.Errorf("environment context does not contain %q: %q", want, got)
	}
	if want := "The bash tool takes network=loopback (the default) or network=proxy"; !strings.Contains(got, want) {
		t.Errorf("environment context does not contain %q: %q", want, got)
	}
}

func TestTitlesFollowTheirTool(t *testing.T) {
	for name, test := range map[string]struct {
		offeredTools []string
		isWanted     bool
	}{
		"offered": {
			offeredTools: []string{"title"},
			isWanted:     true,
		},
		"not offered": {
			offeredTools: []string{"sysinfo"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:    work.At("/workspace"),
				SessionName:  "session-id",
				CurrentCaps:  caps.Read,
				OfferedTools: test.offeredTools,
			})

			for _, text := range []string{"# Titles", "title tool"} {
				isPresent := strings.Contains(got, text)
				if isPresent != test.isWanted {
					t.Errorf("environment context presence of %q is %t, want %t: %q", text, isPresent, test.isWanted, got)
				}
			}
		})
	}
}

func TestCommandsForTheUserAreOfferedAsBangBlocksOnlyWhenSomebodyCanTypeThem(t *testing.T) {
	for name, testCase := range map[string]struct {
		isInteractive bool
		handoff       string
	}{
		"interactive": {
			isInteractive: true,
			handoff:       "Tell the user to apply it with: /!GIT_CEILING_DIRECTORIES=/ git apply <user's path to patch>",
		},
		"non-interactive": {
			handoff: "Tell the user to apply it with: cd <workspace> && GIT_CEILING_DIRECTORIES=/ git apply <user's path to patch>",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:    work.At("/workspace"),
				SessionName:  "session-id",
				TmpDir:       "/state/farm/session",
				HomeDir:      "/state/home",
				CurrentCaps:  caps.Read | caps.Shell,
				OfferedTools: []string{"bash"},
				Conditions:   conditions.Conditions{Interactive: testCase.isInteractive},
			})

			for _, rule := range []string{
				"# Commands for the User",
				"in a fenced bash block whose first line starts with `/!`, for them to paste into their input",
				"`/!` applies to the entire pasted input, so prefer a readable multi-line command over joining it onto one line",
				"`/!` runs bash on the host in the workspace, so do not cd to it",
				"You receive the command, output, exit code, and interrupt/kill state",
				"no terminal and is killed at the configured `experimental.user_command_timeout` (10m by default)",
			} {
				if isPresent := strings.Contains(got, rule); isPresent != testCase.isInteractive {
					t.Errorf("rule %q presence is %t, want %t: %q", rule, isPresent, testCase.isInteractive, got)
				}
			}
			if !strings.Contains(got, testCase.handoff) {
				t.Errorf("system prompt does not contain %q: %q", testCase.handoff, got)
			}
		})
	}
}

func TestAWorkspaceWithNoRepositoryIsCopiedAndMadeOneBeforeTheWork(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:    systemWorkspace(t),
		SessionName:  "session-id",
		TmpDir:       "/state/farm/session",
		HomeDir:      "/state/home",
		CurrentCaps:  caps.Read | caps.Shell,
		OfferedTools: []string{"bash"},
	})

	for _, want := range []string{
		"Copy it into scratch: cp -r <workspace> <destination>",
		"Make the copy a repository: git -C <destination> init, then add and commit everything as the baseline",
		"commit with git -c user.name=oh -c user.email=oh@localhost commit",
		"git -C <workspace> apply --reverse --check <patch>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("read-only workspace workflow does not contain %q: %q", want, got)
		}
	}
	for _, unwanted := range []string{"git clone --shared", "diff --binary HEAD", "real repository"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("read-only workspace workflow without a repository contains %q: %q", unwanted, got)
		}
	}
}

func TestConfiguredPathsSayTheyAreShownWithSymlinksResolved(t *testing.T) {
	want := "The configured paths above show with symlinks resolved; a symlink to one has the same access."
	for name, testCase := range map[string]struct {
		paths    shell.Paths
		expected bool
	}{
		"read":      {paths: shell.Paths{Read: []string{"/reference"}}, expected: true},
		"write":     {paths: shell.Paths{Write: []string{"/output"}}, expected: true},
		"exec":      {paths: shell.Paths{Exec: []string{"/opt"}}, expected: true},
		"path":      {paths: shell.Paths{Path: []string{"/tools/bin"}}, expected: true},
		"home only": {paths: shell.Paths{Home: []string{"/home/user/.config/git/ignore"}}, expected: false},
		"none":      {expected: false},
	} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:   work.At("/workspace"),
				SessionName: "session-id",
				TmpDir:      "/state/farm/session",
				HomeDir:     "/state/home",
				CurrentCaps: caps.Read,
				ExtraPaths:  testCase.paths,
			})

			if isPresent := strings.Contains(got, want); isPresent != testCase.expected {
				t.Errorf("symlink note presence is %t, want %t: %q", isPresent, testCase.expected, got)
			}
		})
	}
}

func TestTheStateSaysWhetherTheSessionIsInteractive(t *testing.T) {
	for name, isInteractive := range map[string]bool{"interactive": true, "non-interactive": false} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:   work.At("/workspace"),
				SessionName: "session-id",
				TmpDir:      "/state/farm/session",
				HomeDir:     "/state/home",
				CurrentCaps: caps.Read,
				Conditions:  conditions.Conditions{Interactive: isInteractive},
			})

			want := "- " + conditions.FormatInteractionNotice(isInteractive)
			state := strings.Index(got, "# State")
			if state == -1 || !strings.Contains(got[state:], want) {
				t.Errorf("state does not contain %q: %q", want, got)
			}
		})
	}
}

func TestARefusedNetworkToolSaysHowItIsGranted(t *testing.T) {
	for name, testCase := range map[string]struct {
		currentCaps   caps.Set
		isInteractive bool
		wanted        []string
	}{
		"interactive": {
			currentCaps:   caps.Read,
			isInteractive: true,
			wanted: []string{
				"The lookup tool is refused; do not call it unless the user grants it with ctrl+x l",
				"The fetch tool is refused; do not call it unless the user grants network access with ctrl+x n",
			},
		},
		"non-interactive": {
			currentCaps: caps.Read,
			wanted: []string{
				"The lookup tool is refused; do not call it\n",
				"The fetch tool is refused; do not call it\n",
			},
		},
		"granted": {
			currentCaps:   caps.Read | caps.Lookup | caps.Network,
			isInteractive: true,
			wanted: []string{
				"The lookup tool is granted external network access\n",
				"The fetch tool is granted external network access\n",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:      work.At("/workspace"),
				SessionName:    "session-id",
				TmpDir:         "/state/farm/session",
				HomeDir:        "/state/home",
				CurrentCaps:    testCase.currentCaps,
				OfferedTools:   []string{"lookup", "fetch"},
				NetworkGranted: testCase.currentCaps.Has(caps.Network),
				Conditions:     conditions.Conditions{Interactive: testCase.isInteractive},
			})

			for _, want := range testCase.wanted {
				if !strings.Contains(got, want) {
					t.Errorf("environment context does not contain %q: %q", want, got)
				}
			}
		})
	}
}

func TestTheSubagentToolSaysWhetherItIsGrantedAndHow(t *testing.T) {
	for name, testCase := range map[string]struct {
		currentCaps   caps.Set
		offeredTools  []string
		isInteractive bool
		want          string
	}{
		"refused interactively": {
			currentCaps:   caps.Read,
			offeredTools:  []string{"subagent"},
			isInteractive: true,
			want:          "- The subagent tool is refused; do not call it unless the user grants subagents with ctrl+x s\n",
		},
		"refused headless": {
			currentCaps:  caps.Read,
			offeredTools: []string{"subagent"},
			want:         "- The subagent tool is refused; do not call it\n",
		},
		"granted": {
			currentCaps:   caps.Read | caps.Subagents,
			offeredTools:  []string{"subagent"},
			isInteractive: true,
			want:          "- The subagent tool is available\n",
		},
		"not offered": {
			currentCaps:   caps.Read | caps.Subagents,
			offeredTools:  []string{"read"},
			isInteractive: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:    work.At("/workspace"),
				SessionName:  "session-id",
				TmpDir:       "/state/farm/session",
				HomeDir:      "/state/home",
				CurrentCaps:  testCase.currentCaps,
				OfferedTools: testCase.offeredTools,
				Conditions:   conditions.Conditions{Interactive: testCase.isInteractive},
			})

			state := strings.Index(got, "# State")
			if testCase.want == "" {
				if strings.Contains(got, "subagent tool") {
					t.Errorf("environment context mentions a subagent tool nobody offered: %q", got)
				}
				return
			}
			if state == -1 || !strings.Contains(got[state:], testCase.want) {
				t.Errorf("state does not contain %q: %q", testCase.want, got)
			}
		})
	}
}

func TestTheShellIsToldItCanReadAndRunASharedSkill(t *testing.T) {
	globalDirectory := t.TempDir()
	skillDirectory := filepath.Join(globalDirectory, "pdf")
	if err := os.MkdirAll(skillDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: pdf\ndescription: Work with PDFs.\n---\nBody"
	if err := os.WriteFile(filepath.Join(skillDirectory, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	globalSkills, err := skill.Discover(t.TempDir(), []string{globalDirectory}, nil)
	if err != nil {
		t.Fatal(err)
	}

	want := "The shell can read and execute files in every skill directory listed under Skills."
	for name, testCase := range map[string]struct {
		skills       []skill.Skill
		offeredTools []string
		isYolo       bool
		expected     bool
	}{
		"confined shell":   {skills: globalSkills, offeredTools: []string{"bash"}, expected: true},
		"no global skills": {offeredTools: []string{"bash"}, expected: false},
		"no shell":         {skills: globalSkills, offeredTools: []string{"read"}, expected: false},
		"unconfined shell": {skills: globalSkills, offeredTools: []string{"bash"}, isYolo: true, expected: false},
	} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:    work.At("/workspace"),
				SessionName:  "session-id",
				TmpDir:       "/state/farm/session",
				HomeDir:      "/state/home",
				CurrentCaps:  caps.Read | caps.Shell,
				OfferedTools: testCase.offeredTools,
				Skills:       testCase.skills,
				Yolo:         testCase.isYolo,
			})

			if isPresent := strings.Contains(got, want); isPresent != testCase.expected {
				t.Errorf("shared skill rule presence is %t, want %t: %q", isPresent, testCase.expected, got)
			}
		})
	}
}

func TestAWorkspaceInsideARepositoryIsKeptFromIt(t *testing.T) {
	repository := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repository, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	workspaceDirectory := filepath.Join(repository, "config", "kitty")
	if err := os.MkdirAll(workspaceDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	ceiling := "GIT_CEILING_DIRECTORIES=" + filepath.Join(repository, "config") + " "

	for name, isInteractive := range map[string]bool{"interactive": true, "non-interactive": false} {
		t.Run(name, func(t *testing.T) {
			got := formatEnvironmentContext(Config{
				Workspace:    work.At(workspaceDirectory),
				SessionName:  "session-id",
				TmpDir:       "/state/farm/session",
				HomeDir:      "/state/home",
				CurrentCaps:  caps.Read | caps.Shell,
				OfferedTools: []string{"bash"},
				Conditions:   conditions.Conditions{Interactive: isInteractive},
			})

			handoff := "cd <workspace> && " + ceiling + "git apply <user's path to patch>"
			if isInteractive {
				handoff = "/!" + ceiling + "git apply <user's path to patch>"
			}
			for _, want := range []string{
				"A repository above the workspace makes git apply skip its paths and still succeed",
				"Check if a standalone patch is already applied: " + ceiling + "git -C <workspace> apply --reverse --check <patch>",
				"Verify a standalone patch applies: " + ceiling + "git -C <workspace> apply --check <patch>",
				"Tell the user to apply it with: " + handoff,
			} {
				if !strings.Contains(got, want) {
					t.Errorf("read-only workspace workflow does not contain %q: %q", want, got)
				}
			}
		})
	}
}

func TestARepositoryWorkspaceAppliesWithoutACeiling(t *testing.T) {
	workspace := systemWorkspace(t)
	if err := os.MkdirAll(filepath.Join(workspace.GetDir(), ".git"), 0o700); err != nil {
		t.Fatal(err)
	}

	got := formatEnvironmentContext(Config{
		Workspace:    workspace,
		SessionName:  "session-id",
		TmpDir:       "/state/farm/session",
		HomeDir:      "/state/home",
		CurrentCaps:  caps.Read | caps.Shell,
		OfferedTools: []string{"bash"},
		Conditions:   conditions.Conditions{Interactive: true},
	})

	if strings.Contains(got, "GIT_CEILING_DIRECTORIES") {
		t.Errorf("a repository workspace is kept from a repository above it: %q", got)
	}
	if want := "Tell the user to apply it with: /!git apply <user's path to patch>"; !strings.Contains(got, want) {
		t.Errorf("environment context does not contain %q: %q", want, got)
	}
}

func TestATaskEnabledPromptDescribesTheSupervisedCall(t *testing.T) {
	got := formatEnvironmentContext(Config{
		Workspace:    work.At("/workspace"),
		SessionName:  "session-id",
		TmpDir:       "/state/farm/session",
		HomeDir:      "/state/home",
		OfferedTools: []string{"bash", "task"},
		CurrentCaps:  caps.Read | caps.Shell,
		TasksGranted: true,
	})
	if !strings.Contains(got, "background tool call keeps running after its receipt returns") ||
		!strings.Contains(got, "use the task tool") {
		t.Errorf("new-session prompt describes unavailable work: %q", got)
	}
}
