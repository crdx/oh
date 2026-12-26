package migrate

import (
	"errors"
	"maps"
	"reflect"
	"regexp"
	"strings"

	"crdx.org/oh/internal/app/config"
)

var formatSixteenPalettes = map[string]bool{
	"dark":       true,
	"grey-dark":  true,
	"grey-light": true,
	"light":      true,
}

var renamedPaletteKeys = map[string]string{
	"normal":          "text",
	"user":            "user_bg",
	"harness":         "note_bg",
	"status_success":  "success",
	"status_info":     "info",
	"status_warning":  "warning",
	"status_danger":   "danger",
	"syntax_type":     "code_type",
	"syntax_literal":  "code_literal",
	"syntax_operator": "code_operator",
	"syntax_keyword":  "code_keyword",
}

var splitPaletteKeys = map[string][]string{
	"accent":         {"inline_code", "code_number"},
	"dim":            {"code_comment"},
	"status_success": {"diff_add"},
	"status_info":    {"link", "code_function"},
	"status_warning": {"heading", "change"},
	"status_danger":  {"diff_del"},
}

var renamedToolPaints = map[string]string{
	"normal":         "text",
	"status_success": "success",
	"status_info":    "info",
	"status_warning": "warning",
	"status_danger":  "danger",
}

const toolThemePath = "ui.theme.tool"

var toolPaintPattern = regexp.MustCompile(`\b(paint|focus)(\s*=\s*)"(normal|status_success|status_info|status_warning|status_danger)"`)

var errThemeKeysNotRenamed = errors.New(
	"the theme colours could not be renamed; rename them by hand: normal is text, user is " +
		"user_bg, harness is note_bg, each status_ key loses its prefix, and " +
		"each syntax_ key becomes code_",
)

func migrateConfigFromVersionSixteen(data []byte) ([]byte, error) {
	_, document, err := readConfigDocument(data)
	if err != nil {
		return nil, err
	}

	migratedData := renameThemeKeys(data)
	if !areThemeKeysRenamed(document, migratedData) {
		return nil, errThemeKeysNotRenamed
	}

	return rewriteConfigVersion(migratedData, config.ThemeKeyFormat), nil
}

func renameThemeKeys(data []byte) []byte {
	text := string(data)
	hasFinalNewline := strings.HasSuffix(text, "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")

	migratedLines := make([]string, 0, len(lines))
	table := ""
	for _, line := range lines {
		trimmedLine := strings.TrimSpace(line)
		if strings.HasPrefix(trimmedLine, "[") {
			table = parseTableName(trimmedLine)
			migratedLines = append(migratedLines, line)
			continue
		}

		key, hasKey := parseConfigLineKey(line)
		if !hasKey {
			migratedLines = append(migratedLines, line)
			continue
		}

		path := strings.Join(strings.Fields(key), "")
		if table != "" {
			path = table + "." + path
		}
		if path == toolThemePath || strings.HasPrefix(path, toolThemePath+".") {
			line = toolPaintPattern.ReplaceAllStringFunc(line, renameToolPaint)
		}
		migratedLines = append(migratedLines, renamePaletteLine(line, key, path)...)
	}

	migratedText := strings.Join(migratedLines, "\n")
	if hasFinalNewline {
		migratedText += "\n"
	}

	return []byte(migratedText)
}

func renamePaletteLine(line string, key string, path string) []string {
	parts := strings.Split(path, ".")
	if len(parts) != 4 || parts[0]+"."+parts[1] != themeTable || !formatSixteenPalettes[parts[2]] {
		return []string{line}
	}

	formerKey := parts[3]
	renamedKey, isRenamed := renamedPaletteKeys[formerKey]
	splitKeys := splitPaletteKeys[formerKey]
	if !isRenamed && len(splitKeys) == 0 {
		return []string{line}
	}

	indentation := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	keyPrefix := strings.TrimSuffix(key, formerKey)
	writtenLine := strings.TrimLeft(line, " \t")

	lines := []string{line}
	if isRenamed {
		lines[0] = indentation + rewriteLineKey(writtenLine, keyPrefix+renamedKey)
	}
	for _, splitKey := range splitKeys {
		lines = append(lines, indentation+rewriteLineKey(withoutComment(writtenLine), keyPrefix+splitKey))
	}

	return lines
}

func withoutComment(line string) string {
	writtenKey, value, found := strings.Cut(line, "=")
	trimmedValue := strings.TrimSpace(value)
	if !found || !strings.HasPrefix(trimmedValue, `"`) {
		return line
	}
	end := strings.Index(trimmedValue[1:], `"`)
	if end < 0 {
		return line
	}

	return writtenKey + "=" + value[:len(value)-len(strings.TrimLeft(value, " \t"))] + trimmedValue[:end+2]
}

func renameToolPaint(match string) string {
	parts := toolPaintPattern.FindStringSubmatch(match)

	return parts[1] + parts[2] + `"` + renamedToolPaints[parts[3]] + `"`
}

func areThemeKeysRenamed(document map[string]any, migratedData []byte) bool {
	_, migratedDocument, err := readConfigDocument(migratedData)
	if err != nil {
		return false
	}
	delete(migratedDocument, "version")

	want := cloneDocument(document)
	delete(want, "version")
	theme := themeOf(want)
	for name, value := range theme {
		palette, isPalette := value.(map[string]any)
		if !isPalette || !formatSixteenPalettes[name] {
			continue
		}
		for formerKey, colour := range maps.Clone(palette) {
			for _, splitKey := range splitPaletteKeys[formerKey] {
				palette[splitKey] = colour
			}
			if renamedKey, isRenamed := renamedPaletteKeys[formerKey]; isRenamed {
				delete(palette, formerKey)
				palette[renamedKey] = colour
			}
		}
	}
	if tools, hasTools := theme["tool"].(map[string]any); hasTools {
		renameToolPaints(tools)
	}

	return reflect.DeepEqual(want, migratedDocument)
}

func renameToolPaints(table map[string]any) {
	for key, value := range table {
		switch entry := value.(type) {
		case map[string]any:
			renameToolPaints(entry)
		case string:
			if renamedPaint, isRenamed := renamedToolPaints[entry]; isRenamed && (key == "paint" || key == "focus") {
				table[key] = renamedPaint
			}
		}
	}
}
