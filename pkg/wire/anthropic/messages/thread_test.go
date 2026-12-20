package messages

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/sim"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/wire/anthropic/thread"
)

type sentRequest struct {
	Header http.Header
	Body   map[string]json.RawMessage
}

func (self sentRequest) parameter() *thread.Parameter {
	raw, hasThread := self.Body["thread"]
	if !hasThread {
		return nil
	}

	var parameter thread.Parameter
	if json.Unmarshal(raw, &parameter) != nil {
		return nil
	}

	return &parameter
}

func (self sentRequest) messageCount() int {
	var sentMessages []json.RawMessage
	_ = json.Unmarshal(self.Body["messages"], &sentMessages)

	return len(sentMessages)
}

func (self sentRequest) has(field string) bool {
	_, hasField := self.Body[field]

	return hasField
}

type threadReply struct {
	status   int
	code     string
	payloads []string
}

func threadError(status int, code string) threadReply {
	return threadReply{status: status, code: code}
}

type threadServer struct {
	sent    []sentRequest
	replies []threadReply
}

func (self *threadServer) serve(t *testing.T) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := sim.ReadBody(request)
		if err != nil {
			t.Error(err)

			return
		}

		var fields map[string]json.RawMessage
		if err := json.Unmarshal(body, &fields); err != nil {
			t.Error(err)

			return
		}
		self.sent = append(self.sent, sentRequest{Header: request.Header.Clone(), Body: fields})

		var scripted threadReply
		if len(self.replies) > 0 {
			scripted, self.replies = self.replies[0], self.replies[1:]
		}
		if scripted.status != 0 {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(scripted.status)
			_, _ = fmt.Fprintf(writer,
				`{"type":"error","error":{"type":"invalid_request_error","message":"no","details":{"error_code":%q}}}`,
				scripted.code)

			return
		}

		writer.Header().Set("Content-Type", "text/event-stream")
		payloads := scripted.payloads
		if payloads == nil {
			payloads = []string{
				fmt.Sprintf(`{"type":"message_start","message":{"id":"msg_%d","role":"assistant","content":[]}}`, len(self.sent)),
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Done."}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{}}`,
				`{"type":"message_stop"}`,
			}
		}
		for _, payload := range payloads {
			_, _ = fmt.Fprintf(writer, "data: %s\n\n", payload)
		}
	}))
	t.Cleanup(server.Close)

	return server
}

func threadedClient(t *testing.T, server *httptest.Server) *Client {
	t.Helper()

	client, err := New(staticToken{}, "claude-opus-5-5", "high", 128_000)
	if err != nil {
		t.Fatal(err)
	}
	client.URL = server.URL
	client.thread = thread.New(server.URL)
	client.Configure("Be brief.", nil)

	return client
}

type staticToken struct{}

func (staticToken) GetToken() (string, error) {
	return "sk-ant-oat-fake", nil
}

func ask(t *testing.T, client *Client, text string) error {
	t.Helper()

	client.AddUserMessage(text)
	_, err := client.Send(t.Context(), func(agent.Output) bool { return true })

	return err
}

func mustAsk(t *testing.T, client *Client, texts ...string) {
	t.Helper()

	for _, text := range texts {
		if err := ask(t, client, text); err != nil {
			t.Fatal(err)
		}
	}
}

func expectThread(t *testing.T, sent sentRequest, kind string, previousID string, messageCount int) {
	t.Helper()

	parameter := sent.parameter()
	switch {
	case kind == "" && parameter != nil:
		t.Fatalf("sent thread %+v, want none", *parameter)
	case kind == "":
	case parameter == nil:
		t.Fatalf("sent no thread, want %s", kind)
	case parameter.Type != kind || parameter.PreviousMessageID != previousID:
		t.Fatalf("sent thread %+v, want %s from %q", *parameter, kind, previousID)
	}

	if got := sent.messageCount(); got != messageCount {
		t.Errorf("sent %d messages, want %d", got, messageCount)
	}

	isContinued := parameter != nil && parameter.Type == thread.Continue
	if sent.has("system") == isContinued || sent.has("tools") && isContinued {
		t.Errorf("a %q request sent system %v and tools %v", kind, sent.has("system"), sent.has("tools"))
	}
}

func TestALaterTurnSendsOnlyItsNewMessages(t *testing.T) {
	server := &threadServer{}
	client := threadedClient(t, server.serve(t))

	mustAsk(t, client, "one", "two", "three")

	expectThread(t, server.sent[0], thread.Create, "", 1)
	expectThread(t, server.sent[1], thread.Continue, "msg_1", 1)
	expectThread(t, server.sent[2], thread.Continue, "msg_2", 1)

	for _, sent := range server.sent {
		if betas := strings.Split(sent.Header.Get("Anthropic-Beta"), ","); !slices.Contains(betas, thread.Beta) {
			t.Errorf("betas are %v, want %s among them", betas, thread.Beta)
		}
	}

	if got := len(client.Dump()); got != 6 {
		t.Errorf("history has %d items, want 6", got)
	}
}

