package commands

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/prompt"
	"crdx.org/oh/internal/app/revocation"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/terminal"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/style"
)

const (
	systemCommandPrefix   = "/"
	sessionJournalName    = "session.jsonl"
	sessionTranscriptName = "chat.md"

	targetPlaceholder       = "<target>"
	defaultConfigName       = "defaults.toml"
	defaultConfigTempPrefix = "oh-default-config-"
)

var (
	ErrNoModelMessage = errors.New("no model message has been received yet")

	errHostCommandsUnavailable = errors.New("commands cannot run on the host here")
	errEditorUnavailable       = errors.New("no editor can be opened here")
)

type Options struct {
	ConfigDir         string
	ConfigFile        string
	GlobalContextFile string
	SkillDirs         []string
	Workspace         *work.Space
	ScratchDir        string
	HomeDir           string
	Session           Session

	OpenEditor        func(paths []string) error
	ReplyInEditor     func(text string) error
	Output            io.Writer
	PathGrants        PathGrants
	Approvals         *approval.Broker
	Revocations       []revocation.Source
	Forwards          Forwards
	Tasks             Tasks
	Subagents         Subagents
	GetInfo           func() (document.Section, error)
	GetContextSources func() ContextSources
	GetModelChoices   func() []model.Choice
	GetSessionChoices func() []slash.ArgumentChoice
	ToolChoices       []slash.ArgumentChoice
	GetCustomCapFlags func() string
	IsYoloInherited   bool
	StartSession      func(SessionStart) error
	StartHostCommand  func(directory string, command string) error
}

type Session struct {
	Name           string
	ID             string
	Directory      string
	IsPersisted    func() bool
	GetLastMessage func() (string, bool)
}

type SessionStart struct {
	ModelGlob         string
	CapFlags          string
	Tools             []string
	IsYolo            bool
	SourceSessionName string
}

type commandEnvironment struct {
	configDir         string
	configPath        string
	globalContextPath string
	skillDirs         []string
	workspace         *work.Space
	scratchDir        string
	homeDir           string
	session           commandSession

	openEditor        func([]string) error
	replyInEditor     func(string) error
	openTarget        func([]string) error
	copyText          func([]string) error
	startHostCommand  func(directory string, command string) error
	pathGrants        PathGrants
	approvals         *approval.Broker
	revocations       []revocation.Source
	forwards          Forwards
	tasks             Tasks
	subagents         Subagents
	getInfo           func() (document.Section, error)
	getContextSources func() ContextSources
	getModelChoices   func() []model.Choice
	getSessionChoices func() []slash.ArgumentChoice
	toolChoices       []slash.ArgumentChoice
	getCustomCapFlags func() string
	isYoloInherited   bool
	startSession      func(SessionStart) error
}

type commandSession struct {
	name           string
	id             string
	directory      string
	isPersisted    func() bool
	getLastMessage func() (string, bool)
}

type commandTarget struct {
	resolveValues func() ([]string, error)
}

func New(options Options) (slash.CommandSet, error) {
	return buildCommands(commandEnvironment{
		configDir:         options.ConfigDir,
		configPath:        options.ConfigFile,
		globalContextPath: options.GlobalContextFile,
		skillDirs:         options.SkillDirs,
		workspace:         options.Workspace,
		scratchDir:        options.ScratchDir,
		homeDir:           options.HomeDir,
		session: commandSession{
			name:           options.Session.Name,
			id:             options.Session.ID,
			directory:      options.Session.Directory,
			isPersisted:    options.Session.IsPersisted,
			getLastMessage: options.Session.GetLastMessage,
		},
		openEditor:    options.OpenEditor,
		replyInEditor: options.ReplyInEditor,
		openTarget:    openDesktopTargets,
		copyText: func(values []string) error {
			return terminal.Copy(options.Output, strings.Join(values, "\n"))
		},
		startHostCommand:  options.StartHostCommand,
		pathGrants:        options.PathGrants,
		approvals:         options.Approvals,
		revocations:       options.Revocations,
		forwards:          options.Forwards,
		tasks:             options.Tasks,
		subagents:         options.Subagents,
		getInfo:           options.GetInfo,
		getContextSources: options.GetContextSources,
		getModelChoices:   options.GetModelChoices,
		getSessionChoices: options.GetSessionChoices,
		toolChoices:       options.ToolChoices,
		getCustomCapFlags: options.GetCustomCapFlags,
		isYoloInherited:   options.IsYoloInherited,
		startSession:      options.StartSession,
	})
}

