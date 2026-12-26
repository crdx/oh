package slash

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/overlay"
)

type usageError struct{}

func (usageError) Error() string {
	return "invalid command usage"
}

func BuildUsageError() error {
	return usageError{}
}

func IsUsageError(err error) bool {
	var target usageError
	return errors.As(err, &target)
}

func FormatError(invocation Invocation, err error) string {
	if IsUsageError(err) {
		return "Usage: " + invocation.Usage
	}

	return invocation.Name + ": " + strutil.Capitalise(err.Error())
}

type Context interface {
	Emit(event agent.Event)
	Send(message string)
	OpenDialog(content overlay.Content)
	ShowNotice(message string)
	ShowNoticeIndented(message string, continuationIndent int)
	ShowNoticeListing(message string)
	ShowPlainNotice(message string)
	ShowPlainNoticeIndented(message string, continuationIndent int)
	ShowPlainNoticeListing(message string)
	ShowSuccess(message string)
}

type Arguments struct {
	Fields []string
	Text   string
}

type Command struct {
	Name                  string
	Description           string
	Run                   func(Context, Arguments) error
	expand                func(Arguments) (string, error)
	listArguments         func() []ArgumentChoice
	completeArgument      func(writtenArguments []string, partial string) []ArgumentChoice
	isPathArgumentAfter   func(string) bool
	argumentUsage         string
	completionUsage       string
	completionDetail      string
	takesAttachedArgument bool
	allowsManyArguments   bool
}

func (self Command) WithAttachedArgument(usage string) Command {
	self.takesAttachedArgument = true
	self.argumentUsage = usage
	return self
}

func (self Command) WithExpansion(expand func(Arguments) (string, error)) Command {
	self.expand = expand
	return self
}

func (self Command) WithArguments(arguments ...string) Command {
	return self.WithFixedChoices(buildPlainChoices(arguments)...)
}

func (self Command) WithListedArguments(list func() []string) Command {
	return self.WithListedChoices(func() []ArgumentChoice { return buildPlainChoices(list()) })
}

func (self Command) WithFixedChoices(choices ...ArgumentChoice) Command {
	fixedChoices := slices.Clone(choices)
	return self.WithListedChoices(func() []ArgumentChoice { return fixedChoices })
}

func (self Command) WithListedChoices(list func() []ArgumentChoice) Command {
	self.listArguments = list
	return self
}

func (self Command) WithArgumentCompletion(complete func(writtenArguments []string, partial string) []string) Command {
	return self.WithArgumentChoices(func(writtenArguments []string, partial string) []ArgumentChoice {
		return buildPlainChoices(complete(writtenArguments, partial))
	})
}

func (self Command) WithArgumentChoices(complete func(writtenArguments []string, partial string) []ArgumentChoice) Command {
	self.completeArgument = complete
	return self
}

type ArgumentChoice struct {
	Text       string
	Detail     string
	TakesValue bool
}

func buildPlainChoices(arguments []string) []ArgumentChoice {
	choices := make([]ArgumentChoice, len(arguments))
	for i, argument := range arguments {
		choices[i] = ArgumentChoice{Text: argument}
	}
	return choices
}

func (self Command) WithManyArguments() Command {
	self.allowsManyArguments = true
	return self
}

func (self Command) WithPathArgumentAfterMatching(match func(string) bool) Command {
	self.isPathArgumentAfter = match
	return self
}

func (self Command) WithArgumentUsage(usage string) Command {
	self.argumentUsage = usage
	return self
}

func (self Command) WithCompletionUsage(usage string) Command {
	self.completionUsage = usage
	return self
}

func (self Command) WithCompletionDetail(detail string) Command {
	self.completionDetail = detail
	return self
}

func (self Command) takesArguments() bool {
	return self.argumentUsage != "" || self.completeArgument != nil || len(self.getArguments()) > 0
}

func (self Command) getArguments() []ArgumentChoice {
	if self.listArguments == nil {
		return nil
	}
	return self.listArguments()
}

func (self Command) formatUsage(prefix string) string {
	name := prefix + self.Name
	if self.argumentUsage != "" {
		return name + " " + self.argumentUsage
	}
	arguments := self.getArguments()
	if len(arguments) == 0 {
		return name
	}

	names := make([]string, len(arguments))
	for i, argument := range arguments {
		names[i] = argument.Text
	}
	slices.Sort(names)
	return name + " {" + strings.Join(names, "|") + "}"
}

type Invocation struct {
	Name      string
	Usage     string
	Command   *Command
	Arguments Arguments
}

func (self Invocation) Expand() (string, bool, error) {
	if self.Command == nil || self.Command.expand == nil {
		return "", false, nil
	}

	expansion, err := self.Command.expand(self.Arguments)
	return expansion, true, err
}

