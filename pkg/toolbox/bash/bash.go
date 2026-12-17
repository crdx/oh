package bash

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"mvdan.cc/sh/v3/syntax"

	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/internal/util/pathutil"
	"crdx.org/oh/pkg/bashlayout"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool"
)

type Network string

const (
	LoopbackNetwork Network = "loopback"
	HostNetwork     Network = "host"

	bashRenderingKind        = "bash"
	hostNetworkRenderingKind = "bash_host_network"
)

type Args struct {
	Command string  `json:"command"`
	Intent  string  `json:"intent,omitempty"`
	Network Network `json:"network,omitempty"`
}

const Name = "bash"

const IntentDescription = `what you are doing, as a 5 to 7 word phrase opening with a capitalised -ing verb, such as "Regenerating every golden in the scratch copy"`

func IsRenderingKind(kind string) bool {
	return kind == bashRenderingKind || kind == hostNetworkRenderingKind
}

func SpokenIntent(intent string) string {
	runes := []rune(strings.TrimSpace(intent))
	if len(runes) == 0 {
		return ""
	}

	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func New(
	root *file.Root,
	buildPolicy func(context.Context) (sandbox.Policy, error),
	approveNetwork func(ctx context.Context, command string, intent string) error,
	runner sandbox.Runner,
	hasNetworkChoice bool,
) tool.Tool {
	schema := tool.Schema{
		tool.String("command", "the command line"),
		tool.String("intent", IntentDescription),
	}
	if hasNetworkChoice {
		schema = append(schema, tool.Enum(
			"network",
			"the networking state available to run on: loopback (default, your sandbox env) or host (the user's)",
			string(LoopbackNetwork),
			string(HostNetwork),
		).Optional())
	}

	return tool.Implement(
		tool.Definition{
			Name:        Name,
			Description: "run a shell command",
			Schema:      schema,
		},
		Describe,
	).
		DefaultsTo(defaultRendering()).
		Validate(func(args Args) error { return validate(args, hasNetworkChoice) }).
		SyntaxFrom("bash", emphasisSource).
		MarksSuccess().
		Exec(func(ctx context.Context, args Args) (string, tool.ToolCallMetrics, error) {
			isHostNetwork := hasNetworkChoice && args.Network == HostNetwork
			if isHostNetwork {
				if err := approveNetwork(ctx, args.Command, SpokenIntent(args.Intent)); err != nil {
					return "", tool.ToolCallMetrics{}, stop.NotRunFrom(ctx, err)
				}
			}
			policy, err := buildPolicy(ctx)
			if err != nil {
				return "", tool.ToolCallMetrics{}, stop.NotRunFrom(ctx, err)
			}
			policy.Network = isHostNetwork
			return exec(ctx, runner, root, policy, args)
		})
}

func ProtectedPolicy(policy sandbox.Policy) sandbox.Policy {
	var readOnlyPaths []string
	for _, path := range policy.Write {
		gitDir := filepath.Join(path, ".git")

		if pathutil.Exists(gitDir) && !slices.Contains(policy.Read, gitDir) && !slices.Contains(readOnlyPaths, gitDir) {
			readOnlyPaths = append(readOnlyPaths, gitDir)
		}
	}

	return policy.WithRead(readOnlyPaths...)
}

func Describe(args Args) tool.CallRendering {
	rendering := DescribeCommand(args.Command)
	rendering.Intent = SpokenIntent(args.Intent)
	if args.Network == HostNetwork {
		rendering.Kind = hostNetworkRenderingKind
	}
	return rendering
}

func DescribeCommand(command string) tool.CallRendering {
	subject := bashlayout.Line(command)

	rendering := defaultRendering()
	rendering.Subject = subject
	rendering.Qualifier = spread(command)
	rendering.Emphasis = tool.Emphasis{
		Kind:   tool.EmphasisSyntax,
		Value:  "bash",
		Source: emphasisSource(Args{Command: command}, subject),
	}
	return rendering
}

func defaultRendering() tool.CallRendering {
	return tool.CallRendering{
		Kind:       bashRenderingKind,
		ShowOutput: true,
	}
}

func emphasisSource(args Args, subject string) string {
	source := strings.TrimSpace(args.Command)
	if strings.ContainsAny(source, "\r\n") && strings.HasPrefix(source, subject) {
		return source
	}

	return ""
}

func validate(args Args, hasNetworkChoice bool) error {
	if strings.TrimSpace(args.Command) == "" {
		return errors.New("command is required")
	}

	if _, err := parse(args.Command); err != nil {
		return fmt.Errorf("invalid Bash command: %w", err)
	}

	if !hasNetworkChoice {
		return nil
	}

	switch args.Network {
	case "", LoopbackNetwork, HostNetwork:
	default:
		return fmt.Errorf(
			"network must be %q or %q (got %q)",
			LoopbackNetwork, HostNetwork, args.Network,
		)
	}

	return nil
}

func parse(command string) (*syntax.File, error) {
	return syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
}

func spread(command string) string {
	if lines := strings.Count(strings.TrimRight(command, "\n"), "\n") + 1; lines > 1 {
		return fmt.Sprintf("%dL", lines)
	}

	return ""
}

func exec(
	ctx context.Context,
	runner sandbox.Runner,
	root *file.Root,
	policy sandbox.Policy,
	args Args,
) (string, tool.ToolCallMetrics, error) {
	if err := root.VerifyPath(); err != nil {
		return "", tool.ToolCallMetrics{}, fmt.Errorf("the workspace changed on disk: %w", err)
	}
	var result sandbox.Result
	var err error
	if output := tool.LiveOutput(ctx); output != nil {
		result, err = runLive(ctx, runner, root, policy, args, output)
	} else {
		result, err = runner.Run(ctx, root.Name(), args.Command, policy)
	}
	metrics := tool.ToolCallMetrics{
		Kind:       tool.MetricResources,
		CPUTime:    result.CPUTime,
		PeakMemory: result.PeakMemory,
	}
	if err != nil {
		return measured(unfinished(result.Output, err), &metrics), metrics, err
	}

	reportText := measured(report(result, policy), &metrics)

	if result.ExitCode != 0 {
		return reportText, metrics, tool.CommandFailed(sandbox.FailureReason(result))
	}

	return reportText, metrics, nil
}

var ErrCommandFailed = tool.ErrCommandFailed

func runLive(
	ctx context.Context,
	runner sandbox.Runner,
	root *file.Root,
	policy sandbox.Policy,
	args Args,
	output *tool.OutputBuffer,
) (sandbox.Result, error) {
	process, err := runner.Start(ctx, root.Name(), args.Command, policy, output)
	if err != nil {
		return sandbox.Result{}, err
	}
	var result sandbox.Result
	if err = tool.Launched(ctx); err != nil {
		process.Stop()
		result, _ = process.Wait()
	} else {
		result, err = process.Wait()
	}
	result.Output = output.Report()
	return result, err
}

func measured(reportText string, metrics *tool.ToolCallMetrics) string {
	metrics.Lines = int64(len(strutil.Lines(reportText)))
	metrics.Bytes = int64(len(reportText))
	metrics.TotalBytes = metrics.Bytes

	return reportText
}

func unfinished(output string, err error) string {
	if strings.TrimSpace(output) == "" {
		return ""
	}

	return strings.TrimRight(output, "\n") + "\nnote: " + strings.TrimSuffix(err.Error(), ".") + "."
}

func report(result sandbox.Result, policy sandbox.Policy) string {
	output := result.Output

	if result.ExitCode == 0 {
		return output
	}

	status := fmt.Sprintf("exit(%d)", result.ExitCode)
	if output != "" {
		status += ":"
	}

	parts := []string{status}
	if output != "" {
		parts = append(parts, output)
	}

	overrunNote := sandbox.OverrunNotice(result, policy)

	switch killedNote := sandbox.KillNotice(result, policy); {
	case killedNote != "":
		parts = append(parts, killedNote)
	case policy.Yolo:
	case matches(output, denials):
		parts = append(parts, note(policy))
	case overrunNote != "":
		parts = append(parts, overrunNote)
	}

	return strings.Join(parts, "\n")
}

var denials = []string{
	"Permission denied",
	"Operation not permitted",
	"Address family not supported",
}

func matches(output string, wordings []string) bool {
	for _, wording := range wordings {
		if strings.Contains(output, wording) {
			return true
		}
	}

	return false
}

func note(policy sandbox.Policy) string {
	reach := "external networks and the host's loopback interface are unavailable."
	if policy.Network {
		reach = "this command ran on the host network."
	}

	lines := []string{
		"note: this command ran in a sandbox.",
		reach,
		"writable: " + strings.Join(policy.Write, ", "),
	}

	if len(policy.Read) > 0 {
		lines = append(lines, "readable: "+strings.Join(policy.Read, ", "))
	}

	return strings.Join(lines, "\n")
}
