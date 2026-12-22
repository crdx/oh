package draw

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"unicode/utf8"

	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/util"
)

const (
	frameSeparator   = "%"
	maximumFileBytes = 1024 * 1024
	bytePrecision    = 3
)

func readFrames(root *file.Root, path string) ([]string, error) {
	pathRoot, name, err := root.Resolve(path)
	if err != nil {
		return nil, err
	}
	text, err := readText(pathRoot, name)
	if pathError, isPathError := errors.AsType[*fs.PathError](err); isPathError {
		err = pathError.Err
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return splitFrames(text), nil
}

func readText(root *file.Root, name string) (string, error) {
	openedFile, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = openedFile.Close() }()

	data, err := io.ReadAll(io.LimitReader(openedFile, maximumFileBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maximumFileBytes {
		return "", fmt.Errorf("file exceeds the %s limit", util.FormatBytes(maximumFileBytes, bytePrecision))
	}
	if !utf8.Valid(data) {
		return "", errors.New("file is not UTF-8 text")
	}
	return string(data), nil
}

func splitFrames(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var frames []string
	var rows []string
	for row := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		if row != frameSeparator {
			rows = append(rows, row)
			continue
		}
		if len(rows) > 0 || len(frames) > 0 {
			frames = append(frames, joinRows(rows))
		}
		rows = nil
	}
	if len(rows) > 0 {
		frames = append(frames, joinRows(rows))
	}
	return frames
}

func joinRows(rows []string) string {
	return "\n" + strings.Join(rows, "\n") + "\n"
}
