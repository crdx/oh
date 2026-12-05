package read_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"crdx.org/oh/internal/file"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/middleware/truncate"
	"crdx.org/oh/pkg/toolbox/read"
)

func testRoot(t *testing.T, name string, content string) *file.Root {
	t.Helper()

	directory := t.TempDir()

	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	t.Cleanup(func() { _ = root.Close() })

	return file.New(root, allowAll)
}

func exec(t *testing.T, root *file.Root, arguments string) (string, error) {
	t.Helper()

	call, err := read.New(root, file.NewSnapshots()).Parse(arguments)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	result, err := call.Exec(t.Context())
	return result.Output, err
}

func encodedPNG(t *testing.T, width int, height int) string {
	t.Helper()

	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatalf("could not encode the test image: %v", err)
	}

	return encoded.String()
}

func TestAnImageIsAttachedForTheModel(t *testing.T) {
	content := encodedPNG(t, 2, 2)
	root := testRoot(t, "picture.png", content)
	call, err := read.New(root, file.NewSnapshots()).Parse(`{"path":"picture.png"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	result, err := call.Exec(t.Context())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := fmt.Sprintf("image/png, %dB", len(content)); result.Output != want {
		t.Errorf("expected %q, got %q", want, result.Output)
	}

	if result.Image.MediaType != "image/png" || string(result.Image.Data) != content {
		t.Errorf("expected the PNG bytes, got %q and %d bytes", result.Image.MediaType, len(result.Image.Data))
	}
}

func TestATruncatedImageIsRefused(t *testing.T) {
	content := encodedPNG(t, 64, 64)
	root := testRoot(t, "picture.png", content[:len(content)/2])

	_, err := exec(t, root, `{"path":"picture.png"}`)
	if err == nil || !strings.HasPrefix(err.Error(), "image cannot be decoded: ") {
		t.Errorf("expected a truncated image to be refused, got %v", err)
	}
}

func TestAnImageReportsAnEstimateFromItsDimensions(t *testing.T) {
	root := testRoot(t, "picture.png", encodedPNG(t, 64, 33))
	call, err := read.New(root, file.NewSnapshots()).Parse(`{"path":"picture.png"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	result, err := call.Exec(t.Context())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Metrics.Kind != tool.MetricImage || result.Metrics.EstimatedTokens != 4 {
		t.Errorf("expected a four-token image estimate, got %#v", result.Metrics)
	}
}

func TestAnOversizedImageIsEstimatedAtTheSizeThatWillBeSent(t *testing.T) {
	root := testRoot(t, "picture.png", encodedPNG(t, 3200, 320))
	call, err := read.New(root, file.NewSnapshots()).Parse(`{"path":"picture.png"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	result, err := call.Exec(t.Context())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Metrics.EstimatedTokens != 49*5 {
		t.Errorf("expected the estimate to follow the bounded size, got %#v", result.Metrics)
	}
}

func TestAnImageCannotBeReadAsLines(t *testing.T) {
	content := "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 24)
	root := testRoot(t, "picture.png", content)

	_, err := exec(t, root, `{"path":"picture.png","limit":1}`)
	if err == nil || err.Error() != "images do not support line ranges" {
		t.Errorf("expected a line range to be refused, got %v", err)
	}
}

func TestAFileWithNoRangeComesBackWhole(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\ntwo\nthree\n")

	output, err := exec(t, root, `{"path":"notes.txt"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if output != "one\ntwo\nthree\n" {
		t.Errorf("expected the whole file, got %q", output)
	}
}

func TestALineRangeComesBackOnItsOwn(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\ntwo\nthree\nfour\n")

	output, err := exec(t, root, `{"path":"notes.txt","offset":2,"limit":2}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if output != "two\nthree" {
		t.Errorf("expected the second and third lines, got %q", output)
	}
}

func TestAReadCutShortContinuesFromTheOffsetItNames(t *testing.T) {
	var whole strings.Builder
	for number := 1; number <= 5000; number++ {
		fmt.Fprintf(&whole, "line %d\n", number)
	}
	root := testRoot(t, "long.txt", whole.String())
	subject := truncate.Tool(read.New(root, file.NewSnapshots()), truncate.NewLimit(12*1024), nil)

	var pieces []string
	arguments := `{"path":"long.txt"}`
	for range 10 {
		call, err := subject.Parse(arguments)
		if err != nil {
			t.Fatal(err)
		}
		result, err := call.Exec(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		shown, notice, isCut := strings.Cut(result.Output, "\n\n[")
		pieces = append(pieces, shown)
		if !isCut {
			break
		}

		var last, total, next int
		if _, err := fmt.Sscanf(notice, "truncated at line %d of %d; continue with offset %d]", &last, &total, &next); err != nil {
			t.Fatalf("expected the notice to name an offset, got %q: %v", notice, err)
		}
		if total != 5000 {
			t.Errorf("expected the notice to count the whole file, got %d", total)
		}
		arguments = fmt.Sprintf(`{"path":"long.txt","offset":%d}`, next)
	}

	if len(pieces) < 2 {
		t.Fatalf("expected the file to take several reads, got %d", len(pieces))
	}
	if got := strings.Join(pieces, "\n"); got != strings.TrimSuffix(whole.String(), "\n") {
		t.Errorf("expected the reads to piece the file back together, got %d of %d bytes", len(got), whole.Len())
	}
}

func TestALineRangeMeasuresOnlyWhatComesBack(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\ntwo\nthree\nfour\n")
	call, err := read.New(root, file.NewSnapshots()).Parse(`{"path":"notes.txt","offset":2,"limit":2}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	result, err := call.Exec(t.Context())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Metrics.Lines != 2 || result.Metrics.Bytes != int64(len(result.Output)) {
		t.Errorf(
			"expected 2 lines and %d bytes, got %d lines and %d bytes",
			len(result.Output), result.Metrics.Lines, result.Metrics.Bytes,
		)
	}
}

func TestALineRangeOfAnEmptyFileIsEmpty(t *testing.T) {
	root := testRoot(t, "empty.txt", "")

	output, err := exec(t, root, `{"path":"empty.txt","offset":1,"limit":100}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if output != "" {
		t.Errorf("expected empty output, got %q", output)
	}
}

func TestAnOffsetPastTheEndSaysHowLongTheFileIs(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\ntwo\n")

	_, err := exec(t, root, `{"path":"notes.txt","offset":9}`)
	if err == nil {
		t.Fatal("expected an offset past the end to be refused")
	}

	if !strings.Contains(err.Error(), "2 lines") {
		t.Errorf("expected the length to be named, got %q", err)
	}
}

func TestAReadWithAnOffsetAndAHugeLimitReadsTheRestWithoutPanicking(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\ntwo\nthree\n")

	for _, test := range []struct {
		arguments string
		want      string
	}{
		{`{"path":"notes.txt","offset":2,"limit":9223372036854775807}`, "two\nthree"},
		{`{"path":"notes.txt","offset":3,"limit":9223372036854775807}`, "three"},
	} {
		output, err := exec(t, root, test.arguments)
		if err != nil {
			t.Errorf("a huge limit with %s got %v, want a successful read", test.arguments, err)
			continue
		}
		if output != test.want {
			t.Errorf("a huge limit with %s got %q, want %q", test.arguments, output, test.want)
		}
	}
}

func TestAHugeFileIsNotCutShort(t *testing.T) {
	content := strings.Repeat("a line of text\n", 8000)
	root := testRoot(t, "big.txt", content)

	output, err := exec(t, root, `{"path":"big.txt"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if output != content {
		t.Errorf("expected %d bytes, got %d", len(content), len(output))
	}
}

func TestRangesOfFilesAboveTheReadLimit(t *testing.T) {
	root, name := largeTextRoot(t)
	execute := func(arguments string) (tool.ToolCallResult, error) {
		call, err := read.New(root, file.NewSnapshots()).Parse(arguments)
		if err != nil {
			t.Fatal(err)
		}
		return call.Exec(t.Context())
	}

	boundedResult, err := execute(fmt.Sprintf(`{"path":%q,"offset":2,"limit":1}`, name))
	if err != nil {
		t.Fatal(err)
	}
	if boundedResult.Output != "wanted" {
		t.Errorf("got %q, want %q", boundedResult.Output, "wanted")
	}
	if boundedResult.Metrics.Bytes != 6 || boundedResult.Metrics.Lines != 1 {
		t.Errorf("unexpected metrics: %+v", boundedResult.Metrics)
	}

	openResult, err := execute(fmt.Sprintf(`{"path":%q,"offset":2}`, name))
	if err != nil {
		t.Fatal(err)
	}
	if openResult.Output != "wanted" {
		t.Errorf("got %q, want %q", openResult.Output, "wanted")
	}

	_, err = execute(fmt.Sprintf(`{"path":%q,"limit":1}`, name))
	if err == nil || err.Error() != "range exceeds the 20M limit" {
		t.Errorf("unexpected oversized range failure: %v", err)
	}

	_, err = execute(fmt.Sprintf(`{"path":%q,"offset":3,"limit":1}`, name))
	if err == nil || err.Error() != "offset 3 exceeds the file's 2 lines" {
		t.Errorf("unexpected past-end failure: %v", err)
	}

	data, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var state file.ReadState
	if err := json.Unmarshal(boundedResult.State, &state); err != nil {
		t.Fatal(err)
	}
	wantSnapshot := file.NewReadSnapshot(name, data)
	if len(state.Files) != 1 || state.Files[0] != wantSnapshot {
		t.Errorf("got %+v, want %+v", state.Files, wantSnapshot)
	}
}

func TestARangeOfALargeFileCanBeCancelled(t *testing.T) {
	root, name := largeTextRoot(t)
	call, err := read.New(root, file.NewSnapshots()).Parse(fmt.Sprintf(`{"path":%q,"limit":1}`, name))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("the user pressed escape"))

	_, err = call.Exec(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want a cancellation", err)
	}
	if want := "The tool call did not run because the user pressed escape"; err.Error() != want {
		t.Errorf("got %q, want %q", err, want)
	}
}

func largeTextRoot(t *testing.T) (*file.Root, string) {
	t.Helper()

	const fileBytes = 20*1024*1024 + 1

	directory := t.TempDir()
	opened, err := os.CreateTemp(directory, "large")
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(opened.Name())
	chunk := strings.Repeat("a", 1024*1024)
	remainingBytes := fileBytes
	for remainingBytes > 0 {
		writtenBytes := min(remainingBytes, len(chunk))
		if _, err := opened.WriteString(chunk[:writtenBytes]); err != nil {
			_ = opened.Close()
			t.Fatal(err)
		}
		remainingBytes -= writtenBytes
	}
	if _, err := opened.WriteString("\nwanted\n"); err != nil {
		_ = opened.Close()
		t.Fatal(err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}

	rootHandle, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rootHandle.Close() })
	return file.New(rootHandle, allowAll), name
}

func TestFilesAboveTheReadLimitAreRefusedBeforeTheirContentsAreLoaded(t *testing.T) {
	const fileBytes = 256 * 1024 * 1024

	tests := []struct {
		name      string
		header    string
		arguments string
		failure   string
	}{
		{
			name:      "image",
			header:    "\x89PNG\r\n\x1a\n",
			arguments: `{"path":"large"}`,
			failure:   "image exceeds the 20M limit",
		},
		{
			name:      "image range",
			header:    "\x89PNG\r\n\x1a\n",
			arguments: `{"path":"large","limit":1}`,
			failure:   "images do not support line ranges",
		},
		{
			name:      "text",
			header:    "plain text",
			arguments: `{"path":"large"}`,
			failure:   "file exceeds the 20M limit",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "large")
			opened, err := os.Create(path) //nolint:gosec // test-owned path
			if err != nil {
				t.Fatal(err)
			}
			if _, err := opened.WriteString(test.header); err != nil {
				_ = opened.Close()
				t.Fatal(err)
			}
			if err := opened.Truncate(fileBytes); err != nil {
				_ = opened.Close()
				t.Fatal(err)
			}
			if err := opened.Close(); err != nil {
				t.Fatal(err)
			}

			rootHandle, err := os.OpenRoot(directory)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rootHandle.Close() }()
			root := file.New(rootHandle, allowAll)
			call, err := read.New(root, file.NewSnapshots()).Parse(test.arguments)
			if err != nil {
				t.Fatal(err)
			}

			runtime.GC()
			var before runtime.MemStats
			runtime.ReadMemStats(&before)
			result, err := call.Exec(t.Context())
			var after runtime.MemStats
			runtime.ReadMemStats(&after)

			if err == nil || err.Error() != test.failure {
				t.Fatalf("got %v, want %q", err, test.failure)
			}
			if result.Metrics.Bytes != fileBytes {
				t.Errorf("reported %d bytes, want %d", result.Metrics.Bytes, fileBytes)
			}
			if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 8*1024*1024 {
				t.Errorf("allocated %d bytes before refusing the file", allocated)
			}
		})
	}
}

func TestABinaryFileIsRefusedWholeAndInRanges(t *testing.T) {
	root := testRoot(t, "program", "\x7fELF\x02\x01\x01\x00\x00\x00\nmore\n")

	for _, arguments := range []string{`{"path":"program"}`, `{"path":"program","offset":2,"limit":1}`} {
		output, err := exec(t, root, arguments)
		if err == nil || err.Error() != "program: file is binary and cannot be read as text" || output != "" {
			t.Errorf("%s gave %q, %v; want a binary refusal", arguments, output, err)
		}
	}
}

func TestOnlyANulByteInTheFirst8000BytesMakesAFileBinary(t *testing.T) {
	early := strings.Repeat("a", 7999) + "\x00\n"
	late := strings.Repeat("a", 8000) + "\x00\n"

	if _, err := exec(t, testRoot(t, "early", early), `{"path":"early"}`); err == nil || err.Error() != "early: file is binary and cannot be read as text" {
		t.Errorf("a NUL byte at offset 7999 gave %v, want a binary refusal", err)
	}
	if output, err := exec(t, testRoot(t, "late", late), `{"path":"late"}`); err != nil || output != late {
		t.Errorf("a NUL byte at offset 8000 gave %v, want the file read as text", err)
	}
}

func TestTextWithoutANulByteIsNeverRefusedAsBinary(t *testing.T) {
	for _, test := range []struct{ name, content string }{
		{"latin1.txt", "caf\xe9 cr\xe8me\n"},
		{"colours.txt", "\x1b[31mred\x1b[0m\n"},
		{"controls.txt", "bell\x07 form\x0c feed\x01\n"},
		{"empty.txt", ""},
	} {
		output, err := exec(t, testRoot(t, test.name, test.content), fmt.Sprintf(`{"path":%q}`, test.name))
		if err != nil || output != test.content {
			t.Errorf("%s gave %q, %v; want it back whole", test.name, output, err)
		}
	}
}

func TestARangeOfALargeBinaryFileIsRefused(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "large")
	if err := os.WriteFile(path, []byte("a first line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 20*1024*1024+1); err != nil {
		t.Fatal(err)
	}
	rootHandle, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rootHandle.Close() })

	output, err := exec(t, file.New(rootHandle, allowAll), `{"path":"large","limit":1}`)
	if err == nil || err.Error() != "large: file is binary and cannot be read as text" || output != "" {
		t.Errorf("got %q, %v; want a binary refusal", output, err)
	}
}

