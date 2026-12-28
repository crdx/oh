package painter

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/tasks"
)

func TestGoldenRowsAroundTheInputAtEveryWidth(t *testing.T) {
	one := func(draw func(columns int) string) string {
		return golden.DrawAtEveryWidth(80, func(columns int) []string { return []string{draw(columns)} })
	}
	golden.Assert(t, "input-widths.ansi", strings.Join([]string{
		"=== a queued message and notice ===\n", golden.DrawAtEveryWidth(50, func(columns int) []string {
			return RenderQueue([]string{"look at **every** golden before you go"}, []string{"the `docs` task finished"}, true, columns, false, link.Roots{}).Rows
		}),
		"=== a running host command ===\n", golden.DrawAtEveryWidth(80, func(columns int) []string {
			return RenderHostCommand("just check | tee check.log", "ok  \tcrdx.org/oh/internal/app/painter", 12*time.Second, time.Minute, columns)
		}),
		"=== a queued host command ===\n", one(func(columns int) string { return RenderQueuedHostCommand("just check | tee check.log", columns) }),
		"=== editing a draft ===\n", golden.DrawAtEveryWidth(80, func(columns int) []string { return RenderDraftEditing("nvim", EditingTheDraft, columns) }),
	}, ""))
}

func TestGoldenCallRowsAtEveryWidth(t *testing.T) {
	bash := `{"command":"git diff --stat internal/app/call","intent":"Checking what changed in the labels"}`
	stock := `{"command":"git diff --stat internal/app/call"}`
	read := `{"path":"internal/app/call/call.go","offset":200,"limit":40}`
	refusal := "internal/app/call/call.go: no such file or directory in the workspace"
	cases := []callRowCase{
		{title: "shell", calls: []callRowCall{{"bash", bash, shellSucceeded("one", 12)}}},
		{title: "shell without an intent", calls: []callRowCall{{"bash", stock, shellSucceeded("one", 12)}}},
		{title: "shell failed", calls: []callRowCall{{"bash", bash, shellFailed("exit(1)")}}},
		{title: "shell stopped", calls: []callRowCall{{"bash", bash, callStopped("stopped", "user pressed escape")}}},
		{title: "read", calls: []callRowCall{{"read", read, readAnswered("one")}}},
		{title: "read refused", calls: []callRowCall{{"read", read, callRefused(refusal)}}},
		{title: "custom tool refused", calls: []callRowCall{{"offload", bash, callRefused(refusal)}}},
	}
	var output strings.Builder
	for _, item := range cases {
		fmt.Fprintf(&output, "=== %s ===\n", item.title)
		output.WriteString(golden.DrawAtEveryWidth(110, func(columns int) []string {
			return []string{strings.TrimRight(drawCallRows(t, item, columns, false), "\n")}
		}))
		fmt.Fprintf(&output, "=== %s, running ===\n", item.title)
		output.WriteString(golden.DrawAtEveryWidth(80, func(columns int) []string {
			return []string{strings.TrimRight(drawRunningCallRow(t, item.calls[0], columns), "\n")}
		}))
	}
	golden.Assert(t, "call-row-widths.ansi", output.String())
}

func TestGoldenFinishedTaskRowsAtEveryWidth(t *testing.T) {
	startedAt := time.Date(2026, time.October, 25, 12, 0, 0, 0, time.UTC)
	draw := func(state tasks.State, failure string, arguments string) string {
		completion, _ := taskrecord.CompletionOf(taskrecord.BuildEndedEvent(tasks.Conclusion{
			Snapshot: tasks.Snapshot{
				ID:         "contracts",
				ToolName:   "offload",
				Run:        2,
				State:      state,
				Failure:    failure,
				StartedAt:  startedAt,
				EndedAt:    startedAt.Add(14 * time.Second),
				Invocation: &tasks.Invocation{Arguments: arguments},
			},
			IsFinal: true,
		}))
		return golden.DrawAtEveryWidth(80, buildTaskRow(completion).RenderRows)
	}

	const spoken = `{"intent":"Rechecking the command contracts"}`
	golden.Assert(t, "finished-row-widths.ansi", strings.Join([]string{
		"=== finished ===\n", draw(tasks.Done, "", spoken),
		"=== finished without an intent ===\n", draw(tasks.Done, "", `{}`),
		"=== failed ===\n", draw(tasks.Failed, "exited 1 before every contract was checked", spoken),
	}, ""))
}
