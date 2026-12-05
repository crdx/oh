package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/sessions"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/util/strutil"
)

const completeFlag = "--complete"

const (
	completeOption        = "option"
	completeModel         = "model"
	completeEffort        = "effort"
	completeStoredSession = "stored-session"
	completeAnySession    = "any-session"
	completeProvider      = "provider"
	completeCaps          = "caps"
	completeTool          = "tool"
	completeSetting       = "setting"
)

const (
	settingAssignment = "="
	settingAppend     = "+="
	settingTable      = "."
)

func completionRequest(args []string) (string, string, bool) {
	if len(args) == 0 || args[0] != completeFlag {
		return "", "", false
	}

	rest := args[1:]
	if len(rest) == 0 {
		return "", "", false
	}

	var word string
	if len(rest) > 1 {
		word = rest[1]
	}

	return rest[0], word, true
}

type Sources struct {
	ModelCachePath string
	SessionsDir    string
	ToolNames      []string
	CustomCapFlags string
	SettingKeys    []config.SettingKey
	IsLoggedIn     func(providerName string) bool
}

func WriteCompletions(out io.Writer, args []string, getSources func() Sources) bool {
	kind, word, isWanted := completionRequest(args)
	if !isWanted {
		return false
	}
	for _, completion := range completions(kind, word, getSources()) {
		_, _ = fmt.Fprintln(out, completion)
	}
	return true
}

func completions(kind string, word string, sources Sources) []string {
	switch kind {
	case completeOption:
		return optionCompletions(word, strutil.OptionNames(usage))
	case completeModel:
		return model.SelectionsMatching(word, model.SignedInChoices(sources.ModelCachePath, sources.IsLoggedIn))
	case completeEffort:
		return effortCompletions(word, model.SignedInChoices(sources.ModelCachePath, sources.IsLoggedIn))
	case completeStoredSession:
		return withPrefix(word, storedSessionNames(sources.SessionsDir))
	case completeAnySession:
		return withPrefix(word, anySessionNames(sources.SessionsDir))
	case completeProvider:
		return withPrefix(word, model.LoginProviderNames())
	case completeCaps:
		return CapsCompletions(word, sources.CustomCapFlags, false)
	case completeTool:
		return withPrefix(word, sources.ToolNames)
	case completeSetting:
		return settingCompletions(word, sources.SettingKeys)
	default:
		return nil
	}
}

func withPrefix(word string, candidates []string) []string {
	var matches []string

	for _, candidate := range candidates {
		if strings.HasPrefix(candidate, word) {
			matches = append(matches, candidate)
		}
	}

	return matches
}

func settingCompletions(word string, keys []config.SettingKey) []string {
	if name, _, isAssigned := strings.Cut(word, settingAssignment); isAssigned {
		return settingValueCompletions(word, strings.TrimSuffix(name, "+"), keys)
	}

	var completions []string
	for _, key := range keys {
		rest, isMatch := strings.CutPrefix(key.Name, word)
		if !isMatch {
			continue
		}
		if table, _, isNested := strings.Cut(rest, settingTable); isNested {
			if completion := word + table + settingTable; !slices.Contains(completions, completion) {
				completions = append(completions, completion)
			}
			continue
		}
		completions = append(completions, key.Name+settingAssignment)
		if key.IsAppendable {
			completions = append(completions, key.Name+settingAppend)
		}
	}

	return completions
}

func settingValueCompletions(word string, name string, keys []config.SettingKey) []string {
	index := slices.IndexFunc(keys, func(key config.SettingKey) bool { return key.Name == name })
	if index == -1 || !keys[index].IsBoolean {
		return nil
	}

	return withPrefix(word, []string{name + settingAssignment + "true", name + settingAssignment + "false"})
}

func optionCompletions(word string, options []string) []string {
	if word == "" {
		return withPrefix("--", options)
	}

	return withPrefix(word, options)
}

func effortCompletions(word string, choices []model.Choice) []string {
	modelQuery, effortQuery, _ := strings.Cut(word, "@")

	var efforts []string

	for _, choice := range model.RankedChoices(modelQuery, choices) {
		for _, effort := range model.EffortsMatching(effortQuery, choice.EffortLevels) {
			if !slices.Contains(efforts, effort) {
				efforts = append(efforts, effort)
			}
		}
	}

	return efforts
}

func storedSessionNames(directory string) []string {
	workspace, err := work.Current()
	if err != nil {
		return nil
	}

	names, err := sessions.NamesInWorkspace(directory, workspace)
	if err != nil {
		return nil
	}

	return names
}

func anySessionNames(directory string) []string {
	workspace, err := work.Current()
	if err != nil {
		return nil
	}

	names, err := sessions.AllNamesInWorkspace(directory, workspace)
	if err != nil {
		return nil
	}

	return names
}

func CapsCompletions(word string, customFlags string, isYolo bool) []string {
	flags := caps.AllFlags
	if isYolo {
		flags = (caps.All() &^ caps.Unconfined()).Flags()
	}

	return withPrefix(word, capsCompletions(flags+customFlags))
}

func capsCompletions(flags string) []string {
	sets := make([]string, 0, len(flags))

	for i := range flags {
		sets = append(sets, flags[:i+1])
	}

	return sets
}