func TestAnHourLongCacheIsAskedForAlongAThread(t *testing.T) {
	server := &threadServer{}
	client := threadedClient(t, server.serve(t))
	client.KeepCacheForAnHour()

	mustAsk(t, client, "one", "two")

	expectThread(t, server.sent[0], thread.Create, "", 1)
	expectThread(t, server.sent[1], thread.Continue, "msg_1", 1)

	for _, sent := range server.sent {
		if got, want := sent.Header.Get("Anthropic-Beta"), Beta+","+hourCacheBeta+","+thread.Beta; got != want {
			t.Errorf("betas are %q, want %q", got, want)
		}
		if got := string(sent.Body["cache_control"]); got != `{"type":"ephemeral","ttl":"1h"}` {
			t.Errorf("a turn asks for %s, want an hour-long breakpoint", got)
		}
	}
}

func TestToolResultsContinueTheThread(t *testing.T) {
	server := &threadServer{}
	client := threadedClient(t, server.serve(t))

	mustAsk(t, client, "one")
	client.AddToolResults([]agent.ToolCallResult{{ID: "toolu_1", Output: "ok"}})
	if _, err := client.Send(t.Context(), func(agent.Output) bool { return true }); err != nil {
		t.Fatal(err)
	}

	expectThread(t, server.sent[1], thread.Continue, "msg_1", 1)
}

func TestALostThreadIsReplayedInFull(t *testing.T) {
	for _, code := range []string{thread.AlreadyContinued, thread.ContinueInFlight, thread.FingerprintMismatch} {
		t.Run(code, func(t *testing.T) {
			server := &threadServer{replies: []threadReply{{}, threadError(http.StatusBadRequest, code)}}
			client := threadedClient(t, server.serve(t))

			mustAsk(t, client, "one", "two", "three")

			expectThread(t, server.sent[1], thread.Continue, "msg_1", 1)
			expectThread(t, server.sent[2], thread.Create, "", 3)
			expectThread(t, server.sent[3], thread.Continue, "msg_3", 1)
		})
	}

	t.Run(thread.NotFound, func(t *testing.T) {
		server := &threadServer{replies: []threadReply{{}, threadError(http.StatusNotFound, thread.NotFound)}}
		client := threadedClient(t, server.serve(t))

		mustAsk(t, client, "one", "two", "three")

		expectThread(t, server.sent[2], thread.Create, "", 3)
		expectThread(t, server.sent[3], thread.Continue, "msg_3", 1)
	})
}

func TestThreeThreadsLostEarlyAreTheLast(t *testing.T) {
	server := &threadServer{replies: []threadReply{
		{},
		threadError(http.StatusNotFound, thread.NotFound),
		{},
		threadError(http.StatusNotFound, thread.NotFound),
		{},
		threadError(http.StatusNotFound, thread.NotFound),
	}}
	client := threadedClient(t, server.serve(t))

	mustAsk(t, client, "one", "two", "three", "four", "five")

	expectThread(t, server.sent[2], thread.Create, "", 3)
	expectThread(t, server.sent[4], thread.Create, "", 5)
	expectThread(t, server.sent[5], thread.Continue, "msg_5", 1)
	expectThread(t, server.sent[6], "", "", 7)
	expectThread(t, server.sent[7], "", "", 9)
}

func TestAnExpiredThreadIsNotCountedAsLostEarly(t *testing.T) {
	server := &threadServer{replies: []threadReply{
		{},
		threadError(http.StatusNotFound, thread.NotFound),
		{},
		threadError(http.StatusNotFound, thread.NotFound),
		{},
		threadError(http.StatusNotFound, thread.NotFound),
		{},
		threadError(http.StatusNotFound, thread.NotFound),
	}}
	client := threadedClient(t, server.serve(t))
	currentTime := time.Date(2026, time.August, 12, 9, 0, 0, 0, time.UTC)
	client.thread.TakeTimeFrom(func() time.Time { return currentTime })

	mustAsk(t, client, "one")
	currentTime = currentTime.Add(thread.Lifetime)
	mustAsk(t, client, "two")
	currentTime = currentTime.Add(thread.Lifetime - time.Second)
	mustAsk(t, client, "three", "four", "five", "six")

	expectThread(t, server.sent[2], thread.Create, "", 3)
	expectThread(t, server.sent[4], thread.Create, "", 5)
	expectThread(t, server.sent[6], thread.Create, "", 7)
	expectThread(t, server.sent[7], thread.Continue, "msg_7", 1)
	expectThread(t, server.sent[8], "", "", 9)
	expectThread(t, server.sent[9], "", "", 11)
}

func TestAContinuedThreadForgivesEarlyLosses(t *testing.T) {
	server := &threadServer{replies: []threadReply{
		{},
		threadError(http.StatusNotFound, thread.NotFound),
		{},
		threadError(http.StatusNotFound, thread.NotFound),
		{},
		{},
		threadError(http.StatusNotFound, thread.NotFound),
	}}
	client := threadedClient(t, server.serve(t))

	mustAsk(t, client, "one", "two", "three", "four", "five", "six")

	expectThread(t, server.sent[4], thread.Create, "", 5)
	expectThread(t, server.sent[5], thread.Continue, "msg_5", 1)
	expectThread(t, server.sent[7], thread.Create, "", 9)
	expectThread(t, server.sent[8], thread.Continue, "msg_8", 1)
}

