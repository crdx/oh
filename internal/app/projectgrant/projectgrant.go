package projectgrant

import (
	"fmt"
	"io"
	"regexp"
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

const (
	questionNote = "  # %s"
	warningNote  = " (%s)"
)

var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type access map[string][]string

type store struct {
	Version  int               `json:"version"`
	Projects map[string]access `json:"projects"`
}

type item struct {
	kind    string
	value   string
	setting string
	text    string
	note    string
}

type Options struct {
	StorePath string
	Workspace *work.Space
	Request   config.ProjectRequest
	Warnings  io.Writer
	CanAsk    bool
	Ask       func(approval.Prompt) (approval.Choice, error)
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

	switch {
	case len(additions) == 0:
	case !options.CanAsk:
		source := disambiguate(pathutil.Shorten(options.Workspace.GetDir()) + "/oh.toml")
		style.WriteWarningf(options.Warnings, tr.ProjectGrantsUnapproved, source, strings.Join(formatSettings(additions, warningNote), ", "))
	default:
		choice, err := options.Ask(approval.ForProject(formatSettings(additions, questionNote)))
		if err != nil {
			return config.ProjectRequest{}, err
		}
		if choice == approval.Deny {
			break
		}
		current = buildAccess(request)
		if choice == approval.AllowOnce {
			break
		}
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
		items = append(items, item{
			kind: capsKind, value: string(flag), setting: "default.caps", text: string(flag), note: caps.DescribeFlag(string(flag)),
		})
	}
	for _, path := range request.Skills {
		items = append(items, buildPathItem(skillKind, "skill.include", path))
	}
	for _, list := range shell.GetGrantLists(&request.Grants) {
		for _, path := range *list.Paths {
			items = append(items, buildPathItem(list.Kind, "grant."+list.Kind, path))
		}
	}
	for _, host := range request.Hosts {
		items = append(items, item{kind: hostKind, value: host, setting: "grant.host", text: host})
	}
	for _, tool := range request.Tools {
		items = append(items, item{
			kind: toolKind, value: formatToolValue(tool), setting: "tool." + formatKey(tool.Name) + ".command", text: formatCommand(tool),
		})
	}
	return items
}

func buildPathItem(kind string, setting string, path string) item {
	value := pathutil.Canonicalise(path)
	return item{kind: kind, value: value, setting: setting, text: pathutil.Shorten(value)}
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
				item.note = tr.ProjectGrantsChanged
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

func formatSettings(items []item, noteFormat string) []string {
	var settings []string
	for len(items) > 0 {
		setting := items[0].setting
		count := slices.IndexFunc(items, func(other item) bool { return other.setting != setting })
		if count < 0 {
			count = len(items)
		}
		settings = append(settings, formatSetting(items[:count], noteFormat))
		items = items[count:]
	}
	return settings
}

func formatSetting(items []item, noteFormat string) string {
	var texts, notes []string
	for _, item := range items {
		texts = append(texts, item.text)
		if item.note != "" {
			notes = append(notes, item.note)
		}
	}

	var value string
	switch items[0].kind {
	case capsKind:
		value = strconv.Quote(strings.Join(texts, ""))
	case toolKind:
		value = texts[0]
	default:
		value = formatList(texts)
	}
	setting := items[0].setting + " = " + value
	if len(notes) > 0 {
		setting += fmt.Sprintf(noteFormat, strings.Join(notes, ", "))
	}
	return setting
}

func formatCommand(tool config.ProjectTool) string {
	if script, isScript := tool.GetScript(); isScript {
		return strconv.Quote(script)
	}
	return formatList(tool.Command)
}

func formatList(values []string) string {
	quotations := make([]string, 0, len(values))
	for _, value := range values {
		quotations = append(quotations, strconv.Quote(value))
	}
	return "[" + strings.Join(quotations, ", ") + "]"
}

func formatKey(name string) string {
	if bareKey.MatchString(name) {
		return name
	}
	return strconv.Quote(name)
}

func disambiguate(path string) string {
	if quotation := strconv.Quote(path); quotation != `"`+path+`"` {
		return quotation
	}
	return path
}
