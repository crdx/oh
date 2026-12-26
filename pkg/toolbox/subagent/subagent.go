package subagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tool"
)

const Name = "subagent"

var ErrWithheld = tool.BuildRefusal("subagents not granted").Guide("The user can grant them with ctrl+x s.")

const (
	Start  = "start"
	Send   = "send"
	Status = "status"
	Output = "output"
	Stop   = "stop"
	List   = "list"
	Models = "models"
)

type Task struct {
	Model     string `json:"model"`
	Prompt    string `json:"prompt"`
	Intent    string `json:"intent"`
	Workspace string `json:"workspace,omitempty"`
	Alias     string `json:"name,omitempty"`
}

func FormatMention(name string) string {
	return Name + ":" + name
}

type Args struct {
	Action       string   `json:"action"`
	Names        []string `json:"names,omitempty"`
	Name         string   `json:"name,omitempty"`
	Message      string   `json:"message,omitempty"`
	Intent       string   `json:"intent,omitempty"`
	SystemPrompt string   `json:"system_prompt,omitempty"`
	Subagents    []Task   `json:"subagents,omitempty"`
}

type Manager interface {
	Start(ctx context.Context, systemPrompt string, tasks []Task) (string, error)
	Send(ctx context.Context, name string, message string) (string, error)
	Broadcast(ctx context.Context, message string) ([]string, error)
	DescribeStatus(names []string) (string, error)
	CollectOutput(names []string) (string, error)
	Stop(names []string) (string, error)
	List() string
	DescribeModels() string
}

func New(manager Manager, isAllowed func() bool) tool.Tool {
	groupIntent := tool.DeclareIntent("what this group of subagents is for", "Reviewing every package for missed errors").MakeOptional()
	groupIntent.Description += " (for start)"
	definition := tool.Definition{
		Name: Name,
		Description: "start independent subagents with a shared optional system prompt and individual tasks, " +
			"send one a message, which a running subagent reads once its current step finishes and a finished one takes as a follow-up, " +
			"or send every running subagent the same message by leaving out the name, " +
			"and inspect or control them by name, or by the alias a task gave its subagent; " +
			"call models to list the valid selections, then give every task one of them exactly as listed; " +
			"a follow-up keeps the model the subagent started on; " +
			"only a limited number run at once, and start says how many are running against the limit; " +
			"a subagent knows only a short description of its sandbox, your system_prompt, any system prompt configured for its listed model, and its prompt: " +
			"none of your instructions, context files or conversation reach it, so give it everything it needs; " +
			"each subagent can read but not write its workspace, and has a shell only while you do, " +
			"it can also read your configured read, home, and executable search paths, " +
			"but not your configured write paths or anything granted during this session, " +
			"writing only to its own scratch, which is subagents/<name> inside your scratch but which it calls /tmp, " +
			"so a /tmp path it reports may mean your /tmp/subagents/<name>/...; " +
			"it reads the rest of your scratch only where one of those configured paths covers it, " +
			"so otherwise put what it needs in its prompt, " +
			"or, for a follow-up, write files into your /tmp/subagents/<name> and refer to them by the /tmp paths it sees; " +
			"never trust an answer blindly: however confident, it is an unverified claim that may be wrong, " +
			"miss part of its task, or describe checks it never ran, " +
			"so before you act on it or pass it on, verify what matters yourself, " +
			"such as by opening files it reports, rerunning key commands, or reading the code it cites; " +
			"a finished subagent's answer, and any message a running one sends you, reaches you on its own, between your tool calls while you work " +
			"or by waking you once you have ended your turn, so carry on or end your turn rather than waiting or polling for it",
		Schema: tool.Schema{
			tool.DeclareEnum("action", "what to do", Start, Send, Status, Output, Stop, List, Models),
			tool.DeclareStringArray("names", "the subagents for status, output, or stop, by name or alias; empty means all of them").MakeOptional(),
			tool.DeclareString("name", "the subagent to send a message to, by name or alias (for send); absent means every running subagent").MakeOptional(),
			tool.DeclareString("message", "the message to send (for send)").MakeOptional(),
			groupIntent,
			tool.DeclareString("system_prompt", "the only instructions every subagent shares, beside a short description of its sandbox (for start)").MakeOptional(),
			tool.DeclareObjectArray("subagents", "one task per independent subagent (for start)", tool.Schema{
				tool.DeclareString("model", "one selection exactly as action=models lists it"),
				tool.DeclareString("prompt", "the whole task for this subagent, with whatever context it needs"),
				tool.DeclareIntent("what this subagent is for", "Reviewing the parser for missed errors"),
				tool.DeclareString("workspace", "the subagent's read-only workspace, any directory you can read outside your /tmp; absent means yours").MakeOptional(),
				tool.DeclareString("name", "an optional alias of your own for this subagent, unique in this session, which works anywhere its given name does").MakeOptional(),
			}).MakeOptional(),
		},
	}
	return tool.Implement(definition, Describe).Decode(decode).Validate(validate).Requires(isAllowed, ErrWithheld).RunPlain(func(ctx context.Context, args Args) (string, error) {
		if ctx.Err() != nil {
			return "", stop.NotRun(ctx)
		}
		output, err := act(ctx, manager, args)
		if err != nil {
			return output, stop.BuildErrorFrom(ctx, "the subagent request", err)
		}
		return output, nil
	})
}

