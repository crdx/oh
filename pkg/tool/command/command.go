package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"crdx.org/oh/internal/priority"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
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
	defaultApprovalTimeout = 5 * time.Minute
	defaultTimeLimit       = 30 * time.Second
	stopGrace              = 2 * time.Second
	strayOutputGrace       = time.Second
	toolVariable           = "OH_TOOL"
	scratchVariable        = "OH_SCRATCH_DIR"
	sessionVariable        = "OH_SESSION"
	capsVariable           = "OH_CAPS"
	approvedVariable       = "OH_APPROVED"
	approvalRequestStatus  = 75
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
	IsEditable  bool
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
}

type Options struct {
	Workspace string
	Scratch   string
	Session   string
	Approve   func(
		ctx context.Context,
		name string,
		subject string,
		editable []string,
		arguments tool.Arguments,
		timeout time.Duration,
	) (map[string]string, error)
	ApproveRequest func(
		ctx context.Context,
		name string,
		request string,
		timeout time.Duration,
	) error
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

	if self.IsEditable && self.Kind != KindString {
		return tool.Parameter{}, fmt.Errorf("%s is not a string, so it cannot be editable", self.Name)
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
	case KindIntent:
		if self.Name != tool.IntentName {
			return tool.Parameter{}, fmt.Errorf("%s is an intent, so it must be called %s", self.Name, tool.IntentName)
		}
		parameter = tool.Intent(self.Description, self.Example)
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

func argv(executable string, command []string, arguments tool.Arguments, edits map[string]string) []string {
	line := make([]string, 0, len(command)+2*len(arguments.Schema()))
	line = append(line, executable)
	line = append(line, command[1:]...)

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
			text, isEdited := edits[parameter.Name]
			if !isEdited {
				text = arguments.GetText(parameter.Name)
			}
			line = append(line, option, text)
		}
	}

	return line
}

func describe(arguments tool.Arguments, subject string) tool.CallRendering {
	rendering := tool.CallRendering{}
	var values []string

	for _, parameter := range arguments.Schema() {
		isIntent := parameter.Name == tool.IntentName && parameter.Type == tool.TypeString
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
				rendering.Intent = tool.SpokenIntent(text)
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
	isApproved := false
	var edits map[string]string
	if declaration.MustAsk && options.Approve != nil {
		values, err := options.Approve(
			ctx,
			declaration.Name,
			declaration.Subject,
			declaration.editable(),
			arguments,
			approvalTimeout,
		)
		if err != nil {
			return "", stop.NotRunFrom(ctx, err)
		}
		edits = changes(arguments, values)
		isApproved = true
	}
	line := argv(executable, declaration.Command, arguments, edits)

	attempt := execute(ctx, declaration, line, options, timeLimit, isApproved)
	if !attempt.isApprovalRequested || isApproved || options.ApproveRequest == nil {
		return withEdits(attempt.text, edits), attempt.err
	}

	if err := options.ApproveRequest(ctx, declaration.Name, attempt.request, approvalTimeout); err != nil {
		return "", stop.NotRunFrom(ctx, err)
	}

	if output := tool.LiveOutput(ctx); output != nil {
		output.Reset()
	}

	attempt = execute(ctx, declaration, line, options, timeLimit, true)
	return attempt.text, attempt.err
}

func (self Declaration) editable() []string {
	var names []string
	for _, parameter := range self.Parameters {
		if parameter.IsEditable {
			names = append(names, parameter.Name)
		}
	}
	return names
}

func changes(arguments tool.Arguments, values map[string]string) map[string]string {
	edits := map[string]string{}
	for name, value := range values {
		if parameter := arguments.Schema().Find(name); parameter != nil && arguments.IsPresent(name) &&
			parameter.Type == tool.TypeString && value != arguments.GetString(name) {
			edits[name] = value
		}
	}
	return edits
}

func withEdits(text string, edits map[string]string) string {
	names := slices.Sorted(maps.Keys(edits))
	notes := make([]string, 0, len(names)+1)
	for _, name := range names {
		notes = append(notes, fmt.Sprintf(editedNote, name, edits[name]))
	}
	if text != "" {
		notes = append(notes, text)
	}
	return strings.Join(notes, "\n\n")
}

type execution struct {
	text                string
	err                 error
	request             string
	isApprovalRequested bool
}

func execute(
	ctx context.Context,
	declaration Declaration,
	line []string,
	options Options,
	timeLimit time.Duration,
	isApproved bool,
) execution {
	if ctx.Err() != nil {
		return execution{err: stop.NotRun(ctx)}
	}
	if declaration.Group != "" && (options.IsGroupAllowed == nil || !options.IsGroupAllowed(declaration.Group)) {
		return execution{err: groupWithheld(declaration)}
	}

	var runContext context.Context
	var cancel context.CancelFunc
	if tasks.Managed(ctx) {
		runContext, cancel = context.WithCancel(ctx)
	} else {
		runContext, cancel = context.WithTimeout(ctx, timeLimit)
	}
	defer cancel()

	//nolint:gosec // the person declared this executable themselves, and every argument is its own word
	process := exec.CommandContext(context.WithoutCancel(runContext), line[0], line[1:]...)
	process.Dir = options.Workspace
	process.Stdin = nil
	process.Env = environment(process.Environ(), declaration.Name, options, isApproved)
	process.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	output, hasEscalated, wasStopped, err := runGroup(runContext, process)
	text := strings.TrimRight(output, "\n")

	if wasStopped && ctx.Err() != nil {
		note := stop.Error(ctx, "the command").Error()
		if hasEscalated {
			note += escalationNote()
		}
		return execution{text: stoppedStatus(text, note), err: stop.Error(ctx, "the command")}
	}

	if wasStopped && errors.Is(runContext.Err(), context.DeadlineExceeded) {
		note := "The command stopped (" + timeLimit.String() + " time limit reached)"
		if hasEscalated {
			note += escalationNote()
		}
		return execution{text: stoppedStatus(text, note), err: tool.CommandFailed(note)}
	}

	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		note, wasSignalled := ending(exit)
		if wasSignalled {
			return execution{text: stoppedStatus(text, note), err: tool.CommandFailed(note)}
		}
		return execution{
			text:                status(text, note),
			err:                 tool.CommandFailed(fmt.Sprintf("the command exited with status %d", exit.ExitCode())),
			request:             text,
			isApprovalRequested: exit.ExitCode() == approvalRequestStatus,
		}
	case err != nil:
		return execution{err: err}
	}

	return execution{text: text}
}

