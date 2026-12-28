package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/command"
	"crdx.org/oh/pkg/tool/middleware/async"
)

const (
	toolsSetting      = "tool"
	proxySetting      = "proxy"
	permissionSetting = "permission"
	enabledSetting    = "enabled"
	protocolSetting   = "protocol"
	argvProtocol      = "argv"
	jsonLinesProtocol = "jsonl"
)

var bashOnlySettings = []string{proxySetting}

type ToolConfig struct {
	IsOffered        *bool             `toml:"enabled"`
	IsGranted        bool              `toml:"granted"`
	IsBackgroundable *bool             `toml:"background"`
	Proxy            Permission        `toml:"proxy"`
	Description      string            `toml:"description"`
	Command          ToolCommand       `toml:"command"`
	Parameters       []CustomParameter `toml:"parameters"`
	Subject          string            `toml:"subject"`
	Timeout          time.Duration     `toml:"timeout"`
	Concurrency      int               `toml:"concurrency"`
	Permission       Permission        `toml:"permission"`
	Protocol         string            `toml:"protocol"`
	Group            string            `toml:"group"`
	Version          int               `toml:"version"`
}

type ToolCommand []string

const (
	scriptName    = "script"
	notAPathStart = " "
)

var scriptShell = ToolCommand{"bash", "-euo", "pipefail", "-c"}

type Permission struct {
	Rule    string
	Timeout time.Duration
}

type CustomParameter struct {
	Name        string   `toml:"name"`
	Kind        string   `toml:"kind"`
	Description string   `toml:"description"`
	Values      []string `toml:"values"`
	Example     string   `toml:"example"`
	IsOptional  bool     `toml:"optional"`
}

func (self *ToolCommand) UnmarshalTOML(value any) error {
	switch setting := value.(type) {
	case string:
		*self = nil
		if strings.TrimSpace(setting) != "" {
			*self = append(slices.Clone(scriptShell), notAPathStart+setting, scriptName)
		}
		return nil
	case []any:
		words := make(ToolCommand, len(setting))
		for at, word := range setting {
			text, isText := word.(string)
			if !isText {
				return errors.New(tr.ToolCommandType)
			}
			words[at] = text
		}
		*self = words
		return nil
	default:
		return errors.New(tr.ToolCommandType)
	}
}

func (self *Permission) UnmarshalTOML(value any) error {
	switch configuredValue := value.(type) {
	case string:
		if strings.TrimSpace(configuredValue) == "" {
			return fmt.Errorf(tr.SettingEmpty, permissionSetting)
		}
		*self = Permission{Rule: configuredValue}
		return nil
	case map[string]any:
		return self.unmarshalTable(configuredValue)
	default:
		return fmt.Errorf(tr.PermissionShape, permissionSetting)
	}
}

