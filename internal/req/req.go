package req

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"crdx.org/oh/internal/transient"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
)

const bodyLimit = 64 * 1024

const (
	healthCheckAfter        = 30 * time.Second
	healthCheckAnswerWithin = 15 * time.Second
)

type Client struct {
	http                  *http.Client
	idle                  time.Duration
	idleChecks            time.Duration
	now                   func() time.Time
	observer              Observer
	streamTimeouts        func() StreamTimeouts
	streamMutex           sync.Mutex
	streamHTTP            *http.Client
	streamResponseTimeout time.Duration
	compression           Compression
	isCompressionRejected atomic.Bool
}

func New(timeout time.Duration) *Client {
	return newClient(&http.Client{Timeout: timeout}, 0)
}

func NewObserved(timeout time.Duration, observer Observer) *Client {
	client := New(timeout)
	client.Observe(observer)

	return client
}

func NewStreaming(responseHeaderTimeout time.Duration, idleTimeout time.Duration) *Client {
	return newClient(newStreamingHTTP(responseHeaderTimeout), idleTimeout)
}

func newClient(client *http.Client, idleTimeout time.Duration) *Client {
	return &Client{
		http:       client,
		idle:       idleTimeout,
		idleChecks: idleCheckPeriod,
		now:        time.Now,
	}
}

func (self *Client) IdleAfter(after time.Duration) {
	self.idle = after
}

func (self *Client) CheckIdleEvery(period time.Duration) {
	self.idleChecks = period
}

func (self *Client) TakeTimeFrom(clock func() time.Time) {
	self.now = clock
}

func (self *Client) Observe(observer Observer) {
	self.observer = observer
}

func (self *Client) Stream(
	ctx context.Context, address string, body any, header http.Header,
) (io.ReadCloser, http.Header, error) {
	return self.postJSON(ctx, address, body, header)
}

func (self *Client) JSON(ctx context.Context, address string, body any, target any) error {
	header := http.Header{}
	header.Set("Accept", "application/json")

	responseBody, _, err := self.postJSON(ctx, address, body, header)
	if err != nil {
		return err
	}
	defer func() { _ = responseBody.Close() }()

	if err := json.NewDecoder(responseBody).Decode(target); err != nil {
		return fmt.Errorf("parse the response: %w", err)
	}

	return nil
}

func (self *Client) Get(ctx context.Context, address string, header http.Header, target any) error {
	_, err := self.GetWithHeaders(ctx, address, header, target)

	return err
}

func (self *Client) GetWithHeaders(
	ctx context.Context, address string, header http.Header, target any,
) (http.Header, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}

	if header != nil {
		request.Header = header.Clone()
	}

	request.Header.Set("Accept", "application/json")

	body, responseHeader, err := self.do(request, nil)
	if err != nil {
		return responseHeader, err
	}
	defer func() { _ = body.Close() }()

	if err := json.NewDecoder(body).Decode(target); err != nil {
		return responseHeader, fmt.Errorf("parse the response: %w", err)
	}

	return responseHeader, nil
}

func (self *Client) Form(ctx context.Context, address string, form url.Values, target any) error {
	encodedBody := form.Encode()
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, address, strings.NewReader(encodedBody),
	)
	if err != nil {
		return err
	}

	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	body, _, err := self.do(request, []byte(encodedBody))
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()

	if err := json.NewDecoder(body).Decode(target); err != nil {
		return fmt.Errorf("parse the response: %w", err)
	}

	return nil
}

