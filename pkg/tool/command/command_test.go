package command_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crdx.org/oh/internal/priority"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/command"
	"crdx.org/oh/pkg/tool/middleware/async"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/toolbox/bash"

	"golang.org/x/sys/unix"
)

const goodbyeFunction = `goodbye() { printf '{"type":"goodbye","text":"%s"}\n' "$1"; }
`

func writeScript(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "reporter")
	//nolint:gosec // a tool the test declares has to be runnable
	if err := os.WriteFile(path, []byte("#!/bin/bash\n"+goodbyeFunction+body+"\n"), 0o700); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	return path
}

func echoingDeclaration(t *testing.T) command.Declaration {
	t.Helper()

	return command.Declaration{
		Name:        "deploy",
		Description: "deploy the site to the named environment",
		Command:     []string{writeScript(t, `read -r hello; goodbye deployed`)},
		Version:     4,
		Parameters: []command.Parameter{
			{
				Name:        "environment",
				Kind:        command.KindEnum,
				Description: "where to deploy to",
				Values:      []string{"staging", "live"},
			},
			{
				Name:        "dry_run",
				Kind:        command.KindBoolean,
				Description: "whether to stop short of deploying",
				IsOptional:  true,
			},
			{
				Name:        "retries",
				Kind:        command.KindInteger,
				Description: "how many times to try again",
				IsOptional:  true,
			},
			{
				Name:        "tag",
				Kind:        command.KindStrings,
				Description: "the tags to deploy",
				IsOptional:  true,
			},
		},
	}
}

func call(t *testing.T, subject tool.Tool, arguments string) (string, error) {
	t.Helper()

	parsed, err := subject.Parse(arguments)
	if err != nil {
		return "", err
	}

	result, err := parsed.Exec(t.Context())

	return result.Output, err
}

