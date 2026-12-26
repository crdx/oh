package umwelt

import (
	"maps"
	"slices"

	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/app/prompt"
	"crdx.org/oh/internal/app/skill"
	"crdx.org/oh/pkg/agent"
)

type staticContextSources struct {
	systemFiles    []contextsource.Source
	projectFiles   []contextsource.Source
	systemSources  []contextsource.Source
	sessionSources []contextsource.Source
	texts          map[string]string
}

func identifyStaticContextSources(sources prompt.Sources, skillCount int) staticContextSources {
	texts := sources.Parts.CollectTexts()
	context := staticContextSources{texts: texts}
	for _, file := range sources.Files {
		fileSource := contextsource.BuildFileFromBytes(file.Path, len(texts[file.Path]))
		if file.IsSystem {
			context.systemFiles = append(context.systemFiles, fileSource)
		} else {
			context.projectFiles = append(context.projectFiles, fileSource)
		}
	}
	context.systemSources = []contextsource.Source{
		contextsource.BuildKindFromBytes(contextsource.EnvironmentInstructions, len(texts[string(contextsource.EnvironmentInstructions)])),
	}
	if guidance := texts[string(contextsource.ModelGuidance)]; guidance != "" {
		context.systemSources = append(context.systemSources, contextsource.BuildKindFromBytes(contextsource.ModelGuidance, len(guidance)))
	}
	if catalogue := texts[string(contextsource.SkillDefinitions)]; catalogue != "" {
		context.sessionSources = append(context.sessionSources, contextsource.BuildCountedFromBytes(contextsource.SkillDefinitions, skillCount, len(catalogue)))
	}
	return context
}

func buildCurrentContextSources(
	staticSources staticContextSources,
	toolSource *contextsource.Source,
	events []agent.Event,
) commands.ContextSources {
	texts := make(map[string]string, len(staticSources.texts))
	maps.Copy(texts, staticSources.texts)
	systemSources := slices.Clone(staticSources.systemSources)
	systemSources = append(systemSources, staticSources.systemFiles...)
	if toolSource != nil {
		systemSources = append(systemSources, *toolSource)
	}
	sessionSources := slices.Clone(staticSources.sessionSources)
	for _, loadedSkill := range skill.ListLoadedSkills(events) {
		sessionSources = append(sessionSources, loadedSkill.Source)
		texts[loadedSkill.Source.GetKey()] = loadedSkill.Text
	}
	return commands.ContextSources{
		SystemSources:  systemSources,
		ProjectSources: slices.Clone(staticSources.projectFiles),
		SessionSources: sessionSources,
		Texts:          texts,
	}
}
