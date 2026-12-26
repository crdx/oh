package umwelt

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/app/prompt"
	"crdx.org/oh/pkg/agent"
)

func TestStaticContextSourcesAccountForEveryPromptContribution(t *testing.T) {
	const systemPath, projectPath = "/config/SYSTEM.md", "/workspace/AGENTS.md"
	sources := prompt.Sources{
		Files: []prompt.File{{Path: systemPath, IsSystem: true}, {Path: projectPath}},
		Parts: contextsource.PromptParts{
			{Source: string(contextsource.EnvironmentInstructions), Text: "umwelt"},
			{Source: string(contextsource.ModelGuidance), Text: "guidance"},
			{Source: systemPath, Text: "system"},
			{Source: projectPath, Text: "project"},
			{Source: string(contextsource.SkillDefinitions), Text: "skills"},
		},
	}
	got := identifyStaticContextSources(sources, 2)
	if want := []contextsource.Source{contextsource.BuildFileFromBytes(systemPath, len("system"))}; !slices.Equal(got.systemFiles, want) {
		t.Errorf("system files = %v, want %v", got.systemFiles, want)
	}
	if want := []contextsource.Source{contextsource.BuildFileFromBytes(projectPath, len("project"))}; !slices.Equal(got.projectFiles, want) {
		t.Errorf("project files = %v, want %v", got.projectFiles, want)
	}
	wantSystemSources := []contextsource.Source{
		contextsource.BuildKindFromBytes(contextsource.EnvironmentInstructions, len("umwelt")),
		contextsource.BuildKindFromBytes(contextsource.ModelGuidance, len("guidance")),
	}
	if !slices.Equal(got.systemSources, wantSystemSources) {
		t.Errorf("system sources = %v, want %v", got.systemSources, wantSystemSources)
	}
	if want := []contextsource.Source{contextsource.BuildCountedFromBytes(contextsource.SkillDefinitions, 2, len("skills"))}; !slices.Equal(got.sessionSources, want) {
		t.Errorf("session sources = %v, want %v", got.sessionSources, want)
	}
}

func TestCurrentContextSourcesCombineEveryKindWithoutChangingTheFixedSources(t *testing.T) {
	staticSources := staticContextSources{
		systemFiles:    []contextsource.Source{{Path: "/config/SYSTEM.md", EstimatedTokens: 700}},
		projectFiles:   []contextsource.Source{{Path: "/workspace/AGENTS.md", EstimatedTokens: 400}},
		systemSources:  []contextsource.Source{{Kind: contextsource.EnvironmentInstructions, EstimatedTokens: 2_000}},
		sessionSources: []contextsource.Source{{Kind: contextsource.SkillDefinitions, Count: 1, EstimatedTokens: 300}},
	}
	toolSource := contextsource.Source{Kind: contextsource.ToolDefinitions, Count: 3, EstimatedTokens: 500}
	events := []agent.Event{
		{
			Kind:    agent.ToolCallRequestEvent,
			ID:      "skill",
			Name:    "read",
			Subject: "/skills/review/SKILL.md",
		},
		{
			Kind:   agent.ToolCallResultEvent,
			ID:     "skill",
			Name:   "read",
			Status: agent.SuccessStatus,
			Text:   strings.Repeat("s", 1_400),
		},
	}

	staticSources.texts = map[string]string{string(contextsource.EnvironmentInstructions): "umwelt"}
	got := buildCurrentContextSources(staticSources, &toolSource, events)
	want := commands.ContextSources{
		SystemSources: []contextsource.Source{
			{Kind: contextsource.EnvironmentInstructions, EstimatedTokens: 2_000},
			{Path: "/config/SYSTEM.md", EstimatedTokens: 700},
			{Kind: contextsource.ToolDefinitions, Count: 3, EstimatedTokens: 500},
		},
		ProjectSources: []contextsource.Source{{Path: "/workspace/AGENTS.md", EstimatedTokens: 400}},
		SessionSources: []contextsource.Source{
			{Kind: contextsource.SkillDefinitions, Count: 1, EstimatedTokens: 300},
			{Path: "/skills/review/SKILL.md", EstimatedTokens: 501},
		},
	}

	if !slices.Equal(got.SystemSources, want.SystemSources) ||
		!slices.Equal(got.ProjectSources, want.ProjectSources) ||
		!slices.Equal(got.SessionSources, want.SessionSources) {
		t.Errorf("context sources = %+v, want %+v", got, want)
	}
	if len(staticSources.systemSources) != 1 || len(staticSources.sessionSources) != 1 || len(staticSources.texts) != 1 {
		t.Errorf("static context sources were changed: %+v", staticSources)
	}
	wantTexts := map[string]string{
		string(contextsource.EnvironmentInstructions): "umwelt",
		"/skills/review/SKILL.md":                     strings.Repeat("s", 1_400),
	}
	if !maps.Equal(got.Texts, wantTexts) {
		t.Errorf("texts = %v, want %v", got.Texts, wantTexts)
	}
}
