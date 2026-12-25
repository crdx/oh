package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/editor"
	"crdx.org/oh/internal/app/experimental"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/snippets"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/ui/style"

	"crdx.org/oh/internal/format"
	"crdx.org/oh/internal/proxy"
	"crdx.org/oh/internal/util/pathutil"
	"crdx.org/oh/pkg/strutil"
)

//go:embed defaults.toml
var defaultsTOML string

func GetDefaultContents() string {
	return defaultsTOML
}

const minimumToolOutputBytes = 1024

const (
	sessionPlaceholder = "{session}"
	hostnameLimit      = 253
)

const (
	snippetDirectoryName = "snippets"
	snippetExtension     = ".md"
)

const (
	versionSetting      = "version"
	snippetSetting      = "snippet"
	defaultSetting      = "default"
	grantSetting        = "grant"
	experimentalSetting = "experimental"
	uiSetting           = "ui"
	themeSetting        = "theme"
	agentSetting        = "agent"
	modelSetting        = "model"
	roundRobinSetting   = "round_robin"
	subagentSetting     = "subagent"

	forwardHostnameKey     = "forward_hostname"
	forwardHostnameSetting = agentSetting + "." + forwardHostnameKey
	migrateCommand         = "oh --ctl migrate"
)

type Config struct {
	Version  int                            `toml:"version"`
	Defaults Defaults                       `toml:"default"`
	Editor   Editor                         `toml:"editor"`
	Input    Input                          `toml:"input"`
	Agent    Agent                          `toml:"agent"`
	Subagent Subagent                       `toml:"subagent"`
	Provider Provider                       `toml:"provider"`
	Snippets map[string]snippets.Definition `toml:"snippet"`
	Tools    map[string]ToolConfig          `toml:"tool"`
	Skills   SkillPaths                     `toml:"skill"`
	Grants   Grants                         `toml:"grant"`
	Bar      Bar                            `toml:"bar"`
	Ui       Ui                             `toml:"ui"`

	Debug Debug `toml:"debug"`

	Experimental map[string]any `toml:"experimental"`

	projectRequest       ProjectRequest
	approvedTools        []ProjectTool
	fallback             *toml.MetaData
	sources              []sourceMetadata
	snippetFileSnapshots map[string]snapshot
	snippetDirectories   []string
}

type sourceMetadata struct {
	source Source
	path   string
	meta   *toml.MetaData
}

type Override struct {
	Path     string
	Settings []string
}

type Defaults struct {
	Caps       DefaultCaps  `toml:"caps"`
	Effort     model.Effort `toml:"effort"`
	IsFast     bool         `toml:"fast"`
	ToolOutput Size         `toml:"tool_output"`
}

func (self Defaults) ForSelections() model.Defaults {
	return model.Defaults{Effort: self.Effort, IsFast: self.IsFast}
}

type DefaultCaps string

func (self *DefaultCaps) UnmarshalText(text []byte) error {
	*self = DefaultCaps(text)
	return nil
}

func (self Config) ParseCaps(flags string) (caps.Set, string, error) {
	toolGroups, err := self.BuildToolGroups()
	if err != nil {
		return 0, "", err
	}
	return caps.ParseWithGroups(flags, toolGroups.ListCustomFlags())
}

type Editor struct {
	Command editor.Command `toml:"command"`
}

type Input struct {
	Nudge     string   `toml:"nudge"`
	SpeedDial []string `toml:"speed_dial"`
}

type Subagent struct {
	Concurrency int             `toml:"concurrency"`
	IsFree      bool            `toml:"free"`
	Models      []SubagentModel `toml:"model"`
}

type Agent struct {
	ModelChoice

	Resync          ResyncThreshold `toml:"resync"`
	ForwardHostname string          `toml:"forward_hostname"`
}

func (self Agent) FormatSetting() string {
	return self.formatSetting(agentSetting)
}

type ModelChoice struct {
	Model      string     `toml:"model"`
	RoundRobin RoundRobin `toml:"round_robin"`

	rotationFile map[string]snapshot
}

func (self ModelChoice) GetRotation() []string {
	if self.Model != "" {
		return []string{self.Model}
	}
	return self.RoundRobin
}

func (self ModelChoice) formatSetting(table string) string {
	if self.Model != "" {
		return table + "." + modelSetting
	}
	return table + "." + roundRobinSetting
}

type RoundRobin []string

const roundRobinFileMarker = "\x00file:"