func TestAConversationTheAPIWontThreadIsSentWhole(t *testing.T) {
	server := &threadServer{replies: []threadReply{threadError(http.StatusBadRequest, thread.Unsupported)}}
	client := threadedClient(t, server.serve(t))

	mustAsk(t, client, "one", "two")

	expectThread(t, server.sent[0], thread.Create, "", 1)
	expectThread(t, server.sent[1], "", "", 1)
	expectThread(t, server.sent[2], "", "", 3)

	if betas := server.sent[2].Header.Get("Anthropic-Beta"); strings.Contains(betas, thread.Beta) {
		t.Errorf("betas are %q, want no %s", betas, thread.Beta)
	}
}

func TestAnUnrelatedRefusalIsNotRetried(t *testing.T) {
	server := &threadServer{replies: []threadReply{{}, threadError(http.StatusNotFound, "not_found_error")}}
	client := threadedClient(t, server.serve(t))

	mustAsk(t, client, "one")
	if err := ask(t, client, "two"); err == nil {
		t.Fatal("want an error")
	}
	mustAsk(t, client, "three")

	if len(server.sent) != 3 {
		t.Fatalf("sent %d requests, want 3", len(server.sent))
	}
	expectThread(t, server.sent[2], thread.Create, "", 3)
}

func TestAChangedSettingStartsANewThread(t *testing.T) {
	server := &threadServer{}
	client := threadedClient(t, server.serve(t))

	mustAsk(t, client, "one")
	client.Effort = "low"
	mustAsk(t, client, "two")
	client.Configure("Be thorough.", nil)
	mustAsk(t, client, "three", "four")

	expectThread(t, server.sent[1], thread.Create, "", 3)
	expectThread(t, server.sent[2], thread.Create, "", 5)
	expectThread(t, server.sent[3], thread.Continue, "msg_3", 1)
}

func TestARewrittenHistoryStartsANewThread(t *testing.T) {
	server := &threadServer{}
	client := threadedClient(t, server.serve(t))

	mustAsk(t, client, "one", "two")
	client.Load(client.Dump()[:2])
	mustAsk(t, client, "again", "more")

	expectThread(t, server.sent[2], thread.Create, "", 3)
	expectThread(t, server.sent[3], thread.Continue, "msg_3", 1)
}

func TestAnotherEndpointIsNeverThreaded(t *testing.T) {
	server := &threadServer{}
	client := threadedClient(t, server.serve(t))
	client.thread = thread.New(Endpoint)

	mustAsk(t, client, "one", "two")

	expectThread(t, server.sent[0], "", "", 1)
	expectThread(t, server.sent[1], "", "", 3)

	if betas := server.sent[1].Header.Get("Anthropic-Beta"); betas != Beta {
		t.Errorf("betas are %q, want %q", betas, Beta)
	}
}

func TestARejectedThreadIsTriedOnceWithout(t *testing.T) {
	server := &threadServer{replies: []threadReply{threadError(http.StatusBadRequest, "")}}
	client := threadedClient(t, server.serve(t))

	mustAsk(t, client, "one", "two")

	expectThread(t, server.sent[0], thread.Create, "", 1)
	expectThread(t, server.sent[1], "", "", 1)
	expectThread(t, server.sent[2], "", "", 3)
}

func TestARequestRejectedEitherWayKeepsThreads(t *testing.T) {
	server := &threadServer{replies: []threadReply{
		threadError(http.StatusBadRequest, ""),
		threadError(http.StatusBadRequest, ""),
	}}
	client := threadedClient(t, server.serve(t))

	if err := ask(t, client, "one"); err == nil {
		t.Fatal("want an error")
	}
	mustAsk(t, client, "two", "three")

	expectThread(t, server.sent[1], "", "", 1)
	expectThread(t, server.sent[2], thread.Create, "", 1)
	expectThread(t, server.sent[3], thread.Continue, "msg_3", 1)
}

func TestAMalformedCallStartsANewThread(t *testing.T) {
	server := &threadServer{replies: []threadReply{{}, {payloads: []string{
		`{"type":"message_start","message":{"id":"msg_2","role":"assistant","content":[]}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"Read","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"[1]"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{}}`,
		`{"type":"message_stop"}`,
	}}}}
	client := threadedClient(t, server.serve(t))

	mustAsk(t, client, "one")
	if err := ask(t, client, "two"); err == nil {
		t.Fatal("want an error")
	}
	if _, err := client.Send(t.Context(), func(agent.Output) bool { return true }); err != nil {
		t.Fatal(err)
	}

	expectThread(t, server.sent[1], thread.Continue, "msg_1", 1)
	expectThread(t, server.sent[2], thread.Create, "", 3)
}
