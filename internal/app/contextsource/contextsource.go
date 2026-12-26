package contextsource

import (
	"strings"

	"crdx.org/oh/internal/util"
)

type Kind string

const (
	EnvironmentInstructions Kind = "environment_instructions"
	ModelGuidance           Kind = "model_guidance"
	SkillDefinitions        Kind = "skill_definitions"
	ToolDefinitions         Kind = "tool_definitions"
)

type Source struct {
	Kind            Kind   `json:"kind,omitempty"`
	Count           int    `json:"count,omitempty"`
	Path            string `json:"path,omitempty"`
	EstimatedTokens int64  `json:"estimated_tokens,omitempty"`
}

func BuildKindFromBytes(kind Kind, bytes int) Source {
	return BuildCountedFromBytes(kind, 0, bytes)
}

func BuildCountedFromBytes(kind Kind, count int, bytes int) Source {
	return Source{
		Kind:            kind,
		Count:           count,
		EstimatedTokens: util.EstimateTokenCount(bytes),
	}
}

func BuildFileFromBytes(path string, bytes int) Source {
	return Source{
		Path:            path,
		EstimatedTokens: util.EstimateTokenCount(bytes),
	}
}

func (self Source) GetKey() string {
	if self.Path != "" {
		return self.Path
	}
	return string(self.Kind)
}

type PromptPart struct {
	Source string `json:"source,omitempty"`
	Text   string `json:"text"`
}

type PromptParts []PromptPart

func (self PromptParts) JoinText() string {
	parts := make([]string, 0, len(self))
	for _, part := range self {
		parts = append(parts, part.Text)
	}
	return strings.Join(parts, "\n\n")
}

func (self PromptParts) CollectTexts() map[string]string {
	sourceParts := make(map[string][]string)
	for _, part := range self {
		if part.Source != "" {
			sourceParts[part.Source] = append(sourceParts[part.Source], part.Text)
		}
	}
	texts := make(map[string]string, len(sourceParts))
	for source, parts := range sourceParts {
		texts[source] = strings.Join(parts, "\n\n")
	}
	return texts
}
