package config

import "strings"

type Reach int

const (
	ReachLive Reach = iota
	ReachNextRun
	ReachNextSession
)

var reaches = map[string]Reach{
	"grant":        ReachNextRun,
	"skill":        ReachNextRun,
	"provider":     ReachNextRun,
	"debug":        ReachNextRun,
	"experimental": ReachNextRun,
	"default":      ReachNextSession,
	"agent":        ReachNextSession,
	"tool":         ReachNextSession,
}

var settingReaches = map[string]Reach{
	"agent.forward_hostname": ReachNextRun,
	"agent.resync":           ReachLive,
	"debug.wire":             ReachNextSession,
	"default.tool_output":    ReachLive,
	"tool.bash.proxy":        ReachLive,
	"tool.fetch.permission":  ReachLive,
	"tool.lookup.permission": ReachLive,
}

func ReachOf(setting string) Reach {
	for candidate := setting; candidate != ""; candidate = getParentSetting(candidate) {
		if reach, isListed := settingReaches[candidate]; isListed {
			return reach
		}
	}
	table, _, _ := strings.Cut(setting, ".")
	return reaches[table]
}

func getParentSetting(setting string) string {
	before, _, ok := strings.CutLast(setting, ".")
	if !ok {
		return ""
	}
	return before
}
