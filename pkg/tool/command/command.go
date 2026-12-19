package command

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/tool/protocol/argv"
	"crdx.org/oh/pkg/tool/protocol/jsonl"
	"crdx.org/oh/pkg/toolbox/bash"
)

type Kind string

const (
	KindString  Kind = "string"
	KindInteger Kind = "integer"
	KindBoolean Kind = "boolean"
	KindStrings Kind = "strings"
	KindEnum    Kind = "enum"
)

var kinds = []Kind{KindString, KindInteger, KindBoolean, KindStrings, KindEnum}

const (
	defaultApprovalTimeout = 5 * time.Minute
	defaultTimeLimit       = 30 * time.Second
	toolVariable           = "OH_TOOL"
	scratchVariable        = "OH_SCRATCH_DIR"
	sessionVariable        = "OH_SESSION"
	capsVariable           = "OH_CAPS"
)

const (
	ProtocolArgv  = "argv"
	ProtocolJSONL = "jsonl"
)

var protocols = map[string]protocol.Protocol{
	ProtocolArgv:  argv.Protocol{},
	ProtocolJSONL: jsonl.Protocol{},
}

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

var ErrCommandFailed = tool.ErrCommandFailed

type Parameter struct {
	Name        string
	Kind        Kind
	Description string
	Values      []string
	IsOptional  bool
}

type Declaration struct {
	Name            string
	Description     string
	Command         []string
	Parameters      []Parameter
	Subject         string
	TimeLimit       time.Duration
	Concurrency     int
	MustAsk         bool
	ApprovalTimeout time.Duration
	Group           string
	Version         int
	Protocol        string
}

type Options struct {
	Workspace string
	Scratch   string
	Session   string
	Approve   func(
		ctx context.Context,
		name string,
		form protocol.Form,
		timeout time.Duration,
	) (map[string]string, error)
	GroupForTool   func(name string) string
	IsGroupAllowed func(group string) bool
	Caps           func() string
}

func New(declaration Declaration, options Options) (tool.Tool, error) {
	schema, err := declaration.buildSchema()
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(declaration.Description) == "" {
		return nil, errors.New("description is empty")
	}

	if len(declaration.Command) == 0 {
		return nil, errors.New("command is empty")
	}

	executable, err := exec.LookPath(declaration.Command[0])
	if err != nil {
		return nil, fmt.Errorf("could not find %s: %w", declaration.Command[0], err)
	}

	subject := declaration.Subject
	if subject == "" && len(schema) > 0 {
		subject = schema[0].Name
	}
	if subject != "" && schema.Find(subject) == nil {
		return nil, fmt.Errorf("subject names %s, which is not a parameter", subject)
	}
	declaration.Subject = subject

	if declaration.Protocol == "" {
		declaration.Protocol = ProtocolArgv
	}
	if _, isKnown := protocols[declaration.Protocol]; !isKnown {
		return nil, fmt.Errorf(unknownProtocol, declaration.Protocol, ProtocolArgv, ProtocolJSONL)
	}

	timeLimit := declaration.TimeLimit
	if timeLimit <= 0 {
		timeLimit = defaultTimeLimit
	}
	approvalTimeout := declaration.ApprovalTimeout
	if approvalTimeout <= 0 {
		approvalTimeout = defaultApprovalTimeout
	}
	version := declaration.Version
	if version == 0 {
		version = 1
	}
	if version < 1 {
		return nil, errors.New("version is not a positive integer")
	}
	concurrency := declaration.Concurrency
	if concurrency == 0 {
		concurrency = 1
	}
	if concurrency < 1 {
		return nil, errors.New("concurrency is not a positive integer")
	}

	builder := tool.Implement(
		tool.Definition{
			Name:        declaration.Name,
			Description: strings.TrimSpace(declaration.Description),
			Schema:      schema,
		},
		func(arguments tool.Arguments) tool.CallRendering {
			return describe(arguments, subject)
		},
	).
		Decode(schema.Decode).
		Revision(strconv.Itoa(version)).
		MarksSuccess().
		TakesAtMost(func(tool.Arguments) time.Duration { return timeLimit })

	if concurrency > 1 {
		builder = builder.IsEmbarrassinglyParallel()
	}

	if declaration.Group != "" {
		builder = builder.Requires(
			func() bool {
				return options.IsGroupAllowed != nil && options.IsGroupAllowed(declaration.Group)
			},
			groupWithheld(declaration),
		)
	}

	slots := make(chan struct{}, concurrency)

	return builder.Plain(func(ctx context.Context, arguments tool.Arguments) (string, error) {
		if err := tool.TakeSlot(ctx, slots); err != nil {
			return "", stop.NotRun(ctx)
		}
		defer func() { <-slots }()
		return run(ctx, declaration, executable, arguments, options, timeLimit, approvalTimeout)
	}), nil
}

