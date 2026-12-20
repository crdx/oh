package toolset

import "slices"

type builtin struct {
	name             string
	isHeadless       bool
	isCompletable    bool
	isBackgroundable bool
	startsTasks      bool
	isGated          bool
}

var builtins = []builtin{
	{name: "read", isHeadless: true, isCompletable: true},
	{name: "ls", isHeadless: true, isCompletable: true},
	{name: "find", isHeadless: true, isCompletable: true, isBackgroundable: true},
	{name: "grep", isHeadless: true, isCompletable: true, isBackgroundable: true, startsTasks: true},
	{name: "write", isHeadless: true, isCompletable: true},
	{name: "edit", isHeadless: true, isCompletable: true},
	{name: "bash", isHeadless: true, isCompletable: true, isBackgroundable: true, startsTasks: true},
	{name: "task", isCompletable: true},
	{name: "forward"},
	{name: "wait"},
	{name: "subagent"},
	{name: "title", isCompletable: true},
	{name: "lookup", isCompletable: true, isBackgroundable: true, startsTasks: true, isGated: true},
	{name: "fetch", isCompletable: true, isGated: true},
}

var (
	HeadlessTools       = builtinNames(func(tool builtin) bool { return tool.isHeadless })
	CompletableNames    = builtinNames(func(tool builtin) bool { return tool.isCompletable })
	BackgroundableNames = builtinNames(func(tool builtin) bool { return tool.isBackgroundable })
	TaskStartingNames   = builtinNames(func(tool builtin) bool { return tool.startsTasks })
	GatedNames          = builtinNames(func(tool builtin) bool { return tool.isGated })
)

func IsBuiltin(name string) bool {
	return slices.ContainsFunc(builtins, func(tool builtin) bool { return tool.name == name })
}

func builtinNames(isIncluded func(builtin) bool) []string {
	var names []string
	for _, tool := range builtins {
		if isIncluded(tool) {
			names = append(names, tool.name)
		}
	}
	return names
}
