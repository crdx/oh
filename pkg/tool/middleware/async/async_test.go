package async_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/middleware/async"
	"crdx.org/oh/pkg/tool/middleware/truncate"
)

type arguments struct {
	Command string `json:"command"`
}

func heldTool(release <-chan struct{}, runs *int) tool.Tool {
	return heldToolWith(release, runs, tool.Builder[arguments].IsRestartable)
}

func heldToolWith(release <-chan struct{}, runs *int, trait func(tool.Builder[arguments]) tool.Builder[arguments]) tool.Tool {
	return trait(tool.Implement(
		tool.Definition{Name: "bash", Description: "run a command", Schema: tool.Schema{tool.DeclareString("command", "shell command")}},
		func(args arguments) tool.CallRendering { return tool.CallRendering{Subject: args.Command} },
	)).RunPlain(func(ctx context.Context, _ arguments) (string, error) {
		*runs++
		if err := tool.Launch(ctx); err != nil {
			return "", err
		}
		<-release
		return "done", nil
	})
}

func TestBackgroundCallReturnsAReceiptAndKeepsExecuting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		release := make(chan struct{})
		runs := 0
		subject := async.WrapTool(heldTool(release, &runs), manager, async.Options{})
		call, err := subject.Parse(`{"command":"sleep","background":true}`)
		if err != nil {
			t.Fatal(err)
		}
		acknowledgement, err := call.Exec(t.Context())
		if err != nil || !acknowledgement.IsPending || acknowledgement.Output != "backgrounded as bash-1; end your turn to wait" {
			t.Errorf("got acknowledgement %+v, %v", acknowledgement, err)
		}
		if acknowledgement.Task != "bash-1" {
			t.Errorf("the acknowledgement ran as task %q, want the task it names", acknowledgement.Task)
		}
		close(release)
		synctest.Wait()
		conclusions := manager.Drain()
		if len(conclusions) != 1 || conclusions[0].Result.Output != "done" || runs != 1 {
			t.Errorf("got %v conclusions after %d executions", conclusions, runs)
		}
	})
}

func TestAnAlwaysBackgroundToolStartsEveryCallInTheBackground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		release := make(chan struct{})
		runs := 0
		subject := async.WrapTool(heldToolWith(release, &runs, tool.Builder[arguments].StartsInBackground), manager, async.Options{})
		if subject.GetSchema().Find("background") != nil || subject.GetSchema().Find("task_name") == nil {
			t.Errorf("got schema %+v, want task_name without background", subject.GetSchema())
		}
		if description := subject.GetDescription(); !strings.Contains(description, "Every call runs in the background.") || strings.Contains(description, "background=true") {
			t.Errorf("got description %q", description)
		}
		frozenSchema := append(subject.GetSchema(), tool.DeclareBoolean("background", "start this call as a background task").MakeOptional())
		for _, launch := range []struct {
			schema    tool.Schema
			arguments string
		}{
			{subject.GetSchema(), `{"command":"sleep"}`},
			{frozenSchema, `{"command":"sleep","background":false}`},
		} {
			call, err := tool.ParseUnder(subject, launch.schema, launch.arguments)
			if err != nil {
				t.Fatal(err)
			}
			if acknowledgement, err := call.Exec(t.Context()); err != nil || !acknowledgement.IsPending {
				t.Errorf("%s got acknowledgement %+v, %v", launch.arguments, acknowledgement, err)
			}
		}
		close(release)
		synctest.Wait()
		if conclusions := manager.Drain(); len(conclusions) != 2 || runs != 2 {
			t.Errorf("got %v conclusions after %d executions", conclusions, runs)
		}
	})
}

func TestAnAlwaysBackgroundToolRunsInTheForegroundWhenTasksAreUnavailable(t *testing.T) {
	release := make(chan struct{})
	close(release)
	runs := 0
	subject := async.WrapTool(heldToolWith(release, &runs, tool.Builder[arguments].StartsInBackground), nil, async.Options{
		BackgroundUnavailable: "background calls are unavailable in print mode",
	})
	if subject.GetSchema().Find("task_name") != nil {
		t.Errorf("got schema %+v, want no task options", subject.GetSchema())
	}
	call, err := subject.Parse(`{"command":"true"}`)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := call.Exec(t.Context()); err != nil || result.IsPending || result.Output != "done" || runs != 1 {
		t.Errorf("got %+v, %v after %d executions", result, err, runs)
	}
}

