package regenerate

import (
	"strings"
	"testing"

	"crdx.org/oh/internal/app/ctl/console"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/agent"
)

const (
	goldenName      = "stored-session"
	goldenDirectory = "/state/sessions"
)

func TestGoldenUsageMatchesTheGolden(t *testing.T) {
	golden.Assert(t, "usage.txt", helpText(Usage))
}

func TestGoldenWhatIsWrittenAgainMatchesTheGolden(t *testing.T) {
	directory := t.TempDir()
	name := storeSession(t, directory)

	var screen, failure strings.Builder
	if err := run(directory, nil, console.Output{Screen: &screen, Failure: &failure}); err != nil {
		t.Fatal(err)
	}

	golden.Assert(t, "report.txt", report(screen.String(), failure.String(), name))
}

func TestGoldenWhatCannotBeWrittenAgainMatchesTheGolden(t *testing.T) {
	directory := t.TempDir()
	name := storeSession(t, directory)

	var screen, failure strings.Builder
	err := run(directory, []string{name, "tame-impala"}, console.Output{Screen: &screen, Failure: &failure})
	if err == nil {
		t.Fatal("expected the missing session to be reported as a failure")
	}

	golden.Assert(t, "failure.txt", strings.Join([]string{
		report(screen.String(), failure.String(), name),
		"=== error ===\n",
		err.Error(),
		"\n",
	}, ""))
}

func TestGoldenAnEmptyDirectoryMatchesTheGolden(t *testing.T) {
	directory := t.TempDir()

	var screen, failure strings.Builder
	err := run(directory, nil, console.Output{Screen: &screen, Failure: &failure})
	if err == nil {
		t.Fatal("expected an empty directory to be reported")
	}

	golden.Assert(t, "nothing-stored.txt", strings.Join([]string{
		report(screen.String(), failure.String(), directory),
		"=== error ===\n",
		strings.ReplaceAll(err.Error(), directory, goldenDirectory),
		"\n",
	}, ""))
}

func helpText(usage string) string {
	return strings.ReplaceAll(usage, "$0", "oh")
}

func storeSession(t *testing.T, directory string) string {
	t.Helper()

	writer, err := store.Create(directory, store.Meta{WorkspaceDir: t.TempDir(), Model: "gpt-5.6-sol"})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.RecordEvent(agent.Event{Kind: agent.UserMessageEvent, Text: "first question"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return writer.GetName()
}

func report(screen string, failure string, named string) string {
	text := strings.Join([]string{
		"=== screen ===\n",
		screen,
		"=== failure ===\n",
		failure,
	}, "")

	return strings.ReplaceAll(text, named, goldenName)
}
