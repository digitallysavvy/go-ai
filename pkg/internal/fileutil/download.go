package fileutil

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/atob"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

const (
	// DefaultMaxDownloadSize is the default maximum download size: 2 GiB.
	//
	// This limit prevents memory exhaustion from unbounded downloads.
	// Very large downloads risk exceeding default memory limits and causing
	// out-of-memory errors. Setting this limit converts an unrecoverable OOM
	// crash into a catchable DownloadError.
	DefaultMaxDownloadSize = 2 * 1024 * 1024 * 1024 // 2 GiB
)

// DownloadOptions contains options for downloading files
type DownloadOptions struct {
	// Timeout for the download operation. Zero means the 60 s default;
	// NoTimeout (any negative value) sets none, as TS download does (the
	// request then ends only with its context).
	Timeout time.Duration

	// Headers to include in the request
	Headers map[string]string

	// MaxSize limits the size of the download (in bytes)
	// Default: 2 GiB (DefaultMaxDownloadSize)
	MaxSize int64

	// URLValidator is called before fetching and after each redirect to validate
	// the URL. Return a non-nil error to abort the download. Nil means no validation.
	URLValidator func(string) error

	// Transport performs the HTTP requests. DefaultDownloadOptions sets it to
	// SafeTransport(), which validates and pins DNS results at connect time.
	// TS removed its DNS-pinned default (2ebc78b654) and asks callers to
	// inject guarded-fetch; Go keeps the protection on by default. A nil
	// Transport uses http.DefaultTransport and performs no connect-time
	// validation; a custom Transport is responsible for equivalent
	// validation (TS: an injected fetch). URL validation, redirect checks
	// and header isolation apply with any Transport.
	Transport http.RoundTripper

	// RawFetch is a TS call of the fetch function itself instead of
	// download(): the request carries no SDK user-agent tag, and a non-2xx
	// response's body is returned as the data (fetch resolves for any
	// status; the caller reads response.arrayBuffer(); DownloadToWriter
	// still fails it). URL validation,
	// connect-time checks, redirect checks, header isolation and MaxSize
	// still apply.
	RawFetch bool

	// Client is the caller's own HTTP client (a provider's HTTPClient, TS
	// `fetch`) for a request to the provider's own origin. NewDownloadClient
	// builds its client from it: its Timeout (when positive) bounds the
	// request, its Jar is used, and its CheckRedirect runs AFTER the SDK's
	// redirect rules (same-origin check, header stripping, https to http
	// refusal, the redirect bound), so it can only make them stricter. Its
	// Transport is not read here: the caller of this package passes it where
	// the routing transport sends same-origin hops (TrustedOriginDownloadOptions).
	// Nil means none.
	Client *http.Client

	// UserAgent selects the SDK user-agent tag the request carries (ignored
	// with RawFetch, which sends none). The zero value is TS download().
	UserAgent UserAgentMode

	// MaxRedirects bounds the redirects followed (TS
	// fetchWithValidatedRedirects maxRedirects). Nil means 10; zero follows
	// none.
	MaxRedirects *int
}

// UserAgentMode is the SDK user-agent tag a download appends to the
// caller's User-Agent, by the TS function the call ports.
type UserAgentMode int

const (
	// UserAgentDownload is TS download() (packages/ai): `ai-sdk/<version>`
	// plus the runtime tag.
	UserAgentDownload UserAgentMode = iota
	// UserAgentAPI is TS getFromApi: the runtime tag only, the shape every
	// SDK client request has (Go sends no ai-sdk-provider-utils tag, see
	// internalhttp applyUserAgentSuffix). TrustedOriginDownloadOptions sets
	// it.
	UserAgentAPI
	// UserAgentNone is TS downloadBlob (fetchUntrustedUrl with no headers):
	// no SDK tag at all. NoTimeoutDownloadOptions sets it.
	UserAgentNone
)

