package link

import (
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/pkg/ui/style"
)

func TestURLLinkKeepsTheCompleteAddressVisible(t *testing.T) {
	address := "https://example.test/authorise?token=one"
	got := RenderURL(address, address)
	want := "\x1b]8;;" + address + "\x1b\\" + address + "\x1b]8;;\x1b\\"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if style.Strip(got) != address {
		t.Errorf("visible address is %q", style.Strip(got))
	}
}

func TestWebURLsAreLinkedOnlyForSupportedSchemes(t *testing.T) {
	for name, test := range map[string]struct {
		address      string
		shouldRender bool
	}{
		"http":             {address: "http://example.test/path", shouldRender: true},
		"https":            {address: "https://example.test/path", shouldRender: true},
		"email":            {address: "mailto:person@example.test", shouldRender: true},
		"encoded space":    {address: "https://example.test/a b", shouldRender: true},
		"relative":         {address: "docs/page.html"},
		"missing host":     {address: "https:path"},
		"unsupported":      {address: "javascript:alert(1)"},
		"terminal control": {address: "https://example.test/\x1b]8;;bad"},
	} {
		got := RenderWebURL("label", test.address)
		wasRendered := got != "label"
		if wasRendered != test.shouldRender {
			t.Errorf("%s: rendered=%t: %q", name, wasRendered, got)
		}
		if style.Strip(got) != "label" {
			t.Errorf("%s: visible label = %q", name, style.Strip(got))
		}
	}
}

func TestSourceLocationsBecomeFileFragmentsWithoutChangingTheirText(t *testing.T) {
	workspace := t.TempDir()
	path := prepareFile(t, workspace, "cmd/oh/draw.go")

	for _, test := range []struct {
		location string
		fragment string
	}{
		{location: "cmd/oh/draw.go:42", fragment: "42"},
		{location: "cmd/oh/draw.go:42:7", fragment: "42:7"},
	} {
		got := Render("see "+test.location+" and carry on", Roots{Workspace: workspace})
		address := linkAddress(t, got)

		if address.Scheme != "file" || address.Path != filepath.ToSlash(path) || address.Fragment != test.fragment {
			t.Errorf("got address %q", address)
		}
		if stripEscapes(got) != "see "+test.location+" and carry on" {
			t.Errorf("expected the visible text unchanged, got %q", stripEscapes(got))
		}
	}
}

func TestSourceLocationsSplitFromTheRight(t *testing.T) {
	for _, test := range []struct {
		value      string
		path       string
		line       string
		column     string
		isLocation bool
	}{
		{value: "draw.go:42", path: "draw.go", line: "42", isLocation: true},
		{value: "draw.go:42:7", path: "draw.go", line: "42", column: "7", isLocation: true},
		{value: "a:place/draw.go:42", path: "a:place/draw.go", line: "42", isLocation: true},
		{value: "a:12:place/draw.go:42", path: "a:12:place/draw.go", line: "42", isLocation: true},
		{value: "draw.go"},
		{value: "draw.go:"},
		{value: "draw.go:line"},
		{value: "draw.go:42:column"},
	} {
		path, line, column, isLocation := splitSourceLocation(test.value)
		if path != test.path || line != test.line || column != test.column || isLocation != test.isLocation {
			t.Errorf("%q split as (%q, %q, %q, %t)", test.value, path, line, column, isLocation)
		}
	}
}

func TestAShortenedPathUsesItsCompleteSourceAsTheTarget(t *testing.T) {
	workspace := t.TempDir()
	parent := filepath.Join(workspace, "parent")
	path := prepareFile(t, workspace, "parent/changes.patch")
	shown := parent + "…"

	got := RenderFromSource(shown, Locate(path, Roots{}), Roots{})
	if address := linkAddress(t, got); address.Path != filepath.ToSlash(path) {
		t.Errorf("got address %q, want complete path %q", address, path)
	}
	if style.Strip(got) != shown {
		t.Errorf("visible path is %q, want %q", style.Strip(got), shown)
	}
}

