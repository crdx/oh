package config

import (
	"reflect"
	"testing"
)

func TestReachOfNamesWhenASettingLands(t *testing.T) {
	cases := map[string]Reach{
		"input.speed_dial":                      ReachLive,
		"ui.theme.dim":                          ReachLive,
		"editor.command":                        ReachLive,
		"snippet.fix":                           ReachLive,
		"grants.deny":                           ReachNextRun,
		"grants.read":                           ReachNextRun,
		"skill.include":                         ReachNextRun,
		"provider.ollama":                       ReachNextRun,
		"agent.forward_hostname":                ReachNextRun,
		"experimental.maximum_running_tasks":    ReachLive,
		"experimental.background_after_seconds": ReachLive,
		"debug.stalls":                          ReachNextRun,
		"debug.cpu_profile":                     ReachNextRun,
		"debug.heap_profile":                    ReachNextRun,
		"debug.wire":                            ReachNextSession,
		"subagent.concurrency":                  ReachLive,
		"subagent.free":                         ReachLive,
		"subagent.model":                        ReachLive,
		"experimental.render_image_previews":    ReachNextRun,
		"experimental.shared_history":           ReachLive,
		"experimental.enter_interrupts":         ReachLive,
		"experimental.user_command_timeout":     ReachLive,
		"experimental.response_timeout":         ReachLive,
		"experimental.stream_idle_timeout":      ReachLive,
		"experimental.subagent_debounce":        ReachLive,
		"agent.resync":                          ReachLive,
		"ui.currency":                           ReachLive,
		"default.caps":                          ReachNextSession,
		"agent.model":                           ReachNextSession,
		"agent.round_robin":                     ReachNextSession,
		"default.effort":                        ReachNextSession,
		"grants":                                ReachNextRun,
		"":                                      ReachLive,
	}

	for setting, want := range cases {
		if got := ReachOf(setting); got != want {
			t.Errorf("%q reaches %d, want %d", setting, got, want)
		}
	}
}

func TestEveryConfigTableSaysWhenItLands(t *testing.T) {
	liveTables := map[string]bool{
		"version":      true,
		"editor":       true,
		"input":        true,
		"snippet":      true,
		"bar":          true,
		"ui":           true,
		"tool":         true,
		"experimental": true,
		"subagent":     true,
	}

	for field := range reflect.TypeFor[Config]().Fields() {
		table, isTagged := field.Tag.Lookup("toml")
		if !isTagged {
			continue
		}
		if _, isWaiting := reaches[table]; isWaiting {
			continue
		}
		if !liveTables[table] {
			t.Errorf("[%s] says nothing about when it lands: add it to reaches or to this test", table)
		}
	}
}
