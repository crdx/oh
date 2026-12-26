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
	rows := []string{renderRunningHostCommand(command, elapsedTime, timeLimit, columns)}

	room := columns - width.Of(hostCommandOutputIndent)
	if latestLine == "" || room < 1 {
		return rows
	}

	return append(rows, hostCommandOutputIndent+style.Subtle(width.Elide(latestLine, room)))
}

func RenderQueuedHostCommand(command string, columns int) string {
	return style.Subtle.Over(width.Elide("⏳ "+buildHostCommandLabel(command).Render(), columns))
}

func renderRunningHostCommand(command string, elapsedTime time.Duration, timeLimit time.Duration, columns int) string {
	label := buildHostCommandLabel(command)
	line := dynamic.RenderRunningLine(label, elapsedTime, timeLimit, 0)

	gap := columns - style.MeasureWidth(line) - style.MeasureWidth(hostCommandStopHint)
	if gap < 1 {
		return dynamic.RenderRunningLine(label, elapsedTime, timeLimit, columns)
	}

	return line + strings.Repeat(" ", gap) + style.Subtle(hostCommandStopHint)
}

func buildHostCommandLabel(command string) call.Label {
	rendering := bash.DescribeCommand(command)
	rendering.Subject = strutil.Flatten(rendering.Subject)
	return call.BuildLabelForRendering(rendering)
}