func TestFrozenOldSchemaKeepsItsForegroundCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		release := make(chan struct{})
		close(release)
		runs := 0
		subject := async.WrapTool(heldTool(release, &runs), manager, async.Options{})
		oldSchema := tool.Schema{tool.DeclareString("command", "shell command")}
		call, err := tool.ParseUnder(subject, oldSchema, `{"command":"true"}`)
		if err != nil {
			t.Fatal(err)
		}
		result, err := call.Exec(t.Context())
		if err != nil || result.IsPending || result.Output != "done" {
			t.Errorf("old call returned %+v, %v", result, err)
		}
		if len(manager.List()) != 0 {
			t.Error("frozen old call unexpectedly became a task")
		}
	})
}

func TestRespawnRequiresBackgroundAtParseTime(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	var runs int
	subject := async.WrapTool(heldTool(nil, &runs), manager, async.Options{})
	if _, err := subject.Parse(`{"command":"true","respawn":true}`); err == nil {
		t.Error("respawned a foreground call")
	}
}

func TestAResumedAsyncToolParsesAgainstItsFrozenSchema(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		completed := make(chan struct{})
		subject := tool.Implement(
			tool.Definition{
				Name:        "weather",
				Description: "get weather",
				Schema: tool.Schema{
					tool.DeclareString("city", "city name"),
					tool.DeclareString("country", "country name"),
				},
			},
			func(args struct{ City, Country string }) tool.CallRendering {
				return tool.CallRendering{Subject: args.City}
			},
		).RunPlain(func(context.Context, struct{ City, Country string }) (string, error) {
			close(completed)
			return "clear", nil
		})
		wrapped := async.WrapTool(subject, manager, async.Options{})
		frozen := tool.Schema{tool.DeclareString("city", "city name"), tool.DeclareBoolean("background", "start in background").MakeOptional()}
		call, err := tool.ParseUnder(wrapped, frozen, `{"city":"Bath","background":true}`)
		if err != nil {
			t.Fatal(err)
		}
		result, err := call.Exec(t.Context())
		if err != nil || !result.IsPending {
			t.Errorf("frozen tool call failed: %+v, %v", result, err)
		}
		<-completed
	})
}

func TestAnAsyncToolResumedHeadlessStillRunsAnOldForegroundCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		close(release)
		runs := 0
		wrapped := async.WrapTool(heldTool(release, &runs), nil, async.Options{BackgroundUnavailable: "background calls are unavailable in print mode"})
		frozen := tool.Schema{tool.DeclareString("command", "shell command"), tool.DeclareBoolean("background", "start in background").MakeOptional()}
		for index, arguments := range []string{`{"command":"true"}`, `{"command":"true","background":false}`} {
			call, err := tool.ParseUnder(wrapped, frozen, arguments)
			if err != nil {
				t.Fatalf("case %d: %v", index, err)
			}
			result, err := call.Exec(t.Context())
			if err != nil || result.Output != "done" || runs != index+1 {
				t.Errorf("case %d: headless foreground returned %+v, %v after %d runs", index, result, err, runs)
			}
		}
	})
}

func TestTheSupervisorStoresOnlyTruncatedToolOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		output := strings.Repeat("x", 2048)
		subject := tool.Implement(
			tool.Definition{Name: "weather", Schema: tool.Schema{}},
			func(struct{}) tool.CallRendering { return tool.CallRendering{} },
		).RunPlain(func(context.Context, struct{}) (string, error) {
			return output, nil
		})
		bounded := truncate.WrapTool(subject, truncate.NewLimit(512), nil)
		call, err := async.WrapTool(bounded, manager, async.Options{}).Parse(`{"background":true}`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := call.Exec(t.Context()); err != nil {
			t.Fatal(err)
		}
		over, release, err := manager.Hold("weather-1")
		if err != nil {
			t.Fatal(err)
		}
		<-over
		release()
		snapshot, err := manager.GetOutput("weather-1")
		if err != nil || len(snapshot.Output) >= len(output) || !strings.Contains(snapshot.Output, "truncated") {
			t.Errorf("the saved output was not bounded: %d bytes, %v", len(snapshot.Output), err)
		}
	})
}

