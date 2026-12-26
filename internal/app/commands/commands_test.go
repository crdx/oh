package commands

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/dispatch"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/snippets"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

type commandTestContext struct {
	events             []agent.Event
	notice             string
	continuationIndent int
	hasOwnStyle        bool
	isListing          bool
	success            string
	paintedOver        []string
	dialog             *document.Content
	view               overlay.Content
}

func newCommandTestContext(t *testing.T) *commandTestContext {
	t.Helper()

	context := &commandTestContext{}
	t.Cleanup(func() {
		for _, text := range context.paintedOver {
			t.Errorf("a status notice would paint its colour over styled text %q", strutil.ShowEscapes(text))
		}
	})
	return context
}

func (self *commandTestContext) Emit(event agent.Event) { self.events = append(self.events, event) }
func (self *commandTestContext) Send(string)            {}

func (self *commandTestContext) OpenDialog(content overlay.Content) {
	self.view = content
	self.hasOwnStyle = true
	dialog, isDocument := content.(*document.View)
	if !isDocument {
		self.notice = drawListing(content)
		return
	}
	data := dialog.GetContent()
	self.dialog = &data
	self.notice = strings.Join(data.RenderRows(0), "\n")
	self.isListing = true
}

const listingColumns, listingLines = 40, 50

func drawListing(content overlay.Content) string {
	var rows []string
	for _, row := range content.Draw(listingColumns, listingLines) {
		if strings.TrimSpace(style.Strip(row)) == "" {
			row = ""
		}
		rows = append(rows, row)
	}
	return strings.TrimRight(strings.Join(rows, "\n"), "\n")
}

func (self *commandTestContext) ShowNotice(text string) {
	self.showStatus(text)
}

func (self *commandTestContext) ShowNoticeIndented(text string, continuationIndent int) {
	self.showStatus(text)
	self.continuationIndent = continuationIndent
}

func (self *commandTestContext) ShowNoticeListing(text string) {
	self.showStatus(text)
	self.isListing = true
}

func (self *commandTestContext) ShowPlainNotice(text string) {
	self.notice = text
	self.hasOwnStyle = true
}

func (self *commandTestContext) ShowPlainNoticeIndented(text string, continuationIndent int) {
	self.notice = text
	self.continuationIndent = continuationIndent
	self.hasOwnStyle = true
}

func (self *commandTestContext) ShowPlainNoticeListing(text string) {
	self.notice = text
	self.hasOwnStyle = true
	self.isListing = true
}

func (self *commandTestContext) ShowSuccess(text string) {
	self.recordPaintedOver(text)
	self.success = text
}

func (self *commandTestContext) showStatus(text string) {
	self.recordPaintedOver(text)
	self.notice = text
}

func (self *commandTestContext) recordPaintedOver(text string) {
	if strings.Contains(text, "\x1b") {
		self.paintedOver = append(self.paintedOver, text)
	}
}

func newCommandRegistry(t *testing.T, environment commandEnvironment) slash.Registry {
	t.Helper()

	set, err := buildCommands(environment)
	if err != nil {
		t.Fatal(err)
	}
	return commandRegistry(t, set)
}

func newCommandRegistryWithSnippets(
	t *testing.T,
	environment commandEnvironment,
	configuredSnippets map[string]snippets.Definition,
) slash.Registry {
	t.Helper()

	snippetSet, err := snippets.New(configuredSnippets)
	if err != nil {
		t.Fatal(err)
	}
	systemSet, err := buildCommands(environment)
	if err != nil {
		t.Fatal(err)
	}
	return commandRegistry(t, systemSet, snippetSet)
}

