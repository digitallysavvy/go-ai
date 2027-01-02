package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// applyUserAgentSuffix appends the Go runtime tag to whatever "User-Agent"
// value is already present on req (set by the client's default headers
// and/or request-specific headers — normally each provider's own
// `ai-sdk-<provider>/VERSION` tag, added via version.ProviderUserAgent at
// provider construction). The final shape matches the owner's 2026-09-30
// decision (updated 2026-10-01 for TS #21344's standards-compliant format):
// `ai-sdk-<provider>/<version> go/<goVersion>`.
//
// TS's provider-utils postToApi/getFromApi additionally chain in their own
// package's `ai-sdk-provider-utils/VERSION` tag here (TS has no single Go
// module equivalent of that internal package, and the owner's decision
// specifies the two-segment shape above), so this only adds the runtime
// tag, not a third "shared layer" segment. http.Header canonicalizes the
// header name for us, so this is case-insensitive with respect to however
// upstream code set it.
func applyUserAgentSuffix(h http.Header) {
	merged := providerutils.WithUserAgentSuffix(
		map[string]string{"user-agent": h.Get("User-Agent")},
		providerutils.RuntimeEnvironmentUserAgent(),
	)
	h.Set("User-Agent", merged["user-agent"])
}

// DefaultHTTPClient is a shared HTTP client with sensible defaults.
//
// It has no whole-request timeout: TS fetch has none, so a slow
// non-streaming call (a reasoning model, an image generation) or a long
// stream must not be cut off at an arbitrary limit; callers bound a call with
// its context. As with Node's fetch (undici headersTimeout), the server must
// start responding within 5 minutes. Like http.DefaultTransport (and Node's
// fetch connect timeout), the connect is bounded by 30 s and the TLS
// handshake by 10 s. As with undici's bodyTimeout, a body read fails once no
// byte has arrived for 300 s (fileutil.IdleBodyTransport); every byte
// restarts that bound, so a long stream that keeps sending keeps working.
var DefaultHTTPClient = &http.Client{
	Transport: newSharedTransport(5 * time.Minute),
}

// sharedDialer bounds the TCP connect of the shared transports, with the
// values of http.DefaultTransport.
var sharedDialer = &net.Dialer{
	Timeout:   30 * time.Second,
	KeepAlive: 30 * time.Second,
}

// newSharedTransport is the transport of DefaultHTTPClient and of the client
// NewClient builds for Config.Timeout: connect and TLS handshake bounded as
// in http.DefaultTransport, and response bodies bounded by
// fileutil.DefaultBodyIdleTimeout of idle time. Setting DialContext turns off
// net/http's automatic HTTP/2, so ForceAttemptHTTP2 restores it.
func newSharedTransport(responseHeaderTimeout time.Duration) http.RoundTripper {
	return fileutil.NewIdleBodyTransport(&http.Transport{
		DialContext:           sharedDialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: responseHeaderTimeout,
		DisableCompression:    false,
	}, fileutil.DefaultBodyIdleTimeout)
}

// Client wraps an HTTP client with additional utilities
//
// mu guards baseURL and headers, the only fields mutated after
// construction (via SetBaseURL and SetHeader respectively). Providers may
// legitimately call SetHeader to refresh an auth token on a *Client shared
// across concurrent in-flight requests (e.g. a token refresh racing a
// request goroutine); without synchronization that is a fatal, unrecoverable
// concurrent map read/write that crashes the process, not a catchable panic.
type Client struct {
	client       *http.Client
	baseURL      string
	baseURLField string
	headers      map[string]string

	headersFunc  func() (map[string]string, error)
	headersCtx   func(ctx context.Context) (map[string]string, error)
	maxBodyBytes int64

	mu sync.RWMutex
}

// Config contains configuration for an HTTP client
type Config struct {
	// BaseURL is the base URL for all requests
	BaseURL string

	// BaseURLField names the option that supplied BaseURL in validation errors.
	// It defaults to "baseURL".
	BaseURLField string

	// Headers are default headers to send with all requests
	Headers map[string]string

	// Timeout for requests (default: none; bound a call with its context)
	Timeout time.Duration

	// HTTPClient is the underlying HTTP client to use
	// If nil, DefaultHTTPClient will be used
	HTTPClient *http.Client

	// HeadersFunc, when set, is called for every request and its result is
	// layered over Headers (TS lazy `headers: () => ...`). An error aborts the
	// request before anything is sent.
	HeadersFunc func() (map[string]string, error)

	// HeadersFuncCtx is HeadersFunc for a credential resolved with the
	// request's context (TS `Resolvable` headers and API keys, TS 7716e189ee /
	// 63bf860638, such as an APIKeyFunc). It is called for every request
	// after HeadersFunc and layered over its result; an error aborts the
	// request before anything is sent.
	HeadersFuncCtx func(ctx context.Context) (map[string]string, error)

	// MaxResponseBytes bounds buffered response body reads. Zero uses
	// fileutil.DefaultMaxDownloadSize (2 GiB), the TS response-handler limit.
	MaxResponseBytes int64
}

// MergeHeaders returns a new map containing each header map in order. Later
// maps override earlier maps, matching the TypeScript SDK combineHeaders
// helper as the request sees it: header names are case-insensitive (TS
// postToApi / getFromApi lower-case the combined record in entry order, so
// the later of two spellings wins), so a later key replaces an earlier key
// that differs only in case and keeps its own spelling. Within one map, keys
// that differ only in case resolve in sorted key order (a Go map has no entry
// order).
func MergeHeaders(headers ...map[string]string) map[string]string {
	merged := make(map[string]string)
	for _, h := range headers {
		keys := make([]string, 0, len(h))
		for k := range h {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for existing := range merged {
				if existing != k && strings.EqualFold(existing, k) {
					delete(merged, existing)
				}
			}
			merged[k] = h[k]
		}
	}
	return merged
}

// NewClient creates a new HTTP client with the given config
func NewClient(cfg Config) *Client {
	client := cfg.HTTPClient
	if client == nil {
		// Create a new client with custom timeout if specified
		if cfg.Timeout > 0 {
			client = &http.Client{
				Timeout:   cfg.Timeout,
				Transport: newSharedTransport(0),
			}
		} else {
			client = DefaultHTTPClient
		}
	}

	return &Client{
		client:       client,
		baseURL:      cfg.BaseURL,
		baseURLField: cfg.BaseURLField,
		headers:      cfg.Headers,

		headersFunc:  cfg.HeadersFunc,
		headersCtx:   cfg.HeadersFuncCtx,
		maxBodyBytes: cfg.MaxResponseBytes,
	}
}

func (c *Client) maxResponseBytes() int64 {
	if c.maxBodyBytes > 0 {
		return c.maxBodyBytes
	}
	return fileutil.DefaultMaxDownloadSize
}

// HTTPClient returns the underlying HTTP client. It is intended for provider
// code that must make auxiliary requests while preserving configured transport,
// proxy, timeout, and middleware behavior.
func (c *Client) HTTPClient() *http.Client {
	return c.client
}