func TestTextRunningPastItsSourceLinksWhatFollowsTheSource(t *testing.T) {
	workspace := t.TempDir()
	first := prepareFile(t, workspace, "first.go")
	second := prepareFile(t, workspace, "second.go")
	shown := first + " " + second

	addresses := linkAddresses(t, RenderFromSource(shown, Locate(first, Roots{}), Roots{}))
	if len(addresses) != 2 || addresses[1].Path != filepath.ToSlash(second) {
		t.Errorf("got addresses %v, want %q and %q", addresses, first, second)
	}
}

func TestAnUnshortenedPathLinksFromItsLocatedSource(t *testing.T) {
	workspace := t.TempDir()
	path := prepareFile(t, workspace, "kept.go")

	got := RenderFromSource(path, Locate(path, Roots{}), Roots{})
	if address := linkAddress(t, got); address.Path != filepath.ToSlash(path) {
		t.Errorf("got address %q, want %q", address, path)
	}
}

func TestAShortenedMissingPathDoesNotLinkAnExistingSourcePrefix(t *testing.T) {
	workspace := t.TempDir()
	parent := filepath.Join(workspace, "parent")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	missingPath := filepath.Join(parent, "missing.patch")
	shown := parent + "…"

	if got := RenderFromSource(shown, Locate(missingPath, Roots{}), Roots{}); got != shown {
		t.Errorf("missing path gained a link to its existing prefix in %q", got)
	}
}

func TestAPathCanLinkItsLabelAtALine(t *testing.T) {
	workspace := t.TempDir()
	path := prepareFile(t, workspace, "cmd/oh/draw.go")
	text := "cmd/oh/draw.go 42-47"

	got := RenderPathAtLine(text, "cmd/oh/draw.go", Roots{Workspace: workspace}, "42")
	address := linkAddress(t, got)

	if address.Scheme != "file" || address.Path != filepath.ToSlash(path) || address.Fragment != "42" {
		t.Errorf("got address %q", address)
	}
	if stripEscapes(got) != text {
		t.Errorf("expected the visible text unchanged, got %q", stripEscapes(got))
	}
	if beforeClose, _, _ := strings.Cut(got, closeLink); !strings.Contains(beforeClose, "42-47") {
		t.Errorf("expected the range inside the link, got %q", got)
	}
}

func TestPathsWithSpacesBecomeLinks(t *testing.T) {
	workspace := t.TempDir()
	relativePath := prepareFile(t, workspace, "reports/final draft.txt")
	absolutePath := prepareFile(t, t.TempDir(), "screenshots/first frame.png")

	text := "read final draft.txt and " + absolutePath + ":12:3."
	got := Render(text, Roots{Workspace: filepath.Dir(relativePath)})

	addresses := linkAddresses(t, got)
	if len(addresses) != 2 {
		t.Fatalf("got %d links in %q, want two", len(addresses), got)
	}
	if addresses[0].Path != filepath.ToSlash(relativePath) || addresses[0].Fragment != "" {
		t.Errorf("first address is %q", addresses[0])
	}
	if addresses[1].Path != filepath.ToSlash(absolutePath) || addresses[1].Fragment != "12:3" {
		t.Errorf("second address is %q", addresses[1])
	}
	if style.Strip(got) != text {
		t.Errorf("visible text is %q, want %q", style.Strip(got), text)
	}
}

func TestAPathSpanningThreeSpacesLinksButOneSpanningFourDoesNot(t *testing.T) {
	workspace := t.TempDir()
	threeSpaces := prepareFile(t, workspace, "notes/one two three four.md")
	fourSpaces := prepareFile(t, workspace, "notes/one two three four five.md")
	roots := Roots{Workspace: workspace}

	addresses := linkAddresses(t, Render("read notes/one two three four.md now", roots))
	if len(addresses) != 1 || addresses[0].Path != filepath.ToSlash(threeSpaces) {
		t.Errorf("got addresses %v, want %q", addresses, threeSpaces)
	}

	spanned := Render("read notes/one two three four five.md now", roots)
	for _, address := range linkAddresses(t, spanned) {
		if address.Path == filepath.ToSlash(fourSpaces) {
			t.Errorf("a path spanning four spaces was linked in %q", spanned)
		}
	}
	if style.Strip(spanned) != "read notes/one two three four five.md now" {
		t.Errorf("visible text is %q", style.Strip(spanned))
	}
}