// DownloadResult contains downloaded file bytes and response metadata.
type DownloadResult struct {
	Data        []byte
	ContentType string

	// Headers are the successful response's HTTP headers, when the request
	// reached an HTTP response (nil for data: URLs). PollJSON callers use
	// this to surface a provider's response headers on the caller-visible
	// result, matching TS getFromApi's responseHeaders.
	Headers map[string][]string

	// StatusCode is the final HTTP response's status (0 for data: URLs), so
	// a caller can tell a 204 / 205 reply, whose body fetch reports as null
	// (see EmptyBinaryBodyError), from a 200 with an empty body.
	StatusCode int
}

// EmptyBinaryBodyError is TS createBinaryResponseHandler's APICallError
// "Response body is empty" for a successful response fetch gives a null
// body (204 No Content, 205 Reset Content): the status and response headers,
// no body. It is nil for every other status (a 200 with an empty body is an
// empty, not a null, body and returns no bytes).
func EmptyBinaryBodyError(provider string, statusCode int, headers http.Header) error {
	if statusCode != http.StatusNoContent && statusCode != http.StatusResetContent {
		return nil
	}
	perr := providererrors.NewProviderError(provider, statusCode, "", "Response body is empty", nil)
	// TS extractResponseHeaders: lower-case names.
	lower := make(map[string]string, len(headers))
	for k, v := range headers {
		lower[strings.ToLower(k)] = providerutils.IsomorphicDecode(providerutils.FetchHeaderEntry(k, v))
	}
	perr.ResponseHeaders = lower
	return perr
}

// maxErrorBodyBytes bounds how much of a non-2xx response body
// DownloadWithMetadata retains on providererrors.DownloadError, so JSON
// status-poll callers (fileutil.PollJSON) can decode a provider's structured
// error envelope without risking unbounded memory use from a hostile or
// oversized error response.
const maxErrorBodyBytes = 64 * 1024

// DefaultDownloadOptions returns default download options
func DefaultDownloadOptions() DownloadOptions {
	return DownloadOptions{
		Timeout:      60 * time.Second,
		Headers:      make(map[string]string),
		MaxSize:      DefaultMaxDownloadSize,
		URLValidator: ValidateDownloadURL,
		Transport:    SafeTransport(),
	}
}

// Download downloads a file from a URL with size limits to prevent memory exhaustion.
//
// It checks the Content-Length header for early rejection, then reads the body
// incrementally and aborts with a DownloadError when the limit is exceeded.
func Download(ctx context.Context, url string, opts DownloadOptions) ([]byte, error) {
	result, err := DownloadWithMetadata(ctx, url, opts)
	if err != nil {
		return nil, err
	}
	return result.Data, nil
}

// DownloadWithMetadata downloads a file from a URL with size limits and returns
// response metadata needed by provider wire encoders.
func DownloadWithMetadata(ctx context.Context, url string, opts DownloadOptions) (*DownloadResult, error) {
	if opts.Timeout == 0 {
		opts.Timeout = 60 * time.Second
	}

	if opts.MaxSize == 0 {
		opts.MaxSize = DefaultMaxDownloadSize
	}

	// Validate URL before fetching (SSRF prevention).
	if opts.URLValidator != nil {
		if err := opts.URLValidator(url); err != nil {
			return nil, err
		}
	}
	if strings.HasPrefix(strings.ToLower(url), "data:") {
		data, err := decodeDataURL(url)
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > opts.MaxSize {
			return nil, providererrors.NewDownloadError(url, 0, "", fmt.Sprintf("Download of %s exceeded maximum size of %d bytes.", URLForText(url), opts.MaxSize), nil)
		}
		return &DownloadResult{Data: data, ContentType: dataURLMediaType(url)}, nil
	}

	client := NewDownloadClient(url, opts)

	// Create request with context for cancellation support
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, providererrors.NewDownloadError(url, 0, "", "", WithURLText(err))
	}

	// Add custom headers (proxy/metadata/cookie/hop-by-hop headers stripped).
	for k, v := range opts.Headers {
		req.Header.Set(k, v)
	}
	SanitizeRequestHeaders(req.Header)
	if !opts.RawFetch {
		setRequestUserAgent(req.Header, opts.UserAgent)
	}

	// Execute request
	resp, err := client.Do(req)
	if err != nil {
		return nil, downloadRequestError(url, err)
	}
	defer resp.Body.Close() //nolint:errcheck

	// TS fails closed on an opaque redirect (status 0) even where any other
	// status is returned as is: an answer without a real HTTP status (below
	// 100) is an error under RawFetch too, with the TS message.
	if opts.RawFetch && resp.StatusCode < 100 {
		current := url
		if resp.Request != nil && resp.Request.URL != nil {
			current = resp.Request.URL.String()
		}
		return nil, providererrors.NewDownloadError(url, 0, "", fmt.Sprintf("Redirect from %s could not be validated and was blocked", URLForText(current)), nil)
	}

	// Check status code
	if !opts.RawFetch && (resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices) {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		downloadErr := providererrors.NewDownloadError(
			url,
			resp.StatusCode,
			responseStatusText(resp),
			"",
			nil,
		)
		downloadErr.Body = body
		downloadErr.Headers = map[string][]string(resp.Header)
		return nil, downloadErr
	}

	data, err := ReadResponseWithSizeLimit(resp, url, opts.MaxSize)
	if err != nil {
		return nil, err
	}

	return &DownloadResult{
		Data:        data,
		ContentType: providerutils.FetchHeaderText(resp.Header, "Content-Type"),
		Headers:     map[string][]string(resp.Header),
		StatusCode:  resp.StatusCode,
	}, nil
}

