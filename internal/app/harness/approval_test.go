package harness

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/experimental"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/painter"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/sim"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/provider/codex"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/task"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

func allowApprovalOnce(chat *App) {
	chat.question.cursor = onceApprovalIndex
	chat.answerQuestion(key.Key{Code: key.Enter})
}

func TestGoldenApprovalsDrawCallerDefinedLifetimes(t *testing.T) {
	passes := map[string]func() string{}
	ansiPasses := map[string]func() string{}
	for _, columns := range []int{30, replayColumns} {
		for index, option := range fetchApproval.question("").Options {
			name := fmt.Sprintf("%d columns with choice %q", columns, option.Label)
			ansiPasses[name] = func() string {
				var stream string
				synctest.Test(t, func(t *testing.T) {
					var screenOutput strings.Builder
					chat := slashCommandFixture(t, caps.Read)
					chat.inputLine = edit.NewInput(nil)
					chat.screen = output.NewTerminalOfSize(&screenOutput, columns, replayLines)
					broker := question.NewBroker()
					t.Cleanup(broker.Open())
					chat.question.broker = broker
					result := make(chan error, 1)
					go func() {
						result <- fetchApproval.ask(t.Context(), broker, permission.Setting{Rule: permission.Ask}, "https://example.com")
					}()
					synctest.Wait()
					chat.onQuestionChange()
					chat.answerQuestion(key.Key{Code: key.Left})
					for range index {
						chat.answerQuestion(key.Key{Code: key.Right})
					}
					chat.show(chat.inputLine)
					stream = screenOutput.String()
					chat.answerQuestion(key.Key{Code: key.Enter})
					err := <-result
					if (err != nil) != (index == denyApprovalIndex) {
						t.Fatalf("choice %d returned %v", index, err)
					}
				})
				return stream
			}
			passes[name] = func() string {
				return strings.Join(playScreenOfSize(t, ansiPasses[name](), columns, replayLines).text(), "\n")
			}
		}
	}
	compareWithGolden(t, "timed-approvals", ".screen", passes)
	compareWithGolden(t, "timed-approvals", ".ansi", ansiPasses)
}

func TestAnInteractiveTimedApprovalCoversOnlyTheSameCustomTool(t *testing.T) {
	const pressEnd = "\x1b[F"
	rig, endpoint := newEndpointRig(t, sim.New(&sim.Scenario{
		Model: "fake",
		Turns: []sim.Turn{
			{Calls: []sim.Call{{Name: "weather", Arguments: `{"city":"London"}`}}},
			{Calls: []sim.Call{{Name: "weather", Arguments: `{"city":"York"}`}}},
			{Calls: []sim.Call{{Name: "forecast", Arguments: `{"city":"Bath"}`}}},
			{Say: "Timed approvals finished."},
			{Calls: []sim.Call{{Name: "weather", Arguments: `{"city":"Leeds"}`}}},
			{Calls: []sim.Call{{Name: "weather", Arguments: `{"city":"Derby"}`}}},
			{Say: "Session approvals finished."},
			{Calls: []sim.Call{{Name: "weather", Arguments: `{"city":"Exeter"}`}}},
			{Calls: []sim.Call{{Name: "weather", Arguments: `{"city":"Truro"}`}}},
			{Say: "Revocation finished."},
		},
	}))
	script := declaredToolScript(t)
	var configuration strings.Builder
	for _, name := range []string{"weather", "forecast"} {
		fmt.Fprintf(&configuration, `[tool.%s]
description = "report the weather"
command = ["%s"]
permission = "ask"
group = "a"
parameters = [{ name = "city", kind = "string", description = "the city" }]
`, name, script)
	}
	writeRigConfig(t, rig, configuration.String())
	session := rig.start("--yolo", "-m", "opencode-go/fake", "-c", "a", "check the weather twice, then the forecast")
	session.waitForDrawn(fmt.Sprintf(tr.CustomToolQuestion, "weather"), 1)
	session.typeText("\t")
	session.waitForShown("[" + tr.AllowForMinutesOption + "]")
	session.typeText(pressEnter)
	session.waitForDrawn(fmt.Sprintf(tr.CustomToolQuestion, "forecast"), 1)
	session.typeText(pressLeft)
	session.waitForShown("[" + tr.DenyOption + "]")
	session.typeText(pressEnter)
	session.waitFor("Timed approvals finished.")
	session.typeText("/grants" + pressEnter + pressEnd)
	session.waitFor(tr.ApprovedHeading)
	session.requireShown("tool:weather")
	session.typeAndSettle(pressEscape)
	session.typeAndSettle("/revoke ")
	session.requireShown("tool:weather")
	session.typeText("tool:weather" + pressEnter)
	session.waitFor("Revoked the approval for tool:weather.")
	session.typeAndSettle(pressEscape)
	questionCount := session.Count(fmt.Sprintf(tr.CustomToolQuestion, "weather"))
	session.typeText("check again" + pressEnter)
	session.waitForDrawn(fmt.Sprintf(tr.CustomToolQuestion, "weather"), questionCount+1)
	session.typeText("\t\t")
	session.waitForShown("[" + tr.AllowForSessionOption + "]")
	session.typeText(pressEnter)
	session.waitFor("Session approvals finished.")
	session.typeText("/grants" + pressEnter + pressEnd)
	session.waitFor("until you quit")
	session.typeAndSettle(pressEscape)
	forgetCount := session.Count("Revoked the approval for tool:weather.")
	session.typeText("/revoke tool:weather" + pressEnter)
	session.waitForCount("Revoked the approval for tool:weather.", forgetCount+1)
	session.typeAndSettle(pressEscape)
	questionCount = session.Count(fmt.Sprintf(tr.CustomToolQuestion, "weather"))
	session.typeText("check after revocation" + pressEnter)
	session.waitForDrawn(fmt.Sprintf(tr.CustomToolQuestion, "weather"), questionCount+1)
	session.waitForShown("[" + tr.AllowOnceOption + "]")
	questionCount = session.Count(fmt.Sprintf(tr.CustomToolQuestion, "weather"))
	session.typeText(pressEnter)
	session.waitForDrawn(fmt.Sprintf(tr.CustomToolQuestion, "weather"), questionCount+1)
	session.waitForShown("Truro")
	session.typeText(pressLeft)
	session.waitForShown("[" + tr.DenyOption + "]")
	session.typeText(pressEnter)
	session.waitFor("Revocation finished.")
	session.quit()
	var results []string
	for _, request := range endpoint.Requests() {
		for _, entry := range request.Input {
			if entry.Type == sim.CallOutput {
				results = append(results, entry.Output)
			}
		}
	}
	joined := strings.Join(results, "\n")
	for _, expected := range []string{"forecast for --city London", "forecast for --city York", deniedApproval, "forecast for --city Leeds", "forecast for --city Derby", "forecast for --city Exeter"} {
		if !strings.Contains(joined, expected) {
			t.Errorf("missing %q in results: %s", expected, joined)
		}
	}
}

