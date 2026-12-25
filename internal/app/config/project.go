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

type ProjectRequest struct {
	Grants shell.Paths
	Caps   string
	Skills []string
	Hosts  []string
	Tools  []ProjectTool
}

type ProjectTool struct {
	Name    string
	Command string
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

func (self Config) offers(name string) bool {
	return self.Tools[name].isOffered() &&
		(!hasTool(self.projectRequest.Tools, name) || hasTool(self.approvedTools, name))
}

func hasTool(tools []ProjectTool, name string) bool {
	return slices.ContainsFunc(tools, func(candidate ProjectTool) bool { return candidate.Name == name })
}

func applyOverride(config *Config, source Source, displayPath string, data []byte) error {
	if err := refuseWorkspaceSettings(data, config.Tools); err != nil {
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
				Command: formatCommand(definition.Command),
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

func isProjectToolRefused(key []string, userTools map[string]ToolConfig) bool {
	if len(key) < 2 || key[0] != toolsSetting {
		return false
	}
	_, isUsers := userTools[key[1]]
	return isUsers || toolset.IsBuiltin(key[1]) || len(key) == 3 && key[2] == "granted"
}

func formatCommand(command ToolCommand) string {
	if at := len(command) - 1; at > 0 && command[at] == scriptName {
		return strings.TrimSpace(command[at-1])
	}
	return strings.Join(command, " ")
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
