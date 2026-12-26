package painter

import (
	"fmt"
	"time"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/toolbox/bash"
	"crdx.org/oh/pkg/ui/fit"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const hostCommandOutputIndent = "  "

var hostCommandStopHint = fmt.Sprintf(tr.StopHint, "esc")

func RenderHostCommand(command string, latestLine string, elapsedTime time.Duration, timeLimit time.Duration, columns int) []string {
	line := dynamic.RenderRunningLine(buildHostCommandLabel(command), elapsedTime, timeLimit, columns)
	rows := []string{fit.Line(
		columns,
		" ",
		fit.Part{Text: line, Least: 1, IsEssential: true, Fills: true},
		fit.Part{Text: style.Subtle(hostCommandStopHint), Yields: 1},
	)}
	if latestLine == "" || columns <= width.Of(hostCommandOutputIndent) {
		return rows
	}

	return append(rows, fit.Cut(columns, hostCommandOutputIndent+style.Subtle(latestLine)))
}

func RenderQueuedHostCommand(command string, columns int) string {
	return style.Subtle.Over(fit.Cut(columns, unsentMark+" "+buildHostCommandLabel(command).Render()))
}

func buildHostCommandLabel(command string) call.Label {
	rendering := bash.DescribeCommand(command)
	rendering.Subject = strutil.Flatten(rendering.Subject)
	return call.BuildLabelForRendering(rendering)
}