// Request represents an HTTP request
type Request struct {
	Method  string
	Path    string
	Headers map[string]string
	Body    interface{}
	Query   map[string]string

	// SearchParams, when non-empty, is an ordered query: its pairs are
	// encoded in insertion order (TS new URLSearchParams + append/set, then
	// toString), ahead of any Query entries (sorted). When it is nil or
	// empty, the URL is built from Query alone, as before.
	SearchParams *SearchParams

	// ValidateResponse, when set, checks a successful (non-error status) body
	// in DoJSON and DoJSONResponse before it is decoded: TS createJsonResponseHandler
	// (response schema). Its error is returned as is.
	ValidateResponse func(statusCode int, headers http.Header, body []byte) error

	// RawFetch makes Do the twin of a TS call of the fetch function itself
	// (`(config.fetch ?? fetch)(url, init)`, no postJsonToApi / getFromApi):
	// the request carries the config headers and Headers only (no runtime
	// user-agent tag, no default Content-Type), and a transport failure is
	// returned as is instead of the retryable "Cannot connect to API"
	// APICallError (no handleFetchError).
	RawFetch bool

	// KeepNullBody makes DoStream return a successful 204 / 205 response as
	// is (its empty body included) instead of the "Failed to process
	// successful response" EmptyResponseBodyError failure of the TS
	// provider-utils stream handlers. Set it for a port of a TS client that
	// does not go through postToApi / getFromApi and checks `response.body`
	// itself (for example @vercel/sandbox).
	KeepNullBody bool

	// RawBodyReadErrors makes DoStream hand out the response body as is: a
	// read error in the middle of it is returned unchanged instead of the
	// "Failed to process successful response" APICallError of TS
	// wrapResponseBodyStream (see successBody). Set it for a port of a TS
	// handler that reads response.body itself, such as
	// createJsonLinesResponseHandler (batch result files).
	RawBodyReadErrors bool
}

// Response represents an HTTP response
type Response struct {
	StatusCode int
	// StatusText is the status line's reason phrase (TS response.statusText),
	// for example "Custom Phrase" for "HTTP/1.1 418 Custom Phrase". It is the
	// standard text for the code when the line carries none Go can split.
	StatusText string
	Headers    http.Header
	Body       []byte

	// statusTextSet records that StatusText came from a status line, so an
	// empty reason phrase stays empty (TS statusText "").
	statusTextSet bool
}

// StatusError is the HTTPStatusError of a failed response with the given
// body (TS reads the failed body as text; callers pass the decoded body
// when they decode it). It keeps the reason phrase.
func (r *Response) StatusError(body []byte) *HTTPStatusError {
	if r == nil {
		return &HTTPStatusError{Body: body}
	}
	return &HTTPStatusError{StatusCode: r.StatusCode, StatusText: r.StatusText, Headers: r.Headers, Body: body, statusTextSet: r.statusTextSet}
}

// HTTPStatusText is TS response.statusText for r: its reason phrase (see
// HTTPStatusError.HTTPStatusText).
func (r *Response) HTTPStatusText() string {
	return r.StatusError(nil).Text()
}

// ResponseFromRaw is the Response of a raw *http.Response whose body the
// caller already read; it keeps the reason phrase (TS response.statusText).
func ResponseFromRaw(resp *http.Response, body []byte) *Response {
	if resp == nil {
		return &Response{Body: body}
	}
	return &Response{StatusCode: resp.StatusCode, StatusText: httpStatusText(resp), Headers: resp.Header, Body: body, statusTextSet: true}
}

// StatusErrorFromRaw is the HTTPStatusError of a failed raw *http.Response
// whose body the caller already read. It keeps the reason phrase.
func StatusErrorFromRaw(resp *http.Response, body []byte) *HTTPStatusError {
	if resp == nil {
		return &HTTPStatusError{Body: body}
	}
	return &HTTPStatusError{StatusCode: resp.StatusCode, StatusText: httpStatusText(resp), Headers: resp.Header, Body: body, statusTextSet: true}
}

// StatusErrorFromDownload is the HTTPStatusError of a failed download's
// response (fileutil Download* / PollJSON) with the given body. It keeps
// the response's reason phrase (DownloadError.StatusText), falling back to
// the standard text when the download carried none.
func StatusErrorFromDownload(dl *providererrors.DownloadError, body []byte) *HTTPStatusError {
	if dl == nil {
		return &HTTPStatusError{Body: body}
	}
	return &HTTPStatusError{StatusCode: dl.StatusCode, StatusText: dl.StatusText, Headers: http.Header(dl.Headers), Body: body}
}

// HTTPStatusError preserves non-2xx response metadata for provider error
// adapters while keeping the historical error string stable.
type HTTPStatusError struct {
	StatusCode int
	// StatusText is the response's reason phrase (TS response.statusText),
	// the fallback message of TS createJsonErrorResponseHandler /
	// createStatusCodeErrorResponseHandler. Empty when the error was not
	// built from a response (see Response.StatusText).
	StatusText string
	Headers    http.Header
	Body       []byte

	statusTextSet bool
}

// HTTPStatusText is TS response.statusText for the failed response. When
// the error was built from a response (Client, Response.StatusError,
// StatusErrorFromRaw) it is the reason phrase, which may be empty, and
// fromResponse is true. Otherwise it is StatusText when set, else the
// standard text for the code. It implements
// providererrors.HTTPStatusTextDetails.
func (e *HTTPStatusError) HTTPStatusText() (text string, fromResponse bool) {
	if e == nil {
		return "", false
	}
	if e.statusTextSet {
		return e.StatusText, true
	}
	if e.StatusText != "" {
		return e.StatusText, true
	}
	return http.StatusText(e.StatusCode), false
}

// Response is the failed response e describes, keeping its reason phrase.
func (e *HTTPStatusError) Response() *Response {
	if e == nil {
		return nil
	}
	return &Response{StatusCode: e.StatusCode, StatusText: e.StatusText, Headers: e.Headers, Body: e.Body, statusTextSet: e.statusTextSet}
}

// Text is HTTPStatusText without the flag: the text TS failed-response
// handlers fall back to.
func (e *HTTPStatusError) Text() string {
	text, _ := e.HTTPStatusText()
	return text
}

func (e *HTTPStatusError) Error() string {
	if e == nil {
		return "HTTP <nil>"
	}
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, string(e.Body))
}

// HTTPStatusDetails implements providererrors.HTTPStatusDetails so
// providererrors.NewProviderError can lift the status code, headers and body
// out of the cause chain.
func (e *HTTPStatusError) HTTPStatusDetails() (int, map[string]string, []byte) {
	if e == nil {
		return 0, nil, nil
	}
	// TS APICallError.responseHeaders is extractResponseHeaders(response):
	// repeated lines joined with ", " (the last Set-Cookie line wins), each
	// byte one character.
	headers := make(map[string]string, len(e.Headers))
	for k, v := range e.Headers {
		if len(v) > 0 {
			headers[strings.ToLower(k)] = providerutils.IsomorphicDecode(providerutils.FetchHeaderEntry(k, v))
		}
	}
	return e.StatusCode, headers, e.Body
}