func TestAQueuedBackgroundReceiptDoesNotClaimTheTaskIsRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		started := make(chan struct{}, tasks.DefaultMaximumRunning)
		for index := range tasks.DefaultMaximumRunning {
			_, err := manager.Start(t.Context(), fmt.Sprintf("hold-%d", index), "bash", true, false,
				func(ctx context.Context) (tool.ToolCallResult, error) {
					started <- struct{}{}
					<-ctx.Done()
					return tool.ToolCallResult{}, ctx.Err()
				}, nil)
			if err != nil {
				t.Fatal(err)
			}
		}
		for range tasks.DefaultMaximumRunning {
			<-started
		}
		call, err := async.WrapTool(heldTool(nil, new(int)), manager, async.Options{}).Parse(`{"command":"later","background":true}`)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := call.Exec(t.Context())
		if err != nil || receipt.Output != "backgrounded as bash-1; end your turn to wait" || strings.Contains(receipt.Output, "is running") {
			t.Errorf("queued call claimed to run: %+v, %v", receipt, err)
		}
		if snapshot, err := manager.GetStatus("bash-1"); err != nil || snapshot.State != tasks.Queued {
			t.Errorf("task was not queued: %+v, %v", snapshot, err)
		}
	})
}

func TestFrozenBackgroundRequestNamesWhyTaskControlsAreUnavailable(t *testing.T) {
	wrapped := async.WrapTool(heldTool(nil, new(int)), nil, async.Options{
		BackgroundUnavailable: "background tasks require the task tool, which is disabled",
	})
	frozen := tool.Schema{tool.DeclareString("command", "shell command"), tool.DeclareBoolean("background", "start in background").MakeOptional()}
	_, err := tool.ParseUnder(wrapped, frozen, `{"command":"true","background":true}`)
	if err == nil || !strings.Contains(err.Error(), "task tool") || strings.Contains(err.Error(), "print mode") {
		t.Errorf("unavailable task controls reported %v", err)
	}
}

func TestANamedCallKeepsItsNameOnceItFinishesWithoutReporting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		release := make(chan struct{})
		close(release)
		runs := 0
		subject := async.WrapTool(heldTool(release, &runs), manager, async.Options{})
		call, err := subject.Parse(`{"command":"quick command","task_name":"build"}`)
		if err != nil {
			t.Fatal(err)
		}
		result, err := call.Exec(t.Context())
		if err != nil || result.IsPending || result.Task != "build" || result.Output != "done" || runs != 1 {
			t.Errorf("foreground call returned %+v, %v after %d runs", result, err, runs)
		}
		if snapshot, err := manager.GetStatus("build"); err != nil || snapshot.State != tasks.Done {
			t.Errorf("the finished call left %+v, %v, want the done task under its name", snapshot, err)
		}
		if conclusions := manager.Drain(); len(conclusions) != 0 {
			t.Errorf("reported %+v, want the caller told alone", conclusions)
		}
	})
}

func TestACallThatFailsStillNamesTheTaskItRanAs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		failingTool := tool.Implement(
			tool.Definition{Name: "bash", Description: "run a command", Schema: tool.Schema{tool.DeclareString("command", "shell command")}},
			func(args arguments) tool.CallRendering { return tool.CallRendering{Subject: args.Command} },
		).RunPlain(func(context.Context, arguments) (string, error) {
			return "exit(1)", errors.New("the command failed")
		})
		call, err := async.WrapTool(failingTool, manager, async.Options{}).Parse(`{"command":"false","task_name":"build"}`)
		if err != nil {
			t.Fatal(err)
		}
		result, err := call.Exec(t.Context())
		if err == nil || result.Task != "build" || result.Output != "exit(1)" {
			t.Errorf("the failed call returned %+v, %v, want its output and the task it ran as", result, err)
		}
	})
}

func TestANamedLaunchTellsTheModelItsRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		release := make(chan struct{})
		close(release)
		runs := 0
		subject := async.WrapTool(heldTool(release, &runs), manager, async.Options{})
		async.Bind(subject, subject.GetSchema())
		want := []tool.ToolCallResult{
			{Output: "backgrounded as docs; end your turn to wait"},
			{Output: "backgrounded as docs (run 2); end your turn to wait", Run: 2},
		}
		for _, expected := range want {
			call, err := subject.Parse(`{"command":"serve docs","background":true,"task_name":"docs"}`)
			if err != nil {
				t.Fatal(err)
			}
			receipt, err := call.Exec(t.Context())
			if err != nil || receipt.Output != expected.Output || receipt.Run != expected.Run {
				t.Errorf("named launch returned %+v, %v; want %+v", receipt, err, expected)
			}
			synctest.Wait()
		}
	})
}

