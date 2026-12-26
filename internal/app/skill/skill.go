package skill

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/util/frontmatter"
	"crdx.org/oh/internal/util/pathutil"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/style"
	"gopkg.in/yaml.v3"
)

const (
	filename      = "SKILL.md"
	readToolName  = "read"
	DirectoryName = "skills"
)

var agentDirectoryNames = []string{".agents", ".agents.local"}

type Skill struct {
	Name        string
	Description string
	Location    string

	directory string
	isGlobal  bool
}

type metadata struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

func CountSkills(skills []Skill) (int, int) {
	var project int
	var global int

	for _, foundSkill := range skills {
		if foundSkill.isGlobal {
			global++
		} else {
			project++
		}
	}

	return project, global
}

func ListEnabledDirectories(skills []Skill) []string {
	var directories []string
	for _, foundSkill := range skills {
		if !slices.Contains(directories, foundSkill.directory) {
			directories = append(directories, foundSkill.directory)
		}
	}
	return directories
}

func HasGlobal(skills []Skill) bool {
	return len(ListGlobalDirectories(skills)) > 0
}

func ListGlobalDirectories(skills []Skill) []string {
	var directories []string
	for _, foundSkill := range skills {
		if foundSkill.isGlobal && !slices.Contains(directories, foundSkill.directory) {
			directories = append(directories, foundSkill.directory)
		}
	}
	return directories
}

func ExcludeGlobal(skills []Skill, directories []string) []Skill {
	excludedDirectories := make(map[string]struct{}, len(directories))
	for _, directory := range directories {
		excludedDirectories[directory] = struct{}{}
	}

	filteredSkills := make([]Skill, 0, len(skills))
	for _, foundSkill := range skills {
		_, isExcluded := excludedDirectories[foundSkill.directory]
		if foundSkill.isGlobal && isExcluded {
			continue
		}
		filteredSkills = append(filteredSkills, foundSkill)
	}

	return filteredSkills
}

func ParseNameFromPath(path string) (string, bool) {
	if filepath.Base(path) != filename {
		return "", false
	}

	directory := filepath.Dir(path)
	if filepath.Base(filepath.Dir(directory)) != DirectoryName {
		return "", false
	}

	return filepath.Base(directory), true
}

type LoadedSkill struct {
	Source contextsource.Source
	Text   string
}

func ListLoadedSkills(events []agent.Event) []LoadedSkill {
	requestedPaths := make(map[string]string)
	seenPaths := make(map[string]struct{})
	var loadedSkills []LoadedSkill

	for _, event := range events {
		if event.Kind == agent.ToolCallRequestEvent && event.Name == readToolName {
			if _, isSkill := ParseNameFromPath(event.Subject); isSkill {
				requestedPaths[event.ID] = event.Subject
			}
			continue
		}
		if event.Kind != agent.ToolCallResultEvent {
			continue
		}

		path, wasRequested := requestedPaths[event.ID]
		if !wasRequested {
			continue
		}
		delete(requestedPaths, event.ID)
		_, wasSeen := seenPaths[path]
		if event.Status == agent.SuccessStatus && !wasSeen {
			loadedSkills = append(loadedSkills, LoadedSkill{
				Source: contextsource.BuildFileFromBytes(path, len(event.Text)),
				Text:   event.Text,
			})
			seenPaths[path] = struct{}{}
		}
	}

	return loadedSkills
}

func Discover(project string, globalDirectories []string, warnings io.Writer) ([]Skill, error) {
	var discoveredSkills []Skill
	for _, name := range agentDirectoryNames {
		projectSkills, err := discover(filepath.Join(project, name, DirectoryName), false, warnings)
		if err != nil {
			return nil, err
		}
		discoveredSkills = append(discoveredSkills, projectSkills...)
	}

	seenDirectories := make(map[string]struct{}, len(globalDirectories))
	for _, directory := range globalDirectories {
		if directory == "" {
			continue
		}

		directory = filepath.Clean(directory)

		identity := directory
		if resolvedDirectory, err := filepath.EvalSymlinks(directory); err == nil {
			identity = resolvedDirectory
		}

		if _, wasSeen := seenDirectories[identity]; wasSeen {
			continue
		}
		seenDirectories[identity] = struct{}{}

		globalSkills, err := discover(directory, true, warnings)
		if err != nil {
			return nil, err
		}
		discoveredSkills = append(discoveredSkills, globalSkills...)
	}

	return discoveredSkills, nil
}