// HTTPResponseHeader returns the raw response header, so error helpers can
// keep Go canonical key casing and every value of a repeated header.
func (e *HTTPStatusError) HTTPResponseHeader() http.Header {
	if e == nil {
		return nil
	}
	return e.Headers
}

// snapshot returns a point-in-time copy of the mutable client state (base
// URL and default headers) under the read lock, so callers never range over
// or concatenate the live fields while SetHeader/SetBaseURL may be running
// on another goroutine.
func (c *Client) requestDefaults(ctx context.Context) (string, map[string]string, error) {
	baseURL, headers := c.snapshot()
	// A base URL that names no host fails every request before anything is
	// sent (a form like "https://" + "api/x" would address host "api" with the
	// provider's credential). One rule: urlnorm.CheckBaseURLHost.
	if p := urlnorm.CheckBaseURLHost(baseURL); p != nil {
		field := c.baseURLField
		if field == "" {
			field = "baseURL"
		}
		return "", nil, providererrors.NewArgumentError(field, p.Message, p.Cause)
	}
	if err := c.overlayRequestHeaders(ctx, headers); err != nil {
		// TS resolves the config headers (a key or token function) before
		// the request and throws its error as is: a FetchRejection, so a
		// provider's error handler returns it unchanged. A LoadAPIKeyError
		// stays unmarked: every handler already returns it as is.
		var loadKeyErr *providererrors.LoadAPIKeyError
		if errwalk.AsTarget(err, &loadKeyErr) {
			return "", nil, err
		}
		return "", nil, RejectFetch(err)
	}
	return baseURL, headers, nil
}

// overlayRequestHeaders layers the request-time headers (HeadersFunc, then
// HeadersFuncCtx) over headers.
func (c *Client) overlayRequestHeaders(ctx context.Context, headers map[string]string) error {
	if c.headersFunc != nil {
		extra, err := c.headersFunc()
		if err != nil {
			return err
		}
		overlayHeaders(headers, extra)
	}
	if c.headersCtx != nil {
		extra, err := c.headersCtx(ctx)
		if err != nil {
			return err
		}
		overlayHeaders(headers, extra)
	}
	return nil
}

// overlayHeaders layers extra over headers. HTTP header names are
// case-insensitive, so an existing entry that differs only in case (the
// providers' tagged static headers are lower-cased) takes the new value under
// its own spelling instead of keeping both, where map order would pick the
// winner.
func overlayHeaders(headers, extra map[string]string) {
	for k, v := range extra {
		keep := k
		if _, exact := headers[k]; !exact {
			// Keep the lexicographically first spelling already present so the
			// result does not depend on map order.
			first := ""
			for existing := range headers {
				if strings.EqualFold(existing, k) && (first == "" || existing < first) {
					first = existing
				}
			}
			if first != "" {
				keep = first
			}
		}
		for existing := range headers {
			if existing != keep && strings.EqualFold(existing, k) {
				delete(headers, existing)
			}
		}
		headers[keep] = v
	}
}

func (c *Client) snapshot() (string, map[string]string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	headers := make(map[string]string, len(c.headers))
	for k, v := range c.headers {
		headers[k] = v
	}
	return c.baseURL, headers
}

// encodeQuery is URLSearchParams.toString() for a parameter map, in sorted
// key order so the URL is deterministic. It uses the
// application/x-www-form-urlencoded byte set: ASCII alphanumerics and
// "*-._" stay literal, space is "+", everything else (including "~", which
// Go's url.QueryEscape leaves alone) is percent-encoded in upper-case hex.
func encodeQuery(q map[string]string) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		formEscape(&b, k)
		b.WriteByte('=')
		formEscape(&b, q[k])
	}
	return b.String()
}

// requestQuery is the "?query" suffix of req's URL ("" with no parameters):
// the ordered SearchParams pairs first, then Query in sorted key order.
func requestQuery(req Request) string {
	var parts []string
	if req.SearchParams.Len() > 0 {
		parts = append(parts, req.SearchParams.Encode())
	}
	if len(req.Query) > 0 {
		parts = append(parts, encodeQuery(req.Query))
	}
	if len(parts) == 0 {
		return ""
	}
	return "?" + strings.Join(parts, "&")
}

// EncodeQuery exposes encodeQuery to provider packages that build their own
// URLs (URLSearchParams escaping).
func EncodeQuery(q map[string]string) string { return encodeQuery(q) }

func formEscape(b *strings.Builder, s string) {
	const hex = "0123456789ABCDEF"
	// Invalid UTF-8 becomes U+FFFD, as the WHATWG encoder does.
	for _, r := range s {
		switch {
		case r == ' ':
			b.WriteByte('+')
		case r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '*' || r == '-' || r == '.' || r == '_'):
			b.WriteByte(byte(r))
		default:
			var buf [4]byte
			n := utf8.EncodeRune(buf[:], r)
			for _, c := range buf[:n] {
				b.WriteByte('%')
				b.WriteByte(hex[c>>4])
				b.WriteByte(hex[c&15])
			}
		}
	}
}

// Do performs an HTTP request
func (c *Client) Do(ctx context.Context, req Request) (*Response, error) {
	baseURL, defaultHeaders, err := c.requestDefaults(ctx)
	if err != nil {
		return nil, err
	}

	// Build full URL
	url := baseURL + req.Path + requestQuery(req)

	// Serialize body if present
	var bodyReader io.Reader
	if req.Body != nil {
		switch body := req.Body.(type) {
		case io.Reader:
			bodyReader = body
		case []byte:
			bodyReader = bytes.NewReader(body)
		default:
			// JSON.stringify bytes: no HTML escaping of <, > and &, no
			// trailing newline (TS postJsonToApi).
			bodyBytes, err := jsonstr.Marshal(req.Body)
			if err != nil {
				return nil, fmt.Errorf("failed to marshal request body: %w", err)
			}
			bodyReader = bytes.NewReader(bodyBytes)
		}
	}

	// Create HTTP request
	reqCtx := ctx
	if mb, ok := req.Body.(*multipartBody); ok {
		var stopWatch func()
		reqCtx, stopWatch = mb.watchRequest(ctx)
		defer stopWatch()
	}
	httpReq, err := http.NewRequestWithContext(reqCtx, req.Method, url, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP request: %w", fileutil.WithURLText(err))
	}

	// Add default headers
	for k, v := range defaultHeaders {
		httpReq.Header.Set(k, v)
	}

	// Add request-specific headers
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}

	if !req.RawFetch {
		// Tag the request's User-Agent, appending to (not replacing) whatever
		// the headers above already set. See applyUserAgentSuffix.
		applyUserAgentSuffix(httpReq.Header)

		// Set content type for JSON body
		if req.Body != nil && httpReq.Header.Get("Content-Type") == "" {
			httpReq.Header.Set("Content-Type", "application/json")
		}
	}

	// Perform request
	start := time.Now()
	httpResp, err := WithFetchRedirects(c.client).Do(httpReq)
	if err != nil {
		if req.RawFetch {
			// TS: the fetch rejection propagates as is.
			if cause, ok := FetchRejectionCause(err); ok {
				return nil, cause
			}
			return nil, fileutil.WithURLText(err)
		}
		return nil, transportErrorForRequest(ctx, err, c.client, start)
	}
	defer httpResp.Body.Close() //nolint:errcheck

	// Read response body with the TS size limit (response-handler.ts
	// readResponseBodyAsText → readResponseWithSizeLimit, 2 GiB default) so a
	// hostile or broken endpoint cannot exhaust memory.
	respBody, err := fileutil.ReadResponseWithSizeLimit(httpResp, url, c.maxResponseBytes())
	if err != nil {
		if !req.RawFetch {
			return nil, successBodyReadFailure(ctx, httpResp, err)
		}
		return nil, err
	}

	return &Response{
		StatusCode:    httpResp.StatusCode,
		StatusText:    httpStatusText(httpResp),
		Headers:       httpResp.Header,
		Body:          respBody,
		statusTextSet: true,
	}, nil
}