// DownloadToWriter downloads a file from a URL and writes it to an io.Writer
// with size limits to prevent memory exhaustion.
func DownloadToWriter(ctx context.Context, url string, writer io.Writer, opts DownloadOptions) error {
	if opts.Timeout == 0 {
		opts.Timeout = 60 * time.Second
	}

	if opts.MaxSize == 0 {
		opts.MaxSize = DefaultMaxDownloadSize
	}

	// Validate URL before fetching (SSRF prevention).
	if opts.URLValidator != nil {
		if err := opts.URLValidator(url); err != nil {
			return err
		}
	}
	if strings.HasPrefix(strings.ToLower(url), "data:") {
		data, err := decodeDataURL(url)
		if err != nil {
			return err
		}
		if int64(len(data)) > opts.MaxSize {
			return providererrors.NewDownloadError(url, 0, "", fmt.Sprintf("Download of %s exceeded maximum size of %d bytes.", URLForText(url), opts.MaxSize), nil)
		}
		_, err = writer.Write(data)
		return err
	}

	client := NewDownloadClient(url, opts)

	// Create request with context for cancellation support
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return providererrors.NewDownloadError(url, 0, "", "", WithURLText(err))
	}

	// Add custom headers (proxy/metadata/cookie/hop-by-hop headers stripped).
	for k, v := range opts.Headers {
		req.Header.Set(k, v)
	}
	SanitizeRequestHeaders(req.Header)
	if !opts.RawFetch {
		setRequestUserAgent(req.Header, opts.UserAgent)
	}

	// Execute request
	resp, err := client.Do(req)
	if err != nil {
		return downloadRequestError(url, err)
	}
	defer resp.Body.Close() //nolint:errcheck

	// Check status code
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return providererrors.NewDownloadError(
			url,
			resp.StatusCode,
			responseStatusText(resp),
			"",
			nil,
		)
	}

	// Early rejection based on Content-Length header
	if contentLength, ok := responseContentLength(resp); ok && contentLength > opts.MaxSize {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return providererrors.NewDownloadError(
			url,
			0,
			"",
			fmt.Sprintf("Download of %s exceeded maximum size of %d bytes (Content-Length: %d).",
				URLForText(url), opts.MaxSize, contentLength),
			nil,
		)
	}

	// Copy to writer with size limit. TS readResponseWithSizeLimit rejects
	// before it passes on the chunk that would cross the limit, so the writer
	// never receives more than MaxSize bytes.
	buf := make([]byte, 32*1024)
	var written int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if written+int64(n) > opts.MaxSize {
				return providererrors.NewDownloadError(
					url,
					0,
					"",
					fmt.Sprintf("Download of %s exceeded maximum size of %d bytes.", URLForText(url), opts.MaxSize),
					nil,
				)
			}
			w, writeErr := writer.Write(buf[:n])
			written += int64(w)
			if writeErr == nil && w < n {
				writeErr = io.ErrShortWrite
			}
			if writeErr != nil {
				return providererrors.NewDownloadError(url, 0, "", "", writeErr)
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return providererrors.NewDownloadError(url, 0, "", "", readErr)
		}
	}
}