func TestAParagraphProbesEachPathLikeWordAFixedNumberOfTimes(t *testing.T) {
	workspace := t.TempDir()
	prepareFile(t, workspace, "main.go")

	const words, pathEvery, probesPerPath = 400, 25, 16
	parts := make([]string, 0, words)
	for at := range words {
		if at%pathEvery == pathEvery/2 {
			parts = append(parts, "main.go")
		} else {
			parts = append(parts, "word"+strconv.Itoa(at))
		}
	}

	probes := 0
	RememberDuring(func() {
		Render(strings.Join(parts, " "), Roots{Workspace: workspace})
		probes = len(existenceMemory.existences)
	})

	if paths := words / pathEvery; probes > paths*probesPerPath {
		t.Errorf("a %d-word paragraph naming %d paths probed %d paths, want at most %d", words, paths, probes, paths*probesPerPath)
	}
}

func TestAPathAlreadyLinkedToTheWebIsNotNestedInAFileLink(t *testing.T) {
	workspace := t.TempDir()
	prepareFile(t, workspace, "cmd/oh/draw.go")
	linkedPath := RenderWebURL("cmd/oh/draw.go", "https://example.test/source")

	if got := Render("read "+linkedPath, Roots{Workspace: workspace}); got != "read "+linkedPath {
		t.Errorf("already-linked path changed: %q", got)
	}
}