func (self *RoundRobin) UnmarshalTOML(value any) error {
	switch configuredValue := value.(type) {
	case string:
		*self = RoundRobin{roundRobinFileMarker + configuredValue}
		return nil
	case []any:
		selections, nonTextPosition := strutil.ParseTextItems(configuredValue)
		if nonTextPosition > 0 {
			return fmt.Errorf(tr.SelectionNotText, nonTextPosition)
		}
		*self = selections
		return nil
	default:
		return fmt.Errorf(tr.RoundRobinShape, roundRobinSetting)
	}
}

func (self *RoundRobin) getFilePath() (string, bool) {
	if len(*self) != 1 {
		return "", false
	}
	return strings.CutPrefix((*self)[0], roundRobinFileMarker)
}

type Provider struct {
	Ollama Ollama `toml:"ollama"`
}

type Ollama struct {
	Host string `toml:"host"`
}

func (self Config) GetHostname(sessionName string, fallbackHostname string) string {
	hostname := self.Agent.ForwardHostname
	if hostname == "" {
		return fallbackHostname
	}
	return strings.ReplaceAll(hostname, sessionPlaceholder, sessionName)
}

type Ui struct {
	StreamingMode      output.StreamingMode      `toml:"streaming"`
	Grouping           output.Grouping           `toml:"grouping"`
	Views              output.Views              `toml:"view"`
	ReasoningRendering output.ReasoningRendering `toml:"reasoning"`
	Currency           string                    `toml:"currency"`
	Theme              style.Theme               `toml:"theme"`
}

type Debug struct {
	ShouldRecordStalls bool `toml:"stalls"`
	ShouldProfileCPU   bool `toml:"cpu_profile"`
	ShouldProfileHeap  bool `toml:"heap_profile"`
	ShouldRecordWire   bool `toml:"wire"`
}

var defaultPermissions = permission.Set{
	Network: permission.Setting{Rule: permission.Ask},
	Lookup:  permission.Setting{Rule: permission.Allow},
	Fetch:   permission.Setting{Rule: permission.Ask},
}

func (self Config) BuildPermissions() (permission.Set, error) {
	set := defaultPermissions
	for _, entry := range []struct {
		setting []string
		value   Permission
		target  *permission.Setting
	}{
		{setting: []string{toolsSetting, "bash", proxySetting}, value: self.Tools["bash"].Proxy, target: &set.Network},
		{setting: []string{toolsSetting, "lookup", permissionSetting}, value: self.Tools["lookup"].Permission, target: &set.Lookup},
		{setting: []string{toolsSetting, "fetch", permissionSetting}, value: self.Tools["fetch"].Permission, target: &set.Fetch},
	} {
		path := self.getSourcePath(entry.setting...)
		if path == "" {
			continue
		}
		permissionSetting, err := entry.value.resolveSetting()
		if err != nil {
			return set, fmt.Errorf("%s: %s: %w", path, strings.Join(entry.setting, "."), err)
		}
		*entry.target = permissionSetting
	}
	return set, nil
}

type SkillPaths struct {
	Include []string `toml:"include"`
	Exclude []string `toml:"exclude"`
}

type Grants struct {
	shell.Paths

	Hosts proxy.Hosts `toml:"host"`
}

type Bar struct {
	Top    Rule `toml:"top"`
	Bottom Rule `toml:"bottom"`
}

type Rule struct {
	Left   []toml.Primitive `toml:"left"`
	Center []toml.Primitive `toml:"center"`
	Right  []toml.Primitive `toml:"right"`
}

type LiveConfig struct {
	Nudge              string
	SpeedDial          []string
	EditorCommand      editor.Command
	SegmentLayout      segment.Layout
	SnippetCommandSet  slash.CommandSet
	StreamingMode      output.StreamingMode
	Grouping           output.Grouping
	Views              output.Views
	ReasoningRendering output.ReasoningRendering
	Theme              style.Theme
	ToolOutputBytes    int
	Permissions        permission.Set
	ResyncThreshold    time.Duration
	Subagent           Subagent
	SelectionDefaults  model.Defaults
	Currency           string
	UnknownSettings    []string
}