// DoJSON performs an HTTP request and decodes the JSON response
func (c *Client) DoJSON(ctx context.Context, req Request, result interface{}) error {
	resp, err := c.Do(ctx, req)
	if err != nil {
		return err
	}
	resp.Body = responseText(resp.Body)

	// Check for error status codes
	if !statusOK(resp.StatusCode) {
		return &HTTPStatusError{
			StatusCode:    resp.StatusCode,
			StatusText:    resp.StatusText,
			Headers:       resp.Headers,
			Body:          resp.Body,
			statusTextSet: resp.statusTextSet,
		}
	}

	// TS createJsonResponseHandler: safeParseJSON (secureJsonParse, then the
	// schema) fails with the APICallError "Invalid JSON response" caused by
	// the JSONParseError, so the provider's validator (which parses with the
	// prototype check) runs first; the plain check covers a validator that
	// does not, and requests without one.
	if req.ValidateResponse != nil {
		if err := req.ValidateResponse(resp.StatusCode, resp.Headers, resp.Body); err != nil {
			return err
		}
	}
	if err := notJSONResponse(resp); err != nil {
		return err
	}
	if err := forbiddenPrototype(resp.Body); err != nil {
		return err
	}

	// Decode JSON response
	if err := decodeJSONBody(resp.Body, result); err != nil {
		return fmt.Errorf("failed to decode JSON response: %w", err)
	}

	return nil
}

// DoJSONResponse performs an HTTP request, decodes the JSON response body into result,
// and returns the raw Response (status code + headers + body).
// Use this instead of DoJSON when the caller needs response headers (e.g. to populate
// EmbeddingResult.Response).
func (c *Client) DoJSONResponse(ctx context.Context, req Request, result interface{}) (*Response, error) {
	resp, err := c.Do(ctx, req)
	if err != nil {
		return nil, err
	}
	resp.Body = responseText(resp.Body)
	if !statusOK(resp.StatusCode) {
		return nil, &HTTPStatusError{
			StatusCode:    resp.StatusCode,
			StatusText:    resp.StatusText,
			Headers:       resp.Headers,
			Body:          resp.Body,
			statusTextSet: resp.statusTextSet,
		}
	}
	// Validator first, as in DoJSON (TS "Invalid JSON response").
	if req.ValidateResponse != nil {
		if err := req.ValidateResponse(resp.StatusCode, resp.Headers, resp.Body); err != nil {
			return nil, err
		}
	}
	if err := notJSONResponse(resp); err != nil {
		return nil, err
	}
	if err := forbiddenPrototype(resp.Body); err != nil {
		return nil, err
	}
	if err := decodeJSONBody(resp.Body, result); err != nil {
		return nil, fmt.Errorf("failed to decode JSON response: %w", err)
	}
	return resp, nil
}

// decodeJSONBody decodes a response body into result. TS response schemas
// declare counts and timestamps as z.number(), which accepts fractional and
// exponent forms (1.5, 2.0, 1e9) that Go's integer struct fields reject; when
// the strict decode fails on such a number, the body is decoded again with
// providerutils.UnmarshalChunk, which truncates only the numbers under the
// member names the decoder reported. A body that decodes strictly is
// unchanged. When the retry also fails on a number (a number where the
// schema wants another type), the strict decode's error is returned, so it
// names the value as sent; when the retry fails on anything else, that
// error is returned, since it is the real schema violation the strict
// decode did not reach (Go reports only the first type error).
//
// The body is read as text first (responseText), as TS parses
// response.text().
func decodeJSONBody(body []byte, result interface{}) error {
	body = responseText(body)
	// zod matches object keys exactly; drop the ones encoding/json would
	// fill a field with only case-insensitively.
	body = jsonexact.Filter(body, result)
	err := jsonexact.Decode(body, result)
	var typeErr *json.UnmarshalTypeError
	if err == nil || !errwalk.AsTarget(err, &typeErr) || !strings.HasPrefix(typeErr.Value, "number") {
		return err
	}
	retryErr := providerutils.UnmarshalChunk(body, result)
	if retryErr == nil {
		return nil
	}
	var retryTypeErr *json.UnmarshalTypeError
	if errwalk.AsTarget(retryErr, &retryTypeErr) && !strings.HasPrefix(retryTypeErr.Value, "number") {
		return retryErr
	}
	return err
}

// notJSONResponse is TS createJsonResponseHandler for a successful body that
// is not JSON text (an empty body included, such as the null body fetch gives
// a 204 or 205 response): safeParseJSON fails and the handler throws the
// APICallError "Invalid JSON response" with the status, headers and body,
// caused by the JSONParseError. It is built without a provider name;
// providererrors.NewProviderError returns it as is under the handler's name.
func notJSONResponse(resp *Response) error {
	if json.Valid(resp.Body) {
		return nil
	}
	return providerutils.InvalidJSONResponseError("", resp.StatusCode, resp.Headers, resp.Body, nil)
}

// forbiddenPrototype is the response handlers' secureJsonParse check: a body
// with a `__proto__` key or a `constructor.prototype` key fails with the TS
// JSONParseError (inside the decode error DoJSON returns for any body that
// does not parse).
func forbiddenPrototype(body []byte) error {
	if err := jsonexact.CheckPrototype(body); err != nil {
		return fmt.Errorf("failed to decode JSON response: %w", providererrors.NewJSONParseError(string(body), err))
	}
	return nil
}

// utf8BOM is the UTF-8 byte order mark TextDecoder drops.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// responseText is a JSON response body as TS response.text() reads it (the
// JSON response and error handlers, response-handler.ts): a WHATWG UTF-8
// decode that drops a leading BOM and turns each maximal invalid sequence
// into one U+FFFD. A valid body without a BOM is returned as is.
func responseText(body []byte) []byte {
	if bytes.HasPrefix(body, utf8BOM) || !utf8.Valid(body) {
		return []byte(prompt.DecodeUTF8Text(body))
	}
	return body
}