func TestAMissingFileDoesNotExposeHowItWasOpened(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\n")

	_, err := exec(t, root, `{"path":"missing.txt"}`)
	if err == nil {
		t.Fatal("expected a missing file to fail")
	}

	const expected = "missing.txt: no such file or directory"

	if err.Error() != expected {
		t.Errorf("expected %q, got %q", expected, err)
	}
}

func TestAPathOutsideTheRootIsRefused(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\n")

	if _, err := exec(t, root, `{"path":"../../etc/passwd"}`); err == nil {
		t.Error("expected a path outside the root to be refused")
	}
}

func TestAFileInAMountedRootCanBeRead(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\n")
	scratch := testRoot(t, "result.txt", "answer\n")
	root.Mount("/tmp", scratch)

	output, err := exec(t, root, `{"path":"/tmp/result.txt"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if output != "answer\n" {
		t.Errorf("got %q, want %q", output, "answer\n")
	}
}

func TestAReadWithNoPathIsRefused(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\n")

	if _, err := read.New(root, file.NewSnapshots()).Parse(`{}`); err == nil || !strings.Contains(err.Error(), "path is required") {
		t.Errorf("got %v, want a read with no path to be refused", err)
	}
}

func TestAReadFocusesTheFileName(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\n")
	call, err := read.New(root, file.NewSnapshots()).Parse(`{"path":"somewhere/notes.txt"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := tool.Emphasis{Kind: tool.EmphasisFocus, Value: "notes.txt"}
	if call.Rendering().Emphasis != want {
		t.Errorf("expected the file name to be focused, got %T", call)
	}
}

func TestRenderSaysWhichLinesAreBeingRead(t *testing.T) {
	rendering := read.Describe(read.Args{Path: "notes.txt", Offset: 10, Limit: 5})
	subject, qualifier := rendering.Subject, rendering.Qualifier

	if subject != "notes.txt" {
		t.Errorf("expected the path, got %q", subject)
	}

	if qualifier != "10-14" {
		t.Errorf("expected the range, got %q", qualifier)
	}
}

func TestASkillReadOwnsItsCompleteRendering(t *testing.T) {
	for name, shape := range map[string]struct {
		path      string
		skillName string
		isSkill   bool
	}{
		"absolute":            {path: "/skills/golang/SKILL.md", skillName: "golang", isSkill: true},
		"project":             {path: ".agents/skills/oh-config/SKILL.md", skillName: "oh-config", isSkill: true},
		"relative":            {path: "skills/guard-basics/SKILL.md", skillName: "guard-basics", isSkill: true},
		"another file":        {path: "cmd/oh/draw.go"},
		"another parent":      {path: "docs/golang/SKILL.md"},
		"no skill of its own": {path: "skills/SKILL.md"},
	} {
		t.Run(name, func(t *testing.T) {
			call, err := read.New(nil, nil).Parse(`{"path":` + strconv.Quote(shape.path) + `}`)
			if err != nil {
				t.Fatal(err)
			}
			rendering := call.Rendering()
			if shape.isSkill {
				if rendering.Kind != "skill" || rendering.Subject != shape.path || rendering.Emphasis.Value != shape.skillName {
					t.Errorf("got %#v, want the complete skill rendering", rendering)
				}
				return
			}
			if rendering.Kind != "read" {
				t.Errorf("got %#v, want an ordinary read rendering", rendering)
			}
		})
	}
}

func TestRenderLeavesPathDisplayProcessingToThePainter(t *testing.T) {
	const path = "/home/alice/.agents/skills/golang/SKILL.md"

	subject := read.Describe(read.Args{Path: path}).Subject

	if subject != path {
		t.Errorf("got %q, want the unprocessed path %q", subject, path)
	}
}

func TestRenderLeavesAnOpenRangeOpen(t *testing.T) {
	qualifier := read.Describe(read.Args{Path: "notes.txt", Offset: 10}).Qualifier

	if qualifier != "10+" {
		t.Errorf("expected an open range, got %q", qualifier)
	}
}

func TestRenderLeavesAnOverflowingRangeOpen(t *testing.T) {
	qualifier := read.Describe(read.Args{Path: "notes.txt", Offset: 2, Limit: 9223372036854775807}).Qualifier

	if qualifier != "2+" {
		t.Errorf("expected an overflowing range to stay open, got %q", qualifier)
	}
}

func TestRenderSaysNothingAboutAWholeFile(t *testing.T) {
	qualifier := read.Describe(read.Args{Path: "notes.txt"}).Qualifier

	if qualifier != "" {
		t.Errorf("expected no range, got %q", qualifier)
	}
}

func allowAll(string) error { return nil }

func TestAFIFOIsRefusedByName(t *testing.T) {
	root := testRoot(t, "notes.txt", "one\n")
	if err := syscall.Mkfifo(filepath.Join(root.Name(), "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := exec(t, root, `{"path":"pipe"}`)

	const expected = "pipe: refusing to open a FIFO, socket, or device"
	if err == nil || err.Error() != expected {
		t.Errorf("expected %q, got %v", expected, err)
	}
}