func (self Config) BuildLive(registry segment.Registry) (LiveConfig, error) {
	layout, err := self.BuildLayout(registry)
	if err != nil {
		return LiveConfig{}, err
	}
	snippetCommandSet, err := snippets.New(self.Snippets)
	if err != nil {
		path := self.getSourcePath(snippetSetting)
		if path == "" {
			return LiveConfig{}, fmt.Errorf("%s: %w", snippetSetting, err)
		}
		return LiveConfig{}, fmt.Errorf("%s: %s: %w", path, snippetSetting, err)
	}
	permissions, err := self.BuildPermissions()
	if err != nil {
		return LiveConfig{}, err
	}
	return LiveConfig{
		Nudge:              self.Input.Nudge,
		SpeedDial:          slices.Clone(self.Input.SpeedDial),
		EditorCommand:      self.Editor.Command,
		SegmentLayout:      layout,
		SnippetCommandSet:  snippetCommandSet,
		StreamingMode:      self.Ui.StreamingMode,
		Grouping:           self.Ui.Grouping,
		Views:              self.Ui.Views,
		ReasoningRendering: self.Ui.ReasoningRendering,
		Theme:              self.Ui.Theme,
		ToolOutputBytes:    self.Defaults.ToolOutput.Bytes,
		Permissions:        permissions,
		ResyncThreshold:    self.Agent.Resync.Duration,
		Subagent:           self.Subagent,
		SelectionDefaults:  self.Defaults.ForSelections(),
		Currency:           self.Ui.Currency,
		UnknownSettings:    self.ListUnknownSettings(),
	}, nil
}

func (self Bar) collectEntries() map[segment.Position][]toml.Primitive {
	return map[segment.Position][]toml.Primitive{
		segment.TopLeft:      self.Top.Left,
		segment.TopCenter:    self.Top.Center,
		segment.TopRight:     self.Top.Right,
		segment.BottomLeft:   self.Bottom.Left,
		segment.BottomCenter: self.Bottom.Center,
		segment.BottomRight:  self.Bottom.Right,
	}
}

func (self Config) BuildLayout(registry segment.Registry) (segment.Layout, error) {
	layout := segment.Layout{}

	for position, entries := range self.Bar.collectEntries() {
		meta := self.findMeta(position)

		for _, entry := range entries {
			var namedFields struct {
				Segment  string  `toml:"segment"`
				Priority *string `toml:"priority"`
			}

			if err := meta.PrimitiveDecode(entry, &namedFields); err != nil {
				return nil, fmt.Errorf("%s: %w", position, err)
			}

			priority := segment.Normal
			if namedFields.Priority != nil {
				switch *namedFields.Priority {
				case "normal":
				case "important":
					priority = segment.Important
				default:
					return nil, fmt.Errorf("%s: %s: %s", position, namedFields.Segment, fmt.Sprintf(tr.PriorityChoice, "normal", "important"))
				}
			}

			options := segmentOptions{meta: meta, entry: entry}

			builtSegment, err := registry.Build(namedFields.Segment, position, options)
			if err != nil {
				return nil, err
			}

			layout[position] = append(layout[position], segment.Instance{
				Name:     namedFields.Segment,
				Segment:  builtSegment,
				Priority: priority,
			})
		}
	}

	return layout, nil
}

type segmentOptions struct {
	meta  *toml.MetaData
	entry toml.Primitive
}

func (self segmentOptions) Read(into any) error {
	if err := self.meta.PrimitiveDecode(self.entry, into); err != nil {
		return err
	}

	return refuseUndrawableText(into)
}

func refuseUndrawableText(options any) error {
	value := reflect.ValueOf(options)
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}
		value = value.Elem()
	}

	if value.Kind() != reflect.Struct {
		return nil
	}

	for field, setting := range value.Fields() {
		name := field.Tag.Get("toml")
		if name == "" {
			name = strings.ToLower(field.Name)
		}

		if err := refuseUndrawableValue(name, setting); err != nil {
			return err
		}
	}

	return nil
}