func (self *Permission) unmarshalTable(configuredTable map[string]any) error {
	var unknown []string
	for name := range configuredTable {
		if name != "rule" && name != "timeout" {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return fmt.Errorf(tr.UnknownSettingNames, strings.Join(unknown, ", "))
	}

	ruleValue, hasRule := configuredTable["rule"]
	if !hasRule {
		return fmt.Errorf(tr.SettingMissing, "rule")
	}
	rule, isText := ruleValue.(string)
	if !isText {
		return fmt.Errorf(tr.SettingNotText, "rule")
	}
	if strings.TrimSpace(rule) == "" {
		return fmt.Errorf(tr.SettingEmpty, "rule")
	}

	var timeout time.Duration
	if timeoutValue, hasTimeout := configuredTable["timeout"]; hasTimeout {
		configuredTimeout, isText := timeoutValue.(string)
		if !isText {
			return fmt.Errorf(tr.SettingNotDuration, "timeout")
		}
		var err error
		if timeout, err = time.ParseDuration(configuredTimeout); err != nil {
			return fmt.Errorf("timeout: %w", err)
		}
		if timeout <= 0 {
			return fmt.Errorf(tr.SettingNotPositive, "timeout", configuredTimeout)
		}
	}

	*self = Permission{Rule: rule, Timeout: timeout}
	return nil
}

func (self *Permission) resolveSetting() (permission.Setting, error) {
	rule := permission.Ask
	if strings.TrimSpace(self.Rule) != "" {
		var err error
		if rule, err = permission.ParseRule(self.Rule); err != nil {
			return permission.Setting{}, err
		}
	}
	if rule == permission.Allow && self.Timeout != 0 {
		return permission.Setting{}, fmt.Errorf(tr.TimeoutOnlyWhenRule, "timeout", "rule", permission.Ask)
	}

	return permission.Setting{Rule: rule, Timeout: self.Timeout}, nil
}

func (self ToolConfig) isOffered() bool { return self.IsOffered == nil || *self.IsOffered }

func (self Config) BuildCustomTools(options command.Options) ([]tool.Tool, error) {
	tools := make([]tool.Tool, 0, len(self.Tools))

	for _, name := range self.ListCustomToolNames() {
		customTool, err := self.buildCustomTool(name, options)
		if err != nil {
			return nil, self.complain(name, err)
		}

		tools = append(tools, customTool)
	}

	return tools, nil
}

func (self Config) ListCustomToolNames() []string {
	names := slices.Sorted(maps.Keys(self.Tools))
	return slices.DeleteFunc(names, func(name string) bool {
		return toolset.IsBuiltin(name) || !self.offers(name)
	})
}

func (self Config) ListEnabledOptInNames() []string {
	return slices.DeleteFunc(slices.Clone(toolset.OptInNames), func(name string) bool {
		isOffered := self.Tools[name].IsOffered
		return isOffered == nil || !*isOffered
	})
}

func (self Config) IsToolBackgroundable(name string) bool {
	if toolset.IsBuiltin(name) {
		return slices.Contains(toolset.BackgroundableNames, name)
	}
	setting := self.Tools[name]
	return setting.IsBackgroundable != nil && *setting.IsBackgroundable
}

func (self Config) ListToolGroupNames() []string {
	names := slices.Sorted(maps.Keys(self.Tools))
	return slices.DeleteFunc(names, func(name string) bool { return !self.offers(name) })
}

func (self Config) BuildToolGroups() (caps.ToolGroups, error) {
	groups := make(caps.ToolGroups)
	for _, name := range slices.Sorted(maps.Keys(self.Tools)) {
		setting := self.Tools[name]
		group := setting.Group
		if group == "" {
			if !setting.IsGranted && self.getSourcePath(toolsSetting, name, "granted") != "" {
				return nil, self.complain(name, fmt.Errorf(tr.UngroupedDenial, "granted = false"))
			}
			continue
		}
		if utf8.RuneCountInString(group) != 1 || group[0] < 'a' || group[0] > 'z' {
			return nil, self.complain(name, fmt.Errorf(tr.GroupLetter, group))
		}
		groups[group] = append(groups[group], name)
	}
	return groups, nil
}

func (self Config) FormatDefaultToolGroupFlags(selectedToolNames []string) string {
	flags := make(map[string]struct{})
	for _, name := range self.ListToolGroupNames() {
		setting := self.Tools[name]
		if !setting.IsGranted || setting.Group == "" {
			continue
		}
		if _, isBuiltIn := caps.FindByFlag(setting.Group); isBuiltIn {
			continue
		}
		if len(selectedToolNames) > 0 && !slices.Contains(selectedToolNames, name) {
			continue
		}
		flags[setting.Group] = struct{}{}
	}
	return strings.Join(slices.Sorted(maps.Keys(flags)), "")
}

func (self Config) complain(name string, err error) error {
	setting := toolsSetting + "." + name
	if path := self.getSourcePath(toolsSetting, name); path != "" {
		setting = path + ": " + setting
	}

	return fmt.Errorf("%s: %w", setting, err)
}

func (self Config) buildCustomTool(name string, options command.Options) (tool.Tool, error) {
	declaration, err := self.declare(name)
	if err != nil {
		return nil, err
	}
	if options.GroupForTool != nil {
		declaration.Group = options.GroupForTool(name)
	}

	for _, candidate := range self.approvedTools {
		if candidate.Name == name {
			declaration.Check = candidate.check
		}
	}

	return command.New(declaration, options)
}

func (self Config) declare(name string) (command.Declaration, error) {
	setting := self.Tools[name]
	if setting.Group != "" && (utf8.RuneCountInString(setting.Group) != 1 || setting.Group[0] < 'a' || setting.Group[0] > 'z') {
		return command.Declaration{}, fmt.Errorf(tr.GroupLetter, setting.Group)
	}

	var approval permission.Setting
	if self.getSourcePath(toolsSetting, name, permissionSetting) != "" {
		var err error
		if approval, err = setting.Permission.resolveSetting(); err != nil {
			return command.Declaration{}, fmt.Errorf("%s: %w", permissionSetting, err)
		}
	}

	if setting.Protocol != "" && setting.Protocol != argvProtocol && setting.Protocol != jsonLinesProtocol {
		return command.Declaration{}, fmt.Errorf(tr.AvailabilityChoice, protocolSetting, argvProtocol, jsonLinesProtocol)
	}

	resolvedCommand, err := self.resolveCommand(name, setting.Command)
	if err != nil {
		return command.Declaration{}, err
	}

	parameters := make([]command.Parameter, 0, len(setting.Parameters))

	for _, parameter := range setting.Parameters {
		parameters = append(parameters, command.Parameter{
			Name:        parameter.Name,
			Kind:        command.Kind(parameter.Kind),
			Description: parameter.Description,
			Values:      parameter.Values,
			Example:     parameter.Example,
			IsOptional:  parameter.IsOptional,
		})
	}

	return command.Declaration{
		Name:        name,
		Description: setting.Description,
		Command:     resolvedCommand,
		Parameters:  parameters,
		Subject:     setting.Subject,
		TimeLimit:   setting.Timeout,
		Concurrency: setting.Concurrency,
		Group:       setting.Group,
		Version:     setting.Version,

		IsArgv:          setting.Protocol != jsonLinesProtocol,
		MustAsk:         approval.Rule == permission.Ask,
		ApprovalTimeout: approval.Timeout,
	}, nil
}

func (self Config) resolveCommand(name string, writtenCommand []string) ([]string, error) {
	sourceDirectory := self.getSourceDirectory(toolsSetting, name)
	resolvedCommand := slices.Clone(writtenCommand)

	for at, word := range resolvedCommand {
		if !isCommandPath(at, word) {
			continue
		}

		path, err := resolveConfigPath(sourceDirectory, word)
		if err != nil {
			return nil, fmt.Errorf("command: %w", err)
		}
		resolvedCommand[at] = path
	}

	return resolvedCommand, nil
}

func isCommandPath(at int, word string) bool {
	if at == 0 {
		return strings.ContainsRune(word, '/')
	}

	return strings.HasPrefix(word, "./") || strings.HasPrefix(word, "../")
}

func (self Config) validateToolSettings() error {
	for _, source := range self.sources {
		for _, key := range source.meta.Undecoded() {
			if len(key) > 0 && (key[0] == toolsSetting || key[0] == "tools") {
				return fmt.Errorf("%s: %s", source.path, fmt.Sprintf(tr.UnknownToolSetting, key.String()))
			}
		}
	}

	for _, name := range slices.Sorted(maps.Keys(self.Tools)) {
		setting := self.Tools[name]
		for _, bashOnly := range bashOnlySettings {
			if path := self.getSourcePath(toolsSetting, name, bashOnly); path != "" && name != "bash" {
				return fmt.Errorf("%s: %s", path, fmt.Sprintf(tr.OnlyForBash, toolsSetting+"."+name+"."+bashOnly))
			}
		}
		if toolset.IsBuiltin(name) {
			if err := self.validateBuiltinSettings(name, setting); err != nil {
				return err
			}
			continue
		}
		if timeoutType := self.getSourceType(toolsSetting, name, "timeout"); timeoutType != "" && timeoutType != "String" {
			return self.complain(name, fmt.Errorf(tr.SettingDurationShape, "timeout", "30s"))
		}
		if setting.Timeout < 0 {
			return self.complain(name, fmt.Errorf(tr.SettingNegative, "timeout"))
		}
		if setting.IsBackgroundable != nil && *setting.IsBackgroundable {
			for _, parameter := range setting.Parameters {
				if async.IsReserved(parameter.Name) {
					return self.complain(name, fmt.Errorf(tr.ReservedParameter, parameter.Name))
				}
			}
		}
	}
	return nil
}

func (self Config) validateBuiltinSettings(name string, setting ToolConfig) error {
	for _, field := range []string{
		enabledSetting, "granted", "background", "description", "command", "parameters", "subject",
		"timeout", "concurrency", permissionSetting, "group", "version", protocolSetting,
	} {
		if field == permissionSetting && slices.Contains(toolset.GatedNames, name) {
			continue
		}
		if field == enabledSetting && slices.Contains(toolset.OptInNames, name) {
			continue
		}
		if self.getSourcePath(toolsSetting, name, field) != "" {
			return self.complain(name, fmt.Errorf(tr.BuiltinToolSetting, field))
		}
	}
	if _, err := setting.Permission.resolveSetting(); err != nil {
		return self.complain(name, fmt.Errorf("%s: %w", permissionSetting, err))
	}
	if _, err := setting.Proxy.resolveSetting(); err != nil {
		return self.complain(name, fmt.Errorf("%s: %w", proxySetting, err))
	}
	return nil
}
