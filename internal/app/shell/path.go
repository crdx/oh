package shell

import (
	"os"
	"slices"
	"strings"

	"crdx.org/oh/internal/util/pathutil"
)

type Paths struct {
	Deny  []string `toml:"deny"`
	Read  []string `toml:"read"`
	Write []string `toml:"write"`
	Exec  []string `toml:"exec"`
	Path  []string `toml:"path"`
	Home  []string `toml:"home"`
}

type GrantList struct {
	Kind  string
	Paths *[]string
}

func GetGrantLists(paths *Paths) []GrantList {
	return []GrantList{
		{"read", &paths.Read},
		{"write", &paths.Write},
		{"exec", &paths.Exec},
		{"path", &paths.Path},
		{"home", &paths.Home},
	}
}

func (self Paths) With(others Paths) Paths {
	combination := clonePaths(self)
	additions := GetGrantLists(&others)
	for i, list := range GetGrantLists(&combination) {
		for _, path := range *additions[i].Paths {
			if !slices.Contains(*list.Paths, path) {
				*list.Paths = append(*list.Paths, path)
			}
		}
	}
	return combination
}

type PathGrant struct {
	Path   string
	Access Access
}

func BuildShellPath(pathDirectories []string) string {
	return strings.Join(append([]string{os.Getenv("PATH")}, pathDirectories...), string(os.PathListSeparator))
}

func ResolveHomeRelativePath(path string) (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}

	return pathutil.ResolveRelativeTo(home, path)
}