func refuseUndrawableValue(name string, setting reflect.Value) error {
	//nolint:exhaustive // every other kind holds no text
	switch setting.Kind() {
	case reflect.String:
		for _, character := range setting.String() {
			if unicode.IsControl(character) {
				return fmt.Errorf(
					tr.ControlCharacter,
					name, character,
				)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range setting.Len() {
			if err := refuseUndrawableValue(fmt.Sprintf("%s[%d]", name, i), setting.Index(i)); err != nil {
				return err
			}
		}
	default:
	}

	return nil
}

func (self Config) GetOverride() (Override, bool) {
	for _, source := range slices.Backward(self.sources) {
		if !source.source.IsOverride {
			continue
		}

		return Override{Path: source.source.Path, Settings: slices.Sorted(slices.Values(listDefinedSettings(source.meta)))}, true
	}
	return Override{}, false
}

func (self Config) ListUnknownSettings() []string {
	var reports []string

	for sourceIndex, source := range self.sources {
		unknown := source.meta.Undecoded()
		namedKeys := make([]string, 0, len(unknown))
		for _, key := range unknown {
			if self.isShadowed(sourceIndex, key) || isExperimental(key) {
				continue
			}
			namedKeys = append(namedKeys, key.String())
		}
		if len(namedKeys) == 0 {
			continue
		}

		slices.Sort(namedKeys)
		reportNames := make(map[string]bool, len(namedKeys))
		unique := namedKeys[:0]
		for _, name := range namedKeys {
			isCovered := false
			for end := strings.LastIndexByte(name, '.'); end >= 0; end = strings.LastIndexByte(name[:end], '.') {
				if reportNames[name[:end]] {
					isCovered = true
					break
				}
			}
			if !isCovered {
				unique = append(unique, name)
				reportNames[name] = true
			}
		}

		reports = append(reports, source.path+": "+fmt.Sprintf(tr.UnknownSettingNames, strings.Join(unique, ", ")))
	}

	return append(reports, self.listExperimentalReports()...)
}

func (self Config) listExperimentalReports() []string {
	var reports []string

	for _, complaint := range experimental.Check(self.Experimental) {
		setting := "experimental." + complaint.Name
		if path := self.getSourcePath(experimentalSetting, complaint.Name); path != "" {
			setting = path + ": " + setting
		}
		reports = append(reports, fmt.Sprintf("%s: %s", setting, complaint.Reason))
	}

	return reports
}

func isExperimental(key toml.Key) bool {
	return len(key) > 0 && key[0] == experimentalSetting
}

func (self Config) isShadowed(sourceIndex int, key toml.Key) bool {
	if len(key) < 3 || key[0] != "bar" {
		return false
	}

	setting := key[:3]
	for _, source := range self.sources[sourceIndex+1:] {
		if source.meta.IsDefined(setting...) {
			return true
		}
	}
	return false
}

func (self Config) findMeta(position segment.Position) *toml.MetaData {
	side, end, _ := strings.Cut(position.String(), ".")

	for _, source := range slices.Backward(self.sources) {
		if source.meta.IsDefined("bar", side, end) {
			return source.meta
		}
	}

	return self.fallback
}

func (self Config) getSourcePath(keys ...string) string {
	for _, source := range slices.Backward(self.sources) {
		if source.meta.IsDefined(keys...) {
			return source.path
		}
	}
	return ""
}

func (self Config) getSourceType(keys ...string) string {
	for _, source := range slices.Backward(self.sources) {
		if source.meta.IsDefined(keys...) {
			return source.meta.Type(keys...)
		}
	}
	return ""
}

func (self Config) getSourceDirectory(keys ...string) string {
	for _, source := range slices.Backward(self.sources) {
		if source.meta.IsDefined(keys...) {
			return source.source.getDirectory()
		}
	}
	return ""
}

func readConfigVersion(data []byte) (int, error) {
	version, err := format.ReadTOML(data)
	if err != nil {
		return 0, err
	}
	if version == 0 {
		return InitialFormat, nil
	}

	return version, nil
}

type Source struct {
	Path       string
	IsOverride bool
	Setting    string
}

func (self Source) getDirectory() string {
	if self.isSetting() {
		return self.Path
	}
	return filepath.Dir(self.Path)
}

func Load(path string) (Config, error) {
	if path == "" {
		return loadSnapshots(nil)
	}
	return LoadSources(Source{Path: path})
}

func LoadSources(sources ...Source) (Config, error) {
	snapshots := make([]sourceSnapshot, 0, len(sources))
	for _, source := range sources {
		snapshots = append(snapshots, sourceSnapshot{source: source, snapshot: readSource(source)})
	}
	return loadSnapshots(snapshots)
}

type sourceSnapshot struct {
	source   Source
	snapshot snapshot
}

func loadSnapshots(sources []sourceSnapshot) (Config, error) {
	var config Config

	defaults, err := toml.Decode(defaultsTOML, &config)
	if err != nil {
		return config, fmt.Errorf("%s: %w", tr.BrokenDefaults, err)
	}

	config.fallback = &defaults

	for _, source := range sources {
		if !source.snapshot.isMissing {
			if err := applySnapshot(&config, source); err != nil {
				return config, err
			}
		}
		if source.source.isVersioned() {
			if err := discoverSnippets(&config, source.source.Path); err != nil {
				return config, err
			}
		}
	}

	if err := config.validateToolSettings(); err != nil {
		return config, err
	}

	toolGroups, err := config.BuildToolGroups()
	if err != nil {
		return config, err
	}
	if _, _, err := caps.ParseWithGroups(string(config.Defaults.Caps)+config.projectRequest.Caps, toolGroups.ListCustomFlags()); err != nil {
		return config, fmt.Errorf("%s.caps: %w", defaultSetting, err)
	}

	return config, nil
}

func applySnapshot(config *Config, source sourceSnapshot) error {
	if source.source.isSetting() {
		return applySetting(config, source.source)
	}

	displayPath := source.source.formatDisplayPath()

	if source.snapshot.failure != nil {
		return fmt.Errorf("%s: %w", displayPath, source.snapshot.failure)
	}

	if source.source.IsOverride {
		return applyOverride(config, source.source, displayPath, source.snapshot.data)
	}

	version, err := readConfigVersion(source.snapshot.data)
	switch {
	case err != nil:
		return fmt.Errorf("%s: %w", displayPath, err)
	case version < Format:
		return fmt.Errorf("%s: %s", displayPath, fmt.Sprintf(tr.ConfigNeedsMigration, version, migrateCommand))
	}

	if err := format.Check(version, Format); err != nil {
		return fmt.Errorf("%s: %w", displayPath, fmt.Errorf(tr.ConfigTooNew, err))
	}

	return applyDocument(config, source.source, displayPath, source.snapshot.data)
}

func applyDocument(config *Config, source Source, displayPath string, data []byte) error {
	previousVersion := config.Version
	previousSnippets := maps.Clone(config.Snippets)
	previousEntries := collectNamedEntries(config).clone()
	meta, err := toml.Decode(string(data), config)
	if err != nil {
		return fmt.Errorf("%s: %w", displayPath, err)
	}
	if err := mergeNamedEntries(config, previousEntries, data); err != nil {
		return fmt.Errorf("%s: %w", displayPath, err)
	}

	if !source.isVersioned() {
		config.Version = previousVersion
	}
	if meta.IsDefined(defaultSetting, "caps") {
		config.projectRequest.Caps = ""
	}

	config.sources = append(config.sources, sourceMetadata{source: source, path: displayPath, meta: &meta})

	if err := applyModelChoice(&config.Agent.ModelChoice, agentSetting, meta, source.getDirectory()); err != nil {
		return fmt.Errorf("%s: %w", displayPath, err)
	}
	if err := normaliseHosts(config, meta); err != nil {
		return fmt.Errorf("%s: %w", displayPath, err)
	}
	if err := refuseEmptySettings(config, meta); err != nil {
		return fmt.Errorf("%s: %w", displayPath, err)
	}
	if err := normaliseInput(config, meta, displayPath); err != nil {
		return err
	}
	if meta.IsDefined("subagent", "concurrency") && config.Subagent.Concurrency < 1 {
		return fmt.Errorf("%s: %s", displayPath, fmt.Sprintf(tr.SettingMinimum, "subagent.concurrency", 1, config.Subagent.Concurrency))
	}
	if err := applySubagentModels(&config.Subagent, meta, data, source.getDirectory()); err != nil {
		return fmt.Errorf("%s: %w", displayPath, err)
	}
	if err := validateExperimentalMinimums(config, meta); err != nil {
		return fmt.Errorf("%s: %w", displayPath, err)
	}
	if meta.IsDefined(defaultSetting, "tool_output") && config.Defaults.ToolOutput.Bytes < minimumToolOutputBytes {
		return fmt.Errorf(
			"%s: %s",
			displayPath, fmt.Sprintf(tr.ToolOutputTooSmall, defaultSetting+".tool_output", minimumToolOutputBytes),
		)
	}
	for _, name := range slices.Sorted(maps.Keys(config.Snippets)) {
		if !meta.IsDefined(snippetSetting, name) {
			continue
		}
		if previous, exists := previousSnippets[name]; exists && previous.File != "" {
			delete(config.snippetFileSnapshots, previous.File)
		}
		definition := config.Snippets[name]
		if err := definition.CheckSource(); err != nil {
			return fmt.Errorf("%s: snippet.%s: %w", displayPath, name, err)
		}
		if definition.File != "" {
			resolvedPath, err := resolveConfigPath(source.getDirectory(), definition.File)
			if err != nil {
				return fmt.Errorf("%s: snippet.%s.file: %w", displayPath, name, err)
			}
			definition.File = resolvedPath
			config.Snippets[name] = definition

			current := readSnapshot(resolvedPath)
			if config.snippetFileSnapshots == nil {
				config.snippetFileSnapshots = make(map[string]snapshot)
			}
			config.snippetFileSnapshots[resolvedPath] = current
			if current.failure != nil {
				return fmt.Errorf(
					"%s: snippet.%s: %s: %w",
					displayPath,
					name,
					fmt.Sprintf(tr.FileReadFailure, resolvedPath),
					current.failure,
				)
			}
			if err := definition.LoadFileContents(resolvedPath, current.data); err != nil {
				return fmt.Errorf("%s: snippet.%s: %w", displayPath, name, err)
			}
		}
		config.Snippets[name] = definition
	}

	if err := resolveConfigPaths(config, meta, source.getDirectory(), displayPath); err != nil {
		return err
	}

	if err := config.Grants.Hosts.Validate(); err != nil {
		return fmt.Errorf("%s: grant.host: %w", displayPath, err)
	}
	for _, mappedPath := range config.Grants.Home {
		if _, below := shell.ResolveHomeRelativePath(mappedPath); !below {
			return fmt.Errorf(
				"%s: grant.home: %s",
				displayPath, fmt.Sprintf(tr.HomeGrantOutside, mappedPath),
			)
		}
	}

	return nil
}

func discoverSnippets(config *Config, configPath string) error {
	directory := filepath.Join(filepath.Dir(configPath), snippetDirectoryName)
	config.snippetDirectories = append(config.snippetDirectories, directory)

	entries, err := os.ReadDir(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", pathutil.Shorten(directory), err)
	}

	for _, entry := range entries {
		name, isSnippet := resolveSnippetFileName(entry)
		if !isSnippet {
			continue
		}
		if _, isDefined := config.Snippets[name]; isDefined {
			continue
		}

		path := filepath.Join(directory, entry.Name())
		if _, isReferenced := config.snippetFileSnapshots[path]; isReferenced {
			continue
		}
		current := readSnapshot(path)
		if current.isMissing {
			continue
		}
		if config.snippetFileSnapshots == nil {
			config.snippetFileSnapshots = make(map[string]snapshot)
		}
		config.snippetFileSnapshots[path] = current
		if current.failure != nil {
			return fmt.Errorf("%s: %w", pathutil.Shorten(path), current.failure)
		}

		var definition snippets.Definition
		if err := definition.LoadFileContents(path, current.data); err != nil {
			return fmt.Errorf("%s: %w", pathutil.Shorten(path), err)
		}
		if config.Snippets == nil {
			config.Snippets = make(map[string]snippets.Definition)
		}
		config.Snippets[name] = definition
	}

	return nil
}

func resolveSnippetFileName(entry fs.DirEntry) (string, bool) {
	name, isSnippet := strings.CutSuffix(entry.Name(), snippetExtension)
	if !isSnippet || name == "" || strings.HasPrefix(name, ".") || entry.IsDir() {
		return "", false
	}

	return name, true
}

func formatSnippetPattern(directory string) string {
	return filepath.Join(directory, "*"+snippetExtension)
}

func applyModelChoice(choice *ModelChoice, table string, meta toml.MetaData, directory string) error {
	modelName := table + "." + modelSetting
	roundRobinName := table + "." + roundRobinSetting
	hasModel := meta.IsDefined(table, modelSetting)
	hasRoundRobin := meta.IsDefined(table, roundRobinSetting)
	switch {
	case hasModel && hasRoundRobin:
		return fmt.Errorf(tr.SettingsInConflict, modelName, roundRobinName)
	case hasModel:
		choice.Model = strings.TrimSpace(choice.Model)
		if choice.Model == "" {
			return fmt.Errorf(tr.SettingEmpty, modelName)
		}
		choice.RoundRobin = nil
		choice.rotationFile = nil
	case hasRoundRobin:
		choice.Model = ""
		choice.rotationFile = nil
		return applyRoundRobin(choice, directory, roundRobinName)
	}
	return nil
}

func applyRoundRobin(choice *ModelChoice, directory string, name string) error {
	if writtenPath, isFile := choice.RoundRobin.getFilePath(); isFile {
		if err := loadRoundRobinFile(choice, directory, writtenPath); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if len(choice.RoundRobin) == 0 {
		return fmt.Errorf(tr.RoundRobinEmpty, name)
	}
	for _, selection := range choice.RoundRobin {
		if strings.TrimSpace(selection) == "" {
			return fmt.Errorf(tr.EmptySelection, name)
		}
	}
	return nil
}

func loadRoundRobinFile(choice *ModelChoice, directory string, writtenPath string) error {
	resolvedPath, err := resolveConfigPath(directory, writtenPath)
	if err != nil {
		return err
	}
	current := readSnapshot(resolvedPath)
	choice.rotationFile = map[string]snapshot{resolvedPath: current}
	if current.failure != nil {
		return fmt.Errorf("%s: %w", fmt.Sprintf(tr.FileReadFailure, resolvedPath), current.failure)
	}
	choice.RoundRobin, err = parseRoundRobinFile(current.data)
	if err != nil {
		return fmt.Errorf("%s: %w", resolvedPath, err)
	}
	return nil
}

func (self Config) collectRotationFiles() (map[string]snapshot, map[string][]string) {
	snapshots := map[string]snapshot{}
	settings := map[string][]string{}
	for path, current := range self.Agent.rotationFile {
		snapshots[path] = current
		settings[path] = []string{agentSetting + "." + roundRobinSetting}
	}
	for _, entry := range self.Subagent.Models {
		for path, current := range entry.rotationFile {
			snapshots[path] = current
			settings[path] = append(settings[path], subagentModelSetting)
		}
	}
	return snapshots, settings
}

func parseRoundRobinFile(data []byte) (RoundRobin, error) {
	var selections RoundRobin
	for line := range strings.Lines(string(data)) {
		selection := strings.TrimSpace(line)
		if selection == "" || strings.HasPrefix(selection, "#") {
			continue
		}
		selections = append(selections, selection)
	}
	if len(selections) == 0 {
		return nil, errors.New(tr.RoundRobinFileEmpty)
	}
	return selections, nil
}

func normaliseInput(config *Config, meta toml.MetaData, displayPath string) error {
	config.Input.Nudge = strings.TrimSpace(config.Input.Nudge)
	if meta.IsDefined("input", "nudge") && config.Input.Nudge == "" {
		return fmt.Errorf("%s: %s", displayPath, fmt.Sprintf(tr.SettingEmpty, "input.nudge"))
	}
	if !meta.IsDefined("input", "speed_dial") {
		return nil
	}

	for i, entry := range config.Input.SpeedDial {
		config.Input.SpeedDial[i] = strings.TrimSpace(entry)
		if config.Input.SpeedDial[i] == "" {
			return fmt.Errorf("%s: %s", displayPath, fmt.Sprintf(tr.EmptyEntry, "input.speed_dial"))
		}
	}

	return nil
}

func deduplicate[Value comparable](values []Value) []Value {
	seenValues := make(map[Value]struct{}, len(values))
	result := make([]Value, 0, len(values))
	for _, value := range values {
		if _, exists := seenValues[value]; exists {
			continue
		}
		seenValues[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

var settingsAWorkspaceMayNotSet = []string{
	"editor",
	experimentalSetting,
	"provider",
	grantSetting + ".deny",
	forwardHostnameSetting,
}

func refuseWorkspaceSettings(data []byte, userTools map[string]ToolConfig) error {
	var document map[string]any
	meta, err := toml.Decode(string(data), &document)
	if err != nil {
		return err
	}

	for _, key := range meta.Keys() {
		if !meta.IsDefined(key...) || (meta.Type(key...) == "Hash" && len(key) < 2) {
			continue
		}

		if slices.Contains(settingsAWorkspaceMayNotSet, key[0]) || slices.Contains(settingsAWorkspaceMayNotSet, key.String()) ||
			isProjectToolRefused(key, userTools) {
			return fmt.Errorf(tr.WorkspaceOverride, key.String(), "oh.toml")
		}
	}

	return nil
}

func refuseEmptySettings(config *Config, meta toml.MetaData) error {
	config.Ui.Currency = strings.TrimSpace(config.Ui.Currency)
	if meta.IsDefined(uiSetting, "currency") && config.Ui.Currency == "" {
		return fmt.Errorf(tr.CurrencyEmpty, uiSetting+".currency")
	}
	if meta.IsDefined("editor", "command") && (len(config.Editor.Command) == 0 || config.Editor.Command[0] == "") {
		return fmt.Errorf(tr.EditorCommandEmpty, "editor.command")
	}
	return nil
}

var experimentalMinimums = []struct {
	name    experimental.Name
	minimum int64
}{
	{name: experimental.MaximumRunningTasks, minimum: 1},
}

func validateExperimentalMinimums(config *Config, meta toml.MetaData) error {
	for _, setting := range experimentalMinimums {
		if err := validateExperimentalMinimum(config, meta, setting.name, setting.minimum); err != nil {
			return err
		}
	}
	return nil
}

func validateExperimentalMinimum(config *Config, meta toml.MetaData, name experimental.Name, minimum int64) error {
	value, isWholeNumber := config.Experimental[string(name)].(int64)
	if meta.IsDefined(experimentalSetting, string(name)) && isWholeNumber && value < minimum {
		return fmt.Errorf(tr.SettingMinimum, experimentalSetting+"."+string(name), minimum, value)
	}
	return nil
}

func normaliseHosts(config *Config, meta toml.MetaData) error {
	config.Provider.Ollama.Host = strings.TrimSpace(config.Provider.Ollama.Host)
	if meta.IsDefined("provider", "ollama", "host") && config.Provider.Ollama.Host == "" {
		return fmt.Errorf(tr.SettingEmpty, "provider.ollama.host")
	}
	if !meta.IsDefined(agentSetting, forwardHostnameKey) {
		return nil
	}
	hostname := strings.TrimSpace(config.Agent.ForwardHostname)
	if hostname == "" {
		return fmt.Errorf(tr.HostnameEmpty, forwardHostnameSetting)
	}
	config.Agent.ForwardHostname = hostname
	if strings.Count(hostname, sessionPlaceholder) != 1 {
		return fmt.Errorf(tr.HostnamePlaceholder, forwardHostnameSetting, sessionPlaceholder)
	}
	return validateHostname(hostname)
}

func validateHostname(hostname string) error {
	if len(hostname) > hostnameLimit {
		return fmt.Errorf(
			tr.HostnameTooLong,
			forwardHostnameSetting, len(hostname), hostnameLimit,
		)
	}

	for _, character := range strings.ReplaceAll(hostname, sessionPlaceholder, "") {
		if !isHostnameCharacter(character) {
			return fmt.Errorf(
				tr.HostnameCharacter,
				forwardHostnameSetting, character,
			)
		}
	}

	return nil
}

func isHostnameCharacter(character rune) bool {
	switch {
	case character >= 'a' && character <= 'z':
		return true
	case character >= 'A' && character <= 'Z':
		return true
	case character >= '0' && character <= '9':
		return true
	default:
		return character == '.' || character == '-'
	}
}

func resolveConfigPaths(config *Config, meta toml.MetaData, directory string, displayPath string) error {
	if err := resolveDenyPaths(config, meta, directory, displayPath); err != nil {
		return err
	}

	lists := []struct {
		name   string
		values *[]string
	}{
		{"skill.include", &config.Skills.Include},
		{"skill.exclude", &config.Skills.Exclude},
		{"grant.read", &config.Grants.Read},
		{"grant.write", &config.Grants.Write},
		{"grant.exec", &config.Grants.Exec},
		{"grant.path", &config.Grants.Path},
		{"grant.home", &config.Grants.Home},
	}
	for _, list := range lists {
		if !meta.IsDefined(strings.Split(list.name, ".")...) {
			continue
		}
		for i, writtenPath := range *list.values {
			resolvedPath, err := resolveConfigPath(directory, writtenPath)
			if err != nil {
				return fmt.Errorf("%s: %s: %w", displayPath, list.name, err)
			}
			(*list.values)[i] = resolvedPath
		}
		*list.values = deduplicate(*list.values)
	}

	return nil
}

func resolveDenyPaths(config *Config, meta toml.MetaData, directory string, displayPath string) error {
	if !meta.IsDefined(grantSetting, "deny") {
		return nil
	}
	for i, writtenPath := range config.Grants.Deny {
		if writtenPath != "~" && !strings.HasPrefix(writtenPath, "~/") && !filepath.IsAbs(writtenPath) {
			return fmt.Errorf("%s: grant.deny: %s", displayPath, fmt.Sprintf(tr.DenyEntryNotAPath, writtenPath))
		}
		resolvedPath, err := resolveConfigPath(directory, writtenPath)
		if err != nil {
			return fmt.Errorf("%s: grant.deny: %w", displayPath, err)
		}
		config.Grants.Deny[i] = resolvedPath
	}
	config.Grants.Deny = deduplicate(config.Grants.Deny)
	return nil
}

func resolveConfigPath(directory string, writtenPath string) (string, error) {
	if writtenPath == "" {
		return "", fmt.Errorf(tr.SettingEmpty, "path")
	}

	path, err := pathutil.Expand(writtenPath)
	if err != nil {
		return "", fmt.Errorf("%s: %w", fmt.Sprintf(tr.PathExpandFailure, writtenPath), err)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(directory, path)
	}

	return filepath.Clean(path), nil
}