func TestANamedForegroundCallHandsOffAfterTheForegroundLimitWithoutRestarting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		release := make(chan struct{})
		runs := 0
		subject := async.WrapTool(heldTool(release, &runs), manager, async.Options{})
		call, err := subject.Parse(`{"command":"slow command","task_name":"build"}`)
		if err != nil {
			t.Fatal(err)
		}
		startedAt := time.Now()
		receipt, err := call.Exec(t.Context())
		if elapsed := time.Since(startedAt); elapsed != tasks.ForegroundLimit {
			t.Errorf("handoff took %s, want %s", elapsed, tasks.ForegroundLimit)
		}
		if err != nil || !receipt.IsPending || receipt.Output != "backgrounded as build; end your turn to wait" {
			t.Errorf("automatic handoff returned %+v, %v", receipt, err)
		}
		close(release)
		synctest.Wait()
		conclusions := manager.Drain()
		if runs != 1 || len(conclusions) != 1 || conclusions[0].Snapshot.ID != "build" || conclusions[0].Result.Output != "done" {
			t.Errorf("handoff restarted or lost the named call: %d runs, %+v", runs, conclusions)
		}
	})
}

func TestNamedBackgroundLaunchesPublishTheirPortOnceStarted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		runs := 0
		release := make(chan struct{})
		close(release)
		publications := 0
		settings := async.Options{PublishPort: func(_ context.Context, port uint16, name string) (string, error) {
			if port != 8000 || name != "docs" || runs != publications+1 {
				t.Errorf("publication did not follow the start: port=%d name=%q runs=%d publications=%d", port, name, runs, publications)
			}
			publications++
			return "Use http://127.1.2.3:8000 for the user", nil
		}}
		subject := async.WrapTool(heldTool(release, &runs), manager, settings)
		async.Bind(subject, subject.GetSchema())
		call, err := subject.Parse(`{"command":"serve docs","background":true,"task_name":"docs","forward_port":8000}`)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := call.Exec(t.Context())
		if err != nil || !strings.Contains(receipt.Output, "backgrounded as docs; end your turn to wait") || !strings.Contains(receipt.Output, "http://127.1.2.3:8000") {
			t.Errorf("named server receipt is %+v, %v", receipt, err)
		}
		synctest.Wait()
		if _, err := manager.Restart(t.Context(), "docs"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if runs != 2 || publications != 2 {
			t.Errorf("restart lost its command or port: %d runs, %d publications", runs, publications)
		}
	})
}

func TestAPortPublicationFailureEndsTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		runs := 0
		subject := async.WrapTool(heldTool(nil, &runs), manager, async.Options{
			PublishPort: func(context.Context, uint16, string) (string, error) { return "", errors.New("port unavailable") },
		})
		call, err := subject.Parse(`{"command":"serve docs","background":true,"forward_port":8000}`)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := call.Exec(t.Context())
		if err != nil || !strings.Contains(receipt.Output, "port 8000 not forwarded (task ended") {
			t.Errorf("port refusal returned %+v, %v", receipt, err)
		}
		synctest.Wait()
		conclusions := manager.Drain()
		if runs != 1 || len(conclusions) != 1 || conclusions[0].Snapshot.State != tasks.Failed ||
			!strings.Contains(conclusions[0].Snapshot.Failure, "port 8000 could not be forwarded: port unavailable") {
			t.Errorf("failed publication left %d executions and %+v", runs, conclusions)
		}
	})
}

func TestACallRefusedBeforeItStartsPublishesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		refused := tool.Implement(
			tool.Definition{Name: "bash", Description: "run a command", Schema: tool.Schema{tool.DeclareString("command", "shell command")}},
			func(args arguments) tool.CallRendering { return tool.CallRendering{Subject: args.Command} },
		).RunPlain(func(context.Context, arguments) (string, error) {
			return "", errors.New("access refused")
		})
		publications := 0
		subject := async.WrapTool(refused, manager, async.Options{
			PublishPort: func(context.Context, uint16, string) (string, error) {
				publications++
				return "published", nil
			},
		})
		call, err := subject.Parse(`{"command":"serve docs","background":true,"forward_port":8000}`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := call.Exec(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if publications != 0 {
			t.Errorf("a refused call published its port %d times", publications)
		}
	})
}

