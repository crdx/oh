package caps

import (
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/pkg/agent"
)

func TestARecordedModeIsReadBackAsItWasWritten(t *testing.T) {
	for _, grantedCaps := range []Set{Read, Read | Write, Read | Shell | Write | Git | Lookup | Network} {
		event := BuildModeEvent(grantedCaps)

		if event.Kind != ModeChange {
			t.Errorf("expected a mode change, got %q", event.Kind)
		}

		readBack, recorded := FindLastRecordedMode([]agent.Event{event})
		if !recorded || readBack != grantedCaps {
			t.Errorf("expected %s, got %s and %t", grantedCaps.FormatFlags(), readBack.FormatFlags(), recorded)
		}
	}
}

func TestTheLastRecordedModeIsTheOneThatCounts(t *testing.T) {
	events := []agent.Event{
		BuildModeEvent(Read | Write),
		{Kind: agent.UserMessageEvent, Text: "hello"},
		BuildModeEvent(Read | Shell),
		{Kind: agent.ModelMessageEvent, Text: "hi"},
	}

	if readBack, recorded := FindLastRecordedMode(events); !recorded || readBack != Read|Shell {
		t.Errorf("expected rx, got %s and %t", readBack.FormatFlags(), recorded)
	}
}

func TestAConversationThatNeverSaidItsModeSaysSo(t *testing.T) {
	events := []agent.Event{
		{Kind: agent.UserMessageEvent, Text: "hello"},
		{Kind: ModeChange, Text: "z"},
	}

	if readBack, recorded := FindLastRecordedMode(events); recorded || readBack != 0 {
		t.Errorf("expected nothing to be found, got %s and %t", readBack.FormatFlags(), recorded)
	}
}

func TestAModeChangeSaysWhatItSwapped(t *testing.T) {
	notice, said := FormatModeNotices(BuildModeToggleEvent(Git, Read|Write|Git))
	if !said || !slices.Equal(notice, []string{formatRepositoryNotice(true)}) {
		t.Errorf("expected %q, got %q and %t", formatRepositoryNotice(true), notice, said)
	}

	notice, said = FormatModeNotices(BuildModeToggleEvent(Write, Read))
	if !said || !slices.Equal(notice, []string{formatWorkspaceNotice(false)}) {
		t.Errorf("expected %q, got %q and %t", formatWorkspaceNotice(false), notice, said)
	}

	if notice, said := FormatModeNotices(BuildModeEvent(Read | Write)); said {
		t.Errorf("expected the opening mode to say nothing, got %q", notice)
	}
}

func TestACustomGroupModeCanBeRestoredAndRendered(t *testing.T) {
	mode := NewModeWithGroups(Read, "", ToolGroups{"a": {"weather"}})
	mode.ToggleGroup("a")
	event := mode.BuildEvent("a")

	grantedGroups, toolGroups, found := FindLastRecordedToolGroups([]agent.Event{event})
	if !found || grantedGroups != "a" || !slices.Equal(toolGroups["a"], []string{"weather"}) {
		t.Errorf("got groups %q, %#v and found %v", grantedGroups, toolGroups, found)
	}
	if notices, isShown := FormatModeNotices(event); !isShown || !slices.Equal(notices, []string{
		"The weather tool is now available.",
	}) {
		t.Errorf("got notices %q and shown %v", notices, isShown)
	}

	takenBack := RemoveModeFlag(event, "a")
	if notices, isShown := FormatModeNotices(takenBack); !isShown || !slices.Equal(notices, []string{
		"The weather tool is now refused.",
	}) {
		t.Errorf("got taken-back notices %q and shown %v", notices, isShown)
	}
}

func TestAChangeTakenBackLeavesTheOnesAfterItSayingWhatTheySaid(t *testing.T) {
	event := BuildModeToggleEvent(Write, Read|Git)
	said, _ := FormatModeNotices(event)

	event = RemoveModeFlag(event, Git.GetFlag())

	if again, _ := FormatModeNotices(event); !slices.Equal(again, said) {
		t.Errorf("expected %q, got %q", said, again)
	}

	if grantedCaps, _ := FindLastRecordedMode([]agent.Event{event}); grantedCaps != Read {
		t.Errorf("expected r, got %s", grantedCaps.FormatFlags())
	}
}

func TestATaskStoppedForARevokedPathNamesThePath(t *testing.T) {
	notice, isShown := FormatTaskStopNotice(BuildTaskStoppedForPathEvent("docs", "/reference"))
	if !isShown {
		t.Fatal("a task stopped for a revoked path said nothing")
	}
	if !strings.Contains(notice, "Task `docs`") || !strings.Contains(notice, "/reference") {
		t.Errorf("got %q, want it to code the task name and name the path", notice)
	}
}

func TestATaskStoppedForACapabilityStillNamesTheCapability(t *testing.T) {
	notice, isShown := FormatTaskStopNotice(BuildTaskStopEvent("docs", Write))
	if !isShown || !strings.Contains(notice, "Task `docs`") || !strings.Contains(notice, "read-only") {
		t.Errorf("got %q (shown %v), want the coded task name and capability reason preserved", notice, isShown)
	}
}

func TestATaskStoppedOnGitWithdrawalDoesNotClaimItWroteGit(t *testing.T) {
	notice, isShown := FormatTaskStopNotice(BuildTaskStopEvent("docs", Git))
	want := "Task `docs` stopped (g withdrawn while it had write access)."
	if !isShown || notice != want {
		t.Errorf("got %q (shown %t), want %q", notice, isShown, want)
	}
}

func TestEveryWithdrawalThatStopsATaskSaysWhy(t *testing.T) {
	for withdrawnCaps, want := range map[Set]string{
		Network: "Task `docs` stopped (network withdrawn).",
		Lookup:  "Task `docs` stopped (lookup refused).",
		Read:    "Task `docs` stopped (read access withdrawn).",
	} {
		if notice, isShown := FormatTaskStopNotice(BuildTaskStopEvent("docs", withdrawnCaps)); !isShown || notice != want {
			t.Errorf("got %q (shown %t), want %q", notice, isShown, want)
		}
	}
}