func TestAWebAddressClosingASentenceLinksToTheAddressAlone(t *testing.T) {
	address := "http://trellis.heroic-ibex.agent:12006/"
	text := "Trellis is at " + address + "."

	got := Render(text, Roots{Workspace: t.TempDir()})

	addresses := linkAddresses(t, got)
	if len(addresses) != 1 || addresses[0].String() != address {
		t.Errorf("got addresses %q, want only %q", addresses, address)
	}
	if style.Strip(got) != text {
		t.Errorf("visible text is %q, want %q", style.Strip(got), text)
	}
	if want := "Trellis is at " + RenderURL(address, address) + "."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAWebAddressSplitAcrossStylesBecomesOneLink(t *testing.T) {
	address := "https://example.test/page"
	styled := "see \x1b[36m" + address + "\x1b[0m."

	got := Render(styled, Roots{Workspace: t.TempDir()})

	if addresses := linkAddresses(t, got); len(addresses) != 1 || addresses[0].String() != address {
		t.Errorf("got addresses %q, want only %q", addresses, address)
	}
	if withoutLinks := stripHyperlinks(got); withoutLinks != styled {
		t.Errorf("expected the styles unchanged, got %q", withoutLinks)
	}
}

func TestAnExistingPathWithinAWebAddressIsNotLinkedAsAFile(t *testing.T) {
	workspace := t.TempDir()
	path := prepareFile(t, workspace, "page.html")
	address := "https://example.test" + filepath.ToSlash(path)

	got := Render("open "+address+" and "+path, Roots{Workspace: workspace})

	addresses := linkAddresses(t, got)
	if len(addresses) != 2 {
		t.Fatalf("expected two links, got %q", got)
	}
	if addresses[0].String() != address {
		t.Errorf("first address is %q, want %q", addresses[0], address)
	}
	if addresses[1].Scheme != "file" || addresses[1].Path != filepath.ToSlash(path) {
		t.Errorf("second address is %q, want the file %q", addresses[1], path)
	}
}

func TestAWebAddressAlreadyLinkedIsNotLinkedAgain(t *testing.T) {
	address := "https://example.test/page"
	linked := RenderURL(address, address)

	if got := Render("see "+linked+".", Roots{Workspace: t.TempDir()}); got != "see "+linked+"." {
		t.Errorf("already-linked address changed: %q", got)
	}
}

func TestAddressesOfOtherSchemesAreLeftAlone(t *testing.T) {
	text := "fetch ftp://example.test/file and ssh://example.test"

	if got := Render(text, Roots{Workspace: t.TempDir()}); got != text {
		t.Errorf("got %q, want the text unchanged", got)
	}
}

func TestAddressesLeaveOutTheirClosingPunctuation(t *testing.T) {
	for _, test := range []struct {
		text    string
		address string
	}{
		{text: "at https://example.test/.", address: "https://example.test/"},
		{text: "at https://example.test/a, then", address: "https://example.test/a"},
		{text: "is it https://example.test/?", address: "https://example.test/"},
		{text: "go to https://example.test/a?b=c!", address: "https://example.test/a?b=c"},
		{text: "(https://example.test/a)", address: "https://example.test/a"},
		{text: "(https://example.test/a_(b))", address: "https://example.test/a_(b)"},
		{text: "see https://example.test/a_(b).", address: "https://example.test/a_(b)"},
		{text: "$(curl -s https://example.test/a)", address: "https://example.test/a"},
		{text: "at `https://example.test/a`", address: "https://example.test/a"},
	} {
		found := FindAddresses(test.text)
		if len(found) != 1 || test.text[found[0].Begin:found[0].End] != test.address {
			t.Errorf("%q: got %v, want %q", test.text, found, test.address)
		}
	}
}

func TestAPathSplitAcrossStylesBecomesOneLink(t *testing.T) {
	workspace := t.TempDir()
	prepareFile(t, workspace, "cmd/oh/draw.go")
	styledPath := "\x1b[2mcmd/oh/\x1b[0m\x1b[1mdraw.go\x1b[0m"

	got := Render("read "+styledPath, Roots{Workspace: workspace})

	if strings.Count(got, openPrefix) != 2 {
		t.Errorf("expected one opening and one closing sequence, got %q", got)
	}
	if withoutLinks := stripHyperlinks(got); withoutLinks != "read "+styledPath {
		t.Errorf("expected the styles within the path unchanged, got %q", withoutLinks)
	}
	if stripEscapes(got) != "read cmd/oh/draw.go" {
		t.Errorf("expected the visible text unchanged, got %q", stripEscapes(got))
	}
}

func TestAbsoluteDirectoriesAndSpecialURLCharacters(t *testing.T) {
	workspace := t.TempDir()
	path := prepareFile(t, workspace, "100%.txt")

	got := Render(workspace+" "+filepath.Base(path), Roots{Workspace: workspace})

	if strings.Count(got, openPrefix) != 4 {
		t.Errorf("expected two links, got %q", got)
	}
	if !strings.Contains(got, "100%25.txt") {
		t.Errorf("expected an escaped URL, got %q", got)
	}
}

func TestMultiDotAndHiddenFilenamesBecomeLinks(t *testing.T) {
	workspace := t.TempDir()
	prepareFile(t, workspace, "AGENTS.local.md")
	prepareFile(t, workspace, ".gitignore")

	got := Render("AGENTS.local.md and .gitignore", Roots{Workspace: workspace})

	if strings.Count(got, openPrefix) != 4 {
		t.Errorf("expected two links, got %q", got)
	}
	if stripEscapes(got) != "AGENTS.local.md and .gitignore" {
		t.Errorf("expected filenames unchanged, got %q", stripEscapes(got))
	}
}

func TestAPathAfterAnAssignmentIsLinkedWithoutItsName(t *testing.T) {
	workspace := t.TempDir()
	path := prepareFile(t, workspace, "changes.patch")

	for _, test := range []struct {
		name string
		text string
		lead string
	}{
		{name: "variable", text: "PATCH=" + path, lead: "PATCH="},
		{name: "flag", text: "--output=" + path, lead: "--output="},
		{name: "relative", text: "PATCH=changes.patch", lead: "PATCH="},
	} {
		got := Render(test.text, Roots{Workspace: workspace})

		if address := linkAddress(t, got); address.Path != filepath.ToSlash(path) {
			t.Errorf("%s: got address %q", test.name, address)
		}
		if stripEscapes(got) != test.text {
			t.Errorf("%s: expected the visible text unchanged, got %q", test.name, stripEscapes(got))
		}
		if before, _, _ := strings.Cut(got, openPrefix); before != test.lead {
			t.Errorf("%s: expected the name outside the link, got %q", test.name, got)
		}
	}
}

func TestRepeatedAssignmentsLinkEachPathAtItsOwnPosition(t *testing.T) {
	workspace := t.TempDir()
	path := prepareFile(t, workspace, "changes.patch")
	text := "PATCH=changes.patch, PATCH=changes.patch"

	got := Render(text, Roots{Workspace: workspace})
	addresses := linkAddresses(t, got)
	if len(addresses) != 2 {
		t.Fatalf("got %d links in %q, want two", len(addresses), got)
	}
	for _, address := range addresses {
		if address.Path != filepath.ToSlash(path) {
			t.Errorf("got address %q, want path %q", address, path)
		}
	}
	if stripEscapes(got) != text {
		t.Errorf("expected the visible text unchanged, got %q", stripEscapes(got))
	}
}

func TestAFilenameHoldingAnEqualsSignIsLinkedWhole(t *testing.T) {
	workspace := t.TempDir()
	prepareFile(t, workspace, "a=b/c.txt")

	got := Render("read a=b/c.txt", Roots{Workspace: workspace})

	if stripHyperlinks(got) != "read a=b/c.txt" {
		t.Errorf("expected the visible text unchanged, got %q", stripHyperlinks(got))
	}
	if before, _, _ := strings.Cut(got, openPrefix); before != "read " {
		t.Errorf("expected the whole name linked, got %q", got)
	}
}

func TestAPathClosingASentenceIsLinkedWithoutItsFullStop(t *testing.T) {
	workspace := t.TempDir()
	path := prepareFile(t, workspace, "changes.patch")

	got := Render("Patch is ready at "+path+".", Roots{Workspace: workspace})

	if address := linkAddress(t, got); address.Path != filepath.ToSlash(path) {
		t.Errorf("got address %q", address)
	}
	if stripEscapes(got) != "Patch is ready at "+path+"." {
		t.Errorf("expected the visible text unchanged, got %q", stripEscapes(got))
	}
	if _, after, _ := strings.Cut(got, closeLink); after != "." {
		t.Errorf("expected the full stop outside the link, got %q", got)
	}
}

func TestMissingPathsAndOrdinaryDottedWordsStayPlain(t *testing.T) {
	text := "missing.go and example.com are not files here"

	if got := Render(text, Roots{Workspace: t.TempDir()}); got != text {
		t.Errorf("got %q, want unchanged text", got)
	}
}

func BenchmarkRenderMissingPathsInProse(benchmark *testing.B) {
	text := strings.Repeat("Consider missing.go among ordinary words in a long explanation, then continue. ", 40)
	roots := Roots{Workspace: benchmark.TempDir()}

	benchmark.ReportAllocs()
	for benchmark.Loop() {
		Render(text, roots)
	}
}

func linkAddress(t *testing.T, rendered string) *url.URL {
	t.Helper()

	addresses := linkAddresses(t, rendered)
	if len(addresses) == 0 {
		t.Fatalf("no hyperlink in %q", rendered)
	}

	return addresses[0]
}

func linkAddresses(t *testing.T, rendered string) []*url.URL {
	t.Helper()

	var addresses []*url.URL
	for {
		begin := strings.Index(rendered, openPrefix)
		if begin < 0 {
			return addresses
		}
		rendered = rendered[begin+len(openPrefix):]
		end := strings.Index(rendered, terminator)
		if end < 0 {
			t.Fatalf("unterminated hyperlink in %q", rendered)
		}
		if end > 0 {
			address, err := url.Parse(rendered[:end])
			if err != nil {
				t.Fatalf("parse hyperlink: %v", err)
			}
			addresses = append(addresses, address)
		}
		rendered = rendered[end+len(terminator):]
	}
}

func prepareFile(t *testing.T, workspace string, name string) string {
	t.Helper()

	path := filepath.Join(workspace, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("prepare directory: %v", err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("prepare file: %v", err)
	}
	return path
}

func stripHyperlinks(text string) string {
	text = strings.ReplaceAll(text, closeLink, "")
	for {
		begin := strings.Index(text, openPrefix)
		if begin < 0 {
			return text
		}
		end := strings.Index(text[begin:], terminator)
		if end < 0 {
			return text
		}
		text = text[:begin] + text[begin+end+len(terminator):]
	}
}

func stripEscapes(text string) string {
	var plain strings.Builder

	for i := 0; i < len(text); {
		if text[i] == '\x1b' {
			i = findEscapeEnd(text, i)
			continue
		}
		plain.WriteByte(text[i])
		i++
	}

	return plain.String()
}

func TestTheScratchAliasLinksToTheHostScratchAlias(t *testing.T) {
	scratch := t.TempDir()
	path := prepareFile(t, scratch, "io/cmd/oh/output/region.go")
	text := ScratchAlias + "/io/cmd/oh/output/region.go"

	got := Render("read "+text, Roots{Scratch: scratch})

	address := linkAddress(t, got)
	if address.Path != filepath.ToSlash(path) {
		t.Errorf("linked %q, want %q", address.Path, path)
	}
	if style.Strip(got) != "read "+text {
		t.Errorf("visible text is %q, want the compact scratch path", style.Strip(got))
	}
}

func TestAPathUnderTheModelsOwnTmpLinksToTheScratchItMapsTo(t *testing.T) {
	scratch := t.TempDir()
	path := prepareFile(t, scratch, "zoom-on.png")

	got := Render("see /tmp/zoom-on.png for it", Roots{Scratch: scratch})

	address := linkAddress(t, got)
	if address.Path != filepath.ToSlash(path) {
		t.Errorf("linked %q, want %q", address.Path, path)
	}
	if style.Strip(got) != "see /tmp/zoom-on.png for it" {
		t.Errorf("visible text is %q, want the path as the model wrote it", style.Strip(got))
	}
}

func TestAPathUnderTmpIsNeverSoughtOnTheHostWhereAScratchStandsForIt(t *testing.T) {
	scratch := t.TempDir()
	host := prepareFile(t, t.TempDir(), "only-here.png")

	text := "see " + filepath.Join(sandbox.TmpDir, filepath.Base(host)) + " for it"
	if got := Render(text, Roots{Scratch: scratch}); got != text {
		t.Errorf("got %q, want the host's own /tmp left alone", got)
	}
}

func TestAPathUnderTmpIsTakenAsTheHostsOwnWhereNoScratchStandsForIt(t *testing.T) {
	path := prepareFile(t, t.TempDir(), "unconfined.txt")

	got := Render("read "+path, Roots{})

	if !strings.Contains(got, openPrefix) || style.Strip(got) != "read "+path {
		t.Errorf("got %q, want the host's own path linked", got)
	}
}

func TestAPathOutsideTmpIsStillFoundUnderTheWorkspace(t *testing.T) {
	workspace := t.TempDir()
	prepareFile(t, workspace, "notes.md")

	got := Render("read notes.md", Roots{Workspace: workspace, Scratch: t.TempDir()})

	if style.Strip(got) != "read notes.md" || !strings.Contains(got, openPrefix) {
		t.Errorf("got %q, want the workspace path linked", got)
	}
}

func TestAPathJoinedToOtherTextByAColonStaysPlain(t *testing.T) {
	workspace := t.TempDir()
	first := prepareFile(t, workspace, "first.patch")
	second := prepareFile(t, workspace, "second.patch")

	for _, text := range []string{
		first + "::" + second,
		"PATH=" + first + ":" + second,
		"host:" + first,
		"error:" + first,
		first + ":notes",
	} {
		if got := Render(text, Roots{Workspace: workspace}); got != text {
			t.Errorf("got %q, want %q unlinked", got, text)
		}
	}
}

func TestAPathBesideAColonThatEndsItsWordIsStillLinked(t *testing.T) {
	workspace := t.TempDir()
	path := prepareFile(t, workspace, "main.go")

	for _, text := range []string{
		path + ": the entry point",
		path + ":12: unused variable",
		path + ":12:3: unused variable",
		"see " + path + ":",
		"PATCH=" + path,
	} {
		got := Render(text, Roots{Workspace: workspace})
		if address := linkAddress(t, got); address.Path != filepath.ToSlash(path) {
			t.Errorf("%q: got address %q", text, address)
		}
		if stripEscapes(got) != text {
			t.Errorf("%q: expected the visible text unchanged, got %q", text, stripEscapes(got))
		}
	}
}