func TestQuestionUsesOnlyTheOptionsAndLifetimesItsCallerSupplies(t *testing.T) {
	for _, option := range []question.Option{
		{Key: 'm', Label: "Markdown", RememberFor: 30 * time.Second},
		{Key: 'm', Label: "Markdown", RememberForSession: true},
	} {
		synctest.Test(t, func(t *testing.T) {
			broker := question.NewBroker()
			t.Cleanup(broker.Open())
			options := []question.Option{{Key: 'p', Label: "Plain"}, option}
			answers := make(chan int, 1)
			go func() {
				index, _ := broker.Ask(t.Context(), question.Question{Key: "format", Label: "Choose a format", Options: options})
				answers <- index
			}()
			synctest.Wait()
			chat := &App{question: questionState{broker: broker}}
			chat.onQuestionChange()
			if !slices.Equal(chat.question.request.Question.Options, options) {
				t.Fatal("the interface changed the caller's options")
			}
			at := time.Now()
			chat.answerQuestion(key.Key{Code: key.Rune, Value: 'm'})
			if index := <-answers; index != 1 {
				t.Fatalf("got original option %d, want Markdown", index)
			}
			memory := broker.RememberedAnswers()
			if len(memory) != 1 || memory[0].Option != option {
				t.Fatalf("remembered the wrong option: %+v", memory)
			}
			if option.RememberForSession && !memory[0].ExpiresAt.IsZero() || option.RememberFor > 0 && !memory[0].ExpiresAt.Equal(at.Add(option.RememberFor)) {
				t.Fatalf("the interface changed the caller's lifetime: %+v", memory)
			}
		})
	}
}

func TestApprovalChoicesHaveNoEditorOrLetterShortcuts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := question.NewBroker()
		t.Cleanup(broker.Open())
		result := make(chan error, 1)
		go func() {
			result <- fetchApproval.ask(t.Context(), broker, permission.Setting{Rule: permission.Ask}, "https://example.com")
		}()
		synctest.Wait()
		chat := &App{question: questionState{broker: broker}}
		chat.onQuestionChange()
		want := []question.Option{
			{Label: tr.DenyOption},
			{Label: tr.AllowOnceOption},
			{Label: tr.AllowForMinutesOption, RememberFor: 5 * time.Minute},
			{Label: tr.AllowForSessionOption, RememberForSession: true},
		}
		if chat.question.cursor != onceApprovalIndex || !slices.Equal(broker.Current().Question.Options, want) {
			t.Fatalf("unexpected default or options: %+v", broker.Current().Question)
		}
		chat.answerQuestion(key.Key{Code: key.Right})
		for _, letter := range "tsyn15" {
			chat.answerQuestion(key.Key{Code: key.Rune, Value: letter})
			if chat.question.cursor != timedApprovalIndex || broker.Current() == nil {
				t.Fatalf("%q changed or answered the question", letter)
			}
		}
		at := time.Now()
		chat.answerQuestion(key.Key{Code: key.Enter})
		if err := <-result; err != nil {
			t.Fatal(err)
		}
		memory := broker.RememberedAnswers()
		if len(memory) != 1 || !memory[0].ExpiresAt.Equal(at.Add(5*time.Minute)) {
			t.Fatalf("typing changed the declared five-minute lifetime: %+v", memory)
		}
	})
}