func buildCommands(environment commandEnvironment) (slash.CommandSet, error) {
	if environment.startHostCommand == nil {
		environment.startHostCommand = func(string, string) error { return errHostCommandsUnavailable }
	}
	if environment.openEditor == nil {
		environment.openEditor = func([]string) error { return errEditorUnavailable }
	}
	if environment.getContextSources == nil {
		environment.getContextSources = func() ContextSources { return ContextSources{} }
	}
	if environment.getModelChoices == nil {
		environment.getModelChoices = func() []model.Choice { return nil }
	}
	if environment.getCustomCapFlags == nil {
		environment.getCustomCapFlags = func() string { return "" }
	}
	openConfiguration := func(additionalPaths []string) error {
		paths := []string{environment.configDir}
		paths = append(paths, additionalPaths...)
		paths = append(paths, environment.configPath)
		return environment.openEditor(paths)
	}

	targets := buildLocationTargets(environment)
	targetNames := slices.Sorted(maps.Keys(targets))

	var set slash.CommandSet
	var help slash.Command
	help = buildHelpCommand(func() document.Content {
		return buildHelpDialog(set.ListUsages(), systemCommandPrefix+help.Name, targetNames)
	})
	commands := []slash.Command{
		buildShellCommand(environment),
		buildEditorCommand(
			"conf",
			tr.ConfDescription,
			buildConfigTarget(environment),
			openConfiguration,
		),
		buildTargetCommand(
			"copy",
			tr.CopyDescription,
			copyTargets(environment, targets),
			targetNames,
			environment.copyText,
			formatCopyConfirmation,
		),
		buildContextCommand(environment.getContextSources),
		buildTargetCommand("edit", tr.EditDescription, targets, targetNames, environment.openEditor, nil),
		buildInfoCommand(environment.getInfo),
		buildTargetCommand("open", tr.OpenDescription, targets, targetNames, environment.openTarget, nil),
		buildSessionCommand(
			"new",
			tr.NewDescription,
			environment,
			environment.startSession,
		),
	}
	if environment.replyInEditor != nil {
		commands = append(commands, buildReplyCommand(environment.session.getLastMessage, environment.replyInEditor))
	}
	if environment.pathGrants.isConfigured() {
		commands = append(commands, buildPathGrantCommands(
			environment.pathGrants,
			environment.forwards,
			environment.approvals,
		)...)
	}
	if environment.pathGrants.isConfigured() || environment.forwards.isConfigured() || len(environment.revocations) > 0 {
		registry := newRevocations(environment.pathGrants, environment.forwards, environment.revocations)
		if _, err := registry.ListTargets(); err != nil {
			return slash.CommandSet{}, err
		}
		commands = append(commands, buildRevokeCommand(registry))
	}
	if environment.tasks.isConfigured() {
		commands = append(commands, buildToolsCommand(environment.tasks))
	}
	if environment.subagents.isConfigured() {
		commands = append(commands, buildSubagentCommands(environment.subagents)...)
	}
	commands = append(commands, help)
	commands = append(commands, requirePersistedSession(
		environment.session.isPersisted,
		buildSessionCommand(
			"fork",
			tr.ForkDescription,
			environment,
			func(start SessionStart) error {
				if start.SourceSessionName == "" {
					start.SourceSessionName = environment.session.name
				}
				return environment.startSession(start)
			},
		),
	)...)

	var err error
	set, err = slash.NewCommandSet(systemCommandPrefix, commands...)
	return set, err
}

func summariseTargets(argumentNames []string, targetNames []string) string {
	var others []string
	for _, argument := range argumentNames {
		if !slices.Contains(targetNames, argument) {
			others = append(others, argument)
		}
	}

	if len(argumentNames)-len(others) < len(targetNames) {
		return "{" + strings.Join(argumentNames, " | ") + "}"
	}
	if len(others) == 0 {
		return targetPlaceholder
	}

	return "{" + strings.Join(append(others, targetPlaceholder), " | ") + "}"
}

func copyTargets(environment commandEnvironment, targets map[string]commandTarget) map[string]commandTarget {
	copiedTargets := maps.Clone(targets)
	copiedTargets["last-message"] = buildLastMessageTarget(environment.session.getLastMessage)
	copiedTargets["session-chat"] = buildTextFileTarget(
		tr.SessionChatLabel,
		filepath.Join(environment.session.directory, sessionTranscriptName),
	)
	copiedTargets["session-name"] = buildStaticTarget(environment.session.name)
	copiedTargets["session-id"] = buildStaticTarget(environment.session.id)
	copiedTargets["system-prompt"] = buildSystemPromptTarget(environment.getContextSources)
	return copiedTargets
}

func buildConfigTarget(environment commandEnvironment) commandTarget {
	prepareDirectory := prepareConfigDir(environment)
	return commandTarget{
		resolveValues: func() ([]string, error) {
			if err := prepareDirectory(); err != nil {
				return nil, err
			}

			var paths []string
			switch _, err := os.Stat(environment.globalContextPath); {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return nil, fmt.Errorf("%s: %w", fmt.Sprintf(tr.TargetInspectFailure, tr.GlobalContextLabel), err)
			default:
				paths = append(paths, environment.globalContextPath)
			}
			return paths, nil
		},
	}
}