const maxDownloadRedirects = 10

// NoTimeout as DownloadOptions.Timeout disables the client timeout: TS
// download / getFromApi set none, so a large file on a slow link is not cut
// off; the caller's context still cancels the request.
const NoTimeout time.Duration = -1

// NoTimeoutDownloadOptions is the TS downloadBlob twin: DefaultDownloadOptions
// with NoTimeout (the redirect, size and SSRF limits stay, and only the
// context ends the request) and no SDK user-agent tag (UserAgentNone:
// downloadBlob sends no headers).
func NoTimeoutDownloadOptions() DownloadOptions {
	opts := DefaultDownloadOptions()
	opts.Timeout = NoTimeout
	opts.UserAgent = UserAgentNone
	return opts
}

// NewDownloadClient builds a per-download HTTP client using opts.Transport.
// When set, opts.URLValidator checks each redirect before it is requested.
// Once the chain crosses an origin, StripCrossOriginRequestHeaders keeps
// Accept, Accept-Encoding, Accept-Language and User-Agent. Content-Type also
// survives on hops that resend the request body.
func NewDownloadClient(rawURL string, opts DownloadOptions) *http.Client {
	timeout := opts.Timeout
	if timeout < 0 {
		timeout = 0 // NoTimeout
	}
	var callerCheck func(*http.Request, []*http.Request) error
	client := &http.Client{
		Timeout:   timeout,
		Transport: opts.Transport,
	}
	if c := opts.Client; c != nil {
		if c.Timeout > 0 && (timeout == 0 || c.Timeout < timeout) {
			client.Timeout = c.Timeout
		}
		client.Jar = c.Jar
		callerCheck = c.CheckRedirect
	}
	validator := opts.URLValidator
	maxRedirects := maxDownloadRedirects
	if opts.MaxRedirects != nil {
		maxRedirects = *opts.MaxRedirects
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if next, ok := fetchRedirectURL(req, via); ok {
			req.URL = next
		}
		// net/http adds a Referer naming the previous hop; TS requests each
		// hop with the caller's headers only, so none is sent.
		req.Header.Del("Referer")
		// TS f608c056a2: a redirect from HTTPS to HTTP is rejected before the
		// target is requested, even for a trusted-origin hop, and before the
		// redirect-count bound (TS checks it on the redirect response itself).
		if len(via) > 0 && strings.EqualFold(via[len(via)-1].URL.Scheme, "https") && strings.EqualFold(req.URL.Scheme, "http") {
			return providererrors.NewDownloadError(rawURL, 0, "", "Redirect from HTTPS to HTTP was blocked", nil)
		}
		if len(via) > maxRedirects {
			return providererrors.NewDownloadError(rawURL, 0, "", fmt.Sprintf("Too many redirects (max %d)", maxRedirects), nil)
		}
		if validator != nil {
			if err := validator(req.URL.String()); err != nil {
				return err
			}
		}
		// http.Client re-copies the ORIGINAL request's headers onto every hop,
		// so once any hop in the chain has left the original origin, headers
		// must stay stripped for the rest of the chain (TS keeps a sticky flag).
		StripCrossOriginRequestHeaders(req, via)
		// The caller's own rule runs last: it can refuse a hop the SDK allows,
		// never allow one the SDK refused.
		if callerCheck != nil {
			return callerCheck(req, via)
		}
		return nil
	}
	return client
}

