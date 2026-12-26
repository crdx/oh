package umwelt

import (
	"testing"

	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/subagents"
	"crdx.org/oh/pkg/ui/style"
)

func TestASubagentModelReadsLikeTheModelSegment(t *testing.T) {
	levels := []string{"low", "medium", "high", "xhigh", "max"}
	for _, test := range []struct {
		label      string
		childModel subagents.ChildModel
		want       string
	}{
		{
			"a model with its effort",
			subagents.ChildModel{
				Choice:    model.Choice{ID: "claude-opus-5-5", EffortLevels: levels},
				Selection: model.Selection{Model: "claude-opus-5-5", Effort: "high"},
			},
			"Opus 5.5 ·▫▫▪▫▫",
		},
		{
			"a model with no effort levels",
			subagents.ChildModel{
				Choice: model.Choice{ID: "claude-opus-5-5"},
			},
			"Opus 5.5",
		},
		{
			"a model whose effort was never recorded",
			subagents.ChildModel{
				Choice: model.Choice{ID: "claude-opus-5-5", EffortLevels: levels},
			},
			"Opus 5.5",
		},
		{
			"a labelled member",
			subagents.ChildModel{
				Choice:    model.Choice{ID: "claude-opus-5-5", EffortLevels: levels},
				Selection: model.Selection{Model: "claude-opus-5-5", Effort: "high"},
				Label:     "explorer",
			},
			"explorer (Opus 5.5 ·▫▫▪▫▫)",
		},
		{"no model at all", subagents.ChildModel{Label: "explorer"}, "explorer"},
	} {
		if got := style.Strip(formatChildModelLabel(test.childModel)); got != test.want {
			t.Errorf("%s reads %q, want %q", test.label, got, test.want)
		}
	}
}