func TestACommandUsesItsDeclaredVersion(t *testing.T) {
	declaration := echoingDeclaration(t)
	first, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if first.GetRevision() != "4" {
		t.Errorf("got version %q", first.GetRevision())
	}

	//nolint:gosec // the fixture remains executable while its content changes
	if err := os.WriteFile(declaration.Command[0], []byte("#!/bin/bash\necho changed\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	changedContents, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !tool.IsCompatible(changedContents, tool.TakeSnapshot(first)) {
		t.Error("an implementation change at the same version was not compatible")
	}

	declaration.Version++
	changedVersion, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if tool.IsCompatible(changedVersion, tool.TakeSnapshot(first)) {
		t.Error("a changed version remained compatible")
	}
}

func TestACommandVersionDefaultsToOneAndMustBePositive(t *testing.T) {
	declaration := echoingDeclaration(t)
	declaration.Version = 0
	current, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if current.GetRevision() != "1" {
		t.Errorf("got default version %q", current.GetRevision())
	}

	declaration.Version = -1
	if _, err := command.New(declaration, command.Options{}); err == nil || !strings.Contains(err.Error(), "positive integer") {
		t.Errorf("got %v", err)
	}
}

func TestCommandConcurrencyDefaultsToOneAndMustBePositive(t *testing.T) {
	declaration := echoingDeclaration(t)
	serial, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if serial.IsConcurrent() {
		t.Error("default command is concurrent")
	}

	declaration.Concurrency = 3
	concurrent, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !concurrent.IsConcurrent() {
		t.Error("command with concurrency three is serial")
	}

	declaration.Concurrency = -1
	if _, err := command.New(declaration, command.Options{}); err == nil || !strings.Contains(err.Error(), "concurrency is not a positive integer") {
		t.Errorf("got %v", err)
	}
}

func TestCommandConcurrencyCapsSimultaneousProcesses(t *testing.T) {
	for _, concurrency := range []int{0, 1, 2} {
		for _, isBackground := range []bool{false, true} {
			name := strconv.Itoa(concurrency) + "-foreground"
			if isBackground {
				name = strconv.Itoa(concurrency) + "-background"
			}
			t.Run(name, func(t *testing.T) {
				state := t.TempDir()
				for _, name := range []string{"running", "maximum"} {
					if err := os.WriteFile(filepath.Join(state, name), []byte("0\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				script := writeScript(t, `
			state=$1
			exec 9>"$state/lock"
			flock 9
			running=$(<"$state/running")
			maximum=$(<"$state/maximum")
			running=$((running + 1))
			printf '%d\n' "$running" > "$state/running"
			if ((running > maximum)); then printf '%d\n' "$running" > "$state/maximum"; fi
			flock -u 9
			sleep 0.05
			flock 9
			running=$(<"$state/running")
			printf '%d\n' "$((running - 1))" > "$state/running"
			goodbye done
			`)
				declaration := command.Declaration{
					Name:        "deploy",
					Description: "deploy concurrently",
					Command:     []string{script, state},
					Concurrency: concurrency,
				}
				subject, err := command.New(declaration, command.Options{})
				if err != nil {
					t.Fatal(err)
				}

				manager := tasks.New(t.Context())
				defer manager.Close()
				arguments := `{}`
				if isBackground {
					subject = async.WrapTool(subject, manager, async.Options{})
					arguments = `{"background":true}`
				}

				var group sync.WaitGroup
				errors := make(chan error, 6)
				for range 6 {
					parsed, err := subject.Parse(arguments)
					if err != nil {
						t.Fatal(err)
					}
					group.Go(func() {
						_, err := parsed.Exec(t.Context())
						errors <- err
					})
				}
				group.Wait()
				close(errors)
				for err := range errors {
					if err != nil {
						t.Fatal(err)
					}
				}
				for _, snapshot := range manager.List() {
					over, release, err := manager.Hold(snapshot.ID)
					if err != nil {
						t.Fatal(err)
					}
					<-over
					release()
					finished, err := manager.GetStatus(snapshot.ID)
					if err != nil || finished.State != tasks.Done {
						t.Errorf("background call failed: %+v, %v", finished, err)
					}
				}
				maximum, err := os.ReadFile(filepath.Join(state, "maximum")) //nolint:gosec // a path below the test directory
				if err != nil {
					t.Fatal(err)
				}
				expectedMaximum := max(concurrency, 1)
				if strings.TrimSpace(string(maximum)) != strconv.Itoa(expectedMaximum) {
					t.Errorf("maximum concurrent processes is %s, want %d", strings.TrimSpace(string(maximum)), expectedMaximum)
				}
			})
		}
	}
}

func TestADeclarationCarriesItsNameDescriptionAndSchema(t *testing.T) {
	subject, err := command.New(echoingDeclaration(t), command.Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if subject.GetName() != "deploy" {
		t.Errorf("got name %q", subject.GetName())
	}
	if subject.GetDescription() != "deploy the site to the named environment" {
		t.Errorf("got description %q", subject.GetDescription())
	}

	encoded, err := json.Marshal(subject.GetSchema())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, wanted := range []string{
		`"enum":["staging","live"]`,
		`"dry_run":{"type":"boolean"`,
		`"retries":{"type":"integer"`,
		`"tag":{"type":"array","description":"the tags to deploy","items":{"type":"string"}}`,
		`"required":["environment"]`,
	} {
		if !strings.Contains(string(encoded), wanted) {
			t.Errorf("schema %s does not contain %s", encoded, wanted)
		}
	}
}

func TestACommandThatFailsReportsItsExitCodeAndOutput(t *testing.T) {
	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, "echo nope >&2; exit 3")}
	declaration.Parameters = nil
	declaration.Subject = ""

	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output, err := call(t, subject, `{}`)
	if !errors.Is(err, command.ErrCommandFailed) || err.Error() != "the command exited with status 3" {
		t.Fatalf("got %v", err)
	}
	if output != "exit(3):\nnope" {
		t.Errorf("got %q", output)
	}
}

func TestTheCommandIsToldItsWorkingDirectory(t *testing.T) {
	workspace := t.TempDir()
	declaration := echoingDeclaration(t)
	declaration.Command = []string{"printenv", "PWD"}
	declaration.Parameters = nil

	subject, err := command.New(declaration, command.Options{Workspace: workspace})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := call(t, subject, `{}`); err == nil || err.Error() != fmt.Sprintf(protocol.NotAMessage, protocol.Excerpt([]byte(workspace))) {
		t.Errorf("got %v, want the workspace %s in place of a message", err, workspace)
	}
}

func TestTheCommandRunsInTheWorkspaceItWasGiven(t *testing.T) {
	workspace := t.TempDir()
	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, `goodbye "$(pwd)"`)}
	declaration.Parameters = nil

	subject, err := command.New(declaration, command.Options{Workspace: workspace})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output, err := call(t, subject, `{}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	resolved, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if output != resolved {
		t.Errorf("got %q, wanted %q", output, resolved)
	}
}

func TestTheCommandReadsTheSessionAndScratchDirectoryItWasGiven(t *testing.T) {
	t.Setenv("OH_SCRATCH_DIR", "/inherited/elsewhere")
	t.Setenv("OH_SESSION", "inherited-session")
	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, `goodbye "${OH_SESSION-unset} ${OH_SCRATCH_DIR-unset}"`)}
	declaration.Parameters = nil

	given, err := command.New(declaration, command.Options{Scratch: "/farm/given", Session: "given-session"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	output, err := call(t, given, `{}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if output != "given-session /farm/given" {
		t.Errorf("got %q, wanted the given session and scratch directory", output)
	}

	withheld, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	output, err = call(t, withheld, `{}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if output != "unset unset" {
		t.Errorf("got %q, wanted no inherited session or scratch directory", output)
	}
}

func TestTheCommandReadsTheCurrentCapsOnEachCall(t *testing.T) {
	t.Setenv("OH_CAPS", "rxwng")
	declaration := command.Declaration{
		Name:        "report_caps",
		Description: "report the current capabilities",
		Command:     []string{writeScript(t, `goodbye "${OH_CAPS-unset}"`)},
	}

	var flags string
	subject, err := command.New(declaration, command.Options{Caps: func() string { return flags }})
	if err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{"rxs", "rxws"} {
		flags = wanted
		output, err := call(t, subject, `{}`)
		if err != nil {
			t.Fatal(err)
		}
		if output != wanted {
			t.Errorf("OH_CAPS is %q, want %q", output, wanted)
		}
	}

	withoutCaps, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	output, err := call(t, withoutCaps, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if output != "unset" {
		t.Errorf("OH_CAPS is %q, want it unset with no Caps callback", output)
	}
}

func TestAGroupRefusesACommandBeforeItStarts(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "runs")
	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, `echo run >> "$1"; read -r hello; goodbye deployed`), marker}
	declaration.Group = "a"
	isGranted := false

	subject, err := command.New(declaration, command.Options{
		IsGroupAllowed: func(group string) bool {
			return group == "a" && isGranted
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := call(t, subject, `{"environment":"live"}`); err == nil || !strings.Contains(err.Error(), "ctrl+x a") {
		t.Errorf("got %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused group reached the command: %v", err)
	}

	isGranted = true
	if _, err := call(t, subject, `{"environment":"live"}`); err != nil {
		t.Errorf("the granted group was refused: %v", err)
	}
	if runs, _ := os.ReadFile(marker); string(runs) != "run\n" { //nolint:gosec // the test's own record
		t.Errorf("the granted call ran %q", runs)
	}
}

func TestACallTheSchemaRefusesNeverReachesTheCommand(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "executed")
	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, `touch "$1"; read -r hello; goodbye deployed`), marker}

	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := call(t, subject, `{"environment":"moon"}`); err == nil ||
		err.Error() != "environment must be one of: staging, live" {
		t.Errorf("got %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused call reached the command: %v", err)
	}
}

func TestACallIsHeadedByItsSubjectAndTrailedByTheRest(t *testing.T) {
	declaration := echoingDeclaration(t)
	declaration.Subject = "environment"

	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	parsed, err := subject.Parse(`{"environment":"live","retries":2}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if parsed.GetRendering().Subject != "live" {
		t.Errorf("got subject %q", parsed.GetRendering().Subject)
	}
	if parsed.GetRendering().Qualifier != "2" {
		t.Errorf("got qualifier %q", parsed.GetRendering().Qualifier)
	}
}

func TestABooleanIsNamedRatherThanValuedInACallRow(t *testing.T) {
	declaration := echoingDeclaration(t)
	declaration.Subject = "environment"

	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for arguments, wanted := range map[string]string{
		`{"environment":"live","dry_run":true}`:  "dry_run",
		`{"environment":"live","dry_run":false}`: "",
	} {
		parsed, err := subject.Parse(arguments)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if parsed.GetRendering().Qualifier != wanted {
			t.Errorf("got qualifier %q, wanted %q", parsed.GetRendering().Qualifier, wanted)
		}
	}
}

func TestADeclarationIsRefusedForTheReasonItIsUnusable(t *testing.T) {
	for _, test := range []struct {
		name    string
		change  func(*command.Declaration)
		wording string
	}{
		{"no name", func(d *command.Declaration) { d.Name = "" }, `"" is not a usable tool name`},
		{"shouting name", func(d *command.Declaration) { d.Name = "Deploy" }, `"Deploy" is not a usable tool name`},
		{"no description", func(d *command.Declaration) { d.Description = " " }, "description is empty"},
		{"no command", func(d *command.Declaration) { d.Command = nil }, "command is empty"},
		{
			"missing command",
			func(d *command.Declaration) { d.Command = []string{"/nowhere/at/all"} },
			"could not find /nowhere/at/all",
		},
		{
			"unknown subject",
			func(d *command.Declaration) { d.Subject = "nothing" },
			"subject names nothing, which is not a parameter",
		},
		{
			"unknown kind",
			func(d *command.Declaration) { d.Parameters[0].Kind = "number" },
			`environment has kind "number", which is not one of: string, integer, boolean, strings, enum, intent`,
		},
		{
			"enum without values",
			func(d *command.Declaration) { d.Parameters[0].Values = nil },
			"environment is an enum, so it needs values",
		},
		{
			"values on a plain kind",
			func(d *command.Declaration) { d.Parameters[2].Values = []string{"one"} },
			"retries is not an enum, so it takes no values",
		},
		{
			"example on a plain kind",
			func(d *command.Declaration) { d.Parameters[2].Example = "Deploying the release" },
			"retries is not an intent, so it takes no example",
		},
		{
			"intent under another name",
			func(d *command.Declaration) { d.Parameters[1].Kind = command.KindIntent },
			"dry_run is an intent, so it must be called intent",
		},
		{
			"no parameter description",
			func(d *command.Declaration) { d.Parameters[1].Description = "" },
			"dry_run has no description",
		},
		{
			"repeated parameter",
			func(d *command.Declaration) { d.Parameters[1].Name = "environment" },
			"environment is declared twice",
		},
		{
			"unusable parameter name",
			func(d *command.Declaration) { d.Parameters[1].Name = "dry run" },
			`"dry run" is not a usable parameter name`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			declaration := echoingDeclaration(t)
			test.change(&declaration)

			_, err := command.New(declaration, command.Options{})
			if err == nil || !strings.Contains(err.Error(), test.wording) {
				t.Errorf("got %v, wanted %s", err, test.wording)
			}
		})
	}
}

func TestACommandMarksItsSuccess(t *testing.T) {
	subject, err := command.New(echoingDeclaration(t), command.Options{})
	if err != nil {
		t.Fatal(err)
	}

	if !tool.MarksSuccess(subject) {
		t.Error("expected a command that exits cleanly to mark its success")
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never appeared", path)
}

func isAlive(pid string) bool {
	_, err := os.Stat("/proc/" + pid)
	return err == nil
}

func requireGone(t *testing.T, pid string) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !isAlive(pid) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("process %s outlived its tool call", pid)
}

func readPid(t *testing.T, path string) string {
	t.Helper()

	waitForFile(t, path)
	content, err := os.ReadFile(path) //nolint:gosec // a path below the test directory
	if err != nil {
		t.Fatal(err)
	}

	return strings.TrimSpace(string(content))
}

func stopOnceItHasAChild(t *testing.T, body string) (string, string) {
	t.Helper()

	state := t.TempDir()
	declaration := command.Declaration{
		Name:        "build",
		Description: "build remotely",
		Command: []string{
			writeScript(t, body+`
sleep 60 &
echo $! > "$1/child.tmp" && mv "$1/child.tmp" "$1/child"
wait
`),
			state,
		},
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancelCause(t.Context())
	finished := make(chan string, 1)
	go func() {
		result, _ := parsed.Exec(ctx)
		finished <- result.Output
	}()

	child := readPid(t, filepath.Join(state, "child"))
	cancel(stop.Because("user pressed escape"))

	select {
	case output := <-finished:
		return child, output
	case <-time.After(10 * time.Second):
		t.Fatal("the stopped call never returned")
	}

	return child, ""
}

func TestACancelledCallDoesNotStartItsCommand(t *testing.T) {
	state := t.TempDir()
	declaration := command.Declaration{
		Name:        "build",
		Description: "build remotely",
		Command:     []string{writeScript(t, `touch "$1/started"`), state},
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("user pressed escape"))

	_, err = parsed.Exec(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want a cancellation", err)
	}
	if want := "The tool call did not run (user pressed escape)"; err.Error() != want {
		t.Errorf("got %q, want %q", err, want)
	}
	if _, err := os.Stat(filepath.Join(state, "started")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got %v, want the command not to start", err)
	}
}

func TestStoppingACallStopsEveryProcessItStarted(t *testing.T) {
	child, output := stopOnceItHasAChild(t, "echo started >&2")
	requireGone(t, child)
	want := "started\nnote: The command stopped (user pressed escape)."
	if output != want {
		t.Errorf("got %q, want %q", output, want)
	}
}

func TestAStoppedCallIsAskedToEndBeforeItIsKilled(t *testing.T) {
	state := t.TempDir()
	declaration := command.Declaration{
		Name:        "build",
		Description: "build remotely",
		Command: []string{
			writeScript(t, `
trap 'echo cleaned > "$1/cleanup"; exit 1' TERM
touch "$1/ready"
while true; do sleep 0.01; done
`),
			state,
		},
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_, _ = parsed.Exec(ctx)
	}()

	waitForFile(t, filepath.Join(state, "ready"))
	cancel()
	<-finished

	if _, err := os.Stat(filepath.Join(state, "cleanup")); err != nil {
		t.Errorf("the call was killed without the chance to clean up: %v", err)
	}
}

func TestAProcessLeftBehindByAFinishedCallIsStoppedAndCannotHoldItOpen(t *testing.T) {
	state := t.TempDir()
	declaration := command.Declaration{
		Name:        "build",
		Description: "build remotely",
		Command: []string{
			writeScript(t, `
sleep 60 &
echo $! > "$1/child"
goodbye done
`),
			state,
		},
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}

	startedAt := time.Now()
	output, err := call(t, subject, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if output != "done" {
		t.Errorf("got %q", output)
	}
	if elapsed := time.Since(startedAt); elapsed > 3*time.Second {
		t.Errorf("the call took %s", elapsed)
	}
	requireGone(t, readPid(t, filepath.Join(state, "child")))
}

func TestACallThatIgnoresTheRequestToEndIsKilled(t *testing.T) {
	child, output := stopOnceItHasAChild(t, "trap '' TERM")
	requireGone(t, child)
	want := "The command stopped (user pressed escape). It ignored SIGTERM, so it was sent SIGKILL after 2s"
	if output != want {
		t.Errorf("got %q, want %q", output, want)
	}
}

func TestACallThatIgnoresItsLimitSaysItWasKilledForIt(t *testing.T) {
	declaration := command.Declaration{
		Name:        "build",
		Description: "build remotely",
		Command:     []string{writeScript(t, "trap '' TERM\necho started >&2\nsleep 60 & wait $!")},
		TimeLimit:   100 * time.Millisecond,
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}

	output, err := call(t, subject, `{}`)
	if !errors.Is(err, command.ErrCommandFailed) || !strings.HasPrefix(err.Error(), "The command stopped (100ms time limit reached)") {
		t.Fatalf("got %v", err)
	}
	want := "started\nnote: The command stopped (100ms time limit reached). It ignored SIGTERM, so it was sent SIGKILL after 2s."
	if output != want {
		t.Errorf("got %q, want %q", output, want)
	}
}

func TestACallKilledByASignalNamesIt(t *testing.T) {
	declaration := command.Declaration{
		Name:        "build",
		Description: "build remotely",
		Command:     []string{writeScript(t, "echo started >&2\nkill -KILL $$")},
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}

	output, err := call(t, subject, `{}`)
	if !errors.Is(err, command.ErrCommandFailed) || err.Error() != "The command stopped (received SIGKILL)" {
		t.Fatalf("got %v", err)
	}
	if output != "started\nnote: The command stopped (received SIGKILL)." {
		t.Errorf("got %q", output)
	}
}

func TestACommandDoesNotStartIfItsGroupIsWithdrawnWhileItWaitsItsTurn(t *testing.T) {
	directory := t.TempDir()
	marker := filepath.Join(directory, "runs")
	gate := filepath.Join(directory, "gate")
	declaration := command.Declaration{
		Name:        "report",
		Description: "write a marker",
		Command: []string{writeScript(t, `read -r hello
echo run >> "$1"
echo started >&2
until [[ -e "$2" ]]; do sleep 0.01; done
goodbye done`), marker, gate},
		Group: "a",
	}
	var isAllowed atomic.Bool
	isAllowed.Store(true)
	consulted := make(chan struct{}, 8)
	subject, err := command.New(declaration, command.Options{
		IsGroupAllowed: func(string) bool {
			isAllowedNow := isAllowed.Load()
			consulted <- struct{}{}
			return isAllowedNow
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	first := make(chan error, 1)
	go func() {
		_, err := parsed.Exec(tool.WithOutput(t.Context(), tool.NewOutputBuffer(sync.OnceFunc(func() { close(started) }))))
		first <- err
	}()
	<-started
	for len(consulted) > 0 {
		<-consulted
	}
	second := make(chan error, 1)
	go func() {
		_, err := call(t, subject, `{}`)
		second <- err
	}()
	<-consulted
	isAllowed.Store(false)
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := <-first; err != nil {
		t.Errorf("the call that held the turn failed: %v", err)
	}
	if err := <-second; err == nil || !strings.Contains(err.Error(), "report tool not granted") {
		t.Errorf("expected withdrawn group refusal, got %v", err)
	}
	if runs, _ := os.ReadFile(marker); string(runs) != "run\n" { //nolint:gosec // the test's own record
		t.Errorf("the command ran after withdrawal: %q", runs)
	}
}

func TestARunningCustomCommandPublishesOutputBeforeItEnds(t *testing.T) {
	declaration := command.Declaration{
		Name:        "progress",
		Description: "report live progress",
		Command:     []string{writeScript(t, "printf 'first phase\\n' >&2; sleep 30")},
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	call, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	var output tool.OutputBuffer
	ctx, cancel := context.WithCancel(tool.WithOutput(t.Context(), &output))
	defer cancel()
	finished := make(chan tool.ToolCallResult, 1)
	go func() {
		result, _ := call.Exec(ctx)
		finished <- result
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(output.String(), "first phase") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(output.String(), "first phase") {
		t.Error("running custom command did not expose collected output")
	}
	select {
	case result := <-finished:
		t.Fatalf("the custom command finished before its live output was read: %+v", result)
	default:
	}
	cancel()
	if result := <-finished; !strings.Contains(result.Output, "first phase") {
		t.Errorf("final command output lost its live prefix: %+v", result)
	}
}

func TestOnlyACallOutsideATaskHasATimeLimitOfItsOwn(t *testing.T) {
	declaration := command.Declaration{
		Name:        "server",
		Description: "run a server",
		Command:     []string{writeScript(t, "sleep 0.4\ngoodbye finished")},
		TimeLimit:   100 * time.Millisecond,
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{}`); err == nil || strings.Contains(output, "finished") {
		t.Errorf("a plain call outlived its limit: %q, %v", output, err)
	}
	parsed, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	manager := tasks.New(t.Context())
	defer manager.Close()
	snapshot, err := manager.Start(t.Context(), "server", "server", true, false, parsed.Exec, nil)
	if err != nil {
		t.Fatal(err)
	}
	over, release, err := manager.Hold(snapshot.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	<-over
	conclusions := manager.Drain()
	if len(conclusions) != 1 || conclusions[0].Failure != nil || !strings.Contains(conclusions[0].Result.Output, "finished") {
		t.Errorf("a supervised call was cut short: %+v", conclusions)
	}
}

func TestACustomCommandRunsAtLowerPriority(t *testing.T) {
	own, err := unix.Getpriority(unix.PRIO_PROCESS, os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	subject, err := command.New(command.Declaration{
		Name:        "niceness",
		Description: "report the niceness",
		Command:     []string{writeScript(t, `goodbye "$(nice)"`)},
	}, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	output, err := call(t, subject, `{}`)
	if want := strconv.Itoa(max(20-own, priority.Niceness)); err != nil || output != want {
		t.Errorf("got %q, %v, want %q", output, err, want)
	}
}

func TestNamedStringParametersUseTheSharedIntentAndShellRendering(t *testing.T) {
	for _, test := range []struct {
		name      string
		subject   string
		arguments string
		intent    string
		command   string
		detail    string
	}{
		{"both", "intent", `{"intent":"reading the requested file","command":"cat foo"}`, "Reading the requested file", "cat foo", ""},
		{"default subject", "", `{"intent":"reading the requested file","command":"cat foo"}`, "Reading the requested file", "cat foo", ""},
		{"command subject", "command", `{"command":"cat foo"}`, "", "cat foo", ""},
		{"intent alone", "intent", `{"intent":"checking the host machine"}`, "Checking the host machine", "", ""},
		{"command alone", "intent", `{"command":"echo first\necho second"}`, "", "echo first\necho second", ""},
		{"heredoc", "intent", `{"command":"cat <<'EOF'\nhello\nEOF"}`, "", "cat <<'EOF'\nhello\nEOF", ""},
		{"invalid shell", "intent", `{"command":"for do done"}`, "", "for do done", ""},
		{"other subject", "workspace", `{"intent":"reading the requested file","command":"cat foo","workspace":"project"}`, "Reading the requested file", "cat foo", "project"},
		{"other qualifier", "intent", `{"intent":"reading the requested file","command":"cat foo","workspace":"project"}`, "Reading the requested file", "cat foo", "project"},
		{"omitted", "intent", `{}`, "", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			declaration := command.Declaration{
				Name:        "offload",
				Description: "report the arguments",
				Subject:     test.subject,
				Command:     []string{writeScript(t, `printf '%s\n' "$@"`)},
				Parameters: []command.Parameter{
					{Name: "intent", Kind: command.KindString, Description: "the intent", IsOptional: true},
					{Name: "command", Kind: command.KindString, Description: "the shell command", IsOptional: true},
					{Name: "workspace", Kind: command.KindString, Description: "the workspace", IsOptional: true},
				},
			}
			subject, err := command.New(declaration, command.Options{})
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := subject.Parse(test.arguments)
			if err != nil {
				t.Fatal(err)
			}
			rendering := parsed.GetRendering()
			if rendering.Intent != test.intent {
				t.Errorf("intent rendering: %+v", rendering)
			}
			if test.command != "" {
				wanted := bash.DescribeCommand(test.command)
				if test.detail != "" {
					wanted.Qualifier = strings.TrimSpace(wanted.Qualifier + " " + test.detail)
				}
				if len(rendering.Continuation) != 1 || !reflect.DeepEqual(rendering.Continuation[0], wanted) {
					t.Fatalf("shell rendering: %+v", rendering)
				}
				if rendering.Subject != "" || rendering.Qualifier != "" {
					t.Errorf("shell arguments repeated in the main row: %+v", rendering)
				}
			} else if len(rendering.Continuation) != 0 {
				t.Errorf("absent command produced a shell row: %+v", rendering)
			}
		})
	}
}

func TestNonStringIntentAndCommandParametersKeepTheirOrdinaryRendering(t *testing.T) {
	declaration := command.Declaration{
		Name:        "inspect",
		Description: "report the arguments",
		Subject:     "intent",
		Command:     []string{writeScript(t, `printf '%s\n' "$@"`)},
		Parameters: []command.Parameter{
			{Name: "intent", Kind: command.KindInteger, Description: "an ordinary number"},
			{Name: "command", Kind: command.KindBoolean, Description: "an ordinary flag"},
		},
	}
	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{"intent":42,"command":true}`)
	if err != nil {
		t.Fatal(err)
	}
	rendering := parsed.GetRendering()
	if rendering.Subject != "42" || rendering.Qualifier != "command" || rendering.Intent != "" || len(rendering.Continuation) != 0 {
		t.Errorf("ordinary rendering changed: %+v", rendering)
	}
}

func TestAnIntentParameterHasItsDescriptionWrittenForIt(t *testing.T) {
	for name, test := range map[string]struct {
		parameter command.Parameter
		want      string
	}{
		"question and example": {
			command.Parameter{Name: "intent", Kind: command.KindIntent, Description: "what this deploy is for", Example: "Shipping the fix to staging"},
			`what this deploy is for, as a 5 to 7 word phrase opening with a capitalised -ing verb, such as "Shipping the fix to staging"`,
		},
		"neither": {
			command.Parameter{Name: "intent", Kind: command.KindIntent},
			tool.DeclareIntent("", "").Description,
		},
	} {
		t.Run(name, func(t *testing.T) {
			subject, err := command.New(command.Declaration{
				Name:        "deploy",
				Description: "deploy a release",
				Command:     []string{writeScript(t, "true")},
				Parameters: []command.Parameter{
					test.parameter,
					{Name: "release", Kind: command.KindString, Description: "the release to deploy"},
				},
			}, command.Options{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			declared := subject.GetSchema().Find("intent")
			if declared == nil || declared.Type != tool.TypeString || declared.Description != test.want {
				t.Fatalf("got the parameter %#v, want a string described as %q", declared, test.want)
			}
			if _, err := subject.Parse(`{"release":"v2"}`); err == nil {
				t.Error("a call with no intent was accepted")
			}

			parsed, err := subject.Parse(`{"intent":"shipping the fix to staging","release":"v2"}`)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if rendering := parsed.GetRendering(); rendering.Intent != "Shipping the fix to staging" || rendering.Subject != "v2" {
				t.Errorf("got the rendering %#v, want the spoken intent ahead of the release", rendering)
			}
		})
	}
}
