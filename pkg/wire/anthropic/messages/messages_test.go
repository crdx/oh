package messages

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/pkg/tool"
)

func assistantItem(text string) json.RawMessage {
	return encodeItem(message{
		Role:    assistantRole,
		Content: []json.RawMessage{encodeItem(textBlock{Type: "text", Text: text})},
	})
}

func userItem(text string) json.RawMessage {
	return encodeItem(message{
		Role:    userRole,
		Content: []json.RawMessage{encodeItem(textBlock{Type: "text", Text: text})},
	})
}

func TestATurnLeftUnfinishedIsToldToCarryOn(t *testing.T) {
	client := &Client{history: []json.RawMessage{userItem("do it"), assistantItem("I was saying")}}
	client.resumeInterruptedTurn()

	if len(client.history) != 3 {
		t.Fatalf("got %d items, want 3", len(client.history))
	}
	if !strings.Contains(string(client.history[2]), continueInstruction) {
		t.Errorf("got %s", client.history[2])
	}
}

func TestATurnAlreadyToldToCarryOnIsNotToldAgain(t *testing.T) {
	client := &Client{history: []json.RawMessage{userItem("do it"), assistantItem("I was saying")}}
	client.resumeInterruptedTurn()
	client.resumeInterruptedTurn()

	if len(client.history) != 3 {
		t.Errorf("got %d items, want 3", len(client.history))
	}
}

func TestAConversationWaitingOnTheModelIsLeftAlone(t *testing.T) {
	for name, history := range map[string][]json.RawMessage{
		"nothing said yet": nil,
		"a question asked": {userItem("do it")},
		"an answer replied": {
			userItem("do it"),
			assistantItem("done"),
			userItem("again"),
		},
		"an empty tail": {
			userItem("do it"),
			assistantItem("done"),
			userItem("again"),
			encodeItem(message{Role: assistantRole}),
		},
	} {
		t.Run(name, func(t *testing.T) {
			client := &Client{history: history}
			client.resumeInterruptedTurn()

			if len(client.history) != len(history) {
				t.Errorf("got %d items, want %d", len(client.history), len(history))
			}
		})
	}
}

func TestWhatWasSentOnceIsSentAgainUnchanged(t *testing.T) {
	client := &Client{instructions: "Be brief."}
	client.AddUserMessage("do it")

	firstRequest := client.buildRequestBody()

	client.history = append(client.history, assistantItem("I was saying"))
	client.resumeInterruptedTurn()
	client.history = append(client.history, assistantItem("carrying on"))
	client.AddUserMessage("thanks")

	secondRequest := client.buildRequestBody()

	if len(secondRequest.Messages) <= len(firstRequest.Messages) {
		t.Fatalf("got %d messages, want more than %d", len(secondRequest.Messages), len(firstRequest.Messages))
	}

	for at, sent := range firstRequest.Messages {
		if string(secondRequest.Messages[at]) != string(sent) {
			t.Errorf("message %d was rewritten:\n%s\n%s", at, sent, secondRequest.Messages[at])
		}
	}

	if string(encodeItem(firstRequest.System)) != string(encodeItem(secondRequest.System)) {
		t.Errorf(
			"the system prompt was rewritten:\n%s\n%s",
			encodeItem(firstRequest.System), encodeItem(secondRequest.System),
		)
	}
}

func TestACorrectionIsSaidInTheConversationRatherThanTheSystemPrompt(t *testing.T) {
	client := &Client{instructions: "Be brief."}
	client.AddUserMessage("do it")
	client.addUserText(invalidToolInputError{toolName: "read"}.getCorrection())

	body := client.buildRequestBody()

	for _, block := range body.System {
		if strings.Contains(block.Text, "could not be used") {
			t.Errorf("the correction reached the system prompt: %s", block.Text)
		}
	}

	lastMessage := body.Messages[len(body.Messages)-1]
	if !strings.Contains(string(lastMessage), "could not be used") {
		t.Errorf("got %s", lastMessage)
	}
}

func cacheLifetimes(t *testing.T, client *Client) []string {
	t.Helper()

	encodedBody, err := json.Marshal(client.buildRequestBody())
	if err != nil {
		t.Fatal(err)
	}

	var lifetimes []string
	for _, piece := range strings.Split(string(encodedBody), `"cache_control":`)[1:] {
		var breakpoint cacheControl
		if err := json.NewDecoder(strings.NewReader(piece)).Decode(&breakpoint); err != nil {
			t.Fatal(err)
		}
		lifetimes = append(lifetimes, breakpoint.TTL)
	}

	return lifetimes
}

