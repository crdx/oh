package command

import (
	"context"
	"strings"
	"time"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tool"
)

const defaultApprovalTimeout = 5 * time.Minute

func approvalTimeout(declaration Declaration) time.Duration {
	if declaration.ApprovalTimeout <= 0 {
		return defaultApprovalTimeout
	}
	return declaration.ApprovalTimeout
}

func askFirst(ctx context.Context, declaration Declaration, arguments tool.Arguments, options Options) (bool, error) {
	if !declaration.MustAsk || options.Approve == nil {
		return false, nil
	}
	detail := argumentLines(declaration.Subject, arguments)
	if err := options.Approve(ctx, declaration.Name, "", detail, approvalTimeout(declaration)); err != nil {
		return false, stop.NotRunFrom(ctx, err)
	}
	return true, nil
}

func argumentLines(subject string, arguments tool.Arguments) string {
	schema := arguments.Schema()
	var lines []string
	if parameter := schema.Find(subject); parameter != nil && arguments.IsPresent(subject) {
		lines = append(lines, argumentLine(arguments, *parameter))
	}
	for _, parameter := range schema {
		if parameter.Name != subject && arguments.IsPresent(parameter.Name) {
			lines = append(lines, argumentLine(arguments, parameter))
		}
	}
	return strings.Join(lines, "\n")
}

func argumentLine(arguments tool.Arguments, parameter tool.Parameter) string {
	value := arguments.GetText(parameter.Name)
	if parameter.Type == tool.TypeArray {
		value = strings.Join(arguments.GetStrings(parameter.Name), ", ")
	}
	return parameter.Name + ": " + value
}
