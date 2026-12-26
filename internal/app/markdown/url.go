package markdown

import (
	"slices"

	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/pkg/ui/style"
)

func HighlightURLs(command string) string {
	spans, err := findBashCommandSpans(command)
	if err != nil {
		spans = nil
	}

	return paintSpans(command, withURLs(spans, findURLSpans(command)), false)
}

func findURLSpans(command string) []sourceSpan {
	var spans []sourceSpan

	for _, bounds := range link.FindAddresses(command) {
		spans = append(spans, sourceSpan{start: bounds.Begin, end: bounds.End, style: style.Hazard})
	}

	return spans
}

func withURLs(spans []sourceSpan, urls []sourceSpan) []sourceSpan {
	if len(urls) == 0 {
		return spans
	}

	overlaid := make([]sourceSpan, 0, len(spans)+len(urls))
	for _, span := range spans {
		overlaid = append(overlaid, aroundURLs(span, urls)...)
	}

	overlaid = append(overlaid, urls...)
	slices.SortFunc(overlaid, bySourcePosition)

	return overlaid
}

func aroundURLs(span sourceSpan, urls []sourceSpan) []sourceSpan {
	var pieces []sourceSpan
	start := span.start

	for _, url := range urls {
		if url.end <= start {
			continue
		}
		if url.start >= span.end {
			break
		}

		if start < url.start {
			pieces = append(pieces, sourceSpan{start: start, end: url.start, style: span.style})
		}

		start = max(start, url.end)
	}

	if start < span.end {
		pieces = append(pieces, sourceSpan{start: start, end: span.end, style: span.style})
	}

	return pieces
}