func (self Declaration) buildSchema() (tool.Schema, error) {
	if !namePattern.MatchString(self.Name) {
		return nil, fmt.Errorf("%q is not a usable tool name", self.Name)
	}

	schema := make(tool.Schema, 0, len(self.Parameters))

	for _, declaration := range self.Parameters {
		if !namePattern.MatchString(declaration.Name) {
			return nil, fmt.Errorf("%q is not a usable parameter name", declaration.Name)
		}
		if schema.Find(declaration.Name) != nil {
			return nil, fmt.Errorf("%s is declared twice", declaration.Name)
		}
		if strings.TrimSpace(declaration.Description) == "" {
			return nil, fmt.Errorf("%s has no description", declaration.Name)
		}

		parameter, err := declaration.build()
		if err != nil {
			return nil, err
		}

		schema = append(schema, parameter)
	}

	return schema, nil
}

func (self Parameter) build() (tool.Parameter, error) {
	if !slices.Contains(kinds, self.Kind) {
		return tool.Parameter{}, fmt.Errorf(
			"%s has kind %q, which is not one of: %s", self.Name, self.Kind, joinKinds(),
		)
	}

	if self.Kind != KindEnum && len(self.Values) > 0 {
		return tool.Parameter{}, fmt.Errorf("%s is not an enum, so it takes no values", self.Name)
	}

	var parameter tool.Parameter

	switch self.Kind {
	case KindString:
		parameter = tool.String(self.Name, self.Description)
	case KindInteger:
		parameter = tool.Integer(self.Name, self.Description)
	case KindBoolean:
		parameter = tool.Boolean(self.Name, self.Description)
	case KindStrings:
		parameter = tool.StringArray(self.Name, self.Description)
	case KindEnum:
		if len(self.Values) == 0 {
			return tool.Parameter{}, fmt.Errorf("%s is an enum, so it needs values", self.Name)
		}
		parameter = tool.Enum(self.Name, self.Description, self.Values...)
	}

	if self.IsOptional {
		parameter = parameter.Optional()
	}

	return parameter, nil
}

func joinKinds() string {
	names := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		names = append(names, string(kind))
	}

	return strings.Join(names, ", ")
}

func describe(arguments tool.Arguments, subject string) tool.CallRendering {
	rendering := tool.CallRendering{}
	var values []string

	for _, parameter := range arguments.Schema() {
		isIntent := parameter.Name == "intent" && parameter.Type == tool.TypeString
		isCommand := parameter.Name == "command" && parameter.Type == tool.TypeString
		if isIntent || isCommand {
			if subject == parameter.Name {
				subject = ""
			}
			if !arguments.IsPresent(parameter.Name) {
				continue
			}
			text := arguments.GetString(parameter.Name)
			if isIntent {
				rendering.Intent = bash.SpokenIntent(text)
			} else {
				rendering.Continuation = []tool.CallRendering{bash.DescribeCommand(text)}
			}
			continue
		}
		if parameter.Name == subject || !arguments.IsPresent(parameter.Name) {
			continue
		}

		if parameter.Type == tool.TypeBoolean {
			if arguments.GetBoolean(parameter.Name) {
				values = append(values, parameter.Name)
			}

			continue
		}

		if text := strings.TrimSpace(arguments.GetText(parameter.Name)); text != "" {
			values = append(values, text)
		}
	}

	if subject == "" {
		rendering.Subject = strutil.FirstLine(strings.Join(values, " "))
	} else {
		rendering.Subject = strutil.FirstLine(arguments.GetText(subject))
		rendering.Qualifier = strutil.FirstLine(strings.Join(values, " "))
	}
	if len(rendering.Continuation) > 0 {
		for _, text := range []string{rendering.Subject, rendering.Qualifier} {
			if text != "" {
				shell := &rendering.Continuation[0]
				shell.Qualifier = strings.TrimSpace(shell.Qualifier + " " + text)
			}
		}
		rendering.Subject = ""
		rendering.Qualifier = ""
	}
	return rendering
}

