package read

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"

	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/internal/util/imageutil"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool"
)

const (
	maxFileBytes     = 20 * 1024 * 1024
	bytePrecision    = 3
	binaryProbeBytes = 8000
)

var (
	errFileTooLarge = errors.New("file is too large to read")
	errBinaryFile   = errors.New("file is binary and cannot be read as text")
)

type loadedFile struct {
	data      []byte
	mediaType string
	size      int64
}

type loadedRange struct {
	contentHash   string
	output        string
	selectedLines int64
	totalLines    int64
}

type Args struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func New(root *file.Root, snapshots *file.Snapshots) tool.Tool {
	restoreReadState := func(payload json.RawMessage) error {
		return snapshots.RestoreReadState(root, payload)
	}

	return tool.Implement(
		tool.Definition{
			Name:        "read",
			Description: "read a text or image file",
			Schema: tool.Schema{
				tool.DeclareString("path", "file"),
				tool.DeclareInteger("offset", "first line, 1-indexed").MakeOptional(),
				tool.DeclareInteger("limit", "max lines").MakeOptional(),
			},
		},
		Describe,
	).
		DeclareState(file.FileReadState, restoreReadState).
		Focuses(chooseFocus).
		IsEmbarrassinglyParallel().
		Run(func(ctx context.Context, args Args) (tool.ToolCallResult, error) {
			if ctx.Err() != nil {
				return tool.ToolCallResult{}, stop.NotRun(ctx)
			}
			result, err := exec(ctx, root, args)
			if err != nil {
				return result, stop.BuildErrorFrom(ctx, "the read", err)
			}
			if ctx.Err() != nil {
				failure := stop.BuildError(ctx, "the read")
				result.Output = stop.Report(result.Output, failure)
				return result, failure
			}
			return result, nil
		})
}

func Describe(args Args) tool.CallRendering {
	lineRange := formatSpan(args.Offset, args.Limit)
	rendering := tool.CallRendering{
		Kind:      "read",
		Subject:   args.Path,
		Qualifier: lineRange,
		PathLine:  lineRange,
	}
	if _, isSkill := parseSkillName(args.Path); isSkill {
		rendering.Kind = "skill"
	}

	return rendering
}

func chooseFocus(rendering tool.CallRendering) string {
	if rendering.Kind == "skill" {
		name, _ := parseSkillName(rendering.Subject)
		return name
	}

	return filepath.Base(rendering.Subject)
}

func parseSkillName(path string) (string, bool) {
	if filepath.Base(path) != "SKILL.md" {
		return "", false
	}

	directory := filepath.Dir(path)
	if filepath.Base(filepath.Dir(directory)) != "skills" {
		return "", false
	}

	return filepath.Base(directory), true
}

func formatSpan(offset int, limit int) string {
	switch {
	case offset > 0 && limit > 0:
		end := offset + limit - 1
		if end < offset {
			return fmt.Sprintf("%d+", offset)
		}
		return fmt.Sprintf("%d-%d", offset, end)
	case offset > 0:
		return fmt.Sprintf("%d+", offset)
	case limit > 0:
		return fmt.Sprintf("1-%d", limit)
	default:
		return ""
	}
}

