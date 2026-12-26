package complete

import (
	"fmt"
	"io"

	"crdx.org/oh/internal/app/ctl/analyse"
	"crdx.org/oh/internal/app/ctl/check"
	"crdx.org/oh/internal/app/ctl/gc"
	"crdx.org/oh/internal/app/ctl/migrate"
	"crdx.org/oh/internal/app/ctl/models"
	"crdx.org/oh/internal/app/ctl/regenerate"
	"crdx.org/oh/internal/app/ctl/render"
	"crdx.org/oh/internal/app/ctl/sessions"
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

var commands = []string{"analyse", "check", "gc", "migrate", "models", "regenerate", "render", "sessions"}

var optionsByCommand = map[string][]string{
	"analyse":    strutil.ListOptionNames(analyse.Usage),
	"check":      strutil.ListOptionNames(check.Usage),
	"gc":         strutil.ListOptionNames(gc.Usage),
	"migrate":    strutil.ListOptionNames(migrate.Usage),
	"models":     strutil.ListOptionNames(models.Usage),
	"regenerate": strutil.ListOptionNames(regenerate.Usage),
	"render":     strutil.ListOptionNames(render.Usage),
	"sessions":   strutil.ListOptionNames(sessions.Usage),
}

func Write(out io.Writer, args []string) bool {
	kind, word, command, isWanted := request(args)
	if !isWanted {
		return false
	}

	for _, completion := range listCompletions(kind, word, command) {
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

func listCompletions(kind string, word string, command string) []string {
	switch kind {
	case kindCommand:
		return util.WithPrefix(word, commands)
	case kindOption:
		return util.WithPrefix(word, optionsByCommand[command])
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
