package find

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"path/filepath"

	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/tool"
)

type Args struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func New(root *file.Root) tool.Tool {
	return tool.Implement(
		tool.Definition{
			Name:        "find",
			Description: "find files",
			Schema: tool.Schema{
				tool.DeclareString("pattern", "glob"),
				tool.DeclareString(
					"path",
					"directory (default: cwd)",
				).MakeOptional(),
			},
		},
		Describe,
	).
		Focuses(util.FindSearchPath).
		IsEmbarrassinglyParallel().
		Exec(func(ctx context.Context, args Args) (string, tool.ToolCallMetrics, error) {
			return exec(ctx, root, args)
		})
}

func Describe(args Args) tool.CallRendering {
	subject, qualifier := util.DescribeSearch(args.Pattern, args.Path, "")
	return tool.CallRendering{Subject: subject, Qualifier: qualifier}
}

func exec(ctx context.Context, root *file.Root, args Args) (string, tool.ToolCallMetrics, error) {
	if args.Pattern == "" {
		return "", tool.ToolCallMetrics{}, errors.New("pattern is required")
	}

	root, name, err := root.Resolve(args.Path)
	if err != nil {
		return "", tool.ToolCallMetrics{}, err
	}
	pattern := path.Clean(args.Pattern)

	var matches []string
	returnedBytes := int64(0)
	isTruncated := false

	err = util.Walk(ctx, root.GetFS(), name, func(path string, entry fs.DirEntry) error {
		if entry.IsDir() {
			return nil
		}

		relativePath, err := filepath.Rel(name, path)
		if err != nil {
			return nil //nolint:nilerr // an unrelatable path is skipped, not fatal
		}

		if !util.MatchGlob(pattern, relativePath) {
			return nil
		}

		matches, returnedBytes, isTruncated = util.AppendSearchResult(matches, returnedBytes, path)
		if isTruncated {
			return fs.SkipAll
		}

		return nil
	})
	if ctx.Err() != nil {
		return "", tool.ToolCallMetrics{}, stop.BuildError(ctx, "the search")
	}
	if err != nil {
		return "", tool.ToolCallMetrics{}, err
	}

	output, metrics := util.SearchReport(matches, isTruncated)
	return output, metrics, nil
}