func exec(ctx context.Context, root *file.Root, args Args) (tool.ToolCallResult, error) {
	if args.Path == "" {
		return tool.ToolCallResult{}, errors.New("path is required")
	}

	root, name, err := root.Resolve(args.Path)
	if err != nil {
		return tool.ToolCallResult{}, err
	}

	loadedFile, err := load(root, name)
	metrics := tool.ToolCallMetrics{Kind: tool.MetricRead, Bytes: loadedFile.size}
	if errors.Is(err, errFileTooLarge) {
		return buildOversizedResult(ctx, root, name, args, loadedFile.mediaType, metrics)
	}
	if err != nil {
		return tool.ToolCallResult{}, readFailure(args.Path, err)
	}

	data := loadedFile.data
	mediaType := loadedFile.mediaType
	if imageutil.IsSupported(mediaType) {
		if args.Offset > 0 || args.Limit > 0 {
			return tool.ToolCallResult{Metrics: metrics}, errors.New("images do not support line ranges")
		}
		if err := imageutil.Verify(data); err != nil {
			return tool.ToolCallResult{}, fmt.Errorf("image cannot be decoded: %w", err)
		}

		metrics.Kind = tool.MetricImage
		if width, height, ok := imageutil.ReadDimensions(data); ok {
			metrics.EstimatedTokens = util.EstimateImageTokenCount(imageutil.Fit(width, height))
		}

		return buildSuccessfulResult(
			args.Path,
			data,
			fmt.Sprintf("%s, %s", mediaType, util.FormatBytes(len(data), bytePrecision)),
			tool.Image{MediaType: mediaType, Data: data},
			metrics,
		), nil
	}

	if isBinary(data) {
		return tool.ToolCallResult{}, buildBinaryFailure(args.Path)
	}

	lines := strutil.SplitLines(string(data))
	metrics.Lines = int64(len(lines))

	if args.Offset <= 0 && args.Limit <= 0 {
		result := buildSuccessfulResult(args.Path, data, string(data), tool.Image{}, metrics)
		result.FileLines = tool.FileLines{First: 1, Total: len(lines)}
		return result, nil
	}

	start := 0
	if args.Offset > 0 {
		start = args.Offset - 1
	}
	if len(lines) == 0 {
		return buildSuccessfulResult(args.Path, data, "", tool.Image{}, metrics), nil
	}
	if start >= len(lines) {
		return tool.ToolCallResult{Metrics: metrics}, fmt.Errorf(
			"offset %d exceeds the file's %d lines", args.Offset, len(lines),
		)
	}

	end := len(lines)
	if args.Limit > 0 && args.Limit < end-start {
		end = start + args.Limit
	}

	output := strings.Join(lines[start:end], "\n")
	metrics.Lines = int64(end - start)
	metrics.Bytes = int64(len(output))
	result := buildSuccessfulResult(args.Path, data, output, tool.Image{}, metrics)
	result.FileLines = tool.FileLines{First: start + 1, Total: len(lines)}
	return result, nil
}

func buildOversizedResult(
	ctx context.Context,
	root *file.Root,
	name string,
	args Args,
	mediaType string,
	metrics tool.ToolCallMetrics,
) (tool.ToolCallResult, error) {
	isRange := args.Offset > 0 || args.Limit > 0
	isImage := imageutil.IsSupported(mediaType)
	if !isRange {
		noun := "file"
		if isImage {
			noun = "image"
		}
		return tool.ToolCallResult{Metrics: metrics}, fmt.Errorf("%s exceeds the %s limit", noun, util.FormatBytes(maxFileBytes, bytePrecision))
	}
	if isImage {
		return tool.ToolCallResult{Metrics: metrics}, errors.New("images do not support line ranges")
	}

	loadedRange, err := loadRange(ctx, root, name, args)
	if errors.Is(err, errBinaryFile) {
		return tool.ToolCallResult{}, err
	}
	if err != nil {
		return tool.ToolCallResult{Metrics: metrics}, readFailure(args.Path, err)
	}

	metrics.Lines = loadedRange.selectedLines
	metrics.Bytes = int64(len(loadedRange.output))
	snapshot := file.ReadSnapshot{Path: args.Path, Hash: loadedRange.contentHash}
	result := buildSuccessfulSnapshotResult(snapshot, loadedRange.output, tool.Image{}, metrics)
	result.FileLines = tool.FileLines{First: max(args.Offset, 1), Total: int(loadedRange.totalLines)}
	return result, nil
}

func readFailure(path string, err error) error {
	if pathError, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("%s: %w", path, pathError.Err)
	}

	return err
}

