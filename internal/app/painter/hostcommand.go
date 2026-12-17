package painter

import (
	"fmt"
	"strings"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/toolbox/bash"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const hostCommandOutputIndent = "  "

var hostCommandStopHint = fmt.Sprintf(tr.StopHint, "esc")

func RenderHostCommand(command string, latestLine string, elapsedTime time.Duration, timeLimit time.Duration, columns int) []string {
	rows := []string{runningHostCommand(command, elapsedTime, timeLimit, columns)}

	room := columns - width.Of(hostCommandOutputIndent)
	if latestLine == "" || room < 1 {
		return rows
	}

	return append(rows, hostCommandOutputIndent+style.Subtle(width.Elide(latestLine, room)))
}

func RenderQueuedHostCommand(command string, columns int) string {
	return style.Subtle.Over(width.Elide("⏳ "+hostCommandLabel(command).Render(), columns))
}

func runningHostCommand(command string, elapsedTime time.Duration, timeLimit time.Duration, columns int) string {
	label := hostCommandLabel(command)
	line := dynamic.RunningLine(label, elapsedTime, timeLimit, 0)

	gap := columns - style.Width(line) - style.Width(hostCommandStopHint)
	if gap < 1 {
		return dynamic.RunningLine(label, elapsedTime, timeLimit, columns)
	}

	return line + strings.Repeat(" ", gap) + style.Subtle(hostCommandStopHint)
}

func hostCommandLabel(command string) call.Label {
	rendering := bash.DescribeCommand(command)
	rendering.Subject = strutil.Flatten(rendering.Subject)
	return call.LabelForRendering(rendering)
}