func TestApprovalKindsUseConsistentRevocationKeys(t *testing.T) {
	for _, test := range []struct {
		approval approval
		key      string
	}{
		{approval: fetchApproval, key: "tool:fetch"},
		{approval: lookupApproval, key: "tool:lookup"},
		{approval: customToolApproval("commit"), key: "tool:commit"},
		{approval: hostNetworkApproval, key: "network:host"},
	} {
		t.Run(test.key, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				broker := question.NewBroker()
				t.Cleanup(broker.Open())
				result := make(chan error, 1)
				go func() {
					result <- test.approval.ask(t.Context(), broker, permission.Setting{Rule: permission.Ask}, "subject")
				}()
				synctest.Wait()
				request := broker.Current()
				if request.Question.Key != test.key {
					t.Fatalf("got key %q, want %q", request.Question.Key, test.key)
				}
				request.Choose(sessionApprovalIndex)
				if err := <-result; err != nil {
					t.Fatal(err)
				}
				if memory := broker.RememberedAnswers(); len(memory) != 1 || memory[0].Key != test.key {
					t.Fatalf("remembered a different key: %+v", memory)
				}
			})
		})
	}
}

type backgroundApprovalCase struct {
	label         string
	wait          time.Duration
	rule          permission.Rule
	isRemembered  bool
	isUnavailable bool
	answer        func(*question.Request)
}

func TestGoldenBackgroundApprovalSeparatesRuntimeFromTheWait(t *testing.T) {
	const longWait = 44 * time.Second
	approve := func(request *question.Request) { request.Choose(onceApprovalIndex) }
	passes := map[string]func() string{}
	for _, test := range []backgroundApprovalCase{
		{label: "allowed by policy", rule: permission.Allow},
		{label: "allowed by remembered approval", isRemembered: true},
		{label: "approved immediately", answer: approve},
		{label: "approved after waiting", wait: longWait, answer: approve},
		{label: "denied", wait: longWait, answer: func(request *question.Request) { request.Choose(denyApprovalIndex) }},
		{label: "cancelled", wait: longWait, answer: (*question.Request).Cancel},
		{label: "expired", wait: longWait},
		{label: "approval unavailable", isUnavailable: true},
	} {
		passes[test.label] = func() string {
			var drawn string
			synctest.Test(t, func(t *testing.T) { drawn = drawBackgroundApproval(t, test) })
			return drawn
		}
	}
	compareWithGolden(t, "background-approval", ".txt", passes)
}

