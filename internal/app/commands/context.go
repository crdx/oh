package commands

import (
	"path/filepath"

	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/skill"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/explorer"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

const systemPromptKey = "system_prompt"

type ContextSources struct {
	SystemSources  []contextsource.Source
	ProjectSources []contextsource.Source
	SessionSources []contextsource.Source
	Texts          map[string]string
	SystemPrompt   string
}

type contextGroup struct {
	heading string
	sources []contextsource.Source
}

func (self ContextSources) listGroups() []contextGroup {
	return []contextGroup{
		{heading: tr.SystemContextHeading, sources: self.SystemSources},
		{heading: tr.ProjectContextHeading, sources: self.ProjectSources},
		{heading: tr.SessionContextHeading, sources: self.SessionSources},
	}
}

func (self ContextSources) find(key string) (contextsource.Source, bool) {
	for _, group := range self.listGroups() {
		for _, source := range group.sources {
			if source.GetKey() == key {
				return source, true
			}
		}
	}
	return contextsource.Source{}, false
}

func buildContextCommand(getSources func() ContextSources) slash.Command {
	return slash.Command{
		Name:        "ctx",
		Description: tr.ContextDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if len(arguments.Fields) != 0 {
				return slash.BuildUsageError()
			}

			context.OpenDialog(buildContextDialog(getSources))
			return nil
		},
	}
}

func buildContextDialog(getSources func() ContextSources) *explorer.View {
	return explorer.New(explorer.Options{
		Title: tr.ContextDialogTitle,
		Empty: tr.NoContextSources,
		Items: func() []explorer.Item { return buildContextItems(getSources()) },
		Open: func(key string) overlay.Content {
			return document.LoadLive(func() (document.Content, error) { return buildContextPane(getSources(), key), nil })
		},
	})
}

func buildContextItems(sources ContextSources) []explorer.Item {
	var items []explorer.Item
	for _, group := range sources.listGroups() {
		for _, source := range group.sources {
			items = append(items, explorer.Item{
				Key:     source.GetKey(),
				Heading: group.heading,
				Label:   formatContextLabel(source),
				Status:  formatEstimatedTokens(source.EstimatedTokens),
			})
		}
	}
	if sources.SystemPrompt != "" {
		items = append(items, explorer.Item{
			Key:     systemPromptKey,
			Heading: tr.PromptHeading,
			Label:   tr.SystemPromptItem,
			Status:  formatEstimatedTokens(util.EstimateTokenCount(len(sources.SystemPrompt))),
		})
	}
	return items
}

func formatEstimatedTokens(tokens int64) string {
	return style.Dim(util.FormatEstimatedTokens(tokens))
}

func formatContextLabel(source contextsource.Source) string {
	if source.Path != "" {
		if name, isSkill := skill.ParseNameFromPath(source.Path); isSkill {
			return style.Skill(name)
		}
		return filepath.Base(source.Path)
	}

	switch source.Kind {
	case contextsource.EnvironmentInstructions:
		return tr.EnvironmentContextLabel
	case contextsource.ModelGuidance:
		return tr.GuidanceContextLabel
	case contextsource.SkillDefinitions:
		return util.Pluralise(source.Count, tr.SkillContextNoun)
	case contextsource.ToolDefinitions:
		return util.Pluralise(source.Count, tr.ToolContextNoun)
	}
	return string(source.Kind)
}

func buildContextPane(sources ContextSources, key string) document.Content {
	if key == systemPromptKey {
		return document.Content{Body: document.BuildText(edit.MakeDrawable(sources.SystemPrompt))}
	}

	var status string
	if source, found := sources.find(key); found && source.Path != "" {
		status = style.Dim(source.Path)
	}
	text, isKnown := sources.Texts[key]
	if !isKnown {
		return document.Content{Status: status, Body: document.BuildText(style.Subtle(tr.UnknownContextText))}
	}
	return document.Content{Status: status, Body: document.BuildText(edit.MakeDrawable(text))}
}
