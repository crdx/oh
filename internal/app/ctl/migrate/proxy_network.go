package migrate

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
)

const proxyNetworkDescription = "the network to run on: loopback (default, the sandbox's own) or " +
	"proxy (loopback plus a proxy out to the allowed hosts)"

var hostNetworkArgument = regexp.MustCompile(`("network"\s*:\s*)"host"`)

func replaceHostNetworkWithProxy(line map[string]json.RawMessage) error {
	if string(line["kind"]) == `"head"` {
		return changeValue(line, "meta", func(meta map[string]json.RawMessage) error {
			return changeValue(meta, "tool_definitions", offerProxyToFrozenBash)
		})
	}

	return with(line, func(event map[string]json.RawMessage) error {
		if kind, _ := parseHistoricalString(event["rendering_kind"]); kind == "bash_host_network" {
			setHistoricalString(event, "rendering_kind", "bash_proxy")
		}

		switch kind, _ := parseHistoricalString(event["kind"]); kind {
		case historicalRequestKind:
			if name, _ := parseHistoricalString(event["name"]); name == "bash" {
				return replaceHostNetworkArgument(event)
			}
		case "task_listing":
			return changeValue(event, "state", replaceHostNetworkInTasks)
		}
		return nil
	})
}

func offerProxyToFrozenBash(definitions []map[string]json.RawMessage) error {
	for _, definition := range definitions {
		if name, _ := parseHistoricalString(definition["name"]); name != "bash" {
			continue
		}
		err := changeValue(definition, "parameters", func(parameters []map[string]json.RawMessage) error {
			for _, parameter := range parameters {
				if name, _ := parseHistoricalString(parameter["name"]); name != "network" {
					continue
				}
				setHistoricalString(parameter, "description", proxyNetworkDescription)
				if err := changeValue(parameter, "values", replaceHostValue); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func replaceHostValue(values []string) error {
	if index := slices.Index(values, "host"); index >= 0 {
		values[index] = "proxy"
	}
	return nil
}

func replaceHostNetworkInTasks(tasks []map[string]json.RawMessage) error {
	for _, task := range tasks {
		if name, _ := parseHistoricalString(task["tool_name"]); name != "bash" {
			continue
		}
		if err := changeValue(task, "invocation", replaceHostNetworkArgument); err != nil {
			return err
		}
		err := changeValue(task, "previous", func(runs []map[string]json.RawMessage) error {
			for _, run := range runs {
				if err := changeValue(run, "invocation", replaceHostNetworkArgument); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func replaceHostNetworkArgument(call map[string]json.RawMessage) error {
	if arguments, isPresent := parseHistoricalString(call["arguments"]); isPresent {
		setHistoricalString(call, "arguments", hostNetworkArgument.ReplaceAllString(arguments, `$1"proxy"`))
	}
	return nil
}

func changeValue[T any](values map[string]json.RawMessage, key string, change func(T) error) error {
	raw, isPresent := values[key]
	if !isPresent {
		return nil
	}

	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("%s could not be read: %w", key, err)
	}
	if err := change(value); err != nil {
		return err
	}
	encodedValue, err := json.Marshal(value)
	if err != nil {
		return err
	}
	values[key] = encodedValue
	return nil
}
