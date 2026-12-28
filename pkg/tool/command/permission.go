package command

import (
	"context"
	"fmt"
	"strings"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/protocol"
)

func askFirst(ctx context.Context, declaration Declaration, arguments tool.Arguments, options Options) (bool, error) {
	if !declaration.MustAsk || options.Approve == nil {
		return false, nil
	}
	request := protocol.Approval{Fields: listArgumentFields(declaration.Subject, arguments)}
	if _, err := options.ask(ctx, declaration, arguments, request); err != nil {
		return false, stop.NotRunFrom(ctx, err)
	}
	return true, nil
}

func (self Options) ask(
	ctx context.Context,
	declaration Declaration,
	arguments tool.Arguments,
	request protocol.Approval,
) (map[string]string, error) {
	return self.Approve(ctx, declaration.Name, getIntent(arguments), request, declaration.ApprovalTimeout)
}

func listArgumentFields(subject string, arguments tool.Arguments) []protocol.Field {
	schema := arguments.GetSchema()
	var fields []protocol.Field
	if parameter := schema.Find(subject); parameter != nil && !isIntent(*parameter) && arguments.IsPresent(subject) {
		fields = append(fields, buildArgumentField(arguments, *parameter))
	}
	for _, parameter := range schema {
		if parameter.Name != subject && !isIntent(parameter) && arguments.IsPresent(parameter.Name) {
			fields = append(fields, buildArgumentField(arguments, parameter))
		}
	}
	return fields
}

func buildArgumentField(arguments tool.Arguments, parameter tool.Parameter) protocol.Field {
	value := arguments.GetText(parameter.Name)
	if parameter.Type == tool.TypeArray {
		value = strings.Join(arguments.GetStrings(parameter.Name), ", ")
	}
	return protocol.Field{Name: parameter.Name, Value: value}
}

type approver struct {
	ask   func(ctx context.Context, request protocol.Approval) (map[string]string, error)
	edits []string
}

func (self *approver) approve(ctx context.Context, request protocol.Approval) (map[string]string, error) {
	values, err := self.ask(ctx, request)
	if err != nil {
		return nil, err
	}
	for _, field := range request.Fields {
		if value := values[field.Name]; value != field.Value {
			self.edits = append(self.edits, fmt.Sprintf(editedNote, field.Name, value))
		}
	}
	return values, nil
}

func (self *approver) report(output string) string {
	if output != "" {
		return strings.Join(append(self.edits, output), "\n\n")
	}
	return strings.Join(self.edits, "\n\n")
}
