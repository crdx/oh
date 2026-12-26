package migrate

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	historicalIntroducesKey       = "introduces"
	historicalTaskNameArgument    = "task_name"
	historicalBackgroundParameter = "background"
	historicalRequestKind         = "tool_call_request"
	historicalResultKind          = "tool_call_result"
	historicalPendingStatus       = "info"
	historicalSuccessStatus       = "success"
	taskKey                       = "task"
)

var historicalReceipts = []*regexp.Regexp{
	regexp.MustCompile(`^backgrounded \(named "([^"]+)"(?:, run \d+)?\); end your turn to wait$`),
	regexp.MustCompile(`^backgrounded \(([^\s()"]+)\)(?:; end your turn to wait)?$`),
	regexp.MustCompile(`^scheduled as (\S+)$`),
	regexp.MustCompile(`^task (\S+) scheduled$`),
	regexp.MustCompile(`^task (\S+) is scheduled; use task to inspect or stop it$`),
	regexp.MustCompile(`^task (\S+) continues in the background; use task to inspect or stop it$`),
	regexp.MustCompile(`^moved to the background as (\S+)$`),
}

var (
	historicalJobStatus = regexp.MustCompile(`^([^\s:]+): `)
	historicalTaskName  = regexp.MustCompile(`^[a-z0-9-]{1,10}$`)
)

var historicalRefusals = []string{
	"task_name and forward_port require background=true",
	"forward_port requires the sandbox loopback network",
	"host-network access refused; command did not run",
}

const historicalConfinementRefusal = "the shell cannot be confined: "

type historicalTaskCall struct {
	toolName       string
	introducedName string
	askedName      string
}

func addCallsToTasks(lines []map[string]json.RawMessage) ([]map[string]json.RawMessage, error) {
	if len(lines) == 0 {
		return lines, nil
	}

	capableTools, err := listHistoricalTaskCapableTools(lines[0])
	if err != nil {
		return nil, err
	}

	calls := map[string]historicalTaskCall{}
	for _, line := range lines[1:] {
		err := with(line, func(event map[string]json.RawMessage) error {
			id, hasID := parseHistoricalString(event["id"])
			if !hasID {
				return nil
			}

			switch kind, _ := parseHistoricalString(event["kind"]); kind {
			case historicalRequestKind:
				calls[id] = historicalTaskCallOf(event)
				delete(event, historicalIntroducesKey)
			case historicalResultKind:
				call, isPaired := calls[id]
				if !isPaired {
					return nil
				}
				if name := historicalTaskOf(call, event, capableTools); name != "" {
					setHistoricalString(event, taskKey, name)
				}
			}

			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	return lines, nil
}

func historicalTaskCallOf(request map[string]json.RawMessage) historicalTaskCall {
	call := historicalTaskCall{}
	call.toolName, _ = parseHistoricalString(request["name"])
	call.introducedName, _ = parseHistoricalString(request[historicalIntroducesKey])
	call.askedName, _ = readHistoricalArgument(parseHistoricalArguments(request["arguments"]), historicalTaskNameArgument)

	return call
}

func historicalTaskOf(call historicalTaskCall, result map[string]json.RawMessage, capableTools []string) string {
	status, _ := parseHistoricalString(result["status"])
	text, _ := parseHistoricalString(result["text"])
	firstLine, _, _ := strings.Cut(text, "\n")

	switch {
	case call.introducedName != "":
		if status != historicalSuccessStatus {
			return ""
		}
		if match := historicalJobStatus.FindStringSubmatch(firstLine); match != nil {
			return match[1]
		}
		return call.introducedName
	case status == historicalPendingStatus:
		for _, receipt := range historicalReceipts {
			if match := receipt.FindStringSubmatch(firstLine); match != nil {
				return match[1]
			}
		}
	}

	isNamed := historicalTaskName.MatchString(call.askedName) && slices.Contains(capableTools, call.toolName)
	isRefused := slices.Contains(historicalRefusals, text) || strings.HasPrefix(text, historicalConfinementRefusal)
	if !isNamed || isRefused {
		return ""
	}

	return call.askedName
}

func listHistoricalTaskCapableTools(head map[string]json.RawMessage) ([]string, error) {
	rawMeta, hasMeta := head["meta"]
	if !hasMeta {
		return nil, nil
	}

	var meta struct {
		Definitions []struct {
			Name       string `json:"name"`
			Parameters []struct {
				Name string `json:"name"`
			} `json:"parameters"`
		} `json:"tool_definitions"`
	}
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return nil, fmt.Errorf("the session metadata could not be read: %w", err)
	}

	var capableTools []string
	for _, definition := range meta.Definitions {
		for _, parameter := range definition.Parameters {
			if parameter.Name == historicalBackgroundParameter {
				capableTools = append(capableTools, definition.Name)
			}
		}
	}

	return capableTools, nil
}