// streamClient returns the client used for streaming requests. The shared
// DefaultHTTPClient has no whole-request timeout; if one is ever set on it
// (for example by a caller mutating DefaultHTTPClient), streams use a copy
// without it so a stream still being read is not aborted. A caller-supplied
// client (or an explicit Config.Timeout) is honoured as is.
func (c *Client) streamClient() *http.Client {
	if c.client == DefaultHTTPClient && DefaultHTTPClient.Timeout > 0 {
		clone := *DefaultHTTPClient
		clone.Timeout = 0
		return &clone
	}
	return c.client
}

// httpStatusText is TS response.statusText (fileutil.ResponseStatusText).
func httpStatusText(resp *http.Response) string {
	return fileutil.ResponseStatusText(resp)
}

// statusOK is fetch's response.ok: a 2xx status. TS postToApi / getFromApi
// run the failed-response handler for anything else, including an
// unfollowed 3xx (post-to-api.ts 111, get-from-api.ts 99).
func statusOK(code int) bool {
	return code >= 200 && code < 300
}

// WithFetchRedirects returns a shallow copy of client whose redirect policy
// keeps only a fixed safelist of request headers (Accept, Accept-Encoding,
// Accept-Language, User-Agent, and Content-Type when a body is resent) once the
// redirect chain crosses an origin (scheme, host and port); see
// fileutil.StripCrossOriginRequestHeaders. This is stricter than fetch, which
// removes only Authorization (undici also Proxy-Authorization and Cookie) and
// forwards a vendor key header such as X-Api-Key to the other origin: the SDK
// never does. Same-origin redirects are unchanged. The client's own
// CheckRedirect runs after the SDK strips headers and can modify the request.
// When no hook is set, the SDK applies net/http's 10-hop limit. The caller's
// client is unchanged.
func WithFetchRedirects(client *http.Client) *http.Client {
	cp := *client
	next := client.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		fileutil.StripCrossOriginRequestHeaders(req, via)
		if next != nil {
			return next(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &cp
}

// DoStream performs an HTTP request that returns a streaming response
func (c *Client) DoStream(ctx context.Context, req Request) (*http.Response, error) {
	baseURL, defaultHeaders, err := c.requestDefaults(ctx)
	if err != nil {
		return nil, err
	}

	// Build full URL
	url := baseURL + req.Path + requestQuery(req)

	// Serialize body if present
	var bodyReader io.Reader
	if req.Body != nil {
		switch body := req.Body.(type) {
		case io.Reader:
			bodyReader = body
		case []byte:
			bodyReader = bytes.NewReader(body)
		default:
			// JSON.stringify bytes: no HTML escaping of <, > and &, no
			// trailing newline (TS postJsonToApi).
			bodyBytes, err := jsonstr.Marshal(req.Body)
			if err != nil {
				return nil, fmt.Errorf("failed to marshal request body: %w", err)
			}
			bodyReader = bytes.NewReader(bodyBytes)
		}
	}

	// Create HTTP request
	reqCtx := ctx
	if mb, ok := req.Body.(*multipartBody); ok {
		var stopWatch func()
		reqCtx, stopWatch = mb.watchRequest(ctx)
		defer stopWatch()
	}
	httpReq, err := http.NewRequestWithContext(reqCtx, req.Method, url, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP request: %w", fileutil.WithURLText(err))
	}

	// Add default headers
	for k, v := range defaultHeaders {
		httpReq.Header.Set(k, v)
	}

	// Add request-specific headers
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}

	// Tag the request's User-Agent, appending to (not replacing) whatever
	// the headers above already set. See applyUserAgentSuffix.
	applyUserAgentSuffix(httpReq.Header)

	// Set content type for JSON body
	if req.Body != nil && httpReq.Header.Get("Content-Type") == "" {
		httpReq.Header.Set("Content-Type", "application/json")
	}

	// Perform request. http.Client.Timeout covers reading the response body,
	// so a timeout set on the shared default client would cut off
	// long-running streams (TS fetch has no overall timeout; callers cancel
	// via ctx); streamClient drops it.
	hc := c.streamClient()
	start := time.Now()
	httpResp, err := WithFetchRedirects(hc).Do(httpReq)
	if err != nil {
		return nil, transportErrorForRequest(ctx, err, hc, start)
	}

	// Check for error status codes
	if !statusOK(httpResp.StatusCode) {
		defer httpResp.Body.Close() //nolint:errcheck
		errBody, readErr := fileutil.ReadResponseWithSizeLimit(httpResp, url, c.maxResponseBytes())
		if readErr != nil {
			if failure := successBodyReadFailure(ctx, httpResp, readErr); failure != readErr {
				return nil, failure
			}
		}
		return nil, &HTTPStatusError{
			StatusCode:    httpResp.StatusCode,
			StatusText:    httpStatusText(httpResp),
			Headers:       httpResp.Header,
			Body:          responseText(errBody),
			statusTextSet: true,
		}
	}

	// fetch gives a 204 or 205 response a null body, so the TS stream
	// response handlers (createEventSourceResponseHandler,
	// createJsonStreamResponseHandler) throw EmptyResponseBodyError, which
	// postToApi wraps in the APICallError "Failed to process successful
	// response" (no response body; not retryable for a 2xx status).
	if !req.KeepNullBody && isNullBodyStatus(httpResp.StatusCode) {
		_ = httpResp.Body.Close()
		return nil, SuccessfulResponseFailure(httpResp, &providererrors.EmptyResponseBodyError{})
	}

	// Return the response for streaming (caller must close Body). A read
	// error in the middle of the body is the TS wrapResponseBodyStream
	// failure (successBody).
	if !req.RawBodyReadErrors {
		wrapSuccessBody(ctx, httpResp)
	}
	return httpResp, nil
}

// isNullBodyStatus reports the fetch spec's null body statuses a client can
// receive as a final response (204 No Content, 205 Reset Content): fetch
// gives them a null response body, net/http an empty one.
func isNullBodyStatus(code int) bool {
	return code == http.StatusNoContent || code == http.StatusResetContent
}

// SuccessfulResponseFailure is the TS postToApi / getFromApi APICallError
// "Failed to process successful response" for a successful resp whose
// response handler failed with cause: the status code and the response
// headers (TS extractResponseHeaders keys), no response body. It is built
// without a provider name; providererrors.NewProviderError (every
// provider's error fallback) returns it as is under its own name.
func SuccessfulResponseFailure(resp *http.Response, cause error) *providererrors.ProviderError {
	_, headers, _ := (&HTTPStatusError{StatusCode: resp.StatusCode, Headers: resp.Header}).HTTPStatusDetails()
	return &providererrors.ProviderError{
		StatusCode:      resp.StatusCode,
		Message:         providererrors.FailedToProcessSuccessfulResponseMessage,
		Cause:           cause,
		ResponseHeaders: headers,
	}
}

// Post performs a POST request
func (c *Client) Post(ctx context.Context, path string, body interface{}) (*Response, error) {
	return c.Do(ctx, Request{
		Method: http.MethodPost,
		Path:   path,
		Body:   body,
	})
}

// PostJSON performs a POST request and decodes the JSON response
func (c *Client) PostJSON(ctx context.Context, path string, body, result interface{}) error {
	return c.DoJSON(ctx, Request{
		Method: http.MethodPost,
		Path:   path,
		Body:   body,
	}, result)
}

// Get performs a GET request
func (c *Client) Get(ctx context.Context, path string) (*Response, error) {
	return c.Do(ctx, Request{
		Method: http.MethodGet,
		Path:   path,
	})
}

// GetJSON performs a GET request and decodes the JSON response
func (c *Client) GetJSON(ctx context.Context, path string, result interface{}) error {
	return c.DoJSON(ctx, Request{
		Method: http.MethodGet,
		Path:   path,
	}, result)
}

// SetHeader sets a default header for all requests
func (c *Client) SetHeader(key, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.headers == nil {
		c.headers = make(map[string]string)
	}
	c.headers[key] = value
}

// Headers returns a copy of the client's default headers (e.g.
// Authorization, provider-specific auth headers, and any custom headers
// merged in at construction). Used by callers that need to authenticate a
// non-HTTP connection (e.g. a WebSocket handshake) the same way the client
// authenticates its own requests.
//
// Request-time headers from Config.HeadersFunc (a lazily loaded API key) are
// layered over the defaults. When that function fails (a missing key) the
// defaults are returned as configured; Do and DoStream surface the error.
func (c *Client) Headers() map[string]string {
	c.mu.RLock()
	out := make(map[string]string, len(c.headers))
	for k, v := range c.headers {
		out[k] = v
	}
	c.mu.RUnlock()
	with := make(map[string]string, len(out))
	for k, v := range out {
		with[k] = v
	}
	if c.overlayRequestHeaders(context.Background(), with) == nil {
		return with
	}
	return out
}

// RequestHeaders is Headers for a connection that must be authenticated like
// a request (a WebSocket handshake): when Config.HeadersFunc fails (a missing
// API key) the error is returned (a LoadAPIKeyError) instead of handing back
// headers without credentials.
func (c *Client) RequestHeaders() (map[string]string, error) {
	return c.RequestHeadersCtx(context.Background())
}

// RequestHeadersCtx is RequestHeaders with the context HeadersFuncCtx
// resolves its credential with.
func (c *Client) RequestHeadersCtx(ctx context.Context) (map[string]string, error) {
	c.mu.RLock()
	out := make(map[string]string, len(c.headers))
	for k, v := range c.headers {
		out[k] = v
	}
	c.mu.RUnlock()
	if err := c.overlayRequestHeaders(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetBaseURL updates the base URL
func (c *Client) SetBaseURL(baseURL string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.baseURL = baseURL
}

// transportError is TransportError (the name older client code uses).
func transportError(err error) error { return TransportError(err) }

// TransportError wraps a failure from an http.Client Do call. Mirrors TS
// provider-utils handleFetchError: a cancellation or the caller's own
// timeout (TS AbortError / TimeoutError) is returned unchanged, a
// FetchRejection is returned as is, and every other transport failure,
// connect, TLS and response-header timeouts included (TS
// RETRYABLE_NETWORK_ERROR_CODES ETIMEDOUT, UND_ERR_CONNECT_TIMEOUT,
// UND_ERR_HEADERS_TIMEOUT), becomes the retryable "Cannot connect to API:
// <cause>" error (IsRetryable reports true). The cause stays available to
// errors.As. Provider code that calls a raw http.Client uses it so its
// transport failures read and retry like the internal client's; with the
// request's context at hand, TransportErrorCtx tells a dial timeout from the
// caller's deadline.
func TransportError(err error) error {
	return transportErrorFor(context.Background(), err, nil, false)
}

// TransportErrorCtx is TransportError for a request made with ctx: once ctx
// is done the failure is the caller's abort or deadline and is returned
// unchanged, and a timeout while ctx is still live is the transport's own
// (a connect, TLS or response-header timeout), which TS retries.
func TransportErrorCtx(ctx context.Context, err error) error {
	return transportErrorFor(ctx, err, ctx.Err, false)
}

// transportErrorForRequest is TransportErrorCtx for a request that hc started
// at start. net/http marks its own Client.Timeout in the error text
// ("Client.Timeout exceeded") only when its timer goroutine has run before the
// transport returns; the request context it derives from the same Timeout can
// end the request first, and the error is then a plain "context deadline
// exceeded" (the order is a race inside net/http). The elapsed time decides it
// whatever that order: the deadline net/http sets is start + Timeout or
// later, so a deadline error after at least the client's Timeout is the
// client's timeout (returned unchanged, TS TimeoutError); before it, the
// deadline is the transport's own (a connect, TLS or response-header
// timeout), which TS retries.
func transportErrorForRequest(ctx context.Context, err error, hc *http.Client, start time.Time) error {
	timedOut := hc != nil && hc.Timeout > 0 && time.Since(start) >= hc.Timeout
	return transportErrorFor(ctx, err, ctx.Err, timedOut)
}

// transportReadBound bounds the read of a transport error whose request
// context is already done (the wait cannot use that context).
var transportReadBound = 5 * time.Second

// transportClass is what the read of a transport error learned.
type transportClass struct {
	rejection     *FetchRejection
	canceled      bool // errors.Is context.Canceled
	clientTimeout bool // http.Client Timeout fired
	deadlineNoHdr bool // a deadline that is not net/http's response-header timeout
	deadline      bool // errors.Is context.DeadlineExceeded
	upload        *multipartReadError
	unreadable    bool // the chain is cyclic or deeper than errwalk reads
}

// transportFallbackText is the text of an error whose Error method faulted.
const transportFallbackText = "the transport error could not be read"

// transportErrorFor is TransportError with ctx, which bounds the reading of err
// (nil: unbounded), and ctxErr, the request context's Err (nil when the
// context is not known). err is the error a caller's http.Client or
// RoundTripper returned: its methods are caller code, so they are read through
// guard.Inspect and the result never runs them again (connectError carries the
// text). An error that could not be read is not classified as a connection
// failure (it is not retried): the fault is the result, or err unchanged when
// the request context ended first. clientTimedOut reports that the request
// has run for its http.Client's whole Timeout (transportErrorForRequest): a
// deadline is then the client's timeout even without net/http's mark.
func transportErrorFor(ctx context.Context, err error, ctxErr func() error, clientTimedOut bool) error {
	if err == nil {
		return nil
	}
	if isSuccessfulResponseFailure(err) {
		// TS handleFetchError returns an APICallError as is: a body read
		// failure of a successful response is never "Cannot connect to API".
		// When its cause chain holds a network failure it is returned marked
		// retryable, everything else kept (TS findNetworkError, then a new
		// APICallError with the same fields and isRetryable true).
		return retryableOnNetworkCause(ctx, err.(*providererrors.ProviderError))
	}
	rctx := ctx
	if rctx != nil && rctx.Err() != nil {
		var cancel context.CancelFunc
		rctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), transportReadBound)
		defer cancel()
	}
	cls, fault := guard.Inspect(rctx, "transport error", err, func(e error) transportClass {
		// our own type: the chain stops at it, no caller method runs
		var upload *multipartReadError
		_ = errwalk.AsTarget(e, &upload)
		var rejection *FetchRejection
		if errwalk.AsTarget(e, &rejection) {
			return transportClass{rejection: rejection, upload: upload}
		}
		_, complete := errwalk.Walk(e, errwalk.TypedDepth, func(error) bool { return false })
		return transportClass{
			upload:        upload,
			unreadable:    !complete,
			canceled:      errwalk.Is(e, context.Canceled),
			clientTimeout: isClientTimeout(e),
			deadlineNoHdr: errwalk.Is(e, context.DeadlineExceeded) && !strings.Contains(e.Error(), "timeout awaiting response headers"),
			deadline:      errwalk.Is(e, context.DeadlineExceeded),
		}
	})
	if fault != nil {
		if fault.Kind == guard.Abandoned {
			return fileutil.WithURLText(err)
		}
		return fault
	}
	if clientTimedOut && cls.deadline {
		// the request ran for its client's whole Timeout: the deadline is the
		// client's even without net/http's mark (transportErrorForRequest)
		cls.clientTimeout = true
	}
	var also error // the caller's own upload read error, for the caller's errors.Is / As
	if cls.upload != nil {
		also = cls.upload.cause
	}
	if cls.rejection != nil {
		return withAlso(cls.rejection, also)
	}
	if cls.canceled || (ctxErr != nil && ctxErr() != nil) || cls.clientTimeout || (ctxErr == nil && cls.deadlineNoHdr) {
		return withAlso(fileutil.WithURLText(err), also)
	}
	if cls.unreadable {
		// TS handleFetchError stops at a cyclic cause chain and returns the
		// error as is: a chain that cannot be read cannot be told from a
		// connection failure, so it is not wrapped as one (and not retried).
		return fileutil.WithURLText(err)
	}
	// transportNetworkFailure reads texts (Error); a fault there leaves the
	// error unclassified as a network failure, and the text probe below
	// routes it behind the fixed text.
	network, netFault := guard.Inspect(rctx, "transport error class", err, func(e error) bool { return transportNetworkFailure(e) })
	if netFault != nil && netFault.Kind == guard.Abandoned {
		return fileutil.WithURLText(err)
	}
	if !network && !cls.deadline && cls.upload == nil {
		// TS handleFetchError returns every other error as is (ruling 39):
		// an error a caller's RoundTripper or http.Client returns for its
		// own reason is not a connection failure and is not retried. (A
		// deadline here is the transport's own connect, TLS or header
		// timeout: the caller's abort and the client's Timeout returned
		// above.) Its text is read once through guard.Inspect: a text that
		// names a URL with more than its host and path is returned behind the
		// scrubbed text (fileutil.ScrubURLText), one whose read faulted
		// behind the fixed text, so no SDK code runs a faulting Error method
		// again; any other error is returned unchanged.
		text, fault := guard.Inspect(rctx, "transport error text", err, func(e error) string {
			s := e.Error()
			if scrubbed := fileutil.ScrubURLText(s, e); scrubbed != s {
				return scrubbed
			}
			return ""
		})
		if fault != nil {
			return &asIsTransportError{err: err, text: transportFallbackText}
		}
		if text != "" {
			return &asIsTransportError{err: err, text: text}
		}
		return err
	}
	return &connectError{err: err, text: transportErrorText(rctx, err), deadline: cls.deadline, also: also}
}

// transportNetworkLinkPackages are the packages of the Go HTTP stack whose
// error types report a failure to reach or talk to the server (TS: the
// fetch-failed TypeError of the platform fetch, whatever its cause).
var transportNetworkLinkPackages = map[string]bool{
	"net": true, "net/http": true, "internal/poll": true, "crypto/tls": true, "crypto/x509": true,
	"golang.org/x/net/http2": true,
}

// transportNetworkFailure is the Go form of TS handleFetchError's two
// network tests (handle-fetch-error.ts): a fetch-failed TypeError with a
// cause (Go: an error of the net/http stack in the chain: a type of
// transportNetworkLinkPackages, a net.Error that reports a timeout, or an
// errors.New value with a "net/http: " / "http2: " text) or a chain holding
// a known network error code (Go: IsConnectionFailure, errno, EOF, DNS, TLS
// and certificate errors). The
// *url.Error net/http wraps every Do failure in is not itself evidence: it
// also wraps the error of a caller's RoundTripper.
func transportNetworkFailure(err error) bool {
	if IsConnectionFailure(err) {
		return true
	}
	found, _ := errwalk.Walk(err, errwalk.TypedDepth, func(e error) bool {
		if _, ok := e.(*neturl.Error); ok {
			return false
		}
		t := reflect.TypeOf(e)
		if t.Kind() == reflect.Pointer { // an error is a value or one pointer
			t = t.Elem()
		}
		if transportNetworkLinkPackages[t.PkgPath()] {
			return true
		}
		if ne, ok := e.(net.Error); ok && ne.Timeout() {
			return true
		}
		if t.PkgPath() != "errors" {
			return false
		}
		// the sentinel errors of net/http and its bundled http2 are
		// errors.New values: their text names the stack
		text := e.Error()
		return strings.HasPrefix(text, "net/http: ") || strings.HasPrefix(text, "http2: ")
	})
	return found
}

// asIsTransportError is a transport error returned as is (not a connection
// failure, not retryable) with the text read once: the URL-scrubbed text, or
// the fixed text when its Error method faulted. err stays in the chain for
// errors.Is / As.
type asIsTransportError struct {
	err  error
	text string
}

func (e *asIsTransportError) Error() string { return e.text }
func (e *asIsTransportError) Unwrap() error { return e.err }

// transportErrorText reads the text of err through guard.Inspect (fixed text on
// a fault): at most guard.MaxErrorText bytes at a character boundary, valid UTF-8
// (a bad byte becomes U+FFFD), and a cut text ends with the SDK's truncation
// marker (the one of the tool output) so the cut is visible. For the
// *url.Error of an http.Client it is the text of the cause, without the
// `Get "<url>": ` prefix (TS handleFetchError: `Cannot connect to API:
// ${cause.message}`, the URL in its own field); any URL of a *url.Error
// elsewhere in the chain is named by its host and path only
// (fileutil.URLForText). The URL stays in the chain for errors.As.
func transportErrorText(ctx context.Context, err error) string {
	type text struct {
		s       string
		omitted int // characters left out
	}
	t, fault := guard.Inspect(ctx, "transport error text", err, func(e error) text {
		s := e.Error()
		if ue, ok := e.(*neturl.Error); ok && ue != nil && ue.Err != nil {
			s = ue.Err.Error()
		}
		s = strings.ToValidUTF8(fileutil.ScrubURLText(s, e), "\uFFFD")
		if len(s) <= guard.MaxErrorText {
			return text{s: s}
		}
		cut := guard.MaxErrorText
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return text{s: strings.Clone(s[:cut]), omitted: utf8.RuneCountInString(s[cut:])}
	})
	if fault != nil {
		return transportFallbackText
	}
	if t.omitted > 0 {
		return t.s + fmt.Sprintf("\n[Output truncated: %d characters omitted.]", t.omitted)
	}
	return t.s
}

// withAlso returns err, or err with also added to its chain.
func withAlso(err, also error) error {
	if also == nil {
		return err
	}
	return &alsoError{err: err, also: also}
}

// alsoError is err whose chain also holds also (Unwrap []error).
type alsoError struct{ err, also error }

func (e *alsoError) Error() string   { return e.err.Error() }
func (e *alsoError) Unwrap() []error { return []error{e.err, e.also} }

// isCallerAbort reports whether a transport failure is TS isAbortError: the
// caller canceled (context.Canceled), the caller's context ended, or the
// http.Client's own Timeout fired (TS fetch with AbortSignal.timeout throws
// a TimeoutError). Without the context (ctxErr nil) a deadline counts as
// the caller's unless it is net/http's response-header timeout; an OS
// connect timeout (ETIMEDOUT) is no deadline.
func isCallerAbort(err error, ctxErr func() error) bool {
	if errwalk.Is(err, context.Canceled) {
		return true
	}
	if ctxErr != nil && ctxErr() != nil {
		return true
	}
	if isClientTimeout(err) {
		return true
	}
	if ctxErr != nil {
		return false
	}
	return errwalk.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "timeout awaiting response headers")
}