func (self *Client) postJSON(
	ctx context.Context, address string, body any, header http.Header,
) (io.ReadCloser, http.Header, error) {
	encodedBody, err := json.Marshal(body)
	if err != nil {
		return nil, nil, fmt.Errorf("encode request: %w", err)
	}

	requestHeader := header.Clone()
	if requestHeader == nil {
		requestHeader = http.Header{}
	}
	requestHeader.Set("Content-Type", "application/json")
	wireBody, err := self.compress(encodedBody, requestHeader)
	if err != nil {
		return nil, nil, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(wireBody))
	if err != nil {
		return nil, nil, err
	}
	request.Header = requestHeader

	responseBody, responseHeader, err := self.do(request, encodedBody)
	if requestHeader.Get("Content-Encoding") == "" || !compressionWasRejected(err) ||
		len(wireBody) == len(encodedBody) {
		return responseBody, responseHeader, err
	}

	self.isCompressionRejected.Store(true)
	if observer, isCounting := self.observer.(CompressionObserver); isCounting {
		observer.CompressionRejected()
	}
	var refusal *StatusError
	if errors.As(err, &refusal) && refusal.IsFinal || ctx.Err() != nil {
		return responseBody, responseHeader, err
	}

	requestHeader.Del("Content-Encoding")
	request, err = http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(encodedBody))
	if err != nil {
		return nil, nil, err
	}
	request.Header = requestHeader
	return self.do(request, encodedBody)
}

func (self *Client) do(request *http.Request, requestBody []byte) (io.ReadCloser, http.Header, error) {
	client, idleTimeout := self.streamSettings()
	var watchdog *idleWatchdog
	if idleTimeout > 0 {
		ctx, cancel := context.WithCancel(request.Context())
		watchdog = newIdleWatchdog(idleTimeout, self.idleChecks, self.now, cancel)
		request = request.WithContext(ctx)
	}

	var exchange ExchangeObserver
	if self.observer != nil {
		exchange = self.observer.Start(Request{
			StartedAt: time.Now(),
			Method:    request.Method,
			URL:       request.URL.String(),
			Protocol:  request.Proto,
			Header:    request.Header.Clone(),
			Body:      bytes.Clone(requestBody),
		})
	}

	response, err := client.Do(request)
	if err != nil {
		if watchdog != nil {
			err = watchdog.explain(err)
			watchdog.stop()
		}

		err = transient.Wrap(err)
		if exchange != nil {
			exchange.Finish(time.Now(), err, false)
		}

		return nil, nil, err
	}

	if watchdog != nil {
		response.Body = watchdog.watch(response.Body)
	}

	if exchange != nil {
		exchange.Response(Response{
			ReceivedAt:   time.Now(),
			Protocol:     response.Proto,
			Status:       response.Status,
			Code:         response.StatusCode,
			Header:       response.Header.Clone(),
			IsCompressed: response.Uncompressed,
		})
		response.Body = &observedBody{
			ReadCloser: response.Body,
			observer:   exchange,
		}
	}

	if response.StatusCode != http.StatusOK {
		defer func() { _ = response.Body.Close() }()

		return nil, response.Header, refusal(response)
	}

	return response.Body, response.Header, nil
}

type observedBody struct {
	io.ReadCloser

	observer   ExchangeObserver
	isFinished bool
}

func (self *observedBody) Read(buffer []byte) (int, error) {
	count, err := self.ReadCloser.Read(buffer)
	if count > 0 && !self.isFinished {
		self.observer.Body(time.Now(), bytes.Clone(buffer[:count]))
	}
	if err != nil {
		self.finish(err, false)
	}
	return count, err
}

func (self *observedBody) Complete() {
	self.finish(nil, false)
}

func (self *observedBody) Close() error {
	err := self.ReadCloser.Close()
	if !self.isFinished {
		self.finish(err, true)
	}
	return err
}

func (self *observedBody) finish(err error, isIncomplete bool) {
	if self.isFinished {
		return
	}
	self.isFinished = true
	if errors.Is(err, io.EOF) {
		err = nil
	}
	self.observer.Finish(time.Now(), err, isIncomplete)
}

var terminalServerStatuses = map[int]bool{
	http.StatusNotImplemented:                true,
	http.StatusHTTPVersionNotSupported:       true,
	http.StatusVariantAlsoNegotiates:         true,
	http.StatusLoopDetected:                  true,
	http.StatusNotExtended:                   true,
	http.StatusNetworkAuthenticationRequired: true,
}

