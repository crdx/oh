package tool_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"crdx.org/oh/pkg/tool"
)

func TestLiveOutputKeepsABoundedTailAndReportsDroppedBytes(t *testing.T) {
	var output tool.OutputBuffer
	data := strings.Repeat("x", 300<<10) + "tail"
	count, err := output.Write([]byte(data))
	if err != nil || count != len(data) {
		t.Fatalf("write accepted %d bytes, %v", count, err)
	}
	if len(output.String()) != 256<<10 || !strings.HasSuffix(output.String(), "tail") || output.CountDroppedBytes() != len(data)-(256<<10) {
		t.Errorf("unexpected output tail: %d bytes, %d dropped", len(output.String()), output.CountDroppedBytes())
	}
	if !strings.Contains(output.Report(), "earlier output bytes") {
		t.Error("bounded output did not report omitted bytes")
	}
	if tool.GetLiveOutput(tool.WithOutput(t.Context(), &output)) != &output {
		t.Error("the execution context lost its output buffer")
	}
	if tool.GetLiveOutput(t.Context()) != nil {
		t.Error("an ordinary context offered a live output buffer")
	}
}

func TestOutputBufferReportsCompleteLinesAfterReleasingItsLock(t *testing.T) {
	var output *tool.OutputBuffer
	observed := ""
	output = tool.NewOutputBuffer(func() { observed = output.String() })

	if _, err := output.Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	if observed != "" {
		t.Errorf("a partial line reported activity with %q", observed)
	}
	if _, err := output.Write([]byte(" line\n")); err != nil {
		t.Fatal(err)
	}
	if observed != "partial line\n" {
		t.Errorf("the completed line reported %q", observed)
	}
}

func TestTruncatedTextStartsAtACompleteUTF8Character(t *testing.T) {
	var output tool.OutputBuffer
	data := "€" + strings.Repeat("a", (256<<10)-2)
	if _, err := output.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(output.String()) || !utf8.ValidString(output.Report()) {
		t.Error("truncation introduced invalid UTF-8 into a valid stream")
	}
	if output.CountDroppedBytes() != len("€") || strings.Contains(output.String(), "€") || strings.Contains(output.String(), "�") {
		t.Errorf("truncation did not omit the whole character: %d dropped bytes", output.CountDroppedBytes())
	}
}

func TestResettingOutputForgetsEverythingAndTellsTheObserver(t *testing.T) {
	observed := 0
	output := tool.NewOutputBuffer(func() { observed++ })
	_, _ = output.Write([]byte(strings.Repeat("x", 300<<10) + "\n"))
	output.Reset()
	if output.String() != "" || output.CountDroppedBytes() != 0 || output.Report() != "" {
		t.Errorf("got %d bytes and %d dropped after a reset", len(output.String()), output.CountDroppedBytes())
	}
	if observed != 2 {
		t.Errorf("the observer heard %d changes, want 2", observed)
	}
	_, _ = output.Write([]byte("fresh\n"))
	if output.Report() != "fresh\n" {
		t.Errorf("got %q after writing again", output.Report())
	}
}
