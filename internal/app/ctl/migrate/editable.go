package migrate

import (
	"errors"
	"reflect"
	"regexp"
	"strings"
)

const (
	formatSeventeenToolTable     = "tool"
	formatSeventeenParametersKey = "parameters"
	editableKey                  = "editable"
	editableSetting              = editableKey + `\s*=\s*(?:true|false)\b`
)

var (
	editableLinePattern        = regexp.MustCompile(`^\s*` + editableSetting + `\s*,?\s*(?:#.*)?$`)
	editableAfterCommaPattern  = regexp.MustCompile(`,\s*` + editableSetting)
	editableBeforeCommaPattern = regexp.MustCompile(`\b` + editableSetting + `\s*,\s*`)
)

var errEditableNotRemoved = errors.New(
	"the editable setting could not be removed; remove it by hand: delete editable from " +
		"each custom tool's parameters",
)

func removeEditable(data []byte) ([]byte, error) {
	_, document, err := readConfigDocument(data)
	if err != nil {
		return nil, err
	}
	if isEditableRemoved(document, data) {
		return data, nil
	}

	migratedData := removeEditableSettings(data)
	if !isEditableRemoved(document, migratedData) {
		return nil, errEditableNotRemoved
	}

	return migratedData, nil
}

func removeEditableSettings(data []byte) []byte {
	text := string(data)
	hasFinalNewline := strings.HasSuffix(text, "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")

	migratedLines := make([]string, 0, len(lines))
	table := ""
	for _, line := range lines {
		trimmedLine := strings.TrimSpace(line)
		if strings.HasPrefix(trimmedLine, "[") {
			table = parseTableName(trimmedLine)
		}

		isComment := strings.HasPrefix(trimmedLine, "#")
		if isComment || !canHoldParameters(table) {
			migratedLines = append(migratedLines, line)
			continue
		}
		if editableLinePattern.MatchString(line) {
			continue
		}

		line = editableAfterCommaPattern.ReplaceAllString(line, "")
		line = editableBeforeCommaPattern.ReplaceAllString(line, "")
		migratedLines = append(migratedLines, line)
	}

	migratedText := strings.Join(migratedLines, "\n")
	if hasFinalNewline {
		migratedText += "\n"
	}

	return []byte(migratedText)
}

func canHoldParameters(table string) bool {
	return table == "" ||
		table == formatSeventeenToolTable ||
		strings.HasPrefix(table, formatSeventeenToolTable+".")
}

func isEditableRemoved(document map[string]any, migratedData []byte) bool {
	_, migratedDocument, err := readConfigDocument(migratedData)
	if err != nil {
		return false
	}
	delete(migratedDocument, "version")

	want := cloneDocument(document)
	delete(want, "version")
	tools, _ := want[formatSeventeenToolTable].(map[string]any)
	for _, value := range tools {
		tool, isTable := value.(map[string]any)
		if !isTable {
			continue
		}
		if parameters, hasParameters := tool[formatSeventeenParametersKey]; hasParameters {
			tool[formatSeventeenParametersKey] = withoutEditable(parameters)
		}
	}

	return reflect.DeepEqual(want, migratedDocument)
}

func withoutEditable(parameters any) any {
	switch list := parameters.(type) {
	case []map[string]any:
		remainder := make([]map[string]any, len(list))
		for i, parameter := range list {
			remainder[i] = cloneDocument(parameter)
			delete(remainder[i], editableKey)
		}

		return remainder
	case []any:
		remainder := make([]any, len(list))
		for i, entry := range list {
			remainder[i] = entry
			if parameter, isTable := entry.(map[string]any); isTable {
				parameterCopy := cloneDocument(parameter)
				delete(parameterCopy, editableKey)
				remainder[i] = parameterCopy
			}
		}

		return remainder
	default:
		return parameters
	}
}
