package harness

import (
	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/preview"
	"crdx.org/oh/pkg/ui/modal"
)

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
			Intent:     child.Intent,
			LastIntent: child.LastIntent,
			IsTimed:    child.IsTimed,
			Duration:   child.Duration,
			EndedAt:    child.EndedAt,
			ToolCalls:  child.ToolCalls,
		})
	}
	return progress
}

func (self *childState) clearChatCache() {
	self.chatCache = nil
}

func (self *App) subagentConversation(name string) (modal.Content, error) {
	chat := self.children.chatCache[name]
	if chat == nil {
		chat = &preview.Watch{Directory: self.children.directory, Name: name, Currency: self.display.tariff.Currency}
		if self.children.chatCache == nil {
			self.children.chatCache = map[string]*preview.Watch{}
		}
		self.children.chatCache[name] = chat
	}
	delta, isRunning, err := self.children.manager.ReadConversation(name, chat.Refresh)
	if err != nil {
		return modal.Content{}, err
	}
	view, _ := self.views.Current()
	options := preview.Options{IsRunning: isRunning, Delta: delta, Reasoning: self.display.reasoningRendering, View: view}
	content := modal.Content{
		Title:         commands.SubagentLabel(name, ""),
		StartAtBottom: true,
		Body: func(columns int) []string {
			return chat.Rows(columns, options)
		},
	}
	for _, child := range self.subagentProgress() {
		if child.Name == name {
			content.Title = commands.SubagentLabel(name, child.Alias)
			content.Status = child.FrameStatus()
		}
	}
	return content, nil
}
