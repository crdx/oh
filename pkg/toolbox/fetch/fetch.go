package fetch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"

	"crdx.org/oh/internal/html2md"
	"crdx.org/oh/internal/proxy"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/tool"
)

const (
	fetchTimeout      = 30 * time.Second
	maxFetchBytes     = 8 * 1024 * 1024
	rawHTMLPathNotice = "[raw HTML saved to %s]"
	userAgent         = "oh fetch"
)

var ErrWithheld = tool.BuildRefusal("network access not granted").Guide("The user can grant it with ctrl+x n.")

type Args struct {
	URL  string `json:"url"`
	Type string `json:"type"`
}

type fetchedPage struct {
	rawHTML    []byte
	statusCode int
}

type refusedError struct {
	refusal error
}

func (self refusedError) Error() string { return self.refusal.Error() }

func New(
	isAllowed func() bool,
	approve func(ctx context.Context, address string, host string, port string) error,
	saveRawHTML func([]byte) (string, error),
) tool.Tool {
	return tool.Implement(
		tool.Definition{
			Name:        "fetch",
			Description: "fetch a web page as markdown, clean HTML, text, or raw",
			Schema: tool.Schema{
				tool.DeclareString("url", "URL to fetch"),
				tool.DeclareString("type", "one of: markdown, clean_html, text, raw"),
			},
		},
		Describe,
	).
		DefaultsTo(Describe(Args{})).
		Validate(validate).
		Focuses(func(rendering tool.CallRendering) string { return rendering.Subject }).
		IsEmbarrassinglyParallel().
		Requires(isAllowed, ErrWithheld).
		Exec(func(ctx context.Context, args Args) (string, tool.ToolCallMetrics, error) {
			if ctx.Err() != nil {
				return "", tool.ToolCallMetrics{}, stop.NotRun(ctx)
			}
			page, err := fetchApproved(ctx, args.URL, func(ctx context.Context, host string, port string) error {
				return approve(ctx, args.URL, host, port)
			})
			if refusal, isRefused := errors.AsType[refusedError](err); isRefused {
				return "", tool.ToolCallMetrics{}, stop.NotRunFrom(ctx, refusal.refusal)
			}
			if err != nil {
				return "", tool.ToolCallMetrics{}, stop.BuildErrorFrom(ctx, "the fetch", err)
			}
			if ctx.Err() != nil {
				return "", tool.ToolCallMetrics{}, stop.BuildError(ctx, "the fetch")
			}
			rawHTMLPath, err := saveRawHTML(page.rawHTML)
			if err != nil {
				failure := fmt.Errorf("save raw HTML: %w", err)
				return "", tool.ToolCallMetrics{}, stop.BuildErrorFrom(ctx, "the fetch", failure)
			}
			if page.statusCode < http.StatusOK || page.statusCode >= http.StatusMultipleChoices {
				body := tool.MarkUntrusted(describeOrigin(args.URL), strings.TrimSpace(string(page.rawHTML)))
				failure := fmt.Errorf("fetch returned HTTP %d (raw HTML saved to %s)\n\n%s", page.statusCode, rawHTMLPath, body)
				return fetchFailureAfterSave(ctx, rawHTMLPath, body, failure)
			}

			output, err := renderPage(page.rawHTML, args.Type)
			if err != nil {
				failure := fmt.Errorf("render fetched page (raw HTML saved to %s): %w", rawHTMLPath, err)
				return fetchFailureAfterSave(ctx, rawHTMLPath, "", failure)
			}
			if output == "" {
				failure := fmt.Errorf("fetch returned no content (raw HTML saved to %s)", rawHTMLPath)
				return fetchFailureAfterSave(ctx, rawHTMLPath, "", failure)
			}
			output = fmt.Sprintf(rawHTMLPathNotice, rawHTMLPath) + "\n\n" + tool.MarkUntrusted(describeOrigin(args.URL), output)
			if ctx.Err() != nil {
				failure := stop.BuildError(ctx, "the fetch")
				output = stop.Report(output, failure)
				return output, tool.GetMetrics(output), failure
			}

			return output, tool.GetMetrics(output), nil
		})
}

