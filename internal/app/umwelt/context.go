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
	texts := sources.Parts.Texts()
	context := staticContextSources{texts: texts}
	for _, file := range sources.Files {
		fileSource := contextsource.FileFromBytes(file.Path, len(texts[file.Path]))
		if file.IsSystem {
			context.systemFiles = append(context.systemFiles, fileSource)
		} else {
			context.projectFiles = append(context.projectFiles, fileSource)
		}
	}
	context.systemSources = []contextsource.Source{
		contextsource.KindFromBytes(contextsource.EnvironmentInstructions, len(texts[string(contextsource.EnvironmentInstructions)])),
	}
	if guidance := texts[string(contextsource.ModelGuidance)]; guidance != "" {
		context.systemSources = append(context.systemSources, contextsource.KindFromBytes(contextsource.ModelGuidance, len(guidance)))
	}
	if catalogue := texts[string(contextsource.SkillDefinitions)]; catalogue != "" {
		context.sessionSources = append(context.sessionSources, contextsource.CountedFromBytes(contextsource.SkillDefinitions, skillCount, len(catalogue)))
	}
	return context
}

func currentContextSources(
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
	for _, loadedSkill := range skill.LoadedSkills(events) {
		sessionSources = append(sessionSources, loadedSkill.Source)
		texts[loadedSkill.Source.Key()] = loadedSkill.Text
	}
	return commands.ContextSources{
		SystemSources:  systemSources,
		ProjectSources: slices.Clone(staticSources.projectFiles),
		SessionSources: sessionSources,
		Texts:          texts,
	}
}