func commandRegistry(t *testing.T, sets ...slash.CommandSet) slash.Registry {
	t.Helper()

	registry, err := slash.NewRegistry(sets...)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestCommandsRunWithoutStoppingTheUmwelt(t *testing.T) {
	const systemPrompt = "# Instructions\n\n\tKeep **this** line.\n"
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	configDirectory := filepath.Join(configHome, "org.crdx", "oh")
	configPath := filepath.Join(configDirectory, "config.toml")
	globalContextPath := filepath.Join(configDirectory, "SYSTEM.md")
	workspaceDirectory := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspaceDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	projectContextPath := filepath.Join(workspaceDirectory, "AGENTS.md")
	if err := os.WriteFile(projectContextPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	scratchDirectory := filepath.Join(t.TempDir(), "scratch")
	homeDirectory := filepath.Join(t.TempDir(), "home")
	skillDirectories := []string{
		filepath.Join(configDirectory, "skills"),
		filepath.Join(t.TempDir(), "shared-skills"),
		filepath.Join(t.TempDir(), "skills-that-were-moved"),
	}
	for _, directory := range skillDirectories[:2] {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	snippetsDirectory := filepath.Join(configDirectory, "snippets")
	if err := os.Mkdir(snippetsDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	sessionDirectory := filepath.Join(t.TempDir(), "sessions", "tame-impala")
	if err := os.MkdirAll(sessionDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionDirectory, sessionJournalName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	chatContents := "# Chat\n\nA useful answer.\n"
	if err := os.WriteFile(filepath.Join(sessionDirectory, sessionTranscriptName), []byte(chatContents), 0o600); err != nil {
		t.Fatal(err)
	}
	var actions []string
	commands := newCommandRegistry(t, commandEnvironment{
		configDir:         configDirectory,
		configPath:        configPath,
		globalContextPath: globalContextPath,
		workspace:         work.At(workspaceDirectory),
		scratchDir:        scratchDirectory,
		homeDir:           homeDirectory,
		skillDirs:         skillDirectories,
		session: commandSession{
			name:           "tame-impala",
			id:             "session-id",
			directory:      sessionDirectory,
			isPersisted:    func() bool { return true },
			getLastMessage: func() (string, bool) { return "The latest answer.", true },
		},
		openEditor: func(paths []string) error {
			actions = append(actions, "edit:"+strings.Join(paths, ","))
			return nil
		},
		openTarget: func(paths []string) error {
			actions = append(actions, "open:"+strings.Join(paths, ","))
			return nil
		},
		copyText: func(values []string) error {
			actions = append(actions, "copy:"+strings.Join(values, ","))
			return nil
		},
		getContextSources: func() ContextSources { return ContextSources{SystemPrompt: systemPrompt} },
		startSession: func(start SessionStart) error {
			action := "new:" + start.ModelGlob
			if start.SourceSessionName != "" {
				action = "fork:" + start.SourceSessionName + ":" + start.ModelGlob
			}
			if start.CapFlags != "" {
				action += ":caps=" + start.CapFlags
			}
			if len(start.Tools) > 0 {
				action += ":tools=" + strings.Join(start.Tools, ",")
			}
			if start.IsYolo {
				action += ":yolo"
			}
			actions = append(actions, action)
			return nil
		},
	})

	tests := map[string]string{
		"/conf":                     "edit:" + strings.Join([]string{configDirectory, configPath}, ","),
		"/edit config-file":         "edit:" + configPath,
		"/edit system-file":         "edit:" + globalContextPath,
		"/open system-file":         "open:" + globalContextPath,
		"/edit workspace-dir":       "edit:" + workspaceDirectory,
		"/edit skills-dir":          "edit:" + strings.Join(skillDirectories[:2], ","),
		"/edit snippets-dir":        "edit:" + snippetsDirectory,
		"/open skills-dir":          "open:" + strings.Join(skillDirectories[:2], ","),
		"/open snippets-dir":        "open:" + snippetsDirectory,
		"/new":                      "new:",
		"/fork":                     "fork:tame-impala:",
		"/new sonnet":               "new:sonnet",
		"/fork sonnet":              "fork:tame-impala:sonnet",
		"/fork sonnet --yolo":       "fork:tame-impala:sonnet:yolo",
		"/new -m sonnet":            "new:sonnet",
		"/new --model sonnet":       "new:sonnet",
		"/new -c rxw --yolo":        "new::caps=rxw:yolo",
		"/new -t read --tool grep":  "new::tools=read,grep",
		"/fork -m sonnet --yolo":    "fork:tame-impala:sonnet:yolo",
		"/fork --caps l -m sonnet":  "fork:tame-impala:sonnet:caps=l",
		"/new --from able-dolphin":  "fork:able-dolphin:",
		"/fork --from able-dolphin": "fork:able-dolphin:",
		"/fork --from able-dolphin -m sonnet --yolo": "fork:able-dolphin:sonnet:yolo",
		"/open config-dir":                           "open:" + configDirectory,
		"/open workspace-dir":                        "open:" + workspaceDirectory,
		"/open scratch-dir":                          "open:" + scratchDirectory,
		"/open home-dir":                             "open:" + homeDirectory,
		"/open session-dir":                          "open:" + sessionDirectory,
		"/copy last-message":                         "copy:The latest answer.",
		"/copy session-chat":                         "copy:" + chatContents,
		"/copy system-prompt":                        "copy:" + systemPrompt,
		"/copy system-file":                          "copy:" + globalContextPath,
		"/copy session-name":                         "copy:tame-impala",
		"/copy session-id":                           "copy:session-id",
		"/copy session-dir":                          "copy:" + sessionDirectory,
		"/copy config-file":                          "copy:" + configPath,
		"/copy skills-dir":                           "copy:" + strings.Join(skillDirectories[:2], ","),
		"/copy snippets-dir":                         "copy:" + snippetsDirectory,
		"/open session-log-file":                     "open:" + filepath.Join(sessionDirectory, sessionJournalName),
		"/edit session-log-file":                     "edit:" + filepath.Join(sessionDirectory, sessionJournalName),
		"/open session-chat-file":                    "open:" + filepath.Join(sessionDirectory, sessionTranscriptName),
		"/edit session-chat-file":                    "edit:" + filepath.Join(sessionDirectory, sessionTranscriptName),
		"/edit agents-file":                          "edit:" + projectContextPath,
		"/open agents-file":                          "open:" + projectContextPath,
		"/copy agents-file":                          "copy:" + projectContextPath,
	}

	wantConfirmations := map[string]string{
		"/copy last-message":  fmt.Sprintf(tr.CopiedTarget, "last message"),
		"/copy session-chat":  fmt.Sprintf(tr.CopiedTarget, "session chat"),
		"/copy system-prompt": fmt.Sprintf(tr.CopiedTarget, "system prompt"),
		"/copy system-file":   fmt.Sprintf(tr.CopiedTargetValues, "system file", globalContextPath),
		"/copy session-name":  fmt.Sprintf(tr.CopiedTargetValues, "session name", "tame-impala"),
		"/copy session-id":    fmt.Sprintf(tr.CopiedTargetValues, "session id", "session-id"),
		"/copy session-dir":   fmt.Sprintf(tr.CopiedTargetValues, "session dir", sessionDirectory),
		"/copy config-file":   fmt.Sprintf(tr.CopiedTargetValues, "config file", configPath),
		"/copy skills-dir":    fmt.Sprintf(tr.CopiedTargetValues, "skills dir", strings.Join(skillDirectories[:2], ", ")),
		"/copy snippets-dir":  fmt.Sprintf(tr.CopiedTargetValues, "snippets dir", snippetsDirectory),
		"/copy agents-file":   fmt.Sprintf(tr.CopiedTargetValues, "agents file", projectContextPath),
	}

	for input, wantAction := range tests {
		t.Run(input, func(t *testing.T) {
			actions = nil
			invocation, found := commands.Find(input)
			if !found {
				t.Fatal("expected command to be found")
			}
			context := newCommandTestContext(t)
			if err := invocation.Command.Run(context, invocation.Arguments); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(actions, []string{wantAction}) {
				t.Errorf("got actions %v, want %q", actions, wantAction)
			}
			wantSuccess := wantConfirmations[input]
			if context.success != wantSuccess {
				t.Errorf("got success %q, want %q", context.success, wantSuccess)
			}
		})
	}

	if _, err := os.Stat(configDirectory); err != nil {
		t.Errorf("config directory was not prepared: %v", err)
	}
}

func TestSnippetsDirectoryTargetRequiresAnExistingDirectory(t *testing.T) {
	configDirectory := t.TempDir()
	if _, exists := buildLocationTargets(commandEnvironment{configDir: configDirectory})["snippets-dir"]; exists {
		t.Error("found snippets-dir before the directory existed")
	}
	if err := os.Mkdir(filepath.Join(configDirectory, "snippets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, exists := buildLocationTargets(commandEnvironment{configDir: configDirectory})["snippets-dir"]; !exists {
		t.Error("snippets-dir was absent after the directory was created")
	}
}

func TestConfCreatesTheConfigDirWithoutCreatingTheGlobalContextFile(t *testing.T) {
	configDirectory := filepath.Join(t.TempDir(), "org.crdx", "oh")
	configPath := filepath.Join(configDirectory, "config.toml")
	globalContextPath := filepath.Join(configDirectory, "SYSTEM.md")
	var opened []string
	commands := newCommandRegistry(t, commandEnvironment{
		configDir:         configDirectory,
		configPath:        configPath,
		globalContextPath: globalContextPath,
		openEditor: func(paths []string) error {
			opened = paths
			return nil
		},
	})

	invocation, found := commands.Find("/conf")
	if !found {
		t.Fatal("expected /conf to be registered")
	}
	if err := invocation.Command.Run(nil, invocation.Arguments); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Stat(configDirectory); err != nil || !info.IsDir() {
		t.Errorf("config directory was not created: %v", err)
	}
	if _, err := os.Stat(globalContextPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("SYSTEM.md was created: %v", err)
	}
	want := []string{configDirectory, configPath}
	if !slices.Equal(opened, want) {
		t.Errorf("got %v, want %v", opened, want)
	}
}

func TestConfIncludesAnExistingGlobalContextFile(t *testing.T) {
	configDirectory := t.TempDir()
	configPath := filepath.Join(configDirectory, "config.toml")
	globalContextPath := filepath.Join(configDirectory, "SYSTEM.md")
	if err := os.WriteFile(globalContextPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	var opened []string
	commands := newCommandRegistry(t, commandEnvironment{
		configDir:         configDirectory,
		configPath:        configPath,
		globalContextPath: globalContextPath,
		openEditor: func(paths []string) error {
			opened = paths
			return nil
		},
	})

	invocation, found := commands.Find("/conf")
	if !found {
		t.Fatal("expected /conf to be registered")
	}
	if err := invocation.Command.Run(nil, invocation.Arguments); err != nil {
		t.Fatal(err)
	}

	want := []string{configDirectory, globalContextPath, configPath}
	if !slices.Equal(opened, want) {
		t.Errorf("got %v, want %v", opened, want)
	}
}

func TestContextReplacesPromptAndTakesNoArguments(t *testing.T) {
	commands := newCommandRegistry(t, fixtureEnvironment(t))
	if _, found := commands.Find("/prompt"); found {
		t.Fatal("/prompt is still registered")
	}
	invocation, found := commands.Find("/ctx now")
	if !found {
		t.Fatal("expected /ctx to be registered")
	}
	if err := invocation.Command.Run(newCommandTestContext(t), invocation.Arguments); !slash.IsUsageError(err) {
		t.Errorf("got %v, want a usage error", err)
	}
}

func TestForkRequiresAPersistedSession(t *testing.T) {
	isPersisted := false
	didStartRun := false
	commands := newCommandRegistry(t, commandEnvironment{
		session: commandSession{
			name:        "tame-impala",
			isPersisted: func() bool { return isPersisted },
		},
		startSession: func(SessionStart) error {
			didStartRun = true
			return nil
		},
	})

	result, failure := dispatch.Handle(commands, dispatch.Actions{}, "/fork")
	if result != dispatch.Rejected {
		t.Fatalf("expected the command to be refused, got result %d", result)
	}
	want := "/fork: Session does not exist yet (prepend a space to send)"
	if failure != want {
		t.Errorf("got %q, want %q", failure, want)
	}
	if didStartRun {
		t.Error("fork started before the session was stored")
	}

	isPersisted = true
	result, failure = dispatch.Handle(commands, dispatch.Actions{}, "/fork")
	if result != dispatch.Handled || failure != "" {
		t.Errorf("stored session got result %d and failure %q", result, failure)
	}
	if !didStartRun {
		t.Error("fork did not start after the session was stored")
	}
}

func TestCommandsRejectUnknownOrExtraTargets(t *testing.T) {
	commands := newCommandRegistry(t, commandEnvironment{
		session: commandSession{isPersisted: func() bool { return true }},
	})

	for _, input := range []string{
		"/edit config-file extra",
		"/conf extra",
		"/edit unknown",
		"/help extra",
		"/info extra",
		"/new one two",
		"/new sonnet -m opus",
		"/fork one two",
		"/new -m",
		"/new -m -c rx",
		"/new -m sonnet --model opus",
		"/new -c rx -c r",
		"/new --yolo --yolo",
		"/new -x",
		"/fork -t",
		"/copy session-name extra",
		"/open session-chat",
		"/edit session-chat",
		"/open system-prompt",
		"/edit system-prompt",
		"/open session-log",
		"/edit session-log",
		"/open unknown",
	} {
		t.Run(input, func(t *testing.T) {
			invocation, found := commands.Find(input)
			if !found {
				t.Fatal("expected command to be found")
			}

			err := invocation.Command.Run(nil, invocation.Arguments)
			if err == nil {
				t.Fatal("expected usage error")
			}
			if !slash.IsUsageError(err) {
				t.Errorf("got error %v", err)
			}
			if message := slash.FormatError(invocation, err); !strings.HasPrefix(message, "Usage: ") {
				t.Errorf("got formatted error %q", message)
			}
		})
	}
}

func TestSessionUsageNamesOnlyAcceptedOptions(t *testing.T) {
	for word := range strings.FieldsSeq(sessionArgumentUsage) {
		name := strings.TrimSuffix(strings.TrimPrefix(word, "["), "]...")
		name = strings.TrimSuffix(name, "]")
		if !strings.HasPrefix(name, optionMarker) {
			continue
		}
		if _, isOption := findSessionOption(name); !isOption {
			t.Errorf("usage names unaccepted option %q", name)
		}
	}
}

func TestAModelThatCannotBeResolvedLeavesTheCommandToBeCorrected(t *testing.T) {
	commands := newCommandRegistry(t, commandEnvironment{
		startSession: func(SessionStart) error {
			return errors.New(`model "opus" is ambiguous`)
		},
	})

	result, failure := dispatch.Handle(commands, dispatch.Actions{}, "/new -m opus")
	if result != dispatch.Rejected {
		t.Fatalf("expected the command to be refused, got result %d", result)
	}

	want := `/new: Model "opus" is ambiguous (prepend a space to send)`
	if failure != want {
		t.Errorf("got %q, want %q", failure, want)
	}
}

func TestTargetCommandsExposeTheirArgumentsForCompletion(t *testing.T) {
	commands := newCommandRegistry(t, commandEnvironment{})

	for prefix, want := range map[string]string{
		"/open c":         "/open config-dir",
		"/copy l":         "/copy last-message",
		"/copy session-n": "/copy session-name",
		"/open session-c": "/open session-chat-file",
		"/open session-l": "/open session-log-file",
		"/open w":         "/open workspace-dir",
		"/open scr":       "/open scratch-dir",
		"/edit sy":        "/edit system-file",
		"/open sy":        "/open system-file",
		"/copy system-p":  "/copy system-prompt",
	} {
		completions := commands.ListCompletions(prefix)
		if len(completions) == 0 || completions[0].Text != want {
			t.Errorf("ListCompletions(%q) got %+v, want %q first", prefix, completions, want)
		}
	}
}

func TestCommandsReportTargetsThatDoNotExistYet(t *testing.T) {
	sessionDirectory := filepath.Join(t.TempDir(), "missing-session")
	didActionRun := false
	commands := newCommandRegistry(t, commandEnvironment{
		session:   commandSession{directory: sessionDirectory},
		skillDirs: []string{filepath.Join(t.TempDir(), "missing-skills")},
		openTarget: func([]string) error {
			didActionRun = true
			return nil
		},
	})

	for input, want := range map[string]string{
		"/open skills-dir":        fmt.Sprintf(tr.TargetMissing, tr.SkillsDirLabel),
		"/open session-dir":       fmt.Sprintf(tr.TargetMissing, tr.SessionDirLabel),
		"/open session-log-file":  fmt.Sprintf(tr.TargetMissing, tr.SessionLogLabel),
		"/open session-chat-file": fmt.Sprintf(tr.TargetMissing, tr.SessionChatLabel),
		"/copy session-chat":      fmt.Sprintf(tr.TargetMissing, tr.SessionChatLabel),
		"/copy system-prompt":     fmt.Sprintf(tr.TargetMissing, tr.SystemPromptLabel),
		"/copy last-message":      "no model message has been received yet",
	} {
		t.Run(input, func(t *testing.T) {
			didActionRun = false
			invocation, found := commands.Find(input)
			if !found {
				t.Fatal("expected command to be found")
			}

			err := invocation.Command.Run(nil, invocation.Arguments)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("got error %v, want %q", err, want)
			}
			if didActionRun {
				t.Error("action ran for a missing target")
			}
		})
	}
}

func TestHelpAndCompletionDescribeEveryTarget(t *testing.T) {
	environment := fixtureEnvironment(t)
	locations := buildLocationTargets(environment)
	all := copyTargets(environment, locations)
	registry := newCommandRegistry(t, environment)
	for _, command := range []string{"/copy ", "/edit ", "/open "} {
		targets := locations
		if command == "/copy " {
			targets = all
		}
		completions := registry.ListCompletions(command)
		if len(completions) != len(targets) {
			t.Fatalf("%q offered %d targets, want %d", command, len(completions), len(targets))
		}
		for _, completion := range completions {
			name := completion.Label
			if _, ok := targets[name]; !ok || completion.Text != command+name {
				t.Errorf("%q offered unexpected target %+v", command, completion)
			}
			if strings.TrimSpace(completion.Description) == "" || completion.Description != tr.TargetDescriptions[name] {
				t.Errorf("%q gave %s the wrong description: %q", command, name, completion.Description)
			}
		}
	}
	for name := range tr.TargetDescriptions {
		if _, exists := all[name]; !exists {
			t.Errorf("description for unknown target %s", name)
		}
	}
}

func TestHelpLeavesOutItsOwnUsage(t *testing.T) {
	got := strings.Join(buildHelpDialog([]string{"/edit", "/help"}, "/help", nil).RenderRows(0), "\n")
	if strings.Contains(got, "/help") {
		t.Errorf("got help %q", got)
	}
}

func TestEditReportsThatNoEditorCanBeOpened(t *testing.T) {
	configDirectory := t.TempDir()
	set, err := New(Options{
		ConfigDir:  configDirectory,
		ConfigFile: filepath.Join(configDirectory, "config.toml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	commands := commandRegistry(t, set)
	invocation, found := commands.Find("/edit config-file")
	if !found {
		t.Fatal("expected /edit to be registered")
	}

	err = invocation.Command.Run(nil, invocation.Arguments)
	if !errors.Is(err, errEditorUnavailable) {
		t.Errorf("got error %v", err)
	}
}

func TestAnInheritedWaiverIsNeitherOfferedAgainNorWidenedByCapabilities(t *testing.T) {
	environment := fixtureEnvironment(t)
	environment.isYoloInherited = true
	commands := newCommandRegistry(t, environment)

	var options []string
	for _, completion := range commands.ListCompletions("/new -") {
		options = append(options, completion.Label)
	}
	if want := []string{"-m", "-c", "-t", "--from"}; !slices.Equal(options, want) {
		t.Errorf("got options %v, want %v", options, want)
	}

	var flags []string
	for _, completion := range commands.ListCompletions("/new -c ") {
		flags = append(flags, completion.Label)
	}
	if want := []string{"s", "sl", "sla"}; !slices.Equal(flags, want) {
		t.Errorf("got capabilities %v, want %v", flags, want)
	}
}

func TestTheSourceOptionListsTheStoredSessions(t *testing.T) {
	environment := fixtureEnvironment(t)
	commands := newCommandRegistry(t, environment)

	var names []string
	for _, completion := range commands.ListCompletions("/new --from a") {
		names = append(names, completion.Label)
	}
	if want := []string{"able-dolphin", "agile-turtle"}; !slices.Equal(names, want) {
		t.Errorf("got %v, want %v", names, want)
	}

	for _, prefix := range []string{"/new --from ", "/fork --from "} {
		var labels []string
		for _, completion := range commands.ListCompletions(prefix) {
			labels = append(labels, completion.Label)
		}
		if want := []string{"able-dolphin", "agile-turtle", "tame-impala", "wise-otter"}; !slices.Equal(labels, want) {
			t.Errorf("%q got %v, want %v", prefix, labels, want)
		}
	}

	environment.getSessionChoices = nil
	commands = newCommandRegistry(t, environment)
	if completions := commands.ListCompletions("/new --from "); len(completions) > 0 {
		t.Errorf("expected no session source to leave the name free-form, got %v", completions)
	}
}

func TestCompletingAToolLeavesTheListedToolsAlone(t *testing.T) {
	environment := fixtureEnvironment(t)
	original := slices.Clone(environment.toolChoices)
	commands := newCommandRegistry(t, environment)

	for range 2 {
		var labels []string
		for _, completion := range commands.ListCompletions("/new -t read -t ") {
			labels = append(labels, completion.Label)
		}
		if want := []string{"bash", "grep"}; !slices.Equal(labels, want) {
			t.Errorf("got %v, want %v", labels, want)
		}
	}
	if !slices.Equal(environment.toolChoices, original) {
		t.Errorf("the listed tools became %v", environment.toolChoices)
	}
}

func TestDefaultConfigOpensAFreshTemporaryCopy(t *testing.T) {
	temporaryDirectory := t.TempDir()
	t.Setenv("TMPDIR", temporaryDirectory)
	contents, err := os.ReadFile("../config/defaults.toml")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	commands := newCommandRegistry(t, commandEnvironment{
		openTarget: func(values []string) error {
			if len(values) != 1 {
				t.Fatalf("got paths %v, want one default config", values)
			}
			path := values[0]
			if filepath.Dir(filepath.Dir(path)) != temporaryDirectory || filepath.Base(path) != defaultConfigName {
				t.Fatalf("got path %q, want defaults.toml in a private temporary directory", path)
			}
			copyContents, err := os.ReadFile(path) //nolint:gosec // the command creates this path in the test directory
			if err != nil {
				t.Fatal(err)
			}
			if string(copyContents) != string(contents) {
				t.Fatal("temporary copy differs from the embedded defaults")
			}
			paths = append(paths, path)
			return os.WriteFile(path, []byte("edited copy"), 0o600)
		},
	})
	entries, err := os.ReadDir(temporaryDirectory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("building commands created temporary files: %v, %v", entries, err)
	}
	for range 2 {
		invocation, isFound := commands.Find("/open defaults-file")
		if !isFound {
			t.Fatal("default config command is missing")
		}
		if err := invocation.Command.Run(newCommandTestContext(t), invocation.Arguments); err != nil {
			t.Fatal(err)
		}
	}
	if paths[0] == paths[1] {
		t.Fatal("opening the default config reused an edited copy")
	}
}

func TestDefaultConfigReportsTemporaryDirectoryFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", path)
	commands := newCommandRegistry(t, commandEnvironment{
		openTarget: func([]string) error {
			t.Fatal("opened a default config after temporary directory failure")
			return nil
		},
	})
	invocation, _ := commands.Find("/open defaults-file")
	err := invocation.Command.Run(newCommandTestContext(t), invocation.Arguments)
	if err == nil || !strings.Contains(err.Error(), "could not create default config directory") {
		t.Fatalf("got error %v, want temporary directory failure", err)
	}
}