func prepareConfigDir(environment commandEnvironment) func() error {
	return func() error {
		return os.MkdirAll(environment.configDir, 0o700)
	}
}

func buildDefaultConfigTarget() commandTarget {
	return commandTarget{
		resolveValues: func() ([]string, error) {
			directory, err := os.MkdirTemp("", defaultConfigTempPrefix)
			if err != nil {
				return nil, fmt.Errorf("could not create default config directory: %w", err)
			}
			path := filepath.Join(directory, defaultConfigName)
			if err := os.WriteFile(path, []byte(config.GetDefaultContents()), 0o600); err != nil {
				return nil, fmt.Errorf("could not write default config: %w", err)
			}
			return []string{path}, nil
		},
	}
}

func buildLocationTargets(environment commandEnvironment) map[string]commandTarget {
	prepareDirectory := prepareConfigDir(environment)

	targets := map[string]commandTarget{
		"agents-file":   buildExistingTarget(tr.ProjectContextLabel, prompt.ListProjectContextPaths(environment.workspace)...),
		"config-dir":    buildPreparedTarget(prepareDirectory, environment.configDir),
		"config-file":   buildPreparedTarget(prepareDirectory, environment.configPath),
		"defaults-file": buildDefaultConfigTarget(),
		"system-file":   buildPreparedTarget(prepareDirectory, environment.globalContextPath),
		"skills-dir":    buildExistingTarget(tr.SkillsDirLabel, environment.skillDirs...),
		"workspace-dir": buildStaticTarget(environment.workspace.GetDir()),
		"scratch-dir":   buildStaticTarget(environment.scratchDir),
		"home-dir":      buildStaticTarget(environment.homeDir),
		"session-dir":   buildExistingTarget(tr.SessionDirLabel, environment.session.directory),
		"session-log-file": buildExistingTarget(
			tr.SessionLogLabel,
			filepath.Join(environment.session.directory, sessionJournalName),
		),
		"session-chat-file": buildExistingTarget(
			tr.SessionChatLabel,
			filepath.Join(environment.session.directory, sessionTranscriptName),
		),
	}

	snippetsDirectory := filepath.Join(environment.configDir, "snippets")
	if info, err := os.Stat(snippetsDirectory); err == nil && info.IsDir() {
		targets["snippets-dir"] = buildStaticTarget(snippetsDirectory)
	}
	return targets
}

func buildHelpCommand(getHelp func() document.Content) slash.Command {
	return slash.Command{
		Name:        "help",
		Description: tr.HelpDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if len(arguments.Fields) != 0 {
				return slash.BuildUsageError()
			}

			context.OpenDialog(document.New(getHelp()))
			return nil
		},
	}
}

func buildInfoCommand(getInfo func() (document.Section, error)) slash.Command {
	return slash.Command{
		Name:        "info",
		Description: tr.InfoDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if len(arguments.Fields) != 0 {
				return slash.BuildUsageError()
			}

			return document.ShowLive(context.OpenDialog, func() (document.Content, error) {
				info, err := getInfo()
				return document.Content{Title: tr.InfoDialogTitle, Body: document.BuildSections(info)}, err
			})
		},
	}
}

func buildEditorCommand(
	name string,
	description string,
	target commandTarget,
	openEditor func([]string) error,
) slash.Command {
	return slash.Command{
		Name:        name,
		Description: description,
		Run: func(_ slash.Context, arguments slash.Arguments) error {
			if len(arguments.Fields) != 0 {
				return slash.BuildUsageError()
			}

			values, err := target.resolveValues()
			if err != nil {
				return err
			}
			return openEditor(values)
		},
	}
}

func requirePersistedSession(isSessionPersisted func() bool, commands ...slash.Command) []slash.Command {
	for i := range commands {
		run := commands[i].Run
		commands[i].Run = func(context slash.Context, arguments slash.Arguments) error {
			if !isSessionPersisted() {
				return errors.New("session does not exist yet")
			}
			return run(context, arguments)
		}
	}
	return commands
}

