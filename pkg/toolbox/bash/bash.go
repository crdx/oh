package bash

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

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
	ProxyNetwork    Network = "proxy"

	bashRenderingKind  = "bash"
	proxyRenderingKind = "bash_proxy"
)

type Args struct {
	Command string  `json:"command"`
	Intent  string  `json:"intent,omitempty"`
	Network Network `json:"network,omitempty"`
}

const Name = "bash"

func New(
	root *file.Root,
	buildPolicy func(context.Context) (sandbox.Policy, error),
	openProxy func(ctx context.Context, command string, intent string) (string, func(), error),
	runner sandbox.Runner,
	hasNetworkChoice bool,
) tool.Tool {
	schema := tool.Schema{
		tool.DeclareString("command", "the command line"),
		tool.DeclareIntent("what you are doing", "Regenerating every golden in the scratch copy"),
	}
	if hasNetworkChoice {
		schema = append(schema, tool.DeclareEnum(
			"network",
			"the network to run on: loopback (default, the sandbox's own) or proxy (loopback plus a proxy out to the allowed hosts)",
			string(LoopbackNetwork),
			string(ProxyNetwork),
		).MakeOptional())
	}

	return tool.Implement(
		tool.Definition{
			Name:        Name,
			Description: "run a shell command",
			Schema:      schema,
		},
		Describe,
	).
		DefaultsTo(buildDefaultRendering()).
		Validate(func(args Args) error { return validate(args, hasNetworkChoice) }).
		DeclareSyntaxFrom("bash", findEmphasisSource).
		MarksSuccess().
		IsRestartable().
		Exec(func(ctx context.Context, args Args) (string, tool.ToolCallMetrics, error) {
			policy, err := buildPolicy(ctx)
			if err != nil {
				return "", tool.ToolCallMetrics{}, stop.NotRunFrom(ctx, err)
			}
			if hasNetworkChoice && args.Network == ProxyNetwork {
				address, closeProxy, err := openProxy(ctx, args.Command, tool.FormatSpokenIntent(args.Intent))
				if err != nil {
					return "", tool.ToolCallMetrics{}, stop.NotRunFrom(ctx, err)
				}
				defer closeProxy()
				policy = throughProxy(policy, address)
			}
			return exec(ctx, runner, root, policy, args)
		})
}

func throughProxy(policy sandbox.Policy, address string) sandbox.Policy {
	for _, name := range []string{"http_proxy", "https_proxy", "HTTP_PROXY", "HTTPS_PROXY"} {
		policy = policy.WithSetEnv(name, address)
	}
	for _, name := range []string{"no_proxy", "NO_PROXY"} {
		policy = policy.WithSetEnv(name, "localhost,127.0.0.1,::1")
	}
	return policy
}

func ProtectPolicy(policy sandbox.Policy) sandbox.Policy {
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
	rendering.Intent = tool.FormatSpokenIntent(args.Intent)
	if args.Network == ProxyNetwork {
		rendering.Kind = proxyRenderingKind
	}
	return rendering
}

func DescribeCommand(command string) tool.CallRendering {
	subject := bashlayout.LayOutLine(command)

	rendering := buildDefaultRendering()
	rendering.Subject = subject
	rendering.Qualifier = formatSpread(command)
	rendering.Emphasis = tool.Emphasis{
		Kind:   tool.EmphasisSyntax,
		Value:  "bash",
		Source: findEmphasisSource(Args{Command: command}, subject),
	}
	return rendering
}

func buildDefaultRendering() tool.CallRendering {
	return tool.CallRendering{
		Kind:       bashRenderingKind,
		ShowOutput: true,
	}
}

func findEmphasisSource(args Args, subject string) string {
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
	case "", LoopbackNetwork, ProxyNetwork:
	default:
		return fmt.Errorf(
			"network must be %q or %q (got %q)",
			LoopbackNetwork, ProxyNetwork, args.Network,
		)
	}

	return nil
}

func parse(command string) (*syntax.File, error) {
	return syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
}

func formatSpread(command string) string {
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
	if output := tool.GetLiveOutput(ctx); output != nil {
		result, err = runLive(ctx, runner, root, policy, args, output)
	} else {
		result, err = runner.Run(ctx, root.GetName(), args.Command, policy)
	}
	metrics := tool.ToolCallMetrics{
		Kind:       tool.MetricResources,
		CPUTime:    result.CPUTime,
		PeakMemory: result.PeakMemory,
	}
	if err != nil {
		return measure(noteUnfinished(result.Output, err), &metrics), metrics, err
	}

	reportText := measure(report(result, policy), &metrics)

	if result.ExitCode != 0 {
		return reportText, metrics, tool.BuildCommandFailure(sandbox.FormatFailureReason(result))
	}

	return reportText, metrics, nil
}

func runLive(
	ctx context.Context,
	runner sandbox.Runner,
	root *file.Root,
	policy sandbox.Policy,
	args Args,
	output *tool.OutputBuffer,
) (sandbox.Result, error) {
	process, err := runner.Start(ctx, root.GetName(), args.Command, policy, output)
	if err != nil {
		return sandbox.Result{}, err
	}
	var result sandbox.Result
	if err = tool.Launch(ctx); err != nil {
		process.Stop()
		result, _ = process.Wait()
	} else {
		result, err = process.Wait()
	}
	result.Output = output.Report()
	return result, err
}

func measure(reportText string, metrics *tool.ToolCallMetrics) string {
	metrics.Lines = int64(len(strutil.SplitLines(reportText)))
	metrics.Bytes = int64(len(reportText))
	metrics.TotalBytes = metrics.Bytes

	return reportText
}

func noteUnfinished(output string, err error) string {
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

	overrunNote := sandbox.FormatOverrunNotice(result, policy)

	switch killedNote := sandbox.FormatKillNotice(result, policy); {
	case killedNote != "":
		parts = append(parts, killedNote)
	case policy.Yolo:
	case matches(output, denials):
		parts = append(parts, formatNote(policy))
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

func formatNote(policy sandbox.Policy) string {
	lines := []string{
		"note: this command ran in a sandbox.",
		"only a network=proxy call can access other networks, and only through its proxy.",
		"writable: " + strings.Join(policy.Write, ", "),
	}

	if len(policy.Read) > 0 {
		lines = append(lines, "readable: "+strings.Join(policy.Read, ", "))
	}

	return strings.Join(lines, "\n")
}
