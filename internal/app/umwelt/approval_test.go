package umwelt

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/painter"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/sim"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/provider/codex"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/toolbox/task"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

const deniedApproval = "user denied it"

var localFetchQuestion = fmt.Sprintf(tr.DestinationQuestion, "127.0.0.1:80")

func fetchApproval(address string) approval.Prompt {
	return approval.ForFetch(address, "example.com", "443")
}

func lookupApproval(query string) approval.Prompt {
	return approval.ForLookup(query, "Finding the page that follows")
}

func standApproval(t *testing.T, chat *App, prompt approval.Prompt) <-chan error {
	t.Helper()

	broker := approval.NewBroker()
	t.Cleanup(broker.Open())
	chat.approvals.Broker = broker
	result := make(chan error, 1)
	go func() {
		result <- broker.Ask(t.Context(), permission.Setting{Rule: permission.Ask}, prompt)
	}()
	<-broker.GetChanges()
	chat.onApprovalChange()
	return result
}

func (self *App) stopClock() {
	at := time.Now()
	self.now = func() time.Time { return at }
}

func pressApproval(chat *App, keypress key.Key) {
	chat.approvals.Press(keypress)
	chat.onApprovalChange()
}

func allowApprovalOnce(chat *App) {
	pressApproval(chat, key.Key{Code: key.Enter})
}

