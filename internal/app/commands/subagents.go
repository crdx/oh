package commands

import (
	"slices"
	"time"

	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/explorer"
	"crdx.org/oh/pkg/ui/modal"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

type Subagents struct {
	Progress     func() []SubagentProgress
	Conversation func(name string) (modal.Content, error)
}

type SubagentProgress struct {
	Name      string
	Alias     string
	State     string
	Failure   string
	IsLive    bool
	Model     string
	IsTimed   bool
	Duration  time.Duration
	ToolCalls int
}

func (self Subagents) isConfigured() bool {
	return self.Progress != nil && self.Conversation != nil
}

func subagentCommands(subagents Subagents) []slash.Command {
	return []slash.Command{subagentsCommand(subagents)}
}

const SubagentsCommandName = "subs"

func subagentsCommand(subagents Subagents) slash.Command {
	return slash.Command{
		Name:        SubagentsCommandName,
		Description: tr.SubagentsDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if len(arguments.Fields) != 0 {
				return slash.Usage()
			}
			context.Dialog(subagentsDialog(subagents))
			return nil
		},
	}
}

func subagentsDialog(subagents Subagents) *explorer.View {
	items := subagentItems(subagents)
	initialItem := ""
	if len(items) > 0 {
		initialItem = items[len(items)-1].Key
	}
	for _, item := range items {
		if item.Heading == tr.RunningHeading {
			initialItem = item.Key
		}
	}
	return explorer.New(explorer.Options{
		Title:       tr.SubagentsDialogTitle,
		Empty:       tr.NoSubagents,
		InitialItem: initialItem,
		Items:       func() []explorer.Item { return subagentItems(subagents) },
		Open: func(name string) overlay.Content {
			return modal.Live(func() (modal.Content, error) { return subagents.Conversation(name) })
		},
	})
}

func subagentItems(subagents Subagents) []explorer.Item {
	var runningItems, finishedItems []explorer.Item
	for _, child := range subagents.Progress() {
		item := explorer.Item{
			Key:     child.Name,
			Heading: tr.FinishedHeading,
			Label:   SubagentLabel(child.Name, child.Alias),
			Status:  child.Status(),
		}
		if child.IsLive {
			item.Heading = tr.RunningHeading
			runningItems = append(runningItems, item)
		} else {
			finishedItems = append(finishedItems, item)
		}
	}
	return slices.Concat(runningItems, finishedItems)
}

func SubagentLabel(name string, alias string) string {
	title := strutil.Flatten(subagentrecord.Title(name, alias))
	if emoji := session.Emoji(name); emoji != "" {
		return emoji + " " + title
	}
	return title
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
