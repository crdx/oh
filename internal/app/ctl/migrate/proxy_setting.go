package migrate

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"crdx.org/oh/internal/app/config"
)

var proxyRenames = map[string]string{
	"tool.bash.host_network":          "proxy",
	"ui.theme.tool.bash.host_network": "proxy",
}

func migrateConfigFromVersionEighteen(data []byte) ([]byte, error) {
	_, document, err := readConfigDocument(data)
	if err != nil {
		return nil, err
	}

	want := cloneDocument(document)
	for path, name := range proxyRenames {
		if err := renameDocumentKey(want, path, name); err != nil {
			return nil, err
		}
	}

	migratedData := renameKeys(data, proxyRenames)
	_, migratedDocument, err := readConfigDocument(migratedData)
	if err != nil || !reflect.DeepEqual(want, migratedDocument) {
		return nil, errors.New("the config could not be changed safely; by hand, rename tool.bash.host_network " +
			"and ui.theme.tool.bash.host_network to proxy")
	}

	return rewriteConfigVersion(migratedData, config.ProxyFormat), nil
}

func renameDocumentKey(document map[string]any, path string, name string) error {
	tablePath, key, _ := strings.CutLast(path, ".")
	if !isPathDefined(document, path) {
		return nil
	}
	table, err := ensureTable(document, tablePath)
	if err != nil {
		return err
	}
	if _, isDefined := table[name]; isDefined {
		return fmt.Errorf("both %s and %s.%s are defined; remove one by hand", path, tablePath, name)
	}
	table[name] = table[key]
	delete(table, key)
	return nil
}

func renameKeys(data []byte, renames map[string]string) []byte {
	lines := readConfigLines(data)
	table := ""
	isTableRenamed := false
	for index, line := range lines {
		switch {
		case line.isHeader:
			table = line.headerName
			var renamedTable string
			if renamedTable, isTableRenamed = renamePath(table, renames); isTableRenamed {
				lines[index].text = strings.Replace(line.text, parseTableName(strings.TrimSpace(line.text)), renamedTable, 1)
			}
		case line.key != "" && !isTableRenamed:
			path := strings.TrimPrefix(table+"."+line.key, ".")
			if renamedKey, isRenamed := renamePath(path, renames); isRenamed {
				key := strings.TrimPrefix(renamedKey, strings.TrimPrefix(table+".", "."))
				lines[index].text = rewriteIndentedKey(line.text, key)
			}
		}
	}
	return joinConfigLines(lines)
}

func renamePath(path string, renames map[string]string) (string, bool) {
	for former, name := range renames {
		if rest, isUnder := strings.CutPrefix(path, former); isUnder && (rest == "" || strings.HasPrefix(rest, ".")) {
			parent, _, _ := strings.CutLast(former, ".")
			return parent + "." + name + rest, true
		}
	}
	return "", false
}
