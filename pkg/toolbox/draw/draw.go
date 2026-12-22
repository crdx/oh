package draw

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/drawing"
	"crdx.org/oh/pkg/ui/width"
)

const (
	Name            = "draw"
	defaultInterval = 500
	panelHeading    = "── Title "
	markSpacing     = 5
	minimumMarkGap  = 2

	description = `show the user persistent text or ascii art in a cute little panel beside the conversation.
Give one frame for a still picture, or several to play once in turn and stop on the last.
For a long animation, hauseve a script to write the frames to a text file and provide its path instead.
A frame can be up to %d columns by %d rows. Smaller is fine, but anything bigger will error.
Use for plans, checklists, findings, drawings, games, stats, progress, info, or just for fun.
Colour text with ANSI codes, such as \e[32m and \e[0m, which take up no space.
Each call replaces everything in the panel, even frames that are still playing.
Write only what goes inside the border. This is the full size, each number ending at its column:

%s`
)

var writtenEscape = regexp.MustCompile(`\\(e|x1b|033|u001b)\[`)

type Args struct {
	Intent   string   `json:"intent"`
	Title    string   `json:"title"`
	Frames   []string `json:"frames,omitempty"`
	Path     string   `json:"path,omitempty"`
	Interval int      `json:"interval,omitempty"`
}

func New(root *file.Root, canvas drawing.Canvas) tool.Tool {
	pen := drawing.NewPen(canvas)
	columns, lines := pen.Size()

	return tool.Implement(
		tool.Definition{
			Name:        Name,
			Description: fmt.Sprintf(description, columns, lines, examplePanel(columns, lines)),
			Schema: tool.Schema{
				tool.Intent("what you are showing", "Showing the plan so far"),
				tool.String("title", "the title of the panel, in a word or two of Title Case, such as House Plan"),
				tool.StringArray("frames", "the frames, each raw text with line breaks").Optional(),
				tool.String("path", "a text file of frames to draw instead, with a line of only % between each frame").Optional(),
				tool.Integer("interval", fmt.Sprintf(
					"how many milliseconds each frame stays, from %d to %d; %d when absent",
					drawing.MinimumInterval, drawing.MaximumInterval, defaultInterval,
				)).Optional(),
			},
		},
		Describe,
	).
		State(Name, pen.Restore).
		Validate(validate).
		Run(func(ctx context.Context, args Args) (tool.ToolCallResult, error) {
			if ctx.Err() != nil {
				return tool.ToolCallResult{}, stop.NotRun(ctx)
			}
			if args.Path != "" {
				frames, err := readFrames(root, args.Path)
				if err != nil {
					return tool.ToolCallResult{}, err
				}
				args.Frames = frames
			}
			picture := pictureOf(args)
			state, err := pen.Draw(picture)
			if err != nil {
				return tool.ToolCallResult{}, err
			}
			return tool.ToolCallResult{Output: outputOf(picture), State: state}, nil
		})
}

func Describe(args Args) tool.CallRendering {
	return tool.CallRendering{Kind: Name, Subject: strings.TrimSpace(args.Title), Intent: tool.SpokenIntent(args.Intent)}
}

func validate(args Args) error {
	if strings.TrimSpace(args.Title) == "" {
		return errors.New("title is required")
	}
	if len(args.Frames) > 0 && args.Path != "" {
		return errors.New("give either frames or path, not both")
	}
	return nil
}

func pictureOf(args Args) drawing.Picture {
	frames := make([]string, len(args.Frames))
	for index, frame := range args.Frames {
		frames[index] = writtenEscape.ReplaceAllString(frame, "\x1b[")
	}
	return drawing.Picture{
		Title:    strings.TrimSpace(args.Title),
		Frames:   frames,
		Interval: cmp.Or(args.Interval, defaultInterval),
	}
}

func outputOf(picture drawing.Picture) string {
	if len(picture.Frames) == 1 {
		return "drawn"
	}
	playTime := time.Duration((len(picture.Frames)-1)*picture.Interval) * time.Millisecond
	return fmt.Sprintf(
		"playing in the background for the next %s; drawing again before then would cut it short",
		util.CompactDuration(playTime),
	)
}

func examplePanel(columns int, lines int) string {
	filledRow := "│ " + ruler(columns) + " │"
	blankRow := "│ " + strings.Repeat(" ", columns) + " │"
	return strings.Join([]string{
		"╭" + panelHeading + strings.Repeat("─", max(0, columns+2-width.Of(panelHeading))) + "╮",
		filledRow + " row 1",
		blankRow + " " + width.VerticalEllipsis,
		filledRow + fmt.Sprintf(" row %d", lines),
		"╰" + strings.Repeat("─", columns+2) + "╯",
	}, "\n")
}

func ruler(columns int) string {
	row := ""
	for mark := markSpacing; mark < columns-minimumMarkGap; mark += markSpacing {
		row = withMark(row, mark)
	}
	return withMark(row, columns)
}

func withMark(row string, column int) string {
	mark := strconv.Itoa(column)
	return row + strings.Repeat(".", column-len(row)-len(mark)) + mark
}
