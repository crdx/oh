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
	request := protocol.Approval{Fields: argumentFields(declaration.Subject, arguments)}
	if _, err := options.Approve(ctx, declaration.Name, request, declaration.ApprovalTimeout); err != nil {
		return false, stop.NotRunFrom(ctx, err)
	}
	return true, nil
}

func argumentFields(subject string, arguments tool.Arguments) []protocol.Field {
	schema := arguments.Schema()
	var fields []protocol.Field
	if parameter := schema.Find(subject); parameter != nil && arguments.IsPresent(subject) {
		fields = append(fields, argumentField(arguments, *parameter))
	}
	for _, parameter := range schema {
		if parameter.Name != subject && arguments.IsPresent(parameter.Name) {
			fields = append(fields, argumentField(arguments, parameter))
		}
	}
	return fields
}

func argumentField(arguments tool.Arguments, parameter tool.Parameter) protocol.Field {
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