type CommandSet struct {
	prefix   string
	commands map[string]*Command
	order    []string
}

func NewCommandSet(prefix string, commands ...Command) (CommandSet, error) {
	if err := validatePrefix(prefix); err != nil {
		return CommandSet{}, err
	}

	set := CommandSet{
		prefix:   prefix,
		commands: make(map[string]*Command, len(commands)),
		order:    make([]string, 0, len(commands)),
	}
	for i := range commands {
		command := &commands[i]
		if command.Name == "" || strings.ContainsRune(command.Name, '/') || strings.ContainsFunc(command.Name, unicode.IsSpace) {
			return CommandSet{}, fmt.Errorf("invalid command name %q", command.Name)
		}
		if command.Run == nil {
			return CommandSet{}, fmt.Errorf("command %q has no handler", prefix+command.Name)
		}
		if _, exists := set.commands[command.Name]; exists {
			return CommandSet{}, fmt.Errorf("command %q is already registered", prefix+command.Name)
		}
		set.commands[command.Name] = command
		set.order = append(set.order, command.Name)
	}

	return set, nil
}

func (self CommandSet) ListUsages() []string {
	usages := make([]string, 0, len(self.order))
	for _, name := range self.order {
		usages = append(usages, self.commands[name].formatUsage(self.prefix))
	}
	return usages
}

type HelpEntry struct {
	Usage       string
	Description string
}

func (self CommandSet) GetHelpEntries() []HelpEntry {
	entries := make([]HelpEntry, 0, len(self.order))
	for _, name := range self.order {
		command := self.commands[name]
		entries = append(entries, HelpEntry{
			Usage:       command.formatUsage(self.prefix),
			Description: command.Description,
		})
	}
	return entries
}

type Registry struct {
	sets []CommandSet
}

func NewRegistry(sets ...CommandSet) (Registry, error) {
	prefixes := make(map[string]struct{}, len(sets))
	for _, set := range sets {
		if err := validatePrefix(set.prefix); err != nil {
			return Registry{}, err
		}
		if _, exists := prefixes[set.prefix]; exists {
			return Registry{}, fmt.Errorf("command prefix %q is already registered", set.prefix)
		}
		prefixes[set.prefix] = struct{}{}
	}

	registeredSets := append([]CommandSet(nil), sets...)
	slices.SortStableFunc(registeredSets, func(left, right CommandSet) int {
		return len(right.prefix) - len(left.prefix)
	})
	return Registry{sets: registeredSets}, nil
}

func (self Registry) ReplaceCommandSet(replacement CommandSet) error {
	if err := validatePrefix(replacement.prefix); err != nil {
		return err
	}
	for i, set := range self.sets {
		if set.prefix == replacement.prefix {
			self.sets[i] = replacement
			return nil
		}
	}
	return fmt.Errorf("command prefix %q is not registered", replacement.prefix)
}

func validatePrefix(prefix string) error {
	if prefix == "" || strings.ContainsFunc(prefix, unicode.IsSpace) {
		return fmt.Errorf("invalid command prefix %q", prefix)
	}
	return nil
}

func (self Registry) Find(message string) (Invocation, bool) {
	text := strings.TrimLeftFunc(message, unicode.IsSpace)
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return Invocation{}, false
	}

	set, isFound := self.getSet(fields[0])
	if !isFound {
		return Invocation{}, false
	}

	bareName := strings.TrimPrefix(fields[0], set.prefix)
	command, isFound := set.commands[bareName]
	if !isFound {
		if command, isFound = set.findAttachedCommand(bareName); !isFound {
			return Invocation{}, false
		}
	}

	name := set.prefix + command.Name

	return Invocation{
		Name:      name,
		Usage:     command.formatUsage(set.prefix),
		Command:   command,
		Arguments: parseArguments(text, name),
	}, true
}

func (self CommandSet) findAttachedCommand(bareName string) (*Command, bool) {
	var longest *Command
	for _, name := range self.order {
		command := self.commands[name]
		if !command.takesAttachedArgument || !strings.HasPrefix(bareName, name) {
			continue
		}
		if longest == nil || len(name) > len(longest.Name) {
			longest = command
		}
	}

	return longest, longest != nil
}

func parseArguments(text string, name string) Arguments {
	argument := strings.TrimSpace(strings.TrimPrefix(text, name))

	return Arguments{Fields: strings.Fields(argument), Text: argument}
}

func (self Registry) FindCommandName(message string) (string, bool) {
	fields := strings.Fields(message)
	if len(fields) == 0 {
		return "", false
	}
	if _, found := self.getSet(fields[0]); !found {
		return "", false
	}
	if strings.Contains(strings.TrimLeft(fields[0], "/"), "/") {
		return "", false
	}
	return fields[0], true
}

