package painter

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/style"
)

func TestGoldenTaskCompletionsShowTheirOriginatingTool(t *testing.T) {
	startedAt := time.Date(2026, time.October, 25, 12, 0, 0, 0, time.UTC)
	var sections []string
	for _, test := range []struct {
		name         string
		toolName     string
		questionWait time.Duration
	}{
		{name: "check-1", toolName: "offload"},
		{name: "check-1", toolName: "bash"},
		{name: "check-1", toolName: "find"},
		{name: "check-1"},
		{name: "offload-1", toolName: "offload"},
		{name: "bash-2", toolName: "bash", questionWait: 44 * time.Second},
	} {
		toolName := test.toolName
		event := taskrecord.BuildEndedEvent(tasks.Conclusion{
			Snapshot: tasks.Snapshot{
				ID:           test.name,
				ToolName:     toolName,
				Run:          1,
				State:        tasks.Done,
				StartedAt:    startedAt,
				EndedAt:      startedAt.Add(14*time.Second + test.questionWait),
				QuestionWait: test.questionWait,
				Invocation:   &tasks.Invocation{Arguments: `{"intent":"Rechecking offline command contracts"}`},
			},
			IsFinal: true,
		})
		completion, _ := taskrecord.CompletionOf(event)
		for _, columns := range []int{120, 60, 30, 16} {
			row := buildTaskRow(completion).RenderRows(columns)[0]
			if style.MeasureWidth(row) > columns {
				t.Errorf("tool %q has a row wider than %d columns: %q", toolName, columns, style.Strip(row))
			}
			title := toolName
			if test.name != "check-1" {
				title = test.name + " / " + toolName
			}
			sections = append(sections, fmt.Sprintf("── %q · %d columns\n%s\n", title, columns, row))
		}
	}
	drawn := strings.Join(sections, "\n")
	golden.Assert(t, "task-origin.ansi", drawn)
	golden.Assert(t, "task-origin.txt", style.Strip(drawn))
}
