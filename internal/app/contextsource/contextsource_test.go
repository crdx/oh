package contextsource

import "testing"

func TestContextSourcesEstimateTokensFromBytes(t *testing.T) {
	file := FileFromBytes("/config/SYSTEM.md", 2_800)
	if file.Key() != "/config/SYSTEM.md" || file.EstimatedTokens != 1_001 {
		t.Errorf("got file source %+v", file)
	}

	umwelt := KindFromBytes(EnvironmentInstructions, 1_400)
	if umwelt.Key() != string(EnvironmentInstructions) || umwelt.EstimatedTokens != 501 {
		t.Errorf("got umwelt source %+v", umwelt)
	}
}

func TestASourceIsKeyedByItsPathOrElseItsKind(t *testing.T) {
	for _, test := range []struct {
		source Source
		want   string
	}{
		{source: Source{Kind: ModelGuidance}, want: "model_guidance"},
		{source: Source{Kind: SkillDefinitions, Count: 26}, want: "skill_definitions"},
		{source: Source{Path: "/skills/one/SKILL.md"}, want: "/skills/one/SKILL.md"},
	} {
		if got := test.source.Key(); got != test.want {
			t.Errorf("got %q, want %q", got, test.want)
		}
	}
}

func TestPromptPartsRenderTheSameTextForThePromptAndItsSources(t *testing.T) {
	parts := PromptParts{
		{Source: string(EnvironmentInstructions), Text: "left"},
		{Text: "# Project Context"},
		{Source: "/workspace/AGENTS.md", Text: "outside"},
		{Source: string(EnvironmentInstructions), Text: "right"},
	}
	if got := parts.Text(); got != "left\n\n# Project Context\n\noutside\n\nright" {
		t.Errorf("prompt = %q", got)
	}
	got := parts.Texts()
	if len(got) != 2 || got[string(EnvironmentInstructions)] != "left\n\nright" || got["/workspace/AGENTS.md"] != "outside" {
		t.Errorf("texts = %q", got)
	}
}