// fetchRedirectURL is the hop TS fetchWithValidatedRedirects requests:
// new URL(response.headers.get('location'), currentUrl). Headers.get joins
// repeated Location lines with ", " and reads each byte as one character, so
// a raw UTF-8 byte is percent-encoded as the UTF-8 of that Latin-1 character
// (`/caf\xc3\xa9` -> `/caf%C3%83%C2%A9`); http.Client follows the first raw
// line. ok is false when both read the same text or the TS text does not
// resolve.
func fetchRedirectURL(req *http.Request, via []*http.Request) (*neturl.URL, bool) {
	if req.Response == nil || len(via) == 0 {
		return nil, false
	}
	h := req.Response.Header
	text := providerutils.FetchHeaderText(h, "Location")
	if len(h.Values("Location")) <= 1 && text == h.Get("Location") {
		return nil, false
	}
	var b strings.Builder
	for _, r := range text {
		if r < utf8.RuneSelf {
			b.WriteRune(r)
			continue
		}
		for _, c := range []byte(string(r)) {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	ref, err := neturl.Parse(b.String())
	if err != nil {
		return nil, false
	}
	return via[len(via)-1].URL.ResolveReference(ref), true
}

// redirectChainCrossedOrigin reports whether req or any earlier hop has a
// different origin from the first request in the chain.
func redirectChainCrossedOrigin(req *http.Request, via []*http.Request) bool {
	// An incomplete chain (a nil hop or URL) fails closed.
	if req == nil || req.URL == nil || via[0] == nil || via[0].URL == nil {
		return true
	}
	origin := via[0].URL
	if !sameOrigin(req.URL, origin) {
		return true
	}
	for _, hop := range via[1:] {
		if hop == nil || hop.URL == nil || !sameOrigin(hop.URL, origin) {
			return true
		}
	}
	return false
}

// blockedRequestHeaders mirrors TS sanitize-request-headers.ts.
var blockedRequestHeaders = []string{
	// Hop-by-hop / transport (RFC 7230 §6.1)
	"Connection", "Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
	// Host / virtual-host routing
	"Host",
	// Proxy / origin spoofing
	"Forwarded", "Proxy-Authorization", "Via", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip",
	// Cloud metadata
	"Metadata", "Metadata-Flavor", "X-Aws-Ec2-Metadata-Token", "X-Metadata-Token",
	// Session / cookie
	"Cookie", "Set-Cookie",
}

// setRequestUserAgent tags h's User-Agent for mode: TS download()'s tags,
// getFromApi's runtime tag, or none.
func setRequestUserAgent(h http.Header, mode UserAgentMode) {
	switch mode {
	case UserAgentAPI:
		merged := providerutils.WithUserAgentSuffix(
			map[string]string{"user-agent": h.Get("User-Agent")},
			providerutils.RuntimeEnvironmentUserAgent(),
		)
		h.Set("User-Agent", merged["user-agent"])
	case UserAgentNone:
	default:
		setDownloadUserAgent(h)
	}
}

// setDownloadUserAgent tags req's User-Agent with the SDK-wide tag plus the
// runtime tag, appending to (not replacing) any caller-supplied value.
// Matches TS packages/ai/src/util/download/download.ts's
// `withUserAgentSuffix({}, ai-sdk/${VERSION}, getRuntimeEnvironmentUserAgent())`.
func setDownloadUserAgent(h http.Header) {
	merged := providerutils.WithUserAgentSuffix(
		map[string]string{"user-agent": h.Get("User-Agent")},
		version.SDKUserAgent(),
		providerutils.RuntimeEnvironmentUserAgent(),
	)
	h.Set("User-Agent", merged["user-agent"])
}

// SanitizeRequestHeaders removes proxy, cloud-metadata, cookie and hop-by-hop
// headers before fetching an untrusted URL (TS sanitizeRequestHeaders).
// Credential headers are intentionally kept for the first hop; they are
// dropped on cross-origin redirects instead.
func SanitizeRequestHeaders(h http.Header) {
	for _, name := range blockedRequestHeaders {
		h.Del(name)
	}
}

func sameOrigin(a, b *neturl.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return originOf(a) == originOf(b)
}

func originOf(u *neturl.URL) string {
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	if port == "" {
		switch scheme {
		case "http", "ws":
			port = "80"
		case "https", "wss":
			port = "443"
		case "ftp":
			port = "21"
		}
	}
	return scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// ReadResponseWithSizeLimit reads resp.Body, rejecting early when
// Content-Length exceeds maxBytes and aborting with a DownloadError once more
// than maxBytes have been read (TS readResponseWithSizeLimit). maxBytes <= 0
// uses DefaultMaxDownloadSize. The body is not closed.
func ReadResponseWithSizeLimit(resp *http.Response, rawURL string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxDownloadSize
	}
	if resp == nil || resp.Body == nil {
		return []byte{}, nil
	}
	if contentLength, ok := responseContentLength(resp); ok && contentLength > maxBytes {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		// TS cancels the body before rejecting (no socket is left open).
		_ = resp.Body.Close()
		return nil, providererrors.NewDownloadError(
			rawURL,
			resp.StatusCode,
			responseStatusText(resp),
			fmt.Sprintf("Download of %s exceeded maximum size of %d bytes (Content-Length: %d).",
				URLForText(rawURL), maxBytes, contentLength),
			nil,
		)
	}
	// Preserve the real HTTP status code even when the body read/decode
	// itself fails (e.g. a truncated 2xx response), so callers such as the
	// gateway retry classifier (pkg/ai.isGatewayCallRetryable) see the
	// status the provider actually returned instead of losing it to a
	// generic body-read error (hand-off: "internal/http real status on
	// body-read errors"; TS keeps e.g. 200 on a truncated 2xx).
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, providererrors.NewDownloadError(rawURL, resp.StatusCode, responseStatusText(resp), "", err)
	}
	if int64(len(data)) > maxBytes {
		_ = resp.Body.Close()
		return nil, providererrors.NewDownloadError(
			rawURL,
			resp.StatusCode,
			responseStatusText(resp),
			fmt.Sprintf("Download of %s exceeded maximum size of %d bytes.", URLForText(rawURL), maxBytes),
			nil,
		)
	}
	return data, nil
}

// ResponseStatusText is TS response.statusText: the reason phrase of resp's
// status line (the standard text when the line carries none Go can split).
func ResponseStatusText(resp *http.Response) string {
	return responseStatusText(resp)
}

func responseStatusText(resp *http.Response) string {
	if resp == nil {
		return ""
	}
	code := strconv.Itoa(resp.StatusCode)
	if strings.HasPrefix(resp.Status, code+" ") {
		return strings.TrimPrefix(resp.Status, code+" ")
	}
	if resp.Status == code {
		// "HTTP/1.1 418" with no reason phrase: fetch's statusText is "".
		return ""
	}
	return http.StatusText(resp.StatusCode)
}

func responseContentLength(resp *http.Response) (int64, bool) {
	if resp == nil {
		return 0, false
	}
	raw := resp.Header.Get("Content-Length")
	if raw == "" {
		if resp.ContentLength > 0 {
			return resp.ContentLength, true
		}
		return 0, false
	}
	raw = strings.TrimLeft(raw, " \t\n\r\f\v")
	sign := int64(1)
	if strings.HasPrefix(raw, "+") {
		raw = raw[1:]
	} else if strings.HasPrefix(raw, "-") {
		sign = -1
		raw = raw[1:]
	}
	var value int64
	digits := 0
	for _, r := range raw {
		if r < '0' || r > '9' {
			break
		}
		digits++
		if value <= (1<<63-1-int64(r-'0'))/10 {
			value = value*10 + int64(r-'0')
		} else {
			value = 1<<63 - 1
		}
	}
	if digits == 0 {
		return 0, false
	}
	return sign * value, true
}

// TransportFailure reports the http.Client failure behind a DownloadError
// that never reached an HTTP response: a refused, reset or unresolvable
// connection, a dial, TLS or response-header timeout, or the caller's abort.
// A provider porting TS getFromApi classifies it with
// internalhttp.TransportErrorCtx, as TS handleFetchError turns a failed fetch
// into the retryable "Cannot connect to API" APICallError (an abort stays
// as is). A rejected URL or redirect hop, a blocked address, a non-2xx
// status or a size limit is no transport failure and keeps its
// DownloadError, like the DownloadError TS fetchWithValidatedRedirects
// throws.
func TransportFailure(err error) (error, bool) {
	var downloadErr *providererrors.DownloadError
	if !errors.As(err, &downloadErr) || downloadErr.StatusCode != 0 || downloadErr.Body != nil ||
		downloadErr.Message != "" || downloadErr.Cause == nil {
		return nil, false
	}
	var urlErr *neturl.Error
	if !errors.As(downloadErr.Cause, &urlErr) || urlErr.Op == "parse" {
		return nil, false
	}
	var inner *providererrors.DownloadError
	var ssrf *providererrors.SSRFError
	if errors.As(downloadErr.Cause, &inner) || errors.As(downloadErr.Cause, &ssrf) {
		return nil, false
	}
	return downloadErr.Cause, true
}

func downloadRequestError(raw string, err error) *providererrors.DownloadError {
	var downloadErr *providererrors.DownloadError
	if errors.As(err, &downloadErr) {
		return downloadErr
	}
	return providererrors.NewDownloadError(raw, 0, "", "", WithURLText(err))
}

// decodeDataURL follows the fetch data: URL processor that TS download relies
// on: the payload is percent-decoded ('+' stays '+'), and a base64 payload is
// decoded with the forgiving-base64 rules (ASCII whitespace ignored, padding
// optional).
func decodeDataURL(raw string) ([]byte, error) {
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return nil, providererrors.NewDownloadError(raw, 0, "", fmt.Sprintf("Invalid URL: %s", URLForText(raw)), nil)
	}
	meta := raw[len("data:"):comma]
	payload := raw[comma+1:]
	if i := strings.IndexByte(payload, '#'); i >= 0 {
		payload = payload[:i] // a fragment is not part of the data
	}
	decoded := percentDecode(payload)
	if isBase64DataURLMeta(meta) {
		data, err := DecodeForgivingBase64(decoded)
		if err != nil {
			return nil, providererrors.NewDownloadError(raw, 0, "", "", err)
		}
		return data, nil
	}
	return []byte(decoded), nil
}