func buildHelpDialog(commandUsages []string, hiddenCommandUsage string, targetNames []string) document.Content {
	commands := document.Section{Heading: tr.CommandsHeading}
	usesTargets := false
	for _, usage := range commandUsages {
		if usage == hiddenCommandUsage {
			continue
		}
		name, arguments, hasArguments := strings.Cut(usage, " ")
		if !hasArguments {
			commands.Add(style.Normal(name))
			continue
		}
		commands.AddLabelledRow(name, arguments)
		usesTargets = usesTargets || strings.Contains(usage, targetPlaceholder)
	}
	sections := []document.Section{commands}
	if usesTargets {
		targets := document.Section{Heading: tr.TargetsHeading}
		for _, name := range targetNames {
			targets.AddLabelledRow(name, tr.TargetDescriptions[name])
		}
		sections = append(sections, targets)
	}
	return document.Content{Title: tr.HelpDialogTitle, Body: document.BuildSections(sections...)}
}

func buildStaticTarget(values ...string) commandTarget {
	return commandTarget{
		resolveValues: func() ([]string, error) { return values, nil },
	}
}

func buildPreparedTarget(prepare func() error, values ...string) commandTarget {
	return commandTarget{
		resolveValues: func() ([]string, error) {
			if err := prepare(); err != nil {
				return nil, err
			}
			return values, nil
		},
	}
}

func buildExistingTarget(description string, paths ...string) commandTarget {
	return commandTarget{
		resolveValues: func() ([]string, error) {
			var present []string
			for _, path := range paths {
				switch _, err := os.Stat(path); {
				case errors.Is(err, fs.ErrNotExist):
					continue
				case err != nil:
					return nil, fmt.Errorf("%s: %w", fmt.Sprintf(tr.TargetInspectFailure, description), err)
				default:
					present = append(present, path)
				}
			}
			if len(present) == 0 {
				return nil, fmt.Errorf(tr.TargetMissing, description)
			}
			return present, nil
		},
	}
}

func buildTextFileTarget(description string, path string) commandTarget {
	return commandTarget{
		resolveValues: func() ([]string, error) {
			contents, err := os.ReadFile(path) //nolint:gosec // the path is selected by the command
			if errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf(tr.TargetMissing, description)
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", fmt.Sprintf(tr.TargetReadFailure, description), err)
			}
			return []string{string(contents)}, nil
		},
	}
}

func buildLastMessageTarget(getLastMessage func() (string, bool)) commandTarget {
	return commandTarget{
		resolveValues: func() ([]string, error) {
			if getLastMessage != nil {
				if message, found := getLastMessage(); found {
					return []string{message}, nil
				}
			}
			return nil, ErrNoModelMessage
		},
	}
}

func buildSystemPromptTarget(getSources func() ContextSources) commandTarget {
	return commandTarget{
		resolveValues: func() ([]string, error) {
			systemPrompt := getSources().SystemPrompt
			if systemPrompt == "" {
				return nil, fmt.Errorf(tr.TargetMissing, tr.SystemPromptLabel)
			}
			return []string{systemPrompt}, nil
		},
	}
}

func formatCopyConfirmation(targetName string, values []string) string {
	description := strings.ReplaceAll(targetName, "-", " ")
	switch targetName {
	case "last-message", "session-chat", "system-prompt":
		return fmt.Sprintf(tr.CopiedTarget, description)
	default:
		return fmt.Sprintf(tr.CopiedTargetValues, description, strings.Join(values, ", "))
	}
}

func buildTargetCommand(
	name string,
	description string,
	targets map[string]commandTarget,
	targetNames []string,
	action func([]string) error,
	confirm func(targetName string, values []string) string,
) slash.Command {
	command := slash.Command{
		Name:        name,
		Description: description,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if len(arguments.Fields) != 1 {
				return slash.BuildUsageError()
			}

			target, isFound := targets[arguments.Fields[0]]
			if !isFound {
				return slash.BuildUsageError()
			}

			values, err := target.resolveValues()
			if err != nil {
				return err
			}

			if err := action(values); err != nil {
				return err
			}
			if confirm != nil {
				context.ShowSuccess(confirm(arguments.Fields[0], values))
			}
			return nil
		},
	}

	argumentNames := slices.Sorted(maps.Keys(targets))
	return command.
		WithFixedChoices(describeChoices(argumentNames, tr.TargetDescriptions)...).
		WithArgumentUsage(summariseTargets(argumentNames, targetNames)).
		WithCompletionUsage(targetPlaceholder)
}

func describeChoices(names []string, descriptions map[string]string) []slash.ArgumentChoice {
	choices := make([]slash.ArgumentChoice, len(names))
	for i, name := range names {
		choices[i] = slash.ArgumentChoice{Text: name, Detail: descriptions[name]}
	}
	return choices
}

func openDesktopTargets(paths []string) error {
	for _, path := range paths {
		//nolint:gosec,noctx // the opener is fixed, takes a path the command chose, and outlives this call
		command := exec.Command("xdg-open", path)
		if err := command.Start(); err != nil {
			return fmt.Errorf("could not open %s: %w", path, err)
		}

		go func() { _ = command.Wait() }()
	}

	return nil
}
