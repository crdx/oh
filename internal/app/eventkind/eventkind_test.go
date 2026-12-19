package eventkind

import (
	"testing"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/conditions"
	"crdx.org/oh/internal/app/environment"
	"crdx.org/oh/internal/app/hostcommand"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/internal/app/turn"
	"crdx.org/oh/pkg/agent"
)

func TestEveryHarnessNoticeIsToldAsTheKindOfNoteItIs(t *testing.T) {
	for kind, want := range map[agent.Kind]agent.NoteKind{
		caps.ModeChange:                    agent.EnvironmentNote,
		conditions.Change:                  agent.EnvironmentNote,
		environment.Change:                 agent.EnvironmentNote,
		toolset.AvailabilityChange:         agent.EnvironmentNote,
		pathgrant.Change:                   agent.EnvironmentNote,
		portgrant.ForwardChange:            agent.EnvironmentNote,
		turn.TimePassage:                   agent.EnvironmentNote,
		hostcommand.Ran:                    agent.HostCommandNote,
		turn.HarnessPoke:                   agent.PokeNote,
		subagentrecord.ReportsDelivered:    agent.SubagentNote,
		subagentrecord.AccessWithdrawnStop: agent.SubagentNote,
		agent.UserMessageEvent:             "",
		agent.ModelMessageEvent:            "",
		agent.ToolCallResultEvent:          "",
		agent.InterruptionEvent:            "",
		agent.FailureEvent:                 "",
		agent.SilentTurnEvent:              "",
		agent.StartupEvent:                 "",
		agent.CacheRebuildEvent:            "",
		agent.PrefixRewriteEvent:           "",
		agent.ModelReasoningEvent:          "",
		agent.ToolCallRequestEvent:         "",
		agent.StateChangeEvent:             "",
		agent.RetryingEvent:                "",
	} {
		if got := Of(kind).NoteKind; got != want {
			t.Errorf("%s: got %q, want %q", kind, got, want)
		}
	}
}

func TestEveryHarnessNoticeIsToldAsSomeKindOfNote(t *testing.T) {
	for kind, spec := range specs {
		if spec.IsNotice() != (spec.NoteKind != "") {
			t.Errorf("%s: is a notice %t, but is told as note %q", kind, spec.IsNotice(), spec.NoteKind)
		}
	}
}