const shouldRetryHeader = "X-Should-Retry"

type StatusError struct {
	Status      int
	Code        string
	Message     string
	Body        string
	MediaType   string
	Wait        time.Duration
	IsFinal     bool
	IsRetriable bool
}

func (self *StatusError) Error() string {
	return self.DescribeFailure().Text()
}

func (self *StatusError) DescribeFailure() agent.Failure {
	body := ""
	if self.Message == "" && !isHTMLMediaType(self.MediaType) {
		body = self.Body
	}

	return agent.Failure{
		Kind:       agent.HTTPStatusFailure,
		Message:    self.Message,
		HTTPStatus: self.Status,
		Code:       self.Code,
		Body:       body,
		MediaType:  self.MediaType,
	}
}

func IsRejected(err error) bool {
	var refusedRequest *StatusError

	return errors.As(err, &refusedRequest) && refusedRequest.Status >= 400 && refusedRequest.Status < 500
}

func (self *StatusError) Retriable() bool {
	if self.IsFinal {
		return false
	}
	if self.IsRetriable {
		return true
	}

	if self.Status == http.StatusTooManyRequests {
		return true
	}

	return self.Status/100 == 5 && !terminalServerStatuses[self.Status]
}

func (self *StatusError) RetryAfter() time.Duration {
	return self.Wait
}

func refusal(response *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(response.Body, bodyLimit))

	retryAdvice := strings.TrimSpace(response.Header.Get(shouldRetryHeader))
	refusedRequest := &StatusError{
		Status:      response.StatusCode,
		Body:        string(body),
		MediaType:   mediaType(response.Header.Get("Content-Type"), body),
		Wait:        retryAfter(response.Header.Get("Retry-After")),
		IsFinal:     strings.EqualFold(retryAdvice, "false"),
		IsRetriable: strings.EqualFold(retryAdvice, "true"),
	}

	var payload struct {
		Error struct {
			Message string          `json:"message"`
			Code    json.RawMessage `json:"code"`
			Type    string          `json:"type"`
			Status  string          `json:"status"`
		} `json:"error"`

		Detail string `json:"detail"`
	}

	_ = json.Unmarshal(body, &payload)

	refusedRequest.Code = util.JSONScalar(payload.Error.Code)
	for _, name := range []string{payload.Error.Type, payload.Error.Status} {
		if name != "" && (refusedRequest.Code == "" || refusedRequest.Code == strconv.Itoa(refusedRequest.Status)) {
			refusedRequest.Code = name
		}
	}

	for _, sentence := range []string{payload.Error.Message, payload.Detail} {
		if sentence != "" {
			refusedRequest.Message = sentence

			break
		}
	}

	return refusedRequest
}

func mediaType(header string, body []byte) string {
	detectedMediaType, _, _ := mime.ParseMediaType(http.DetectContentType(body))
	if isHTMLMediaType(detectedMediaType) {
		return detectedMediaType
	}

	declaredMediaType, _, err := mime.ParseMediaType(header)
	if err == nil {
		return declaredMediaType
	}

	return detectedMediaType
}

func isHTMLMediaType(mediaType string) bool {
	return mediaType == "text/html" || mediaType == "application/xhtml+xml"
}

func CacheLifetime(header http.Header) time.Duration {
	for directive := range strings.SplitSeq(header.Get("Cache-Control"), ",") {
		value, found := strings.CutPrefix(strings.TrimSpace(directive), "max-age=")
		if !found {
			continue
		}

		seconds, err := strconv.Atoi(strings.Trim(value, `"`))
		if err == nil {
			return max(time.Duration(seconds)*time.Second, 0)
		}
	}

	return 0
}

func retryAfter(header string) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0
	}

	if seconds, err := strconv.Atoi(header); err == nil {
		return max(time.Duration(seconds)*time.Second, 0)
	}

	if date, err := http.ParseTime(header); err == nil {
		return max(time.Until(date), 0)
	}

	return 0
}
