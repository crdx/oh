package commands

import (
	"time"

	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/explorer"
	"crdx.org/oh/pkg/ui/overlay"
)

type Subagents struct {
	Progress     func() []SubagentProgress
	Conversation func(name string) (document.Content, error)
}

type SubagentProgress struct {
	Name     string
	Alias    string
	State    string
	Failure  string
	IsLive   bool
	Model    string
	Intent   string
	IsTimed  bool
	Duration time.Duration
	EndedAt  time.Time
}

func (self Subagents) isConfigured() bool {
	return self.Progress != nil && self.Conversation != nil
}

func buildSubagentCommands(subagents Subagents) []slash.Command {
	return []slash.Command{buildSubagentsCommand(subagents)}
}

const SubagentsCommandName = "subs"

func buildSubagentsCommand(subagents Subagents) slash.Command {
	return slash.Command{
		Name:        SubagentsCommandName,
		Description: tr.SubagentsDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if len(arguments.Fields) != 0 {
				return slash.BuildUsageError()
			}
			context.OpenDialog(buildSubagentsDialog(subagents))
			return nil
		},
	}
}

func buildSubagentsDialog(subagents Subagents) *explorer.View {
	return explorer.New(explorer.Options{
		Title:       tr.SubagentsDialogTitle,
		Empty:       tr.NoSubagents,
		InitialItem: chooseInitialActivityItem(buildSubagentItems(subagents)),
		Items:       func() []explorer.Item { return buildSubagentItems(subagents) },
		Open: func(name string) overlay.Content {
			return document.LoadLive(func() (document.Content, error) { return subagents.Conversation(name) })
		},
	})
}

func buildSubagentItems(subagents Subagents) []explorer.Item {
	var activities []activity
	for _, child := range subagents.Progress() {
		activities = append(activities, child.buildActivity())
	}
	return buildActivityItems(activities)
}

func FormatSubagentLabel(name string, alias string) string {
	animal, _ := session.ParseAnimal(name)
	return strutil.Flatten(subagentrecord.FormatTitle(withEmoji(name, animal), alias))
}

func withEmoji(name string, displayName string) string {
	if emoji := session.GetEmoji(name); emoji != "" {
		return displayName + " " + emoji
	}
	return displayName
}

func (self SubagentProgress) BuildSummary() document.Body {
	subject := self.buildActivity()
	return subject.renderFrameRows(
		strutil.Flatten(self.Intent),
		subject.formatStatus(),
		self.Model,
		formatActivityDetail(strutil.Flatten(self.Failure)),
	)
}

func (self SubagentProgress) buildActivity() activity {
	return activity{
		key:      self.Name,
		label:    FormatSubagentLabel(self.Name, self.Alias),
		state:    self.State,
		outcome:  resolveSubagentRowState(subagentrecord.State(self.State)),
		isLive:   self.IsLive,
		isHeld:   self.State == string(subagentrecord.Stopping),
		isTimed:  self.IsTimed,
		duration: self.Duration,
		endedAt:  self.EndedAt,
	}
}

func resolveSubagentRowState(state subagentrecord.State) dynamic.RowState {
	switch state {
	case subagentrecord.Done:
		return dynamic.Succeeded
	case subagentrecord.Failed:
		return dynamic.Failed
	case subagentrecord.Stopped, subagentrecord.Ended:
		return dynamic.Cancelled
	case subagentrecord.Running, subagentrecord.Stopping:
	}
	return dynamic.Running
}
