package migrate

import (
	"encoding/json"
	"fmt"
)

const (
	historicalPokeKind         = "harness_poke"
	historicalInstructionsKind = "harness_instructions"
	continueRequestKind        = "continue_request"
	historicalPokeMessage      = "No reply was returned; continue from where you stopped."
	renamedInstructionsKind    = "environment_instructions"
)

var oldSourceKeys = []string{
	"system_context_sources",
	"session_context_sources",
	"system_context_files",
	"project_context_files",
}

func currentKindsReplaceOldKinds(line map[string]json.RawMessage) error {
	if string(line["kind"]) == `"head"` {
		return currentSourcesReplaceOldSources(line)
	}

	return with(line, func(event map[string]json.RawMessage) error {
		if kind, _ := historicalString(event["kind"]); kind == historicalPokeKind {
			setHistoricalString(event, "kind", continueRequestKind)
		}
		return nil
	})
}

func currentSourcesReplaceOldSources(head map[string]json.RawMessage) error {
	rawMeta, hasMeta := head["meta"]
	if !hasMeta {
		return nil
	}

	var meta map[string]json.RawMessage
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return fmt.Errorf("the session metadata could not be read: %w", err)
	}

	isChanged := false
	for _, key := range oldSourceKeys {
		isRestated, err := restateOldInstructions(meta, key, "kind")
		if err != nil {
			return err
		}
		isChanged = isChanged || isRestated
	}

	isRestated, err := restateOldInstructions(meta, "system_prompt_parts", "source")
	if err != nil {
		return err
	}
	isChanged = isChanged || isRestated

	if !isChanged {
		return nil
	}

	restatedMeta, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	head["meta"] = restatedMeta

	return nil
}

func restateOldInstructions(meta map[string]json.RawMessage, key string, field string) (bool, error) {
	rawEntries, ok := meta[key]
	if !ok {
		return false, nil
	}

	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(rawEntries, &entries); err != nil {
		return false, fmt.Errorf("the %s could not be read: %w", key, err)
	}

	isChanged := false
	for _, entry := range entries {
		if value, _ := historicalString(entry[field]); value == historicalInstructionsKind {
			setHistoricalString(entry, field, renamedInstructionsKind)
			isChanged = true
		}
	}

	if !isChanged {
		return false, nil
	}

	restatedEntries, err := json.Marshal(entries)
	if err != nil {
		return false, err
	}
	meta[key] = restatedEntries

	return true, nil
}
