package commands

import (
	"fmt"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/cli"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/strutil"
)

const (
	sessionArgumentUsage   = "[-m <model>] [-c <flags>] [-t <tool>]... [--yolo] [--from <session>]"
	sessionCompletionUsage = "[<options>]"
	optionMarker           = "-"
)

type sessionOptionKind int

const (
	modelOption sessionOptionKind = iota
	capsOption
	toolOption
	yoloOption
	sourceOption
)

type sessionOption struct {
	kind  sessionOptionKind
	names []string
}

var sessionOptions = []sessionOption{
	{kind: modelOption, names: []string{"-m", "--model"}},
	{kind: capsOption, names: []string{"-c", "--caps"}},
	{kind: toolOption, names: []string{"-t", "--tool"}},
	{kind: yoloOption, names: []string{"--yolo"}},
	{kind: sourceOption, names: []string{"--from"}},
}

func (self sessionOption) takesValue() bool {
	return self.kind != yoloOption
}

func (self sessionOption) isRepeatable() bool {
	return self.kind == toolOption
}

func (self sessionOption) isUsedBy(start SessionStart) bool {
	switch self.kind {
	case modelOption:
		return start.ModelGlob != ""
	case capsOption:
		return start.CapFlags != ""
	case yoloOption:
		return start.IsYolo
	case sourceOption:
		return start.SourceSessionName != ""
	case toolOption:
		return false
	}

	return false
}

func (self sessionOption) matchName(partial string) (string, bool) {
	for _, name := range self.names {
		if strings.HasPrefix(name, partial) {
			return name, true
		}
	}

	return "", false
}

func (self SessionStart) withValue(option sessionOption, value string) SessionStart {
	switch option.kind {
	case modelOption:
		self.ModelGlob = value
	case capsOption:
		self.CapFlags = value
	case toolOption:
		self.Tools = append(slices.Clone(self.Tools), value)
	case yoloOption:
		self.IsYolo = true
	case sourceOption:
		self.SourceSessionName = value
	}

	return self
}

func findSessionOption(word string) (sessionOption, bool) {
	for _, option := range sessionOptions {
		if slices.Contains(option.names, word) {
			return option, true
		}
	}

	return sessionOption{}, false
}

func buildSessionCommand(
	name string,
	description string,
	environment commandEnvironment,
	startSession func(SessionStart) error,
) slash.Command {
	return slash.Command{
		Name:        name,
		Description: description,
		Run: func(_ slash.Context, arguments slash.Arguments) error {
			start, err := parseSessionStart(arguments.Fields)
			if err != nil {
				return err
			}
			return startSession(start)
		},
	}.
		WithArgumentUsage(sessionArgumentUsage).
		WithCompletionUsage(sessionCompletionUsage).
		WithArgumentChoices(func(writtenArguments []string, partial string) []slash.ArgumentChoice {
			return completeSessionArguments(environment, writtenArguments, partial)
		})
}

func parseSessionStart(fields []string) (SessionStart, error) {
	var start SessionStart
	for i := 0; i < len(fields); i++ {
		option, isOption := findSessionOption(fields[i])
		if !isOption {
			if strings.HasPrefix(fields[i], optionMarker) || start.ModelGlob != "" {
				return SessionStart{}, slash.BuildUsageError()
			}
			start.ModelGlob = fields[i]
			continue
		}
		if option.isUsedBy(start) && !option.isRepeatable() {
			return SessionStart{}, slash.BuildUsageError()
		}
		value := ""
		if option.takesValue() {
			i++
			if i == len(fields) || strings.HasPrefix(fields[i], optionMarker) {
				return SessionStart{}, slash.BuildUsageError()
			}
			value = fields[i]
		}
		start = start.withValue(option, value)
	}

	return start, nil
}

func completeSessionArguments(
	environment commandEnvironment,
	writtenArguments []string,
	partial string,
) []slash.ArgumentChoice {
	if count := len(writtenArguments); count > 0 {
		if option, isOption := findSessionOption(writtenArguments[count-1]); isOption && option.takesValue() {
			start, err := parseSessionStart(writtenArguments[:count-1])
			if err != nil || option.isUsedBy(start) {
				return nil
			}
			return listSessionValueChoices(environment, option, start, partial)
		}
	}

	start, err := parseSessionStart(writtenArguments)
	if err != nil {
		return nil
	}

	var choices []slash.ArgumentChoice
	for _, option := range sessionOptions {
		if option.isUsedBy(start) && !option.isRepeatable() || option.kind == yoloOption && environment.isYoloInherited {
			continue
		}
		if option.kind == toolOption && len(listUnlistedTools(environment, start)) == 0 {
			continue
		}
		if name, isMatching := option.matchName(partial); isMatching {
			choices = append(choices, slash.ArgumentChoice{
				Text:       name,
				Detail:     strutil.Uncapitalise(cli.FindOptionDescription(name)),
				TakesValue: option.takesValue(),
			})
		}
	}
	return choices
}

func listSessionValueChoices(
	environment commandEnvironment,
	option sessionOption,
	start SessionStart,
	partial string,
) []slash.ArgumentChoice {
	switch option.kind {
	case modelOption:
		var choices []slash.ArgumentChoice
		model.VisitMatchingSelections(partial, environment.getModelChoices(), func(selection string, choice model.Choice) {
			detail := strutil.Flatten(choice.Name)
			if choice.ContextWindowTokens > 0 {
				window := fmt.Sprintf(tr.ModelContextSize, util.FormatWholeThousands(choice.ContextWindowTokens))
				if detail != "" {
					detail += ", "
				}
				detail += window
			}
			choices = append(choices, slash.ArgumentChoice{Text: selection, Detail: detail})
		})
		return choices
	case capsOption:
		values := cli.ListCapsCompletions(partial, environment.getCustomCapFlags(), start.IsYolo || environment.isYoloInherited)
		choices := make([]slash.ArgumentChoice, len(values))
		for i, flags := range values {
			var names []string
			for _, flag := range flags {
				names = append(names, caps.DescribeFlag(string(flag)))
			}
			choices[i] = slash.ArgumentChoice{Text: flags, Detail: strings.Join(names, ", ")}
		}
		return choices
	case sourceOption:
		if environment.getSessionChoices != nil {
			return slash.MatchChoices(partial, environment.getSessionChoices())
		}
	case toolOption:
		return slash.MatchChoices(partial, listUnlistedTools(environment, start))
	case yoloOption:
		return nil
	}
	return nil
}

func listUnlistedTools(environment commandEnvironment, start SessionStart) []slash.ArgumentChoice {
	return slices.DeleteFunc(slices.Clone(environment.toolChoices), func(choice slash.ArgumentChoice) bool {
		return slices.Contains(start.Tools, choice.Text)
	})
}