type Completion struct {
	Text           string
	Label          string
	Description    string
	TakesArguments bool
	IsFinal        bool
}

type completionTarget struct {
	set              CommandSet
	command          *Command
	precedingText    string
	partial          string
	writtenArguments []string
}

func (self completionTarget) listArguments() []ArgumentChoice {
	if self.command.completeArgument != nil {
		return self.command.completeArgument(self.writtenArguments, self.partial)
	}

	choices := MatchChoices(self.partial, self.command.getArguments())
	return slices.DeleteFunc(choices, func(choice ArgumentChoice) bool {
		return slices.Contains(self.writtenArguments, choice.Text)
	})
}

func (self Registry) Completes(prefix string) bool {
	target, isCompletable := self.findCompletionTarget(prefix)
	if !isCompletable {
		return false
	}

	return target.command == nil || len(target.listArguments()) > 0
}

func (self Registry) ListCompletions(prefix string) []Completion {
	target, isCompletable := self.findCompletionTarget(prefix)
	if !isCompletable {
		return nil
	}

	if target.command == nil {
		names := MatchPrefixes(target.partial, target.set.listCommandNames())
		completions := make([]Completion, len(names))
		for i, name := range names {
			command := target.set.commands[name]
			text := target.set.prefix + name
			label := text
			if command.completionUsage != "" {
				label += " " + command.completionUsage
			} else if command.argumentUsage != "" {
				label = command.formatUsage(target.set.prefix)
			}
			completions[i] = Completion{
				Text:           text,
				Label:          label,
				Description:    cmp.Or(command.completionDetail, command.Description),
				TakesArguments: command.takesArguments(),
				IsFinal:        command.argumentUsage == "" && command.listArguments == nil && command.completeArgument == nil,
			}
		}
		return completions
	}

	arguments := target.listArguments()
	completions := make([]Completion, len(arguments))
	for i, argument := range arguments {
		completions[i] = Completion{
			Text:           target.precedingText + argument.Text,
			Label:          argument.Text,
			Description:    argument.Detail,
			TakesArguments: argument.TakesValue,
		}
	}
	return completions
}

func (self Registry) findCompletionTarget(prefix string) (completionTarget, bool) {
	if strings.ContainsAny(prefix, "\t\r\n") {
		return completionTarget{}, false
	}

	name, argumentPrefix, hasArgument := strings.Cut(prefix, " ")
	set, isFound := self.getSet(name)
	if !isFound {
		return completionTarget{}, false
	}

	bareName := strings.TrimPrefix(name, set.prefix)
	if !hasArgument {
		if strings.Contains(bareName, "/") || set.isOnlyAttached(bareName) {
			return completionTarget{}, false
		}
		return completionTarget{set: set, partial: bareName}, true
	}
	command, isFound := set.commands[bareName]
	if !isFound || command.listArguments == nil && command.completeArgument == nil {
		return completionTarget{}, false
	}

	partialStart := strings.LastIndex(argumentPrefix, " ") + 1
	if partialStart > 0 && !command.allowsManyArguments && command.completeArgument == nil {
		return completionTarget{}, false
	}

	partial := argumentPrefix[partialStart:]
	return completionTarget{
		set:              set,
		command:          command,
		precedingText:    strings.TrimSuffix(prefix, partial),
		partial:          partial,
		writtenArguments: strings.Fields(argumentPrefix[:partialStart]),
	}, true
}

func (self Registry) getSet(name string) (CommandSet, bool) {
	for _, set := range self.sets {
		if strings.HasPrefix(name, set.prefix) {
			return set, true
		}
	}
	return CommandSet{}, false
}

func (self CommandSet) isOnlyAttached(bareName string) bool {
	_, isAttached := self.findAttachedCommand(bareName)
	return isAttached && len(MatchPrefixes(bareName, self.listCommandNames())) == 0
}

func (self CommandSet) listCommandNames() []string {
	names := make([]string, 0, len(self.commands))
	for name, command := range self.commands {
		if command.takesAttachedArgument {
			continue
		}
		names = append(names, name)
	}
	return names
}

func MatchPrefixes(prefix string, candidates []string) []string {
	var matches []string
	for _, candidate := range candidates {
		if strings.HasPrefix(candidate, prefix) {
			matches = append(matches, candidate)
		}
	}
	slices.Sort(matches)
	return matches
}

func MatchChoices(prefix string, candidates []ArgumentChoice) []ArgumentChoice {
	var matches []ArgumentChoice
	for _, candidate := range candidates {
		if strings.HasPrefix(candidate.Text, prefix) {
			matches = append(matches, candidate)
		}
	}
	slices.SortFunc(matches, func(first ArgumentChoice, second ArgumentChoice) int {
		return strings.Compare(first.Text, second.Text)
	})
	return matches
}
