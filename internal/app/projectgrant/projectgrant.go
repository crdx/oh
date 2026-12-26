package projectgrant

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/state"
	"crdx.org/oh/internal/util/pathutil"
	"crdx.org/oh/pkg/ui/style"
)

const storeFormat = 1

const (
	capsKind  = "caps"
	skillKind = "skill"
	toolKind  = "tool"
	hostKind  = "host"
)

type access map[string][]string

type store struct {
	Version  int               `json:"version"`
	Projects map[string]access `json:"projects"`
}

type item struct {
	kind  string
	value string
	label string
}

type Options struct {
	StorePath string
	Workspace *work.Space
	Request   config.ProjectRequest
	Warnings  io.Writer
	CanAsk    bool
	Ask       func(approval.Prompt) (bool, error)
}

func Review(options Options) (config.ProjectRequest, error) {
	request := listItems(options.Request)
	if len(request) == 0 {
		return options.Request, nil
	}

	var approvals store
	if err := state.Read(options.StorePath, storeFormat, &approvals); err != nil {
		return config.ProjectRequest{}, fmt.Errorf("%s: %w", options.StorePath, err)
	}

	project := options.Workspace.GetResolvedDir()
	current := approvals.Projects[project]
	additions := current.findLacking(request)
	source := disambiguate(pathutil.Shorten(options.Workspace.GetDir()) + "/oh.toml")

	switch {
	case len(additions) == 0:
	case !options.CanAsk:
		style.WriteWarningf(options.Warnings, tr.ProjectGrantsUnapproved, source, strings.Join(describe("%s %s", additions), ", "))
	default:
		isApproved, err := options.Ask(approval.Prompt{
			Label:  fmt.Sprintf(tr.ProjectGrantsQuestion, source),
			Detail: strings.Join(describe("%-5s  %s", additions), "\n"),
		})
		if err != nil {
			return config.ProjectRequest{}, err
		}
		if !isApproved {
			break
		}
		current = buildAccess(request)
		if err := approve(options.StorePath, project, current); err != nil {
			return config.ProjectRequest{}, err
		}
	}

	return current.limit(options.Request), nil
}

func approve(path string, project string, approval access) error {
	return state.Update(path, storeFormat, func(approvals *store) error {
		approvals.Version = storeFormat
		if approvals.Projects == nil {
			approvals.Projects = map[string]access{}
		}
		approvals.Projects[project] = approval
		return nil
	})
}

func listItems(request config.ProjectRequest) []item {
	var items []item
	for _, flag := range request.Caps {
		items = append(items, item{kind: capsKind, value: string(flag), label: caps.DescribeFlag(string(flag))})
	}
	for _, tool := range request.Tools {
		items = append(items, item{
			kind: toolKind, value: formatToolValue(tool), label: tool.Name + ": " + disambiguate(tool.Command),
		})
	}
	for _, path := range request.Skills {
		items = append(items, buildPathItem(skillKind, path))
	}
	for _, list := range shell.GetGrantLists(&request.Grants) {
		for _, path := range *list.Paths {
			items = append(items, buildPathItem(list.Kind, path))
		}
	}
	for _, host := range request.Hosts {
		items = append(items, item{kind: hostKind, value: host, label: disambiguate(host)})
	}
	return items
}

func buildPathItem(kind string, path string) item {
	value := pathutil.Canonicalise(path)
	return item{kind: kind, value: value, label: disambiguate(pathutil.Shorten(value))}
}

func formatToolValue(tool config.ProjectTool) string {
	return tool.Name + " " + tool.Digest
}

func buildAccess(items []item) access {
	approval := access{}
	for _, item := range items {
		approval[item.kind] = append(approval[item.kind], item.value)
	}
	return approval
}

func (self access) findLacking(items []item) []item {
	var additions []item
	for _, item := range items {
		if !slices.Contains(self[item.kind], item.value) {
			if item.kind == toolKind && self.hasEarlier(item) {
				item.label = fmt.Sprintf(tr.ProjectGrantsChanged, item.label)
			}
			additions = append(additions, item)
		}
	}
	return additions
}

func (self access) hasEarlier(tool item) bool {
	name, _, _ := strings.Cut(tool.value, " ")
	return slices.ContainsFunc(self[toolKind], func(value string) bool {
		return strings.HasPrefix(value, name+" ")
	})
}

func (self access) limit(request config.ProjectRequest) config.ProjectRequest {
	isPathWithheld := func(kind string) func(string) bool {
		return func(path string) bool { return !slices.Contains(self[kind], pathutil.Canonicalise(path)) }
	}
	for _, list := range shell.GetGrantLists(&request.Grants) {
		*list.Paths = slices.DeleteFunc(slices.Clone(*list.Paths), isPathWithheld(list.Kind))
	}
	request.Skills = slices.DeleteFunc(slices.Clone(request.Skills), isPathWithheld(skillKind))
	request.Caps = strings.Join(slices.DeleteFunc(strings.Split(request.Caps, ""), func(flag string) bool {
		return !slices.Contains(self[capsKind], flag)
	}), "")
	request.Hosts = slices.DeleteFunc(slices.Clone(request.Hosts), func(host string) bool {
		return !slices.Contains(self[hostKind], host)
	})
	request.Tools = slices.DeleteFunc(slices.Clone(request.Tools), func(tool config.ProjectTool) bool {
		return !slices.Contains(self[toolKind], formatToolValue(tool))
	})
	return request
}

func describe(format string, items []item) []string {
	rows := make([]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, fmt.Sprintf(format, item.kind, item.label))
	}
	return rows
}

func disambiguate(path string) string {
	if quotation := strconv.Quote(path); quotation != `"`+path+`"` {
		return quotation
	}
	return path
}