func configuredClient() *Client {
	client := &Client{identity: Identity}
	client.Configure("Be brief.", []tool.Definition{{Name: "read"}, {Name: "bash"}})
	client.AddUserMessage("do it")

	return client
}

func TestTheCacheLifetimeIsLeftToTheEndpointByDefault(t *testing.T) {
	lifetimes := cacheLifetimes(t, configuredClient())

	if len(lifetimes) != 4 {
		t.Fatalf("got %d breakpoints, want 4", len(lifetimes))
	}
	for _, lifetime := range lifetimes {
		if lifetime != "" {
			t.Errorf("a breakpoint asks for %q, want nothing beyond an ephemeral breakpoint", lifetime)
		}
	}
}

func TestEveryBreakpointKeepsTheCacheForAnHourWhenAsked(t *testing.T) {
	client := configuredClient()
	client.KeepCacheForAnHour()
	lifetimes := cacheLifetimes(t, client)

	if len(lifetimes) != 4 {
		t.Fatalf("got %d breakpoints, want 4", len(lifetimes))
	}
	for _, lifetime := range lifetimes {
		if lifetime != hourCacheTTL {
			t.Errorf("a breakpoint asks for %q, want %q", lifetime, hourCacheTTL)
		}
	}
}

func TestOnlyAnHourLongCacheAsksForTheExtendedCacheBeta(t *testing.T) {
	client := configuredClient()
	if betas := client.buildSubscriptionHeaders("token").Get("Anthropic-Beta"); betas != Beta {
		t.Errorf("betas are %q, want %q", betas, Beta)
	}

	client.KeepCacheForAnHour()
	if betas := strings.Split(client.buildSubscriptionHeaders("token").Get("Anthropic-Beta"), ","); !slices.Contains(betas, hourCacheBeta) {
		t.Errorf("betas are %v, want %s among them", betas, hourCacheBeta)
	}
}

func TestKeepingTheCacheLongerLeavesTheDescribedToolsAlone(t *testing.T) {
	client := configuredClient()
	client.KeepCacheForAnHour()
	client.buildRequestBody()

	if lifetime := client.tools[len(client.tools)-1].Cache.TTL; lifetime != "" {
		t.Errorf("the described tools ask for %q, want them unchanged", lifetime)
	}
}

func TestAnEndpointClientTakesNoEffortOrOneItKnows(t *testing.T) {
	for effort, isAccepted := range map[string]bool{"": true, "xhigh": true, "whatever": false} {
		_, err := NewAt("http://somewhere/v1/messages", nil, "qwen3.8-max", effort, 64_000)
		if (err == nil) != isAccepted {
			t.Errorf("effort %q: got %v", effort, err)
		}
	}

	if _, err := New(noTokens{}, "claude-opus-5", "", 64_000); err == nil {
		t.Error("expected the subscription to insist on an effort")
	}
}

func TestAnEndpointClientAsksForThinkingOnlyWhenItHasNoEffortToGive(t *testing.T) {
	effortless, err := NewAt("http://somewhere/v1/messages", nil, "minimax-m3", "", 64_000)
	if err != nil {
		t.Fatal(err)
	}
	graded, err := NewAt("http://somewhere/v1/messages", nil, "qwen3.8-max", "xhigh", 64_000)
	if err != nil {
		t.Fatal(err)
	}
	subscribed, err := New(noTokens{}, "claude-opus-5", "high", 64_000)
	if err != nil {
		t.Fatal(err)
	}

	for name, test := range map[string]struct {
		client   *Client
		thinking string
		output   string
	}{
		"effortless": {effortless, `{"type":"enabled"}`, `null`},
		"graded":     {graded, `null`, `{"effort":"xhigh"}`},
		"subscribed": {subscribed, `{"type":"adaptive","display":"summarized"}`, `{"effort":"high"}`},
	} {
		body := test.client.buildBody()

		thinking, err := json.Marshal(body.Thinking)
		if err != nil {
			t.Fatal(err)
		}
		output, err := json.Marshal(body.Output)
		if err != nil {
			t.Fatal(err)
		}
		if string(thinking) != test.thinking || string(output) != test.output {
			t.Errorf("%s: got thinking %s and output %s", name, thinking, output)
		}
	}
}
