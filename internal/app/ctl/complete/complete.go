package complete

import (
	"fmt"
	"io"
	"maps"
	"slices"

	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/strutil"
)

const Flag = "--complete"

const (
	kindCommand = "command"
	kindOption  = "option"
	kindSession = "session"
)

func Write(out io.Writer, args []string, usages map[string]string) bool {
	kind, word, command, isWanted := request(args)
	if !isWanted {
		return false
	}

	for _, completion := range listCompletions(kind, word, usages, command) {
		_, _ = fmt.Fprintln(out, completion)
	}

	return true
}

func request(args []string) (string, string, string, bool) {
	if len(args) < 2 || args[0] != Flag {
		return "", "", "", false
	}

	var word string
	if len(args) > 2 {
		word = args[2]
	}

	var command string
	if len(args) > 3 {
		command = args[3]
	}

	return args[1], word, command, true
}

func listCompletions(kind string, word string, usages map[string]string, command string) []string {
	switch kind {
	case kindCommand:
		return util.WithPrefix(word, slices.Sorted(maps.Keys(usages)))
	case kindOption:
		return util.WithPrefix(word, strutil.ListOptionNames(usages[command]))
	case kindSession:
		return util.WithPrefix(word, listStoredNames())
	default:
		return nil
	}
}

func listStoredNames() []string {
	names, err := session.ListStoredNames(location.GetSessionsDir())
	if err != nil {
		return nil
	}

	return names
}