// isClientTimeout reports an http.Client Timeout (net/http marks it
// "(Client.Timeout exceeded ...)" in the *url.Error text).
func isClientTimeout(err error) bool {
	var netErr net.Error
	return errwalk.AsTarget(err, &netErr) && netErr.Timeout() && strings.Contains(err.Error(), "Client.Timeout exceeded")
}

// connectError is a failure to reach the API (TS: an APICallError with
// isRetryable=true built by handleFetchError). The cause stays available to
// errors.As; a transport timeout's cause no longer matches
// errors.Is(err, context.DeadlineExceeded), since it is not the caller's
// deadline (TS: an APICallError, not a TimeoutError), so callers that stop
// on a deadline still retry it.
type connectError struct {
	err      error
	text     string // err's text, read once through guard.ErrorText
	deadline bool   // err matches context.DeadlineExceeded, read once
	also     error  // the caller's upload read error (see multipartReadError)
}

// Is and As reach the caller's upload read error as well as the unwrap chain.
func (e *connectError) Is(target error) bool { return e.also != nil && errwalk.Is(e.also, target) }
func (e *connectError) As(target any) bool   { return e.also != nil && asTarget(e.also, target) }

func (e *connectError) Error() string { return "Cannot connect to API: " + e.text }
func (e *connectError) Unwrap() error {
	if e.deadline {
		return transportTimeoutCause{e.err}
	}
	return e.err
}