func drawBackgroundApproval(t *testing.T, test backgroundApprovalCase) string {
	t.Helper()
	broker := question.NewBroker()
	if !test.isUnavailable {
		t.Cleanup(broker.Open())
	}
	if test.isRemembered {
		rememberBackgroundApproval(t, broker)
	}
	manager := tasks.New(t.Context())
	defer manager.Close()
	setting := permission.Setting{Rule: test.rule}
	if test.answer == nil && test.wait > 0 {
		setting.Timeout = test.wait
	}
	const workTime = 800 * time.Millisecond
	_, err := manager.Start(t.Context(), "bash-1", "bash", true, false, func(ctx context.Context) (tool.ToolCallResult, error) {
		if err := approveHostNetwork(ctx, broker, setting, "true", "Checking background approval timing"); err != nil {
			return tool.ToolCallResult{}, err
		}
		time.Sleep(workTime)
		return tool.ToolCallResult{Output: "ok"}, nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	status, err := task.New(manager).Parse(`{"action":"status","name":"bash-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	readStatus := func() string {
		t.Helper()
		result, err := status.Exec(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return result.Output
	}
	synctest.Wait()
	request := broker.Current()
	if hasPrompt := test.answer != nil || test.wait > 0; (request != nil) != hasPrompt {
		t.Fatalf("approval prompt standing = %t, want %t", request != nil, hasPrompt)
	}
	var output strings.Builder
	fmt.Fprintf(&output, "Initial status: %s\n", readStatus())
	if request != nil {
		fmt.Fprintf(&output, "Prompt: %s\n", request.Question.Label)
		time.Sleep(test.wait)
		if test.answer != nil {
			test.answer(request)
		}
		synctest.Wait()
		fmt.Fprintf(&output, "After prompt: %s\n", readStatus())
	}
	time.Sleep(workTime)
	synctest.Wait()
	conclusions := manager.Drain()
	if len(conclusions) != 1 {
		t.Fatalf("got %d conclusions, want one", len(conclusions))
	}
	fmt.Fprintf(&output, "Settled status: %s\n\n", readStatus())
	output.WriteString(drawBackgroundApprovalNotice(t, taskrecord.EndedEvent(conclusions[0])))
	return output.String()
}

func rememberBackgroundApproval(t *testing.T, broker *question.Broker) {
	t.Helper()
	result := make(chan error, 1)
	go func() {
		result <- approveHostNetwork(t.Context(), broker, permission.Setting{Rule: permission.Ask}, "true", "Getting approval for later commands")
	}()
	synctest.Wait()
	request := broker.Current()
	if request == nil {
		t.Fatal("no prompt to remember")
	}
	request.Choose(sessionApprovalIndex)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func drawBackgroundApprovalNotice(t *testing.T, event agent.Event) string {
	t.Helper()
	var output strings.Builder
	drawn, areSaid := painter.DrawnNotices(event, painter.NoticeDrawing{
		Introductions: painter.NewIntroductions(),
		Toggles:       experimental.New(map[string]any{string(experimental.TaskOutputLines): int64(0)}),
	})
	if !areSaid || len(drawn) != 1 {
		t.Fatalf("drawn notices: %+v", drawn)
	}
	panel := painter.NewPendingMessages(drawn, false, link.Roots{})
	panel.MarkSent()
	output.WriteString("Terminal:\n")
	for _, row := range panel.Rows(replayColumns) {
		row = strings.TrimRight(style.Plain(row), " ")
		if row != "" {
			fmt.Fprintln(&output, row)
		}
	}
	transcript, isSaid := taskrecord.EndedNotice(event)
	if !isSaid {
		t.Fatal("no transcript notice")
	}
	pending := pendingNotices{}
	pending.add(event)
	notes := pending.modelNotes()
	fmt.Fprintf(&output, "\nTranscript:\n%s\n\nAnthropic:\n%s\n\nCodex:\n%s\n",
		transcript, agent.FormatNotes(agent.SystemReminders, notes), agent.FormatNotes(codex.Notes, notes))
	return output.String()
}

func TestSwitchingSessionsKeepsRememberedApprovalsAndModelHistorySeparate(t *testing.T) {
	for _, command := range []string{"/new", "/fork"} {
		t.Run(command, func(t *testing.T) {
			const oldMessage = "This message belongs to the old session."
			const firstDone = "The first session is complete."
			const nextDone = "The next session is complete."
			rig, endpoint := newEndpointRig(t, sim.New(&sim.Scenario{Model: "fake", Turns: []sim.Turn{
				{Calls: []sim.Call{{Name: "weather", Arguments: `{"city":"London"}`}}},
				{Calls: []sim.Call{{Name: "weather", Arguments: `{"city":"York"}`}}},
				{Say: firstDone},
				{Calls: []sim.Call{{Name: "weather", Arguments: `{"city":"Bath"}`}}},
				{Say: nextDone},
			}}))
			writeRigConfig(t, rig, fmt.Sprintf(`[tool.weather]
 description = "report the weather"
 command = ["%s"]
 permission = "ask"
 group = "a"
 parameters = [{ name = "city", kind = "string", description = "the city" }]
`, declaredToolScript(t)))
			session := rig.start("--yolo", "-c", "a", "-m", "opencode-go/fake", oldMessage)
			prompt := fmt.Sprintf(tr.CustomToolQuestion, "weather")
			session.waitForDrawn(prompt, 1)
			session.typeText("\t\t")
			session.waitForShown("[" + tr.AllowForSessionOption + "]")
			session.typeText(pressEnter)
			session.waitFor(firstDone)
			if got := session.Count(prompt); got != 1 {
				t.Fatalf("the remembered answer was not reused in the same session: %d prompts", got)
			}
			previousRequests := len(endpoint.Requests())
			session.typeText(command + " -m opencode-go/fake -c a -t weather" + pressEnter)
			session.waitForDrawn(readyBanner, 2)
			if command == "/new" {
				session.typeText("Check the next city." + pressEnter)
			}
			session.waitForDrawn(prompt, 2)
			session.waitForShown("[" + tr.AllowOnceOption + "]")
			session.typeText(pressEnter)
			session.waitFor(nextDone)
			session.quit()

			for _, request := range endpoint.Requests()[previousRequests:] {
				for _, item := range request.Input {
					if strings.Contains(item.Content, oldMessage) {
						t.Fatalf("the next provider conversation included an old message: %+v", item)
					}
				}
			}
		})
	}
}