func discover(scope string, isGlobal bool, warnings io.Writer) ([]Skill, error) {
	scopeRoot, err := os.OpenRoot(scope)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not scan skills in %s: %w", pathutil.Shorten(scope), err)
	}
	defer func() { _ = scopeRoot.Close() }()

	directory, err := scopeRoot.Open(".")
	if err != nil {
		return nil, fmt.Errorf("could not scan skills in %s: %w", pathutil.Shorten(scope), err)
	}
	entries, err := directory.ReadDir(-1)
	_ = directory.Close()
	if err != nil {
		return nil, fmt.Errorf("could not scan skills in %s: %w", pathutil.Shorten(scope), err)
	}
	slices.SortFunc(entries, func(left, right fs.DirEntry) int {
		return strings.Compare(left.Name(), right.Name())
	})

	var out []Skill
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		directory := filepath.Join(scope, entry.Name())
		location := filepath.Join(directory, filename)
		shownLocation := pathutil.Shorten(location)
		data, err := scopeRoot.ReadFile(filepath.Join(entry.Name(), filename))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			style.WriteWarningf(warnings, "%s: %v", shownLocation, err)
			continue
		}

		skillMetadata, err := parse(data)
		if err != nil {
			style.WriteWarningf(warnings, "%s: %v", shownLocation, err)
			continue
		}
		skillMetadata.Name = strings.TrimSpace(skillMetadata.Name)
		skillMetadata.Description = strings.TrimSpace(skillMetadata.Description)
		if skillMetadata.Description == "" {
			style.WriteWarningf(warnings, "%s: skill description is missing", shownLocation)
			continue
		}
		if skillMetadata.Name == "" {
			skillMetadata.Name = entry.Name()
		}
		if skillMetadata.Name != entry.Name() {
			style.WriteWarningf(warnings, "%s: skill name %q does not match directory %q", shownLocation, skillMetadata.Name, entry.Name())
		}

		absoluteLocation, err := filepath.Abs(location)
		if err != nil {
			style.WriteWarningf(warnings, "%s: could not resolve location: %v", shownLocation, err)
			continue
		}

		out = append(out, Skill{
			Name:        skillMetadata.Name,
			Description: skillMetadata.Description,
			Location:    absoluteLocation,
			directory:   filepath.Dir(absoluteLocation),
			isGlobal:    isGlobal,
		})
	}

	return out, nil
}

func parse(data []byte) (metadata, error) {
	header, _, isPresent, err := frontmatter.Split(data)
	if err != nil {
		return metadata{}, fmt.Errorf("skill has %w", err)
	}
	if !isPresent {
		return metadata{}, errors.New("skill has no YAML frontmatter")
	}

	var parsedMetadata metadata
	if err := yaml.Unmarshal(header, &parsedMetadata); err != nil {
		return metadata{}, fmt.Errorf("could not parse skill frontmatter: %w", err)
	}

	return parsedMetadata, nil
}

func MountGlobalSkills(root *file.Root, skills []Skill) []*file.Root {
	var mountedRoots []*file.Root

	for _, foundSkill := range skills {
		if !foundSkill.isGlobal {
			continue
		}

		mountedRoot := file.NewLazy(foundSkill.directory, func(string) error { return file.ErrReadOnly })
		root.Mount(foundSkill.directory, mountedRoot)
		mountedRoots = append(mountedRoots, mountedRoot)
	}

	return mountedRoots
}
