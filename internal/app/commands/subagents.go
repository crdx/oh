package commands

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/app/modal"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/internal/util/strutil"
)

type Subagents struct {
	List     func() []SubagentListing
	Progress func() []SubagentProgress
	Show     func(name string) error
}

type SubagentProgress struct {
	Name       string
	Alias      string
	State      string
	Failure    string
	IsLive     bool
	Model      string
	IsTimed    bool
	Duration   time.Duration
	Intent     string
	ToolCalls  int
	LastIntent string
}

type SubagentListing struct {
	Name      string
	Intent    string
	IsMissing bool
}

func (self Subagents) isConfigured() bool {
	return self.List != nil && self.Progress != nil && self.Show != nil
}

func subagentCommands(subagents Subagents) []slash.Command {
	return []slash.Command{
		subagentsCommand(subagents),
		subagentCommand(subagents),
	}
}

func subagentsCommand(subagents Subagents) slash.Command {
	return slash.Command{
		Name:        "subs",
		Description: tr.SubagentsDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if len(arguments.Fields) != 0 {
				return slash.Usage()
			}
			return modal.ShowLive(context.Dialog, func() (modal.Content, error) {
				var activities activityList
				for _, child := range subagents.Progress() {
					activities.add(child.IsLive, subagentrecord.Title(child.Name, child.Alias), child.Status(),
						style.Dim(strutil.Flatten(child.Model)), subagentDetail(child),
					)
				}
				return activities.dialog(tr.SubagentsDialogTitle, tr.NoSubagents), nil
			})
		},
	}
}

const catSubagentAction = "cat"

func subagentCommand(subagents Subagents) slash.Command {
	return slash.Command{
		Name:        "sub",
		Description: tr.SubagentDescription,
		Run: func(_ slash.Context, arguments slash.Arguments) error {
			action, name, isNamed := strings.Cut(arguments.Text, " ")
			name = strings.TrimSpace(name)
			if action != catSubagentAction || !isNamed || name == "" || strings.ContainsAny(name, " \t") {
				return slash.Usage()
			}
			if !slices.ContainsFunc(subagents.List(), func(child SubagentListing) bool { return child.Name == name }) {
				return fmt.Errorf(tr.NoSubagentNamed, name)
			}
			return subagents.Show(name)
		},
	}.
		WithArgumentUsage(catSubagentAction + " <name>").
		WithArgumentChoices(func(writtenArguments []string, partial string) []slash.ArgumentChoice {
			switch {
			case len(writtenArguments) == 0:
				return slash.MatchingChoices(partial, []slash.ArgumentChoice{{Text: catSubagentAction, Detail: tr.SubagentCatAction, TakesValue: true}})
			case len(writtenArguments) == 1 && writtenArguments[0] == catSubagentAction:
				var choices []slash.ArgumentChoice
				for _, child := range subagents.List() {
					if !child.IsMissing {
						choices = append(choices, slash.ArgumentChoice{Text: child.Name, Detail: strutil.Flatten(child.Intent)})
					}
				}
				return slash.MatchingChoices(partial, choices)
			default:
				return nil
			}
		}).
		WithCompletionUsage("<action>")
}

func (self SubagentProgress) Status() string {
	duration := activityLabel(activityTime(self.Duration, self.IsTimed), self.State)
	switch self.State {
	case string(subagentrecord.Failed):
		return style.Failure(duration)
	case string(subagentrecord.Stopped), string(subagentrecord.Stopping), string(subagentrecord.Ended):
		return style.Warning(duration)
	}
	if self.IsLive {
		return style.Normal(duration)
	}
	return style.Dim(duration)
}

func subagentDetail(child SubagentProgress) string {
	var parts []string
	if child.Intent != "" {
		parts = append(parts, style.Reasoning(strutil.Flatten(child.Intent)))
	}
	if activity := subagentActivity(child); activity != "" {
		parts = append(parts, style.Dim(activity))
	}
	return strings.Join(parts, "  ")
}

func subagentActivity(child SubagentProgress) string {
	if !child.IsTimed {
		return ""
	}
	activity := util.Plural(child.ToolCalls, tr.ToolCallNoun)
	if child.IsLive && child.LastIntent != "" {
		activity = fmt.Sprintf(tr.LastIntent, activity, strutil.Flatten(child.LastIntent))
	}
	return activity
}
