package commands

import (
	"strings"
	"time"

	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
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
	Name       string
	Alias      string
	State      string
	Failure    string
	IsLive     bool
	Model      string
	Intent     string
	LastIntent string
	IsTimed    bool
	Duration   time.Duration
	EndedAt    time.Time
	ToolCalls  int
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
	return explorer.New(explorer.Options{
		Title:       tr.SubagentsDialogTitle,
		Empty:       tr.NoSubagents,
		InitialItem: initialActivityItem(subagentItems(subagents)),
		Items:       func() []explorer.Item { return subagentItems(subagents) },
		Open: func(name string) overlay.Content {
			return modal.Live(func() (modal.Content, error) { return subagents.Conversation(name) })
		},
	})
}

func subagentItems(subagents Subagents) []explorer.Item {
	var activities []activity
	for _, child := range subagents.Progress() {
		activities = append(activities, child.activity())
	}
	return activityItems(activities)
}

func SubagentLabel(name string, alias string) string {
	title := strutil.Flatten(subagentrecord.Title(name, alias))
	if emoji := session.Emoji(name); emoji != "" {
		return emoji + " " + title
	}
	return title
}

func (self SubagentProgress) FrameStatus() string {
	subject := self.activity()
	return subject.frameStatus(
		subject.status(),
		activityDetail(strutil.Flatten(self.Model)),
		intentDetail(self.Intent),
		activityDetail(self.toolCallCount()),
		intentDetail(self.latestIntent()),
		activityDetail(strutil.Flatten(self.Failure)),
	)
}

func (self SubagentProgress) toolCallCount() string {
	if !self.IsTimed || self.ToolCalls == 0 {
		return ""
	}
	return util.Plural(self.ToolCalls, tr.ToolCallNoun)
}

func (self SubagentProgress) latestIntent() string {
	if !self.IsTimed || !self.IsLive {
		return ""
	}
	return self.LastIntent
}

func intentDetail(intent string) string {
	if strings.TrimSpace(intent) == "" {
		return ""
	}
	return style.Reasoning(strutil.Flatten(intent))
}

func (self SubagentProgress) activity() activity {
	return activity{
		key:      self.Name,
		label:    SubagentLabel(self.Name, self.Alias),
		state:    self.State,
		outcome:  subagentRowState(subagentrecord.State(self.State)),
		isLive:   self.IsLive,
		isHeld:   self.State == string(subagentrecord.Stopping),
		isTimed:  self.IsTimed,
		duration: self.Duration,
		endedAt:  self.EndedAt,
	}
}

func subagentRowState(state subagentrecord.State) dynamic.RowState {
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
