package migrate

import (
	"errors"
	"reflect"
	"regexp"
	"strings"

	"crdx.org/oh/internal/app/config"
)

var formatSeventeenPalettes = map[string]bool{
	"dark":       true,
	"grey-dark":  true,
	"grey-light": true,
	"light":      true,
}

const (
	changePaletteKey = "change"
	changeToolPaint  = "change"
	plainToolPaint   = "text"
)

var changeToolPaintPattern = regexp.MustCompile(`\b(paint|focus)(\s*=\s*)(?:"\s*(?i:change)\s*"|'\s*(?i:change)\s*')`)

var errChangePaintNotRemoved = errors.New(
	"the change colour could not be removed; remove it by hand: delete the change key from " +
		"each ui.theme palette, and write text wherever a tool's paint or focus is change",
)

func migrateConfigFromVersionSeventeen(data []byte) ([]byte, error) {
	_, document, err := readConfigDocument(data)
	if err != nil {
		return nil, err
	}

	migratedData := removeChangePaint(data)
	if !isChangePaintRemoved(document, migratedData) {
		return nil, errChangePaintNotRemoved
	}
	migratedData, err = removeEditable(migratedData)
	if err != nil {
		return nil, err
	}

	return rewriteConfigVersion(migratedData, config.PlainCallFormat), nil
}

func removeChangePaint(data []byte) []byte {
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
		if isChangePaletteKey(path) {
			continue
		}
		if path == toolThemePath || strings.HasPrefix(path, toolThemePath+".") {
			line = changeToolPaintPattern.ReplaceAllString(line, `${1}${2}"`+plainToolPaint+`"`)
		}
		migratedLines = append(migratedLines, line)
	}

	migratedText := strings.Join(migratedLines, "\n")
	if hasFinalNewline {
		migratedText += "\n"
	}

	return []byte(migratedText)
}

func isChangePaletteKey(path string) bool {
	parts := strings.Split(path, ".")

	return len(parts) == 4 &&
		parts[0]+"."+parts[1] == themeTable &&
		formatSeventeenPalettes[parts[2]] &&
		parts[3] == changePaletteKey
}

func isChangePaintRemoved(document map[string]any, migratedData []byte) bool {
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
		if isPalette && formatSeventeenPalettes[name] {
			delete(palette, changePaletteKey)
		}
	}
	if tools, hasTools := theme["tool"].(map[string]any); hasTools {
		makeChangeToolPaintsPlain(tools)
	}
	dropEmptyPalettes(want)
	dropEmptyPalettes(migratedDocument)

	return reflect.DeepEqual(want, migratedDocument)
}

func dropEmptyPalettes(document map[string]any) {
	ui, hasUi := document["ui"].(map[string]any)
	if !hasUi {
		return
	}
	if theme, hasTheme := ui["theme"].(map[string]any); hasTheme {
		for name := range formatSeventeenPalettes {
			if palette, isPalette := theme[name].(map[string]any); isPalette && len(palette) == 0 {
				delete(theme, name)
			}
		}
		if len(theme) == 0 {
			delete(ui, "theme")
		}
	}
	if len(ui) == 0 {
		delete(document, "ui")
	}
}

func makeChangeToolPaintsPlain(table map[string]any) {
	for key, value := range table {
		switch entry := value.(type) {
		case map[string]any:
			makeChangeToolPaintsPlain(entry)
		case string:
			isPaint := key == "paint" || key == "focus"
			if isPaint && strings.ToLower(strings.TrimSpace(entry)) == changeToolPaint {
				table[key] = plainToolPaint
			}
		}
	}
}
