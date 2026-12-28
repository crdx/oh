package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/tool"
)

const commandSeparators = " \t\r\n\"'`;&|()<>=$"

var projectSettings = []string{
	"agent.model",
	"agent.resync",
	"agent.round_robin",
	"bar",
	"debug",
	"default",
	"grant.exec",
	"grant.home",
	"grant.host",
	"grant.path",
	"grant.read",
	"grant.write",
	"input",
	"skill",
	"snippet",
	"subagent",
	"tool.*.background",
	"tool.*.command",
	"tool.*.concurrency",
	"tool.*.description",
	"tool.*.enabled",
	"tool.*.group",
	"tool.*.parameters",
	"tool.*.permission",
	"tool.*.protocol",
	"tool.*.subject",
	"tool.*.timeout",
	"tool.*.version",
	"ui",
	"version",
}

type ProjectRequest struct {
	Grants shell.Paths
	Caps   string
	Skills []string
	Hosts  []string
	Tools  []ProjectTool
}

type ProjectTool struct {
	Name    string
	Command ToolCommand
	Digest  string

	definition ToolConfig
	directory  string
}

func (self Config) GetProjectRequest() ProjectRequest {
	return self.projectRequest
}

func (self Config) WithApproval(approval ProjectRequest) Config {
	self.Grants.Paths = self.Grants.With(approval.Grants)
	self.Grants.Hosts = deduplicate(slices.Concat(self.Grants.Hosts, approval.Hosts))
	self.Defaults.Caps += DefaultCaps(approval.Caps)
	self.Skills.Include = deduplicate(slices.Concat(self.Skills.Include, approval.Skills))
	self.approvedTools = approval.Tools
	return self
}

func (self *ProjectRequest) withdrawSettingsIn(document *toml.MetaData) {
	if document.IsDefined(defaultSetting, "caps") {
		self.Caps = ""
	}
	for _, list := range shell.GetGrantLists(&self.Grants) {
		if document.IsDefined(grantSetting, list.Kind) {
			*list.Paths = nil
		}
	}
	if document.IsDefined(grantSetting, "host") {
		self.Hosts = nil
	}
	if document.IsDefined("skill", "include") {
		self.Skills = nil
	}
}

func (self Config) offers(name string) bool {
	return self.Tools[name].isOffered() &&
		(!hasTool(self.projectRequest.Tools, name) || hasTool(self.approvedTools, name))
}

func hasTool(tools []ProjectTool, name string) bool {
	return slices.ContainsFunc(tools, func(candidate ProjectTool) bool { return candidate.Name == name })
}

func applyOverride(config *Config, source Source, displayPath string, data []byte) error {
	if err := refuseUserSettings(data, config.Tools); err != nil {
		return fmt.Errorf("%s: %w", displayPath, err)
	}

	user := *config
	user.Tools = maps.Clone(config.Tools)
	config.Grants, config.Skills = Grants{}, SkillPaths{}
	if err := applyDocument(config, source, displayPath, data); err != nil {
		return err
	}

	request := ProjectRequest{
		Grants: config.Grants.Paths,
		Hosts:  deduplicate(config.Grants.Hosts),
		Skills: config.Skills.Include,
	}
	config.Grants = user.Grants
	config.Skills = SkillPaths{
		Include: user.Skills.Include,
		Exclude: deduplicate(slices.Concat(user.Skills.Exclude, config.Skills.Exclude)),
	}
	config.Defaults.Caps, request.Caps = splitCaps(string(config.Defaults.Caps), string(user.Defaults.Caps))
	for _, name := range slices.Sorted(maps.Keys(config.Tools)) {
		if _, isUsers := user.Tools[name]; !isUsers {
			definition := config.Tools[name]
			request.Tools = append(request.Tools, ProjectTool{
				Name:    name,
				Command: definition.Command,
				Digest:  definition.calculateDigest(source.getDirectory()),

				definition: definition,
				directory:  source.getDirectory(),
			})
		}
	}
	config.projectRequest = request
	return nil
}

func splitCaps(projectCaps string, userCaps string) (DefaultCaps, string) {
	var retention, additions strings.Builder
	for _, flag := range projectCaps {
		switch {
		case flag == 'r' || strings.ContainsRune(userCaps, flag):
			retention.WriteRune(flag)
		case !strings.ContainsRune(additions.String(), flag):
			additions.WriteRune(flag)
		}
	}
	return DefaultCaps(retention.String()), additions.String()
}

func refuseUserSettings(data []byte, userTools map[string]ToolConfig) error {
	var project Config
	meta, err := toml.Decode(string(data), &project)
	if err != nil {
		return err
	}

	for _, name := range slices.Sorted(maps.Keys(project.Tools)) {
		if _, isUsers := userTools[name]; isUsers || toolset.IsBuiltin(name) {
			return fmt.Errorf(tr.WorkspaceOverride, toolsSetting+"."+name, "oh.toml")
		}
	}
	for _, key := range listKnownSettings(meta) {
		if !isProjectSetting(key) {
			return fmt.Errorf(tr.WorkspaceOverride, key.String(), "oh.toml")
		}
	}
	return nil
}

func listKnownSettings(meta toml.MetaData) []toml.Key {
	unknownKeys := meta.Undecoded()
	return slices.DeleteFunc(meta.Keys(), func(key toml.Key) bool {
		isTable := meta.Type(key...) == "Hash"
		return isTable || slices.ContainsFunc(unknownKeys, func(unknown toml.Key) bool { return slices.Equal(unknown, key) })
	})
}

func isProjectSetting(key toml.Key) bool {
	return slices.ContainsFunc(projectSettings, func(setting string) bool {
		names := strings.Split(setting, ".")
		return len(key) >= len(names) && slices.EqualFunc(names, key[:len(names)], func(name string, part string) bool {
			return name == "*" || name == part
		})
	})
}

func (self ProjectTool) GetScript() (string, bool) {
	at := len(scriptShell)
	if len(self.Command) != at+2 || !slices.Equal(self.Command[:at], scriptShell) || self.Command[at+1] != scriptName {
		return "", false
	}
	return strings.CutPrefix(self.Command[at], notAPathStart)
}

func (self ToolConfig) calculateDigest(directory string) string {
	digest := sha256.New()
	definition, err := toml.Marshal(self)
	_, _ = fmt.Fprintf(digest, "%s %v\n", definition, err)
	for _, word := range self.Command {
		names := strings.FieldsFunc(word, func(character rune) bool {
			return strings.ContainsRune(commandSeparators, character)
		})
		for _, name := range append(names, word) {
			writeFileDigest(digest, directory, name)
		}
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func writeFileDigest(output io.Writer, directory string, name string) {
	path, err := resolveConfigPath(directory, name)
	if err != nil {
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}

	contents := sha256.New()
	file, err := os.Open(path) //nolint:gosec // the path is one the command names
	if err == nil {
		_, err = io.Copy(contents, file)
		_ = file.Close()
	}
	_, _ = fmt.Fprintf(output, "%q %x %v\n", name, contents.Sum(nil), err)
}

func (self ProjectTool) check() error {
	if self.definition.calculateDigest(self.directory) != self.Digest {
		return tool.BuildRefusal(fmt.Sprintf(tr.ProjectToolChanged, self.Name)).Guide(tr.ProjectToolApproval)
	}
	return nil
}
