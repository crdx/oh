package mermaid

import (
	"fmt"
	"strings"
	"testing"

	"crdx.org/oh/internal/mermaid/runewidth"
)

func TestRenderGraphHandlesLongChainWithoutPanic(t *testing.T) {
	config := upstreamASCIIFlowchartConfig()

	var builder strings.Builder
	builder.WriteString("graph TD\n")
	for i := 1; i < 30; i++ {
		fmt.Fprintf(&builder, "N%d --> N%d\n", i, i+1)
	}

	output, err := renderUpstreamDiagram(builder.String(), config)
	if err != nil {
		t.Fatalf("renderUpstreamDiagram() error = %v", err)
	}

	if !strings.Contains(output, "N30") {
		t.Fatalf("expected output to contain the last node\noutput:\n%s", output)
	}
}

func TestRenderGraphKeepsDisplayWidthForWideNodeLabels(t *testing.T) {
	config := upstreamASCIIFlowchartConfig()
	output, err := renderUpstreamDiagram("graph LR\nA[\"中A\"] --> B", config)
	if err != nil {
		t.Fatalf("renderUpstreamDiagram() error = %v", err)
	}

	assertUniformDisplayWidth(t, output)
}

func TestRenderGraphKeepsDisplayWidthForWideSubgraphTitles(t *testing.T) {
	config := upstreamASCIIFlowchartConfig()
	output, err := renderUpstreamDiagram("graph LR\nsubgraph sg [数据库]\nA --> B\nend", config)
	if err != nil {
		t.Fatalf("renderUpstreamDiagram() error = %v", err)
	}

	assertUniformDisplayWidth(t, output)
}

func TestRenderGraphSupportsLiteralNewlineInNodeLabel(t *testing.T) {
	config := upstreamASCIIFlowchartConfig()
	output, err := renderUpstreamDiagram("graph LR\nA[\"line1\nline2\"] --> B", config)
	if err != nil {
		t.Fatalf("renderUpstreamDiagram() error = %v", err)
	}

	if !strings.Contains(output, "line1") || !strings.Contains(output, "line2") {
		t.Fatalf("expected output to contain both label lines\noutput:\n%s", output)
	}
	if strings.Contains(output, "A[\"line1") || strings.Contains(output, "line2\"]") {
		t.Fatalf("expected parser to keep literal newline inside the label\noutput:\n%s", output)
	}
}

func assertUniformDisplayWidth(t *testing.T, output string) {
	t.Helper()

	lines := strings.Split(output, "\n")
	if len(lines) == 0 {
		t.Fatal("expected rendered output")
	}

	want := runewidth.StringWidth(lines[0])
	for i, line := range lines[1:] {
		if got := runewidth.StringWidth(line); got != want {
			t.Fatalf("line %d display width = %d, want %d\noutput:\n%s", i+2, got, want, output)
		}
	}
}