// ConvertBase64ToBytes ports TS provider-utils convertBase64ToUint8Array:
// base64url characters ('-', '_') are mapped to the standard alphabet and the
// result is decoded with the forgiving rules of atob (ASCII whitespace
// ignored, padding optional; a length of 1 mod 4 or a non-alphabet byte is an
// error). A failure is the DOMException atob throws (*atob.InvalidCharacterError
// with Node's message).
func ConvertBase64ToBytes(s string) ([]byte, error) {
	data, err := DecodeForgivingBase64(strings.NewReplacer("-", "+", "_", "/").Replace(s))
	if err != nil {
		return nil, atob.Error(s)
	}
	return data, nil
}

// DecodeForgivingBase64 is the WHATWG forgiving-base64 decode behind JS atob:
// ASCII whitespace is ignored, up to two trailing "=" are dropped when the
// length is a multiple of 4, and any other "=" or a length of 1 mod 4 fails.
func DecodeForgivingBase64(s string) ([]byte, error) {
	compact := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\f', '\r':
			return -1
		}
		return r
	}, s)
	if len(compact)%4 == 0 {
		if strings.HasSuffix(compact, "==") {
			compact = compact[:len(compact)-2]
		} else if strings.HasSuffix(compact, "=") {
			compact = compact[:len(compact)-1]
		}
	}
	if strings.Contains(compact, "=") || len(compact)%4 == 1 {
		return nil, base64.CorruptInputError(0)
	}
	return base64.RawStdEncoding.DecodeString(compact)
}