func TestARevokedPortIsNotPublishedAgainOnRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		runs := 0
		release := make(chan struct{})
		close(release)
		publications := 0
		subject := async.WrapTool(heldTool(release, &runs), manager, async.Options{
			PublishPort: func(context.Context, uint16, string) (string, error) {
				publications++
				return "published", nil
			},
		})
		async.Bind(subject, subject.GetSchema())
		call, err := subject.Parse(`{"command":"serve docs","background":true,"task_name":"docs","forward_port":8000}`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := call.Exec(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if !manager.ForgetPort("docs", 8000) {
			t.Fatal("the task did not hold the revoked port")
		}
		if _, err := manager.Restart(t.Context(), "docs"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		snapshot, err := manager.GetStatus("docs")
		if err != nil {
			t.Fatal(err)
		}
		if runs != 2 || publications != 1 || snapshot.Invocation.ForwardPort != 0 {
			t.Errorf("restart after revocation: %d runs, %d publications, %+v", runs, publications, snapshot.Invocation)
		}
	})
}

func TestTaskLaunchOptionsAreValidated(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	subject := async.WrapTool(heldTool(nil, new(int)), manager, async.Options{
		PublishPort: func(context.Context, uint16, string) (string, error) { return "forwarded", nil },
	})
	nameParameter := subject.GetSchema().Find("task_name")
	if nameParameter == nil || !strings.Contains(nameParameter.Description, "use a single word") || !strings.Contains(nameParameter.Description, tasks.GetNamePattern()) {
		t.Errorf("task_name description does not mandate its shape: %+v", nameParameter)
	}
	for _, arguments := range []string{
		`{"command":"true","forward_port":8000}`,
		`{"command":"true","task_name":"two words"}`,
		`{"command":"true","background":true,"forward_port":65536}`,
		`{"command":"true","background":true,"forward_port":-1}`,
	} {
		if _, err := subject.Parse(arguments); err == nil {
			t.Errorf("invalid launch options were accepted: %s", arguments)
		}
	}
}

func TestAnInvalidAsyncOptionDoesNotHideTheCallRendering(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	subject := async.WrapTool(heldTool(nil, new(int)), manager, async.Options{
		PublishPort: func(context.Context, uint16, string) (string, error) { return "forwarded", nil },
	})
	for _, arguments := range []string{
		`{"command":"serve docs","background":true,"task_name":"http-server","forward_port":8000}`,
		`{"command":"serve docs","background":"yes"}`,
		`{"command":"serve docs","background":true,"task_name":7}`,
		`{"command":"serve docs","background":true,"forward_port":"8000"}`,
		`{"command":"serve docs","background":true,"respawn":"yes"}`,
	} {
		if _, err := subject.Parse(arguments); err == nil {
			t.Errorf("accepted invalid async options: %s", arguments)
		}
		rendering, isRendered := subject.Render(arguments)
		if !isRendered || rendering.Subject != "serve docs" {
			t.Errorf("%s got rendered=%t and rendering %+v", arguments, isRendered, rendering)
		}
	}
}

func TestTheDescriptionStaysTrueWhenTheForegroundLimitChanges(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	subject := async.WrapTool(heldTool(nil, new(int)), manager, async.Options{})
	description := subject.GetDescription()
	for _, limit := range []time.Duration{time.Second, 2 * time.Minute, 90 * time.Second} {
		manager.SetForegroundLimit(limit)
		if got := subject.GetDescription(); got != description || !strings.Contains(got, "after the configured foreground limit continues in the background") || !strings.Contains(got, "A task runs until it exits or you stop it") {
			t.Errorf("got description %q after changing the foreground limit to %s", got, limit)
		}
	}
}

func TestAnExplicitToolLimitIsTheTaskLimitTheModelIsTold(t *testing.T) {
	for _, test := range []struct {
		name  string
		limit time.Duration
		want  string
	}{
		{"none", 0, "A task runs until it exits or you stop it"},
		{"ten minutes", 10 * time.Minute, "A task stops after 10 active minutes"},
		{"forty-five minutes", 45 * time.Minute, "A task stops after 45 active minutes"},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager := tasks.New(t.Context())
			defer manager.Close()
			description := async.WrapTool(heldTool(nil, new(int)), manager, async.Options{RunLimit: test.limit}).GetDescription()
			if !strings.Contains(description, test.want) {
				t.Errorf("got description %q, want it to say %q", description, test.want)
			}
		})
	}
}