func TestGoldenApprovalsDrawCallerDefinedLifetimes(t *testing.T) {
	passes := map[string]func() string{}
	ansiPasses := map[string]func() string{}
	for _, columns := range []int{30, replayColumns} {
		for index, choice := range []approval.Choice{approval.Deny, approval.Allow, approval.AllowForMinutes, approval.AllowForSession} {
			name := fmt.Sprintf("%d columns with choice %q", columns, choice)
			ansiPasses[name] = func() string {
				var stream string
				synctest.Test(t, func(t *testing.T) {
					var screenOutput strings.Builder
					chat := slashCommandFixture(t, caps.Read)
					chat.inputLine = edit.NewInput(nil)
					chat.screen = output.NewTerminalOfSize(&screenOutput, columns, replayLines)
					broker := approval.NewBroker()
					t.Cleanup(broker.Open())
					chat.approvals.Broker = broker
					result := make(chan error, 1)
					go func() {
						result <- broker.Ask(t.Context(), permission.Setting{Rule: permission.Ask}, fetchApproval("https://example.com"))
					}()
					synctest.Wait()
					chat.onApprovalChange()
					pressApproval(chat, key.Key{Code: key.Left})
					for range index {
						pressApproval(chat, key.Key{Code: key.Right})
					}
					chat.show(chat.inputLine)
					stream = screenOutput.String()
					pressApproval(chat, key.Key{Code: key.Enter})
					err := <-result
					if (err != nil) != (choice == approval.Deny) {
						t.Fatalf("choice %s returned %v", choice, err)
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

func TestGoldenToolApprovalsShowTheirFields(t *testing.T) {
	tab := key.Key{Code: key.Rune, Value: '\t'}
	backTab := key.Key{Code: key.Rune, Value: '\t', Mod: key.Shift}
	typeKeys := func(text string) []key.Key {
		var keys []key.Key
		for _, character := range text {
			keys = append(keys, key.Key{Code: key.Rune, Value: character})
		}
		return keys
	}
	commit := func(message string) approval.Prompt {
		return approval.ForTool("commit", "", protocol.Approval{
			Question: "Commit these files?",
			Text:     "main.go\ntool.go",
			Fields: []protocol.Field{
				{Name: "branch", Value: "main"},
				{Name: "message", Value: message, IsEditable: true},
				{Name: "trailer", IsEditable: true},
			},
		})
	}
	deploy := func(intent string) approval.Prompt {
		return approval.ForTool("deploy", intent, protocol.Approval{Fields: []protocol.Field{
			{Name: "environment", Value: "live"},
			{Name: "tag", Value: "release, stable"},
		}})
	}
	publish := approval.ForTool("publish", "Sharing the notes with everyone on the list", protocol.Approval{
		Question: "Publish these notes?",
		Text:     "notes.md",
		Fields:   []protocol.Field{{Name: "title", Value: "Release notes", IsEditable: true}},
	})
	tall := commit("Fix the build" + strings.Repeat("\nand one more line", 40))

	ansiPasses := map[string]func() string{}
	passes := map[string]func() string{}
	for _, columns := range []int{40, replayColumns} {
		for name, scene := range map[string]struct {
			prompt approval.Prompt
			keys   []key.Key
		}{
			"arguments that cannot be edited": {prompt: deploy("")},
			"arguments under an intent":       {prompt: deploy("Shipping the fix to every customer")},
			"a request under an intent":       {prompt: publish, keys: []key.Key{tab}},
			"nothing being edited":            {prompt: commit("Fix the build")},
			"a field being edited":            {prompt: commit("Fix the build"), keys: slices.Concat([]key.Key{tab}, typeKeys(" on arm64"))},
			"an empty field being edited":     {prompt: commit("Fix the build"), keys: []key.Key{backTab}},
			"a long line being edited":        {prompt: commit("Fix the build"), keys: slices.Concat([]key.Key{tab}, typeKeys(strings.Repeat(" and the next one", 6)))},
			"a new line being edited":         {prompt: commit("Fix the build"), keys: slices.Concat([]key.Key{tab, {Code: key.Enter, Mod: key.Shift}}, typeKeys("on arm64"))},
			"edits once they are finished":    {prompt: commit("Fix the build"), keys: slices.Concat([]key.Key{tab}, typeKeys(" on arm64"), []key.Key{{Code: key.Enter}, {Code: key.Enter}})},
			"a field taller than the screen":  {prompt: tall},
			"a tall field scrolled up":        {prompt: tall, keys: slices.Concat(repeatKey(key.Up, 20), repeatKey(key.Down, 5))},
			"control and wide characters":     {prompt: commit("\x1b[31mFix\tthe\x07 build\r\n日本語 👩‍👩‍👧 done")},
			"the end of a tall field":         {prompt: tall, keys: []key.Key{tab}},
			"the field below a tall one":      {prompt: tall, keys: []key.Key{tab, tab}},
			"the middle of a tall field":      {prompt: tall, keys: slices.Concat([]key.Key{tab}, repeatKey(key.Up, 20))},
		} {
			pass := fmt.Sprintf("%s, %d columns", name, columns)
			ansiPasses[pass] = func() string {
				var screenOutput strings.Builder
				chat := slashCommandFixture(t, caps.Read)
				chat.inputLine = edit.NewInput(nil)
				chat.screen = output.NewTerminalOfSize(&screenOutput, columns, replayLines)
				standApproval(t, chat, scene.prompt)
				chat.stopClock()
				chat.show(chat.inputLine)
				for _, keypress := range scene.keys {
					chat.onKey(chat.inputLine, nil, keypress)
				}
				return screenOutput.String()
			}
			passes[pass] = func() string {
				return strings.Join(playScreenOfSize(t, ansiPasses[pass](), columns, replayLines).text(), "\n")
			}
		}
	}
	for name, columns := range map[string]int{"wide": replayColumns, "narrow": 40} {
		pass := "a message beside a path, " + name
		ansiPasses[pass] = func() string { return drawCommitApproval(t, columns) }
		passes[pass] = func() string {
			return strings.Join(playScreenOfSize(t, ansiPasses[pass](), columns, replayLines).text(), "\n")
		}
	}
	compareWithGolden(t, "tool-approvals", ".screen", passes)
	compareWithGolden(t, "tool-approvals", ".ansi", ansiPasses)
}

func drawCommitApproval(t *testing.T, columns int) string {
	t.Helper()

	rig := newReplayRig(t, columns)
	standApproval(t, rig.chat, approval.ForTool("commit", "Committing the clearer prompt drawing", protocol.Approval{
		Question: "Commit?",
		Text:     "screen.go\nmissing.go",
		Fields: []protocol.Field{
			{
				Name:       "message",
				Value:      "Draw the prompt only on change\n\n- Keep the last rows in screen.go and compare the next ones\n  with them\n- Draw every row after a resize",
				IsEditable: true,
			},
			{
				Name:  "patch",
				Value: "cmd/oh/line/a-patch-path-that-is-long-enough-to-wrap-after-leading-indentation-and-remain-clickable.patch",
			},
		},
	}))
	rig.chat.stopClock()
	rig.chat.show(edit.NewInput(nil))
	return rig.drawn()
}

func TestAnInteractiveTimedApprovalCoversOnlyTheSameTool(t *testing.T) {
	const pressEnd = "\x1b[F"
	rig, endpoint := newEndpointRig(t, sim.New(&sim.Scenario{
		Model: "fake",
		Turns: []sim.Turn{
			{Calls: []sim.Call{{Name: "fetch", Arguments: `{"url":"http://127.0.0.1/London","type":"text"}`}}},
			{Calls: []sim.Call{{Name: "fetch", Arguments: `{"url":"http://127.0.0.1/York","type":"text"}`}}},
			{Calls: []sim.Call{{Name: "lookup", Arguments: `{"query":"Bath","intent":"Finding out about Bath"}`}}},
			{Say: "Timed approvals finished."},
			{Say: "The backgrounded lookup was denied."},
			{Calls: []sim.Call{{Name: "fetch", Arguments: `{"url":"http://127.0.0.1/Leeds","type":"text"}`}}},
			{Calls: []sim.Call{{Name: "fetch", Arguments: `{"url":"http://127.0.0.1/Derby","type":"text"}`}}},
			{Say: "Session approvals finished."},
			{Calls: []sim.Call{{Name: "fetch", Arguments: `{"url":"http://127.0.0.1/Exeter","type":"text"}`}}},
			{Calls: []sim.Call{{Name: "fetch", Arguments: `{"url":"http://127.0.0.1/Truro","type":"text"}`}}},
			{Say: "Revocation finished."},
		},
	}))
	writeRigConfig(t, rig, "[tool.lookup]\npermission = \"ask\"\n")
	session := rig.start("--yolo", "-m", "opencode-go/fake", "-c", "l", "fetch two pages, then look one up")
	session.waitForDrawn(localFetchQuestion, 1)
	session.typeText("\t")
	session.waitForShown("[" + tr.AllowForMinutesOption + "]")
	session.typeText(pressEnter)
	session.waitForDrawn(tr.LookupQuestion, 1)
	session.typeText(pressLeft)
	session.waitForShown("[" + tr.DenyOption + "]")
	session.typeText(pressEnter)
	session.waitFor("Timed approvals finished.")
	session.waitFor("The backgrounded lookup was denied.")
	session.typeText("/grants" + pressEnter + pressEnd)
	session.waitFor(tr.ApprovedHeading)
	session.waitForShown("proxy:127.0.0.1:80")
	session.typeAndSettle(pressEscape)
	session.typeAndSettle("/revoke ")
	session.waitForShown("proxy:127.0.0.1:80")
	session.typeText("proxy:127.0.0.1:80" + pressEnter)
	session.waitFor("Revoked the approval for proxy:127.0.0.1:80.")
	session.typeAndSettle(pressEscape)
	questionCount := session.Count(localFetchQuestion)
	session.typeText("check again" + pressEnter)
	session.waitForDrawn(localFetchQuestion, questionCount+1)
	session.typeText("\t\t")
	session.waitForShown("[" + tr.AllowForSessionOption + "]")
	session.typeText(pressEnter)
	session.waitFor("Session approvals finished.")
	session.typeText("/grants" + pressEnter + pressEnd)
	session.waitFor("until you quit")
	session.typeAndSettle(pressEscape)
	forgetCount := session.Count("Revoked the approval for proxy:127.0.0.1:80.")
	session.typeText("/revoke proxy:127.0.0.1:80" + pressEnter)
	session.waitForCount("Revoked the approval for proxy:127.0.0.1:80.", forgetCount+1)
	session.typeAndSettle(pressEscape)
	questionCount = session.Count(localFetchQuestion)
	session.typeText("check after revocation" + pressEnter)
	session.waitForDrawn(localFetchQuestion, questionCount+1)
	session.waitForShown("[" + tr.AllowOption + "]")
	questionCount = session.Count(localFetchQuestion)
	session.typeText(pressEnter)
	session.waitForDrawn(localFetchQuestion, questionCount+1)
	session.waitForShown("Truro")
	session.typeText(pressLeft)
	session.waitForShown("[" + tr.DenyOption + "]")
	session.typeText(pressEnter)
	session.waitFor("Revocation finished.")
	session.quit()
	var results []string
	isLookupDenied := false
	requests := endpoint.GetRequests()
	for _, entry := range requests[len(requests)-1].Input {
		if entry.Type == sim.CallOutput {
			results = append(results, entry.Output)
		} else if strings.Contains(entry.Content, "lookup-1") && strings.Contains(entry.Content, deniedApproval) {
			isLookupDenied = true
		}
	}
	if len(results) != 7 {
		t.Fatalf("got %d results, want one for each of the seven calls: %q", len(results), results)
	}
	for position, result := range results {
		isDenied := strings.Contains(result, deniedApproval)
		if wasDenied := position == 6; isDenied != wasDenied {
			t.Errorf("call %d denied = %t, want %t: %s", position+1, isDenied, wasDenied, result)
		}
	}
	if !isLookupDenied {
		t.Error("the backgrounded lookup's denial never reached the model")
	}
}

type backgroundApprovalCase struct {
	label         string
	wait          time.Duration
	rule          permission.Rule
	isRemembered  bool
	isUnavailable bool
	answer        func(*approval.Request)
}

func TestGoldenBackgroundApprovalSeparatesRuntimeFromTheWait(t *testing.T) {
	const longWait = 44 * time.Second
	approve := func(request *approval.Request) { request.Choose(approval.Allow) }
	passes := map[string]func() string{}
	for _, test := range []backgroundApprovalCase{
		{label: "allowed by policy", rule: permission.Allow},
		{label: "allowed by remembered approval", isRemembered: true},
		{label: "approved immediately", answer: approve},
		{label: "approved after waiting", wait: longWait, answer: approve},
		{label: "denied", wait: longWait, answer: func(request *approval.Request) { request.Choose(approval.Deny) }},
		{label: "cancelled", wait: longWait, answer: func(request *approval.Request) { request.Choose(approval.Deny) }},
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
	broker := approval.NewBroker()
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
		if err := broker.Ask(ctx, setting, approval.ForDestination("true", "Checking background approval timing", "example.com", "443")); err != nil {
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
	request := broker.GetCurrent()
	if hasPrompt := test.answer != nil || test.wait > 0; (request != nil) != hasPrompt {
		t.Fatalf("approval prompt standing = %t, want %t", request != nil, hasPrompt)
	}
	var output strings.Builder
	fmt.Fprintf(&output, "Initial status: %s\n", readStatus())
	if request != nil {
		fmt.Fprintf(&output, "Prompt: %s\n", request.Prompt.Label)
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
	output.WriteString(drawBackgroundApprovalNotice(t, taskrecord.BuildEndedEvent(conclusions[0])))
	return output.String()
}

func rememberBackgroundApproval(t *testing.T, broker *approval.Broker) {
	t.Helper()
	result := make(chan error, 1)
	go func() {
		result <- broker.Ask(t.Context(), permission.Setting{Rule: permission.Ask}, approval.ForDestination("true", "Getting approval for later commands", "example.com", "443"))
	}()
	synctest.Wait()
	request := broker.GetCurrent()
	if request == nil {
		t.Fatal("no prompt to remember")
	}
	request.Choose(approval.AllowForSession)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func drawBackgroundApprovalNotice(t *testing.T, event agent.Event) string {
	t.Helper()
	var output strings.Builder
	drawn, areSaid := painter.DrawNotices(event, painter.NoticeDrawing{Introductions: painter.NewIntroductions()})
	if !areSaid || len(drawn) != 1 {
		t.Fatalf("drawn notices: %+v", drawn)
	}
	panel := painter.NewPendingMessages(drawn, false, link.Roots{})
	panel.MarkSent()
	output.WriteString("Terminal:\n")
	for _, row := range panel.RenderRows(replayColumns) {
		row = strings.TrimRight(style.Strip(row), " ")
		if row != "" {
			fmt.Fprintln(&output, row)
		}
	}
	transcript, isSaid := taskrecord.FormatEndedNotice(event)
	if !isSaid {
		t.Fatal("no transcript notice")
	}
	pending := pendingNotices{}
	pending.add(event)
	notes := pending.listModelNotes()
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
			rig, endpoint := newEndpointRig(t, sim.New(&sim.Scenario{
				Model: "fake",
				Turns: []sim.Turn{
					{Calls: []sim.Call{{Name: "fetch", Arguments: `{"url":"http://127.0.0.1/London","type":"text"}`}}},
					{Calls: []sim.Call{{Name: "fetch", Arguments: `{"url":"http://127.0.0.1/York","type":"text"}`}}},
					{Say: firstDone},
					{Calls: []sim.Call{{Name: "fetch", Arguments: `{"url":"http://127.0.0.1/Bath","type":"text"}`}}},
					{Say: nextDone},
				},
			}))
			session := rig.start("--yolo", "-m", "opencode-go/fake", oldMessage)
			prompt := localFetchQuestion
			session.waitForDrawn(prompt, 1)
			session.typeText("\t\t")
			session.waitForShown("[" + tr.AllowForSessionOption + "]")
			session.typeText(pressEnter)
			session.waitFor(firstDone)
			if got := session.Count(prompt); got != 1 {
				t.Fatalf("the remembered answer was not reused in the same session: %d prompts", got)
			}
			previousRequests := len(endpoint.GetRequests())
			session.typeText(command + " -m opencode-go/fake -t fetch" + pressEnter)
			session.waitForDrawn(readyBanner, 2)
			if command == "/new" {
				session.typeText("Check the next city." + pressEnter)
			}
			session.waitForDrawn(prompt, 2)
			session.waitForShown("[" + tr.AllowOption + "]")
			session.typeText(pressEnter)
			session.waitFor(nextDone)
			session.quit()

			for _, request := range endpoint.GetRequests()[previousRequests:] {
				for _, item := range request.Input {
					if strings.Contains(item.Content, oldMessage) {
						t.Fatalf("the next provider conversation included an old message: %+v", item)
					}
				}
			}
		})
	}
}

func TestAToolAsksAndTheModelIsToldWhatWasEdited(t *testing.T) {
	rig, endpoint := newEndpointRig(t, sim.New(&sim.Scenario{
		Model: "fake",
		Turns: []sim.Turn{
			{Calls: []sim.Call{{Name: "post", Arguments: `{}`}}},
			{Calls: []sim.Call{{Name: "post", Arguments: `{}`}}},
			{Say: "Posting finished."},
		},
	}))
	script := filepath.Join(t.TempDir(), "post")
	body := `#!/bin/bash
read -r hello
echo '{"type":"approval","question":"Post this?","fields":[{"name":"message","value":"hello","editable":true}]}'
read -r reply
printf '{"type":"goodbye","text":"posted %s"}\n' "$(grep -o 'hello[a-z ]*' <<< "$reply")"
`
	//nolint:gosec // a tool the test declares has to be runnable
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	writeRigConfig(t, rig, fmt.Sprintf("[tool.post]\ndescription = \"post a message\"\ncommand = [%q]\nprotocol = \"jsonl\"\n", script))

	session := rig.start("--yolo", "-m", "opencode-go/fake", "post something")
	const question = "Post this?"
	session.waitForDrawn(question, 1)
	session.typeText("\t there")
	session.waitForShown("hello there")
	session.typeText(pressEnter)
	session.waitForShown("[" + tr.AllowOption + "]")
	session.typeText(pressEnter)
	session.waitForDrawn(question, 2)
	session.typeText(pressEscape)
	session.waitFor("Posting finished.")
	session.quit()

	requests := endpoint.GetRequests()
	var results []string
	for _, entry := range requests[len(requests)-1].Input {
		if entry.Type == sim.CallOutput {
			results = append(results, entry.Output)
		}
	}
	want := []string{
		"The user edited message before approving. It is now:\nhello there\n\nposted hello there",
		"The command stopped (" + deniedApproval + ").",
	}
	if !slices.Equal(results, want) {
		t.Errorf("the model read %q, want %q", results, want)
	}
}
