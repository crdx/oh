package command_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"crdx.org/oh/internal/priority"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/command"
	"crdx.org/oh/pkg/tool/middleware/async"
	"crdx.org/oh/pkg/toolbox/bash"

	"golang.org/x/sys/unix"
)

func writeScript(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "reporter")
	//nolint:gosec // a tool the test declares has to be runnable
	if err := os.WriteFile(path, []byte("#!/bin/bash\n"+body+"\n"), 0o700); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	return path
}

func echoingDeclaration(t *testing.T) command.Declaration {
	t.Helper()

	return command.Declaration{
		Name:        "deploy",
		Description: "deploy the site to the named environment",
		Command:     []string{writeScript(t, `printf '%s\n' "$@"`)},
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
	if first.Revision() != "4" {
		t.Errorf("got version %q", first.Revision())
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
	if current.Revision() != "1" {
		t.Errorf("got default version %q", current.Revision())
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
	if serial.Concurrent() {
		t.Error("default command is concurrent")
	}

	declaration.Concurrency = 3
	concurrent, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !concurrent.Concurrent() {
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
					subject = async.Tool(subject, manager, async.Options{})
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
					finished, err := manager.Status(snapshot.ID)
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

	if subject.Name() != "deploy" {
		t.Errorf("got name %q", subject.Name())
	}
	if subject.Description() != "deploy the site to the named environment" {
		t.Errorf("got description %q", subject.Description())
	}

	encoded, err := json.Marshal(subject.Schema())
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

func TestEverySuppliedParameterBecomesAnOptionInDeclarationOrder(t *testing.T) {
	subject, err := command.New(echoingDeclaration(t), command.Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output, err := call(t, subject, `{"environment":"live","dry_run":true,"retries":2,"tag":["one","two"]}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wanted := strings.Join([]string{
		"--environment", "live",
		"--dry-run",
		"--retries", "2",
		"--tag", "one",
		"--tag", "two",
	}, "\n")

	if output != wanted {
		t.Errorf("got %q, wanted %q", output, wanted)
	}
}

func TestAnAbsentParameterAndAFalseBooleanContributeNothing(t *testing.T) {
	subject, err := command.New(echoingDeclaration(t), command.Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output, err := call(t, subject, `{"environment":"staging","dry_run":false}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if output != "--environment\nstaging" {
		t.Errorf("got %q", output)
	}
}

func TestAnArgumentIsOneWordHoweverItIsWritten(t *testing.T) {
	declaration := echoingDeclaration(t)
	declaration.Parameters = []command.Parameter{
		{Name: "message", Kind: command.KindString, Description: "what to say"},
	}

	subject, err := command.New(declaration, command.Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output, err := call(t, subject, `{"message":"; rm -rf / # $(whoami) 'quoted'"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if output != "--message\n; rm -rf / # $(whoami) 'quoted'" {
		t.Errorf("got %q", output)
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

func TestTheCommandRunsInTheWorkspaceItWasGiven(t *testing.T) {
	workspace := t.TempDir()
	declaration := echoingDeclaration(t)
	declaration.Command = []string{writeScript(t, "pwd")}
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
	declaration.Command = []string{writeScript(t, `echo "${OH_SESSION-unset} ${OH_SCRATCH_DIR-unset}"`)}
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
		Command:     []string{writeScript(t, `printf '%s\n' "${OH_CAPS-unset}"`)},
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

func TestTheApprovalSeesEverySuppliedArgumentAndCanRefuseIt(t *testing.T) {
	refusal := errors.New("the user said no")
	var askedName string
	var askedSubject string
	var askedArguments tool.Arguments
	var askedTimeout time.Duration

	declaration := echoingDeclaration(t)
	declaration.MustAsk = true

	subject, err := command.New(declaration, command.Options{
		Approve: func(
			_ context.Context,
			name string,
			subject string,
			_ []string,
			arguments tool.Arguments,
			timeout time.Duration,
		) (map[string]string, error) {
			askedName = name
			askedSubject = subject
			askedArguments = arguments
			askedTimeout = timeout
			return nil, refusal
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := call(
		t,
		subject,
		`{"environment":"live","dry_run":false,"retries":2,"tag":["a b","release"]}`,
	); !errors.Is(err, refusal) {
		t.Fatalf("got %v", err)
	}
	if askedArguments.GetString("environment") != "live" ||
		askedArguments.GetBoolean("dry_run") ||
		askedArguments.GetInteger("retries") != 2 ||
		strings.Join(askedArguments.GetStrings("tag"), "|") != "a b|release" {
		t.Errorf("got the wrong arguments")
	}
	if askedName != "deploy" {
		t.Errorf("got name %q", askedName)
	}
	if askedSubject != "environment" {
		t.Errorf("got subject %q", askedSubject)
	}
	if askedTimeout != 5*time.Minute {
		t.Errorf("got timeout %s", askedTimeout)
	}
}

func TestTheApprovalReceivesItsConfiguredTimeout(t *testing.T) {
	const configuredTimeout = 10 * time.Minute

	declaration := echoingDeclaration(t)
	declaration.MustAsk = true
	declaration.ApprovalTimeout = configuredTimeout
	var askedTimeout time.Duration

	subject, err := command.New(declaration, command.Options{
		Approve: func(_ context.Context, _ string, _ string, _ []string, _ tool.Arguments, timeout time.Duration) (map[string]string, error) {
			askedTimeout = timeout
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := call(t, subject, `{"environment":"live"}`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if askedTimeout != configuredTimeout {
		t.Errorf("got timeout %s", askedTimeout)
	}
}

func TestAGroupRefusesACommandBeforeApproval(t *testing.T) {
	declaration := echoingDeclaration(t)
	declaration.Group = "a"
	declaration.MustAsk = true
	isGranted := false
	approvalCount := 0

	subject, err := command.New(declaration, command.Options{
		IsGroupAllowed: func(group string) bool {
			return group == "a" && isGranted
		},
		Approve: func(context.Context, string, string, []string, tool.Arguments, time.Duration) (map[string]string, error) {
			approvalCount++
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := call(t, subject, `{"environment":"live"}`); err == nil || !strings.Contains(err.Error(), "ctrl+x a") {
		t.Errorf("got %v", err)
	}
	if approvalCount != 0 {
		t.Errorf("a refused group reached approval %d times", approvalCount)
	}

	isGranted = true
	if _, err := call(t, subject, `{"environment":"live"}`); err != nil {
		t.Errorf("the granted group was refused: %v", err)
	}
	if approvalCount != 1 {
		t.Errorf("a granted call asked %d times", approvalCount)
	}
}

func TestAToolTheDeclarationDoesNotGateIsNeverAskedAbout(t *testing.T) {
	subject, err := command.New(echoingDeclaration(t), command.Options{
		Approve: func(context.Context, string, string, []string, tool.Arguments, time.Duration) (map[string]string, error) {
			t.Error("the tool was asked about")
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := call(t, subject, `{"environment":"live"}`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestACallTheSchemaRefusesNeverReachesTheCommand(t *testing.T) {
	declaration := echoingDeclaration(t)
	declaration.MustAsk = true

	subject, err := command.New(declaration, command.Options{
		Approve: func(context.Context, string, string, []string, tool.Arguments, time.Duration) (map[string]string, error) {
			t.Error("the command was approved")
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := call(t, subject, `{"environment":"moon"}`); err == nil ||
		err.Error() != "environment must be one of: staging, live" {
		t.Errorf("got %v", err)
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

	if parsed.Rendering().Subject != "live" {
		t.Errorf("got subject %q", parsed.Rendering().Subject)
	}
	if parsed.Rendering().Qualifier != "2" {
		t.Errorf("got qualifier %q", parsed.Rendering().Qualifier)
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
		if parsed.Rendering().Qualifier != wanted {
			t.Errorf("got qualifier %q, wanted %q", parsed.Rendering().Qualifier, wanted)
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
	child, output := stopOnceItHasAChild(t, "echo started")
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
echo done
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
		Command:     []string{writeScript(t, "trap '' TERM\necho started\nsleep 60 & wait $!")},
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
		Command:     []string{writeScript(t, "echo started\nkill -KILL $$")},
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

func TestACommandDoesNotStartIfItsGroupIsWithdrawnDuringApproval(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "executed")
	declaration := command.Declaration{
		Name:        "report",
		Description: "write a marker",
		Command:     []string{writeScript(t, `touch "$1"`), marker},
		Group:       "a",
		MustAsk:     true,
	}
	isAllowed := true
	subject, err := command.New(declaration, command.Options{
		IsGroupAllowed: func(string) bool { return isAllowed },
		Approve: func(context.Context, string, string, []string, tool.Arguments, time.Duration) (map[string]string, error) {
			isAllowed = false
			return map[string]string{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = call(t, subject, `{}`)
	if err == nil || !strings.Contains(err.Error(), "report tool not granted") {
		t.Errorf("expected withdrawn group refusal, got %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the command ran after withdrawal: %v", err)
	}
}

func TestARunningCustomCommandPublishesOutputBeforeItEnds(t *testing.T) {
	declaration := command.Declaration{
		Name:        "progress",
		Description: "report live progress",
		Command:     []string{writeScript(t, "printf 'first phase\\n'; sleep 30")},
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
		Command:     []string{writeScript(t, "sleep 0.4\necho finished")},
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
		Command:     []string{writeScript(t, "nice")},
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
			rendering := parsed.Rendering()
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
			result, err := parsed.Exec(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var arguments map[string]string
			if err := json.Unmarshal([]byte(test.arguments), &arguments); err != nil {
				t.Fatal(err)
			}
			for name, value := range arguments {
				if !strings.Contains(result.Output, "--"+name+"\n"+value) {
					t.Errorf("execution lost %s: %q", name, result.Output)
				}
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
	rendering := parsed.Rendering()
	if rendering.Subject != "42" || rendering.Qualifier != "command" || rendering.Intent != "" || len(rendering.Continuation) != 0 {
		t.Errorf("ordinary rendering changed: %+v", rendering)
	}
}

func requestingDeclaration(t *testing.T, body string) command.Declaration {
	t.Helper()

	return command.Declaration{
		Name:        "remember",
		Description: "remember a fact",
		Command:     []string{writeScript(t, body)},
	}
}

const requestingScript = `if [[ "${OH_APPROVED-}" == 1 ]]; then
    echo saved
else
    printf 'Add to global memory?\n\nNew fact\n'
    exit 75
fi`

func TestACommandAsksForApprovalWithItsRequestStatusAndRunsAgainOnceApproved(t *testing.T) {
	var askedName, askedRequest string
	var askedTimeout time.Duration
	subject, err := command.New(requestingDeclaration(t, requestingScript), command.Options{
		ApproveRequest: func(_ context.Context, name string, request string, timeout time.Duration) error {
			askedName = name
			askedRequest = request
			askedTimeout = timeout
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	var output tool.OutputBuffer
	result, err := parsed.Exec(tool.WithOutput(t.Context(), &output))
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "saved" || output.String() != "saved\n" {
		t.Errorf("got result %q and live output %q, want only the approved run", result.Output, output.String())
	}
	if askedName != "remember" || askedRequest != "Add to global memory?\n\nNew fact" || askedTimeout != 5*time.Minute {
		t.Errorf("asked %q about %q for %s", askedName, askedRequest, askedTimeout)
	}
}

func TestARefusedRequestDoesNotRunTheCommandAgain(t *testing.T) {
	refusal := errors.New("the user said no")
	runs := filepath.Join(t.TempDir(), "runs")
	subject, err := command.New(
		requestingDeclaration(t, "echo run >> "+runs+"\n"+requestingScript),
		command.Options{
			ApproveRequest: func(context.Context, string, string, time.Duration) error { return refusal },
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{}`); !errors.Is(err, refusal) {
		t.Fatalf("got %v", err)
	}
	recorded, err := os.ReadFile(runs) //nolint:gosec // the test's own run log
	if err != nil {
		t.Fatal(err)
	}
	if string(recorded) != "run\n" {
		t.Errorf("the command ran %d times", strings.Count(string(recorded), "run"))
	}
}

func TestACommandApprovedBeforeItRunsIsToldSoAndNeverAskedAgain(t *testing.T) {
	declaration := requestingDeclaration(t, requestingScript)
	declaration.MustAsk = true
	subject, err := command.New(declaration, command.Options{
		Approve: func(context.Context, string, string, []string, tool.Arguments, time.Duration) (map[string]string, error) {
			return map[string]string{}, nil
		},
		ApproveRequest: func(context.Context, string, string, time.Duration) error {
			t.Error("a command approved before it ran was asked about again")
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{}`); err != nil || output != "saved" {
		t.Errorf("got %q, %v", output, err)
	}
}

func TestARequestNobodyCanAnswerFailsWithItsStatus(t *testing.T) {
	subject, err := command.New(requestingDeclaration(t, requestingScript), command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	output, err := call(t, subject, `{}`)
	if !errors.Is(err, command.ErrCommandFailed) || !strings.Contains(err.Error(), "status 75") {
		t.Errorf("got %v", err)
	}
	if output != "exit(75):\nAdd to global memory?\n\nNew fact" {
		t.Errorf("got output %q", output)
	}
}

func TestACommandThatAsksAgainAfterApprovalFails(t *testing.T) {
	asked := 0
	subject, err := command.New(requestingDeclaration(t, "echo again; exit 75"), command.Options{
		ApproveRequest: func(context.Context, string, string, time.Duration) error {
			asked++
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{}`); !errors.Is(err, command.ErrCommandFailed) || !strings.Contains(err.Error(), "status 75") {
		t.Errorf("got %v", err)
	}
	if asked != 1 {
		t.Errorf("asked %d times, want 1", asked)
	}
}

func TestAnInheritedApprovalNeverReachesTheCommand(t *testing.T) {
	t.Setenv("OH_APPROVED", "1")
	subject, err := command.New(
		requestingDeclaration(t, `printf '%s\n' "${OH_APPROVED-unset}"`),
		command.Options{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{}`); err != nil || output != "unset" {
		t.Errorf("got %q, %v", output, err)
	}
}

func messageDeclaration(t *testing.T) command.Declaration {
	t.Helper()

	return command.Declaration{
		Name:        "commit",
		Description: "commit the staged changes",
		Command:     []string{writeScript(t, `printf '%s\n' "$@"`)},
		MustAsk:     true,
		Parameters: []command.Parameter{
			{Name: "message", Kind: command.KindString, Description: "the commit message", IsEditable: true},
			{Name: "branch", Kind: command.KindString, Description: "the branch to commit to"},
		},
	}
}

func TestAnEditedArgumentReachesTheCommandAndTheModel(t *testing.T) {
	var askedEditable []string
	subject, err := command.New(messageDeclaration(t), command.Options{
		Approve: func(
			_ context.Context,
			_ string,
			_ string,
			editable []string,
			_ tool.Arguments,
			_ time.Duration,
		) (map[string]string, error) {
			askedEditable = editable
			return map[string]string{"message": "Drop the krea tool"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	output, err := call(t, subject, `{"message":"Drop krea","branch":"main"}`)
	if err != nil {
		t.Fatal(err)
	}
	want := "The user edited message before approving the call, so the command ran with:\nDrop the krea tool\n\n" +
		"--message\nDrop the krea tool\n--branch\nmain"
	if output != want {
		t.Errorf("got output %q, want %q", output, want)
	}
	if !slices.Equal(askedEditable, []string{"message"}) {
		t.Errorf("got editable %q", askedEditable)
	}
}

func TestAnArgumentLeftAsItWasAddsNoNote(t *testing.T) {
	subject, err := command.New(messageDeclaration(t), command.Options{
		Approve: func(
			context.Context,
			string,
			string,
			[]string,
			tool.Arguments,
			time.Duration,
		) (map[string]string, error) {
			return map[string]string{"message": "Drop krea"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if output, err := call(t, subject, `{"message":"Drop krea","branch":"main"}`); err != nil ||
		output != "--message\nDrop krea\n--branch\nmain" {
		t.Errorf("got %q, %v", output, err)
	}
}

func TestOnlyAStringCanBeEditable(t *testing.T) {
	declaration := messageDeclaration(t)
	declaration.Parameters = append(declaration.Parameters, command.Parameter{
		Name: "count", Kind: command.KindInteger, Description: "how many", IsEditable: true,
	})
	if _, err := command.New(declaration, command.Options{}); err == nil ||
		err.Error() != "count is not a string, so it cannot be editable" {
		t.Errorf("got %v", err)
	}
}