func fetchApproved(ctx context.Context, address string, approve proxy.Approve) (fetchedPage, error) {
	ctx, stopFetch := context.WithCancelCause(ctx)
	defer stopFetch(nil)
	timer := time.AfterFunc(fetchTimeout, func() { stopFetch(context.DeadlineExceeded) })
	defer timer.Stop()

	var questionLock sync.Mutex
	var refusal error
	client := buildClient(ctx, func(ctx context.Context, host string, port string) error {
		questionLock.Lock()
		defer questionLock.Unlock()
		timer.Stop()
		defer timer.Reset(fetchTimeout)
		refusal = approve(ctx, host, port)
		return refusal
	})
	page, err := fetchPage(ctx, client, address)

	questionLock.Lock()
	defer questionLock.Unlock()
	if refusal != nil {
		return fetchedPage{}, refusedError{refusal: refusal}
	}
	return page, err
}

func fetchFailureAfterSave(
	ctx context.Context,
	rawHTMLPath string,
	partialOutput string,
	failure error,
) (string, tool.ToolCallMetrics, error) {
	failure = stop.BuildErrorFrom(ctx, "the fetch", failure)
	if ctx.Err() == nil {
		return "", tool.ToolCallMetrics{}, failure
	}

	output := fmt.Sprintf(rawHTMLPathNotice, rawHTMLPath)
	if partialOutput != "" {
		output += "\n\n" + partialOutput
	}
	output = stop.Report(output, failure)
	return output, tool.GetMetrics(output), failure
}

func Describe(args Args) tool.CallRendering {
	qualifier := ""
	if args.Type != "" {
		qualifier = "as " + args.Type
	}
	return tool.CallRendering{
		Kind:      "fetch",
		Subject:   args.URL,
		Qualifier: qualifier,
	}
}

func describeOrigin(address string) string {
	return "the web page at " + address
}

func validate(args Args) error {
	address, err := url.Parse(args.URL)
	if err != nil || address.Host == "" || (address.Scheme != "http" && address.Scheme != "https") {
		return errors.New("url must be an absolute HTTP(S) URL")
	}

	switch args.Type {
	case "markdown", "clean_html", "text", "raw":
		return nil
	default:
		return errors.New("type must be markdown, clean_html, text, or raw")
	}
}

func fetchPage(ctx context.Context, client *http.Client, address string) (fetchedPage, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return fetchedPage{}, err
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Accept", "text/html, application/xhtml+xml")

	response, err := client.Do(request)
	if err != nil {
		return fetchedPage{}, fmt.Errorf("fetch failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()

	contents, err := io.ReadAll(io.LimitReader(response.Body, maxFetchBytes+1))
	if err != nil {
		return fetchedPage{}, fmt.Errorf("failed to read page: %w", err)
	}
	if len(contents) > maxFetchBytes {
		return fetchedPage{}, fmt.Errorf("page exceeds the %s limit", util.FormatBytes(maxFetchBytes, 3))
	}

	return fetchedPage{rawHTML: contents, statusCode: response.StatusCode}, nil
}

func renderPage(contents []byte, format string) (string, error) {
	if format == "raw" {
		return string(contents), nil
	}

	document, err := html.Parse(bytes.NewReader(contents))
	if err != nil {
		return "", fmt.Errorf("failed to parse page: %w", err)
	}
	removeUnwantedNodes(document)

	root := findElement(document, "body")
	if root == nil {
		root = document
	}

	switch format {
	case "clean_html":
		return renderChildren(root)
	case "text":
		return renderText(root), nil
	case "markdown":
		return html2md.Convert(root), nil
	default:
		panic("validated fetch type became unknown")
	}
}