func groupWithheld(declaration Declaration) error {
	return tool.Refused(declaration.Name + " tool not granted").
		Guide("The user can grant it with ctrl+x " + declaration.Group + ".")
}

func escalationNote() string {
	return fmt.Sprintf(
		". It ignored SIGTERM, so it was sent SIGKILL after %s",
		stopGrace,
	)
}

func ending(exit *exec.ExitError) (string, bool) {
	if waitStatus, isWaitStatus := exit.Sys().(syscall.WaitStatus); isWaitStatus && waitStatus.Signaled() {
		if name := unix.SignalName(waitStatus.Signal()); name != "" {
			return "The command stopped (received " + name + ")", true
		}
		return fmt.Sprintf("The command stopped (received signal %d)", waitStatus.Signal()), true
	}

	return fmt.Sprintf("exit(%d)", exit.ExitCode()), false
}

func runGroup(ctx context.Context, process *exec.Cmd) (string, bool, bool, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", false, false, err
	}
	process.Stdout = writer
	process.Stderr = writer

	err = priority.Start(process)
	_ = writer.Close()
	if err != nil {
		_ = reader.Close()
		return "", false, false, err
	}

	output := tool.LiveOutput(ctx)
	if output == nil {
		output = &tool.OutputBuffer{}
	}
	endOfOutput := make(chan struct{})
	go func() {
		defer close(endOfOutput)
		_, _ = io.Copy(output, reader)
	}()

	group := -process.Process.Pid
	hasEscalated := false
	wasStopped := false
	processEnd := make(chan error, 1)
	go func() { processEnd <- process.Wait() }()

	select {
	case err = <-processEnd:
	case <-ctx.Done():
		select {
		case err = <-processEnd:
		default:
			wasStopped = true
			_ = syscall.Kill(group, syscall.SIGTERM)
			select {
			case err = <-processEnd:
			case <-time.After(stopGrace):
				_ = syscall.Kill(group, syscall.SIGKILL)
				hasEscalated = true
				err = <-processEnd
			}
		}
	}
	_ = syscall.Kill(group, syscall.SIGKILL)

	select {
	case <-endOfOutput:
	case <-time.After(strayOutputGrace):
		_ = reader.Close()
		<-endOfOutput
	}
	_ = reader.Close()

	return output.Report(), hasEscalated, wasStopped, err
}

func status(output string, note string) string {
	if strings.TrimSpace(output) == "" {
		return note
	}

	return note + ":\n" + output
}

func stoppedStatus(output string, note string) string {
	return stop.Report(output, errors.New(note))
}

func environment(inheritedEnvironment []string, name string, options Options, isApproved bool) []string {
	result := slices.DeleteFunc(slices.Clone(inheritedEnvironment), func(entry string) bool {
		return strings.HasPrefix(entry, scratchVariable+"=") ||
			strings.HasPrefix(entry, sessionVariable+"=") ||
			strings.HasPrefix(entry, capsVariable+"=") ||
			strings.HasPrefix(entry, approvedVariable+"=")
	})
	result = append(result, toolVariable+"="+name)
	if isApproved {
		result = append(result, approvedVariable+"=1")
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
