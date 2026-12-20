package messages

import (
	"encoding/json"
	"strings"
	"testing"

	"crdx.org/oh/pkg/agent"
)

func TestASealedThoughtWithoutABlockStopIsNativeStateButNotCompletedPortableReasoning(t *testing.T) {
	var reply reply
	var outputs []agent.Output
	yield := func(output agent.Output) bool {
		outputs = append(outputs, output)
		return true
	}

	payloads := []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Signed but not stopped."}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"seal-1"}}`,
	}
	for _, payload := range payloads {
		if done, err := reply.step(payload, yield); err != nil || done {
			t.Fatalf("step returned done %t and error %v", done, err)
		}
	}

	if len(outputs) != 1 || outputs[0].Kind != agent.ModelReasoningEvent ||
		outputs[0].Text != "Signed but not stopped." || outputs[0].Done {
		t.Errorf("unexpected portable outputs: %+v", outputs)
	}

	nativeState := string(reply.buildProse())
	if !strings.Contains(nativeState, `"thinking":"Signed but not stopped."`) ||
		!strings.Contains(nativeState, `"signature":"seal-1"`) {
		t.Errorf("sealed native state is incomplete: %s", nativeState)
	}
}

func TestAnUnsignedStoppedThoughtIsCompletedPortableReasoningButNotNativeState(t *testing.T) {
	var reply reply
	var outputs []agent.Output
	yield := func(output agent.Output) bool {
		outputs = append(outputs, output)
		return true
	}

	payloads := []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Stopped but not signed."}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":""}}`,
		`{"type":"content_block_stop","index":0}`,
	}
	for _, payload := range payloads {
		if done, err := reply.step(payload, yield); err != nil || done {
			t.Fatalf("step returned done %t and error %v", done, err)
		}
	}

	if len(outputs) != 2 || outputs[0].Text != "Stopped but not signed." ||
		outputs[1].Kind != agent.ModelReasoningEvent || !outputs[1].Done {
		t.Errorf("unexpected portable outputs: %+v", outputs)
	}

	if nativeState := string(reply.buildProse()); strings.Contains(nativeState, "Stopped but not signed.") {
		t.Errorf("unsigned thought reached native state: %s", nativeState)
	}
}

func TestHourLongCacheWritesAreReportedApart(t *testing.T) {
	var reported usage
	payload := `{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":40,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":15,"ephemeral_1h_input_tokens":25},"output_tokens":5}`
	if err := json.Unmarshal([]byte(payload), &reported); err != nil {
		t.Fatal(err)
	}

	normalised := reported.normalise()
	if normalised.InputTokens != 150 {
		t.Errorf("got %d input tokens, want 150", normalised.InputTokens)
	}
	if normalised.Cache.WriteTokens != 40 || normalised.Cache.HourWriteTokens != 25 {
		t.Errorf("got %+v, want 40 writes with 25 kept for an hour", *normalised.Cache)
	}
}

func TestTheClosingUsageKeepsTheHourLongCacheWrites(t *testing.T) {
	var reply reply
	yield := func(agent.Output) bool { return true }

	payloads := []string{
		`{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":10,"cache_read_input_tokens":100,` +
			`"cache_creation_input_tokens":40,"cache_creation":{"ephemeral_5m_input_tokens":15,"ephemeral_1h_input_tokens":25},` +
			`"output_tokens":1}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":12,"cache_read_input_tokens":110,` +
			`"cache_creation_input_tokens":50,"output_tokens":5}}`,
	}
	for _, payload := range payloads {
		if done, err := reply.step(payload, yield); err != nil || done {
			t.Fatalf("step returned done %t and error %v", done, err)
		}
	}

	want := agent.CacheUsage{ReadTokens: 110, WriteTokens: 50, HourWriteTokens: 25}
	if reply.usage.InputTokens != 172 || reply.usage.OutputTokens != 5 || *reply.usage.Cache != want {
		t.Errorf("got %+v with cache %+v, want the closing totals with 25 writes kept for an hour", reply.usage, *reply.usage.Cache)
	}
}
