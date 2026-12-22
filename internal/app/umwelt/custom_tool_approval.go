package umwelt

import (
	"context"
	"fmt"
	"strings"
	"time"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/strutil"
)

func customToolApproval(name string) approval {
	return approval{
		key:   "tool:" + name,
		label: fmt.Sprintf(tr.CustomToolQuestion, name),
	}
}

func (self approval) confirmCustomTool(
	ctx context.Context,
	broker *question.Broker,
	label string,
	detail string,
	timeout time.Duration,
) error {
	prompt := self.question(strings.Trim(strutil.PrintableLines(detail), " \n"))
	if label = strutil.Flatten(label); label != "" {
		prompt.Label = label
	}
	return self.confirmWith(ctx, broker, prompt, timeout)
}