// IsRetryable reports true: TS retries connection failures.
func (e *connectError) IsRetryable() bool { return true }

// transportTimeoutCause is a transport timeout as a connectError cause: it
// reads like err (errors.As reaches err's chain, *url.Error and net.Error
// included, and errors.Is matches what err does) except that it is not
// context.DeadlineExceeded.
type transportTimeoutCause struct{ err error }

func (c transportTimeoutCause) Error() string { return c.err.Error() }

func (c transportTimeoutCause) Is(target error) bool {
	return target != context.DeadlineExceeded && errwalk.Is(c.err, target)
}

func (c transportTimeoutCause) As(target interface{}) bool { return asTarget(c.err, target) }

// asTarget is errors.As for a target only known at run time (the As methods
// above receive one), on the bounded, cycle-safe walk: an error chain from a
// caller's RoundTripper or body reader may be cyclic.
func asTarget(err error, target any) bool {
	val := reflect.ValueOf(target)
	if val.Kind() != reflect.Pointer || val.IsNil() {
		return false
	}
	typ := val.Type().Elem()
	found, _ := errwalk.Walk(err, errwalk.TypedDepth, func(e error) bool {
		if reflect.TypeOf(e).AssignableTo(typ) {
			val.Elem().Set(reflect.ValueOf(e))
			return true
		}
		as, ok := e.(interface{ As(any) bool })
		return ok && as.As(target)
	})
	return found
}