func loadRange(ctx context.Context, root *file.Root, name string, args Args) (loadedRange, error) {
	openedFile, err := root.Open(name)
	if err != nil {
		return loadedRange{}, err
	}
	defer func() { _ = openedFile.Close() }()

	contentHasher := sha256.New()
	reader := bufio.NewReader(openedFile)
	start := int64(max(args.Offset-1, 0))
	lineIndex := int64(0)
	isLineStart := true
	var output strings.Builder
	var result loadedRange
	probedBytes := 0

	for {
		if err := ctx.Err(); err != nil {
			return loadedRange{}, err
		}

		fragment, readErr := reader.ReadSlice('\n')
		if len(fragment) > 0 {
			_, _ = contentHasher.Write(fragment)
		}
		if probedBytes < binaryProbeBytes {
			if isBinary(fragment[:min(len(fragment), binaryProbeBytes-probedBytes)]) {
				return loadedRange{}, buildBinaryFailure(args.Path)
			}
			probedBytes += len(fragment)
		}

		hasLine := len(fragment) > 0 && (readErr == nil || errors.Is(readErr, io.EOF))
		isSelected := lineIndex >= start && (args.Limit <= 0 || result.selectedLines < int64(args.Limit))
		if isSelected && len(fragment) > 0 {
			content := fragment
			if readErr == nil {
				content = content[:len(content)-1]
			}
			separatorBytes := 0
			if isLineStart && result.selectedLines > 0 {
				separatorBytes = 1
			}
			if output.Len()+separatorBytes+len(content) > maxFileBytes {
				return loadedRange{}, fmt.Errorf("range exceeds the %s limit", util.FormatBytes(maxFileBytes, bytePrecision))
			}
			if separatorBytes > 0 {
				output.WriteByte('\n')
			}
			_, _ = output.Write(content)
		}

		if hasLine {
			lineIndex++
			isLineStart = true
		} else {
			isLineStart = false
		}
		if hasLine && isSelected {
			result.selectedLines++
		}
		if readErr != nil && !errors.Is(readErr, bufio.ErrBufferFull) && !errors.Is(readErr, io.EOF) {
			return loadedRange{}, readErr
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}

	result.totalLines = lineIndex
	if result.totalLines > 0 && start >= result.totalLines {
		return result, fmt.Errorf(
			"offset %d exceeds the file's %d lines", args.Offset, result.totalLines,
		)
	}

	result.contentHash = hex.EncodeToString(contentHasher.Sum(nil))
	result.output = output.String()
	return result, nil
}

func buildBinaryFailure(path string) error {
	return fmt.Errorf("%s: %w", path, errBinaryFile)
}

func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), binaryProbeBytes)], 0) >= 0
}

func load(root *file.Root, name string) (loadedFile, error) {
	openedFile, err := root.Open(name)
	if err != nil {
		return loadedFile{}, err
	}
	defer func() { _ = openedFile.Close() }()

	info, err := openedFile.Stat()
	if err != nil {
		return loadedFile{}, err
	}
	if info.Size() > maxFileBytes {
		header, err := io.ReadAll(io.LimitReader(openedFile, 512))
		if err != nil {
			return loadedFile{}, err
		}
		return loadedFile{
			mediaType: http.DetectContentType(header),
			size:      info.Size(),
		}, errFileTooLarge
	}

	data, err := io.ReadAll(io.LimitReader(openedFile, maxFileBytes+1))
	if err != nil {
		return loadedFile{}, err
	}
	mediaType := http.DetectContentType(data)
	if len(data) > maxFileBytes {
		return loadedFile{
			mediaType: mediaType,
			size:      max(info.Size(), int64(len(data))),
		}, errFileTooLarge
	}

	return loadedFile{data: data, mediaType: mediaType, size: int64(len(data))}, nil
}

func buildSuccessfulResult(
	path string,
	data []byte,
	output string,
	image tool.Image,
	metrics tool.ToolCallMetrics,
) tool.ToolCallResult {
	return buildSuccessfulSnapshotResult(file.NewReadSnapshot(path, data), output, image, metrics)
}

func buildSuccessfulSnapshotResult(
	snapshot file.ReadSnapshot,
	output string,
	image tool.Image,
	metrics tool.ToolCallMetrics,
) tool.ToolCallResult {
	return tool.ToolCallResult{
		State:   file.EncodeReadState(snapshot),
		Output:  output,
		Image:   image,
		Metrics: metrics,
	}
}
