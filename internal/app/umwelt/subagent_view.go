package umwelt

import (
	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/preview"
	"crdx.org/oh/internal/app/segment/activeModel"
	"crdx.org/oh/internal/app/subagents"
	"crdx.org/oh/pkg/ui/document"
)

func (self *App) listSubagentProgress() []commands.SubagentProgress {
	if self.children.manager == nil {
		return nil
	}
	var progress []commands.SubagentProgress
	for _, child := range self.children.manager.ListProgress() {
		progress = append(progress, commands.SubagentProgress{
			Name:     child.Name,
			Alias:    child.Alias,
			State:    string(child.State),
			Failure:  child.Failure,
			IsLive:   child.State.IsLive(),
			Model:    formatChildModelLabel(child.Model),
			Intent:   child.Intent,
			IsTimed:  child.IsTimed,
			Duration: child.Duration,
			EndedAt:  child.EndedAt,
		})
	}
	return progress
}

func formatChildModelLabel(childModel subagents.ChildModel) string {
	name := childModel.Selection.Model
	if name == "" {
		name = childModel.Choice.ID
	}
	if name == "" {
		return childModel.Label
	}
	settings := activeModel.Settings{Name: name, IsFast: childModel.Selection.IsFast}
	if childModel.Selection.Effort != "" {
		settings.Effort = childModel.Selection.Effort
		settings.EffortLevels = childModel.Choice.EffortLevels
	}
	label := activeModel.RenderLabel(settings)
	if childModel.Label != "" {
		return childModel.Label + " (" + label + ")"
	}
	return label
}

func (self *childState) clearChatCache() {
	self.chatCache = nil
}

func (self *App) buildSubagentConversation(name string) (document.Content, error) {
	chat := self.children.chatCache[name]
	if chat == nil {
		chat = &preview.Watch{Directory: self.children.directory, Name: name}
		if self.children.chatCache == nil {
			self.children.chatCache = map[string]*preview.Watch{}
		}
		self.children.chatCache[name] = chat
	}
	delta, isRunning, err := self.children.manager.ReadConversation(name, chat.Refresh)
	if err != nil {
		return document.Content{}, err
	}
	view, _ := self.views.GetCurrent()
	options := preview.Options{IsRunning: isRunning, Delta: delta, Reasoning: self.display.reasoningRendering, View: view}
	content := document.Content{
		Title:         commands.FormatSubagentLabel(name, ""),
		StartAtBottom: true,
		Body: func(columns int) []string {
			return chat.RenderRows(columns, options)
		},
	}
	for _, child := range self.listSubagentProgress() {
		if child.Name == name {
			content.Title = commands.FormatSubagentLabel(name, child.Alias)
			content.Head = child.BuildSummary()
		}
	}
	return content, nil
}
