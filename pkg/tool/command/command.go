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
	"crdx.org/oh/pkg/tool/drawing"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/toolbox/bash"
)

type Kind string

const (
	KindString  Kind = "string"
	KindInteger Kind = "integer"
	KindBoolean Kind = "boolean"
	KindStrings Kind = "strings"
	KindEnum    Kind = "enum"
	KindIntent  Kind = "intent"
)

var kinds = []Kind{KindString, KindInteger, KindBoolean, KindStrings, KindEnum, KindIntent}

const (
	defaultTimeLimit  = 30 * time.Second
	toolVariable      = "OH_TOOL"
	scratchVariable   = "OH_SCRATCH_DIR"
	sessionVariable   = "OH_SESSION"
	capsVariable      = "OH_CAPS"
	directoryVariable = "PWD"
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

var ErrCommandFailed = tool.ErrCommandFailed

type Parameter struct {
	Name        string
	Kind        Kind
	Description string
	Values      []string
	Example     string
	IsOptional  bool
}

type Declaration struct {
	Name        string
	Description string
	Command     []string
	Parameters  []Parameter
	Subject     string
	TimeLimit   time.Duration
	Concurrency int
	Group       string
	Version     int

	IsArgv          bool
	MustAsk         bool
	ApprovalTimeout time.Duration
	Check           func() error
}

type Options struct {
	Workspace      string
	Scratch        string
	Session        string
	Approve        func(ctx context.Context, name string, intent string, request protocol.Approval, timeout time.Duration) (map[string]string, error)
	GroupForTool   func(name string) string
	IsGroupAllowed func(group string) bool
	Caps           func() string
	Canvas         drawing.Canvas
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

	timeLimit := declaration.TimeLimit
	if timeLimit <= 0 {
		timeLimit = defaultTimeLimit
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
		DeclareRevision(strconv.Itoa(version)).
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
			buildGroupWithheldError(declaration),
		)
	}

	var pen *drawing.Pen
	if options.Canvas != nil {
		pen = drawing.NewPen(options.Canvas)
		builder = builder.DeclareState(pictureStatePrefix+declaration.Name, pen.Restore)
	}

	slots := make(chan struct{}, concurrency)

	return builder.Run(func(ctx context.Context, arguments tool.Arguments) (tool.ToolCallResult, error) {
		if err := tool.TakeSlot(ctx, slots); err != nil {
			return tool.ToolCallResult{}, stop.NotRun(ctx)
		}
		defer func() { <-slots }()
		callSketch := &sketch{pen: pen}
		output, err := run(ctx, declaration, executable, arguments, options, timeLimit, callSketch)
		if err != nil {
			return tool.ToolCallResult{Output: output}, err
		}
		return tool.ToolCallResult{Output: output, State: callSketch.state}, nil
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
		if declaration.Kind != KindIntent && strings.TrimSpace(declaration.Description) == "" {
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

	if self.Kind != KindIntent && self.Example != "" {
		return tool.Parameter{}, fmt.Errorf("%s is not an intent, so it takes no example", self.Name)
	}

	var parameter tool.Parameter

	switch self.Kind {
	case KindString:
		parameter = tool.DeclareString(self.Name, self.Description)
	case KindInteger:
		parameter = tool.DeclareInteger(self.Name, self.Description)
	case KindBoolean:
		parameter = tool.DeclareBoolean(self.Name, self.Description)
	case KindStrings:
		parameter = tool.DeclareStringArray(self.Name, self.Description)
	case KindEnum:
		if len(self.Values) == 0 {
			return tool.Parameter{}, fmt.Errorf("%s is an enum, so it needs values", self.Name)
		}
		parameter = tool.DeclareEnum(self.Name, self.Description, self.Values...)
	case KindIntent:
		if self.Name != tool.IntentName {
			return tool.Parameter{}, fmt.Errorf("%s is an intent, so it must be called %s", self.Name, tool.IntentName)
		}
		parameter = tool.DeclareIntent(self.Description, self.Example)
	}

	if self.IsOptional {
		parameter = parameter.MakeOptional()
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

func isIntent(parameter tool.Parameter) bool {
	return parameter.Name == tool.IntentName && parameter.Type == tool.TypeString
}

func getIntent(arguments tool.Arguments) string {
	parameter := arguments.GetSchema().Find(tool.IntentName)
	if parameter == nil || !isIntent(*parameter) || !arguments.IsPresent(tool.IntentName) {
		return ""
	}
	return tool.FormatIntent(arguments.GetString(tool.IntentName))
}

func describe(arguments tool.Arguments, subject string) tool.CallRendering {
	rendering := tool.CallRendering{Intent: getIntent(arguments)}
	var values []string

	for _, parameter := range arguments.GetSchema() {
		isCommand := parameter.Name == "command" && parameter.Type == tool.TypeString
		if isIntent(parameter) || isCommand {
			if subject == parameter.Name {
				subject = ""
			}
			if isCommand && arguments.IsPresent(parameter.Name) {
				rendering.Continuation = []tool.CallRendering{bash.DescribeCommand(arguments.GetString(parameter.Name))}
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
		rendering.Subject = strutil.GetFirstLine(strings.Join(values, " "))
	} else {
		rendering.Subject = strutil.GetFirstLine(arguments.GetText(subject))
		rendering.Qualifier = strutil.GetFirstLine(strings.Join(values, " "))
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
	callSketch *sketch,
) (string, error) {
	if ctx.Err() != nil {
		return "", stop.NotRun(ctx)
	}
	isApproved, err := askFirst(ctx, declaration, arguments, options)
	if err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", stop.NotRun(ctx)
	}
	if declaration.IsArgv {
		return runArgv(ctx, declaration, executable, arguments, options, timeLimit, isApproved)
	}
	if err := refuse(declaration, options); err != nil {
		return "", err
	}

	call := execution{
		Name:        declaration.Name,
		Line:        append([]string{executable}, declaration.Command[1:]...),
		Arguments:   arguments,
		Directory:   options.Workspace,
		Environment: buildEnvironment(os.Environ(), declaration.Name, options),
		TimeLimit:   timeLimit,
		Sketch:      callSketch,
	}
	if options.Approve != nil {
		call.Approve = func(ctx context.Context, request protocol.Approval) (map[string]string, error) {
			return options.ask(ctx, declaration, arguments, request)
		}
	}
	return execute(ctx, call)
}

func refuse(declaration Declaration, options Options) error {
	if declaration.Group != "" && (options.IsGroupAllowed == nil || !options.IsGroupAllowed(declaration.Group)) {
		return buildGroupWithheldError(declaration)
	}
	if declaration.Check != nil {
		return declaration.Check()
	}
	return nil
}

func buildGroupWithheldError(declaration Declaration) error {
	return tool.BuildRefusal(declaration.Name + " tool not granted").
		Guide("The user can grant it with ctrl+x " + declaration.Group + ".")
}

func buildEnvironment(inheritedEnvironment []string, name string, options Options) []string {
	result := slices.DeleteFunc(slices.Clone(inheritedEnvironment), func(entry string) bool {
		return strings.HasPrefix(entry, scratchVariable+"=") ||
			strings.HasPrefix(entry, sessionVariable+"=") ||
			strings.HasPrefix(entry, capsVariable+"=") ||
			options.Workspace != "" && strings.HasPrefix(entry, directoryVariable+"=")
	})
	result = append(result, toolVariable+"="+name)
	if options.Workspace != "" {
		result = append(result, directoryVariable+"="+options.Workspace)
	}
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