func TestABackgroundCallRunsUnderTheLongerToolLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		release := make(chan struct{})
		subject := async.WrapTool(heldTool(release, new(int)), manager, async.Options{RunLimit: 45 * time.Minute})
		call, err := subject.Parse(`{"command":"sleep","background":true,"task_name":"long"}`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := call.Exec(t.Context()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(40 * time.Minute)
		synctest.Wait()
		for _, snapshot := range manager.List() {
			if snapshot.ID == "long" && snapshot.State != tasks.Running {
				t.Errorf("the call was %s after 40 minutes, want it running under its 45-minute limit", snapshot.State)
			}
		}
		close(release)
		synctest.Wait()
	})
}

func TestAScheduledCallTakesAtMostItsTaskRunLimit(t *testing.T) {
	manager := tasks.New(t.Context())
	defer manager.Close()
	subject := tool.Implement(
		tool.Definition{Name: "build", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering { return tool.CallRendering{} },
	).
		TakesAtMost(func(struct{}) time.Duration { return 30 * time.Second }).
		RunPlain(func(context.Context, struct{}) (string, error) { return "", nil })

	tests := map[string]struct {
		subject tool.Tool
		want    time.Duration
	}{
		"scheduled without a run limit": {subject: async.WrapTool(subject, manager, async.Options{}), want: 0},
		"scheduled with a run limit":    {subject: async.WrapTool(subject, manager, async.Options{RunLimit: time.Hour}), want: time.Hour},
		"without background calls":      {subject: async.WrapTool(subject, nil, async.Options{BackgroundUnavailable: "background calls are unavailable in print mode"}), want: 30 * time.Second},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			call, err := test.subject.Parse(`{}`)
			if err != nil {
				t.Fatal(err)
			}
			if got := call.GetTimeLimit(); got != test.want {
				t.Errorf("got time limit %s, want %s", got, test.want)
			}
		})
	}
}

func TestEveryCallTakesTheNextNumberButOnlyDetachedCallsReport(t *testing.T) {
	for _, isBackground := range []bool{false, true} {
		t.Run(fmt.Sprintf("background=%t", isBackground), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				manager := tasks.New(t.Context())
				defer manager.Close()
				quickRelease := make(chan struct{})
				close(quickRelease)
				quickRuns := 0
				quick := async.WrapTool(heldTool(quickRelease, &quickRuns), manager, async.Options{})
				for number := range 216 {
					call, err := quick.Parse(`{"command":"quick"}`)
					if err != nil {
						t.Fatal(err)
					}
					result, err := call.Exec(t.Context())
					if err != nil || result.IsPending || result.Output != "done" || result.Task != fmt.Sprintf("bash-%d", number+1) {
						t.Fatalf("foreground result: %+v, %v", result, err)
					}
				}
				release := make(chan struct{})
				runs := 0
				slow := async.WrapTool(heldTool(release, &runs), manager, async.Options{})
				for number := 1; number <= 2; number++ {
					call, err := slow.Parse(fmt.Sprintf(`{"command":"slow","background":%t}`, isBackground))
					if err != nil {
						t.Fatal(err)
					}
					receipt, err := call.Exec(t.Context())
					want := fmt.Sprintf("backgrounded as %s; end your turn to wait", fmt.Sprintf("bash-%d", 216+number))
					if err != nil || !receipt.IsPending || receipt.Output != want || receipt.Task != fmt.Sprintf("bash-%d", 216+number) {
						t.Fatalf("background receipt: %+v, %v; want %s", receipt, err, want)
					}
					synctest.Wait()
				}
				close(release)
				synctest.Wait()
				conclusions := manager.Drain()
				if len(conclusions) != 2 || runs != 2 || quickRuns != 216 {
					t.Fatalf("got %d conclusions, %d slow runs, %d quick runs", len(conclusions), runs, quickRuns)
				}
				for _, conclusion := range conclusions {
					if conclusion.Snapshot.ID != "bash-217" && conclusion.Snapshot.ID != "bash-218" {
						t.Errorf("completion has a different name: %+v", conclusion)
					}
				}
			})
		})
	}
}