// Timeout reports true (net.Error).
func (c transportTimeoutCause) Timeout() bool { return true }

// Temporary reports true (net.Error).
func (c transportTimeoutCause) Temporary() bool { return true }

// FetchRejection marks an error a provider's own http.RoundTripper raises
// before (or instead of) a network round trip: a credential, signing or
// configuration failure. In TS such an error is thrown by the provider's
// fetch wrapper or by its headers() resolution (bedrock / anthropic-aws
// createSigV4FetchFunction, google-vertex and azure token headers), and
// provider-utils handleFetchError returns any rejection that is not a failed
// fetch unchanged: it is not the retryable APICallError "Cannot connect to
// API". transportError therefore returns a FetchRejection itself (without
// the *url.Error "Post <url>:" prefix or the connect wrapper), and a
// provider's error handler returns Err as is (FetchRejectionCause), so the
// caller gets the credential error unchanged and the core retry does not
// retry it. Only pre-network errors are marked: an error of the base
// transport the RoundTripper delegates to keeps the failed-fetch path.
//
// Err must not carry a token or secret in its text.
type FetchRejection struct{ Err error }

// Error returns Err's text.
func (e *FetchRejection) Error() string { return e.Err.Error() }

// Unwrap returns Err.
func (e *FetchRejection) Unwrap() error { return e.Err }

// RejectFetch marks err (when non-nil) as a FetchRejection.
func RejectFetch(err error) error {
	if err == nil {
		return nil
	}
	var existing *FetchRejection
	if errwalk.AsTarget(err, &existing) {
		return err
	}
	return &FetchRejection{Err: err}
}

// UnwrapFetchRejection returns the error a FetchRejection marks, or err
// itself. Call sites that return a request error as is (TS: postToApi lets a
// transport failure propagate unchanged) use it so the marker never reaches
// the caller.
func UnwrapFetchRejection(err error) error {
	if cause, ok := FetchRejectionCause(err); ok {
		return cause
	}
	return err
}

// FetchRejectionCause returns the error a provider RoundTripper rejected the
// request with (see FetchRejection), when err's chain holds one. Provider
// error handlers return it unwrapped, like TS.
func FetchRejectionCause(err error) (error, bool) {
	var rejection *FetchRejection
	if errwalk.AsTarget(err, &rejection) {
		return rejection.Err, true
	}
	return nil, false
}

// StatusProviderError builds a *providererrors.ProviderError for a non-2xx
// provider response, mirroring the TS APICallError a failedResponseHandler
// produces: the status code (and so retryability), response headers and body
// are preserved and the message is taken from the JSON error body when
// present.
func StatusProviderError(providerName string, statusCode int, headers http.Header, body []byte) error {
	return StatusProviderErrorFrom(providerName, &HTTPStatusError{StatusCode: statusCode, Headers: headers, Body: body})
}

// StatusProviderErrorFrom is StatusProviderError for a status error built
// from the response, so the fallback message is its reason phrase (TS
// response.statusText).
func StatusProviderErrorFrom(providerName string, cause *HTTPStatusError) error {
	return providererrors.NewProviderError(providerName, 0, "", cause.Error(), cause)
}