// percentDecode is the URL standard's percent-decode: each valid %XX becomes
// its byte and anything else (including a malformed escape) stays literal.
func percentDecode(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	hex := func(c byte) int {
		switch {
		case c >= '0' && c <= '9':
			return int(c - '0')
		case c >= 'a' && c <= 'f':
			return int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			return int(c-'A') + 10
		}
		return -1
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && hex(s[i+1]) >= 0 && hex(s[i+2]) >= 0 {
			out = append(out, byte(hex(s[i+1])<<4|hex(s[i+2])))
			i += 2
			continue
		}
		out = append(out, s[i])
	}
	return string(out)
}

func isBase64DataURLMeta(meta string) bool {
	_, ok := stripBase64Marker(meta)
	return ok
}

// stripBase64Marker removes the WHATWG data URL base64 marker (a ";", any
// spaces, then "base64" in any case, at the end of the media type) and
// reports whether it was there.
func stripBase64Marker(meta string) (string, bool) {
	trimmed := strings.Trim(meta, " \t\n\r\f")
	if len(trimmed) < len("base64") || !strings.EqualFold(trimmed[len(trimmed)-len("base64"):], "base64") {
		return meta, false
	}
	rest := strings.TrimRight(trimmed[:len(trimmed)-len("base64")], " ")
	if !strings.HasSuffix(rest, ";") {
		return meta, false
	}
	return strings.TrimRight(strings.TrimSuffix(rest, ";"), " "), true
}

