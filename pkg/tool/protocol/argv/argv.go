package argv

import (
	"context"
	"strings"

	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/protocol"
)

type Protocol struct{}

func (Protocol) Run(ctx context.Context, call protocol.Call) (string, error) {
	call.Line = append(call.Line, Options(call.Arguments)...)
	process, err := protocol.Launch(ctx, call, false)
	if err != nil {
		return "", err
	}
	return process.Wait(ctx, nil).Report()
}

func Options(arguments tool.Arguments) []string {
	var line []string
	for _, parameter := range arguments.Schema() {
		if !arguments.IsPresent(parameter.Name) {
			continue
		}
		option := "--" + strings.ReplaceAll(parameter.Name, "_", "-")
		switch parameter.Type {
		case tool.TypeBoolean:
			if arguments.GetBoolean(parameter.Name) {
				line = append(line, option)
			}
		case tool.TypeArray:
			for _, item := range arguments.GetStrings(parameter.Name) {
				line = append(line, option, item)
			}
		case tool.TypeString, tool.TypeInteger, tool.TypeObject:
			line = append(line, option, arguments.GetText(parameter.Name))
		}
	}
	return line
}