func run(
	ctx context.Context,
	declaration Declaration,
	executable string,
	arguments tool.Arguments,
	options Options,
	timeLimit time.Duration,
	approvalTimeout time.Duration,
) (string, error) {
	if ctx.Err() != nil {
		return "", stop.NotRun(ctx)
	}

	var ask func(ctx context.Context, form protocol.Form) (map[string]string, error)
	if options.Approve != nil {
		ask = func(ctx context.Context, form protocol.Form) (map[string]string, error) {
			return options.Approve(ctx, declaration.Name, form, approvalTimeout)
		}
	}
	if declaration.MustAsk && ask != nil {
		if _, err := ask(ctx, argumentsForm(declaration.Subject, arguments)); err != nil {
			return "", stop.NotRunFrom(ctx, err)
		}
		ask = func(_ context.Context, form protocol.Form) (map[string]string, error) { return form.Values(), nil }
	}
	if ctx.Err() != nil {
		return "", stop.NotRun(ctx)
	}
	if declaration.Group != "" && (options.IsGroupAllowed == nil || !options.IsGroupAllowed(declaration.Group)) {
		return "", groupWithheld(declaration)
	}

	call := protocol.Call{
		Line:        append([]string{executable}, declaration.Command[1:]...),
		Arguments:   arguments,
		Directory:   options.Workspace,
		Environment: environment(os.Environ(), declaration.Name, options),
		TimeLimit:   timeLimit,
		Form:        ask,
	}
	return protocols[declaration.Protocol].Run(ctx, call)
}

func argumentsForm(subject string, arguments tool.Arguments) protocol.Form {
	var form protocol.Form
	schema := arguments.Schema()
	if parameter := schema.Find(subject); parameter != nil && arguments.IsPresent(subject) {
		form.Fields = append(form.Fields, argumentField(arguments, *parameter, true))
	}
	for _, parameter := range schema {
		if parameter.Name != subject && arguments.IsPresent(parameter.Name) {
			form.Fields = append(form.Fields, argumentField(arguments, parameter, false))
		}
	}
	return form
}

func argumentField(arguments tool.Arguments, parameter tool.Parameter, isSubject bool) protocol.FormField {
	value := arguments.GetText(parameter.Name)
	if parameter.Type == tool.TypeArray {
		value = strings.Join(arguments.GetStrings(parameter.Name), ", ")
	}
	return protocol.FormField{Name: parameter.Name, Kind: protocol.FieldText, Value: value, IsSubject: isSubject}
}

func groupWithheld(declaration Declaration) error {
	return tool.Refused(declaration.Name + " tool not granted").
		Guide("The user can grant it with ctrl+x " + declaration.Group + ".")
}

func environment(inheritedEnvironment []string, name string, options Options) []string {
	result := slices.DeleteFunc(slices.Clone(inheritedEnvironment), func(entry string) bool {
		return strings.HasPrefix(entry, scratchVariable+"=") ||
			strings.HasPrefix(entry, sessionVariable+"=") ||
			strings.HasPrefix(entry, capsVariable+"=")
	})
	result = append(result, toolVariable+"="+name)
	if options.Scratch != "" {
		result = append(result, scratchVariable+"="+options.Scratch)
	}
	if options.Session != "" {
		result = append(result, sessionVariable+"="+options.Session)
	}
	if options.Caps != nil {
		result = append(result, capsVariable+"="+options.Caps())
	}
	return result
}