func act(ctx context.Context, manager Manager, args Args) (string, error) {
	switch args.Action {
	case Start:
		tasks := slices.Clone(args.Subagents)
		for index := range tasks {
			tasks[index].Intent = tool.FormatSpokenIntent(tasks[index].Intent)
			tasks[index].Alias = strings.TrimSpace(tasks[index].Alias)
		}
		return manager.Start(ctx, args.SystemPrompt, tasks)
	case Send:
		if args.Name == "" {
			return broadcast(ctx, manager, args.Message)
		}
		return manager.Send(ctx, args.Name, args.Message)
	case Status:
		return manager.DescribeStatus(args.Names)
	case Output:
		return manager.CollectOutput(args.Names)
	case Stop:
		return manager.Stop(args.Names)
	case List:
		return manager.List(), nil
	case Models:
		return manager.DescribeModels(), nil
	}
	return "", errors.New("unknown subagent action")
}

var statusActions = []string{Start, Send, Status, Stop}

func Describe(args Args) tool.CallRendering {
	rendering := tool.CallRendering{
		Kind:          Name + "_" + args.Action,
		ReportsStatus: slices.Contains(statusActions, args.Action),
	}
	switch args.Action {
	case Start:
		rendering.Subject = formatStartSubject(args)
		rendering.Intent = tool.FormatSpokenIntent(args.Intent)
	case Send:
		rendering.Subject = args.Name
		rendering.Mentions = listMentions([]string{args.Name})
		if args.Name == "" {
			rendering.Subject = "all"
			rendering.Mentions = nil
		}
	case List:
		rendering.Subject = "subagents"
	case Models:
		rendering.Subject = "models"
	case Status, Output, Stop:
		rendering.Subject = formatNames(args.Names, ", ")
		rendering.Mentions = listMentions(args.Names)
	}
	return rendering
}

func broadcast(ctx context.Context, manager Manager, message string) (string, error) {
	names, err := manager.Broadcast(ctx, message)
	if err != nil {
		return "", err
	}
	if len(names) == 1 {
		return "queued for " + names[0], nil
	}
	return "queued for " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1], nil
}

func formatStartSubject(args Args) string {
	if len(args.Subagents) == 1 {
		if args.Subagents[0].Model != "" {
			return "subagent · " + args.Subagents[0].Model
		}
		return "subagent"
	}
	subject := fmt.Sprintf("%d subagents", len(args.Subagents))
	if len(args.Subagents) == 0 {
		return subject
	}
	if selections := groupSelections(args.Subagents); len(selections) > 0 {
		subject += " · " + strings.Join(selections, ", ")
	}
	return subject
}

func groupSelections(tasks []Task) []string {
	var models []string
	counts := map[string]int{}
	for _, task := range tasks {
		if task.Model == "" {
			continue
		}
		if counts[task.Model] == 0 {
			models = append(models, task.Model)
		}
		counts[task.Model]++
	}
	selections := make([]string, 0, len(models))
	for _, model := range models {
		if counts[model] > 1 {
			selections = append(selections, fmt.Sprintf("%d× %s", counts[model], model))
			continue
		}
		selections = append(selections, model)
	}
	return selections
}

func formatNames(names []string, separator string) string {
	if len(names) == 0 {
		return "all"
	}
	return strings.Join(names, separator)
}

func listMentions(names []string) []string {
	var mentionNames []string
	for _, name := range names {
		mentionNames = append(mentionNames, FormatMention(name))
	}
	return mentionNames
}

func decode(raw string) (Args, error) {
	var args Args
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return args, fmt.Errorf("could not parse the arguments: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return args, errors.New("more than one argument object or invalid trailing text")
	}
	return args, nil
}

func validate(args Args) error {
	isStart := args.Action == Start
	isSend := args.Action == Send
	switch args.Action {
	case Start:
		if len(args.Subagents) == 0 {
			return errors.New("start requires a nonempty subagents list")
		}
		if strings.TrimSpace(args.Intent) == "" {
			return errors.New("start requires a nonempty intent")
		}
		var aliases []string
		for index, task := range args.Subagents {
			if alias := strings.TrimSpace(task.Alias); alias != "" {
				if slices.Contains(aliases, alias) {
					return fmt.Errorf("subagents[%d].name %q is given to another subagent", index, alias)
				}
				aliases = append(aliases, alias)
			}
			if strings.TrimSpace(task.Model) == "" {
				return fmt.Errorf("subagents[%d].model is required; call action=models for valid selections", index)
			}
			if strings.TrimSpace(task.Prompt) == "" {
				return fmt.Errorf("subagents[%d].prompt is empty", index)
			}
			if strings.TrimSpace(task.Intent) == "" {
				return fmt.Errorf("subagents[%d].intent is empty", index)
			}
		}
	case Send:
		if strings.TrimSpace(args.Message) == "" {
			return errors.New("send requires a nonempty message")
		}
	case Status, Output, Stop, List, Models:
	default:
		return fmt.Errorf("unknown subagent action %q", args.Action)
	}
	if (args.Action == List || args.Action == Models) && len(args.Names) > 0 {
		return fmt.Errorf("%s takes no names", args.Action)
	}
	if (isStart || isSend) && len(args.Names) > 0 {
		return errors.New("names is for status, output, and stop")
	}
	if !isSend && (args.Name != "" || args.Message != "") {
		return errors.New("name and message require action=send")
	}
	if !isStart && (args.Intent != "" || args.SystemPrompt != "" || len(args.Subagents) != 0) {
		return errors.New("intent, system_prompt and subagents require action=start")
	}
	return nil
}
