package harness

import (
	"fmt"
	"strings"

	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/modal"
	"crdx.org/oh/internal/app/preview"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/subagentview"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util/strutil"
	"crdx.org/oh/pkg/session"
)

func (self *App) listSubagents() []commands.SubagentListing {
	var listing []commands.SubagentListing
	for _, event := range self.recordedEvents {
		if event.Kind != subagentrecord.Started {
			continue
		}
		origin, _ := subagentrecord.DecodeOrigin(event)
		listing = append(listing, commands.SubagentListing{
			Name:      event.Subagent,
			Intent:    origin.Intent,
			IsMissing: !session.Exists(self.children.directory, event.Subagent),
		})
	}
	return listing
}

func (self *App) subagentProgress() []commands.SubagentProgress {
	if self.children.manager == nil {
		return nil
	}
	var progress []commands.SubagentProgress
	for _, child := range self.children.manager.Progress() {
		progress = append(progress, commands.SubagentProgress{
			Name:       child.Name,
			Alias:      child.Alias,
			State:      string(child.State),
			Failure:    child.Failure,
			IsLive:     child.State.IsLive(),
			Model:      child.Model,
			IsTimed:    child.IsTimed,
			Duration:   child.Duration,
			Intent:     child.Intent,
			ToolCalls:  child.ToolCalls,
			LastIntent: child.LastIntent,
		})
	}
	return progress
}

func (self *App) subagentStatus(name string) string {
	for _, child := range self.subagentProgress() {
		if child.Name == name {
			status := child.Status()
			if child.Failure != "" {
				status += style.Failure(", " + strutil.Flatten(child.Failure))
			}
			return status
		}
	}
	return ""
}

func (self *App) showSubagent(name string) error {
	view := subagentview.View{Directory: self.children.directory, Name: name, Currency: self.display.tariff.Currency}
	if self.runMode.isPlain {
		rows, err := subagentview.Read(view.Directory, name, view.Currency, self.screen.Columns())
		if err != nil {
			return err
		}
		self.screen.Line(strings.Join(rows, "\n"))
		return nil
	}
	return modal.ShowLive(self.showDialog, func() (modal.Content, error) {
		delta, isRunning, err := self.children.manager.ReadConversation(name, view.Refresh)
		if err != nil {
			return modal.Content{}, err
		}
		options := preview.Options{IsRunning: isRunning, Delta: delta, Reasoning: self.display.reasoningRendering}
		return modal.Content{
			Title:         fmt.Sprintf(tr.SubagentDialogTitle, name),
			Status:        self.subagentStatus(name),
			StartAtBottom: true,
			RenderRows: func(columns int) []string {
				return view.Rows(columns, options)
			},
		}, nil
	})
}
