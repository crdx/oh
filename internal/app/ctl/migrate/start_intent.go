package migrate

import "encoding/json"

func startsForgetTheIntentsOfTheirSubagents(line map[string]json.RawMessage) error {
	return with(line, func(event map[string]json.RawMessage) error {
		if string(event["kind"]) != `"tool_call_request"` {
			return nil
		}
		if name, _ := historicalString(event["name"]); name != "subagent" {
			return nil
		}
		if action, _ := historicalArgument(historicalArguments(event["arguments"]), "action"); action != "start" {
			return nil
		}

		delete(event, "intent")
		return nil
	})
}