// dataURLMediaType is the Content-Type fetch gives a data: URL response (the
// WHATWG data: URL processor): the media type parsed and serialized, minus
// the base64 marker; "text/plain" is prepended when it starts with ";", and an
// absent or unparseable type is text/plain;charset=US-ASCII.
func dataURLMediaType(raw string) string {
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return ""
	}
	meta := strings.Trim(raw[len("data:"):comma], " \t\n\r\f")
	if stripped, ok := stripBase64Marker(meta); ok {
		meta = stripped
	}
	if strings.HasPrefix(meta, ";") {
		meta = "text/plain" + meta
	}
	if mt, ok := parseWHATWGMediaType(meta); ok {
		return mt
	}
	return "text/plain;charset=US-ASCII"
}

func isHTTPToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// parseWHATWGMediaType parses and serializes a MIME type like the MIME Sniffing
// standard (parameters keep their order, the first of a repeated name wins).
func parseWHATWGMediaType(input string) (string, bool) {
	input = strings.Trim(input, " \t\n\r")
	slash := strings.IndexByte(input, '/')
	if slash < 0 {
		return "", false
	}
	typ := input[:slash]
	rest := input[slash+1:]
	subtype, params, _ := strings.Cut(rest, ";")
	subtype = strings.TrimRight(subtype, " \t\n\r")
	if !isHTTPToken(typ) || !isHTTPToken(subtype) {
		return "", false
	}
	var out strings.Builder
	out.WriteString(strings.ToLower(typ) + "/" + strings.ToLower(subtype))
	seen := map[string]bool{}
	for params != "" {
		params = strings.TrimLeft(params, " \t\n\r")
		end := strings.IndexAny(params, ";=")
		var name string
		if end < 0 {
			name, params = params, ""
		} else {
			name = params[:end]
			if params[end] == ';' {
				params = params[end+1:]
				continue
			}
			params = params[end+1:]
		}
		name = strings.ToLower(name)
		var value string
		if strings.HasPrefix(params, `"`) {
			var b strings.Builder
			i := 1
			for ; i < len(params); i++ {
				c := params[i]
				if c == '\\' && i+1 < len(params) {
					i++
					b.WriteByte(params[i])
					continue
				}
				if c == '"' {
					i++
					break
				}
				b.WriteByte(c)
			}
			value = b.String()
			rem := params[i:]
			if k := strings.IndexByte(rem, ';'); k >= 0 {
				params = rem[k+1:]
			} else {
				params = ""
			}
			if !isHTTPToken(name) || seen[name] {
				continue
			}
		} else {
			var v string
			if k := strings.IndexByte(params, ';'); k >= 0 {
				v, params = params[:k], params[k+1:]
			} else {
				v, params = params, ""
			}
			value = strings.TrimRight(v, " \t\n\r")
			if value == "" || !isHTTPToken(name) || seen[name] {
				continue
			}
		}
		seen[name] = true
		out.WriteString(";" + name + "=")
		if isHTTPToken(value) {
			out.WriteString(value)
		} else {
			out.WriteString(`"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`)
		}
	}
	return out.String(), true
}
