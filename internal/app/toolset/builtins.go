package toolset

import "slices"

type builtin struct {
	name             string
	isHeadless       bool
	isCompletable    bool
	isBackgroundable bool
	isGated          bool
	isOptIn          bool
}

var builtins = []builtin{
	{name: "read", isHeadless: true, isCompletable: true},
	{name: "ls", isHeadless: true, isCompletable: true},
	{name: "find", isHeadless: true, isCompletable: true, isBackgroundable: true},
	{name: "grep", isHeadless: true, isCompletable: true, isBackgroundable: true},
	{name: "write", isHeadless: true, isCompletable: true},
	{name: "edit", isHeadless: true, isCompletable: true},
	{name: "bash", isHeadless: true, isCompletable: true, isBackgroundable: true},
	{name: "task", isCompletable: true},
	{name: "forward"},
	{name: "subagent"},
	{name: "title", isCompletable: true},
	{name: "lookup", isCompletable: true, isBackgroundable: true, isGated: true},
	{name: "fetch", isCompletable: true, isGated: true},
	{name: "draw", isOptIn: true},
}

var (
	HeadlessTools       = listBuiltinNames(func(tool builtin) bool { return tool.isHeadless })
	CompletableNames    = listBuiltinNames(func(tool builtin) bool { return tool.isCompletable })
	BackgroundableNames = listBuiltinNames(func(tool builtin) bool { return tool.isBackgroundable })
	GatedNames          = listBuiltinNames(func(tool builtin) bool { return tool.isGated })
	OptInNames          = listBuiltinNames(func(tool builtin) bool { return tool.isOptIn })
)

func IsBuiltin(name string) bool {
	return slices.ContainsFunc(builtins, func(tool builtin) bool { return tool.name == name })
}

func listBuiltinNames(isIncluded func(builtin) bool) []string {
	var names []string
	for _, tool := range builtins {
		if isIncluded(tool) {
			names = append(names, tool.name)
		}
	}
	return names
}
