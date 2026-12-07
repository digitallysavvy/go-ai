package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

const mcpHTTPAcceptHeader = "application/json, text/event-stream"

// setMCPUserAgent tags req's User-Agent with the shared `ai-sdk/VERSION` tag
// plus the runtime tag, appending to (not replacing) whatever req.Header
// already carries. Matches TS mcp-http-transport.ts/mcp-sse-transport.ts's
// `withUserAgentSuffix(headers, ai-sdk/${VERSION}, getRuntimeEnvironmentUserAgent())`.
func setMCPUserAgent(h http.Header) {
	merged := providerutils.WithUserAgentSuffix(
		map[string]string{"user-agent": h.Get("User-Agent")},
		version.SDKUserAgent(),
		providerutils.RuntimeEnvironmentUserAgent(),
	)
	h.Set("User-Agent", merged["user-agent"])
}

// Inbound SSE reconnection backoff, matching TS HttpMCPTransport's
// `reconnectionOptions` (mcp-http-transport.ts): 1s initial delay, 1.5x
// growth, capped at 30s, giving up after 2 attempts.
const (
	inboundSSEInitialReconnectionDelay    = 1 * time.Second
	inboundSSEMaxReconnectionDelay        = 30 * time.Second
	inboundSSEReconnectionDelayGrowFactor = 1.5
	inboundSSEMaxRetries                  = 2
)

// HTTPTransport implements the Transport interface for HTTP-based communication
// This transport communicates with MCP servers over HTTP
type HTTPTransport struct {
	// URL of the MCP server
	url string

	// HTTP client
	client    *http.Client
	sseClient SSEClient

	// streamClient is client without the overall http.Client.Timeout, which
	// would also cut off a long-lived text/event-stream body (the standing
	// inbound GET, or a POST response that streams while a slow tool runs).
	// requestTimeout bounds POSTs until their response headers arrive (and
	// for the whole exchange when the response is not an event stream).
	streamClient   *http.Client
	requestTimeout time.Duration

	// Message queue for receiving
	receiveMu    sync.Mutex
	receiveQueue []*MCPMessage

	// State
	connected bool
	// started is set by the first successful Connect and never cleared (TS
	// start()'s abortController).
	started         bool
	protocolVersion string
	mu              sync.Mutex
	// closeGen counts Close calls, so a Connect that a Close overlaps (during
	// its OAuth refresh, or before its inbound SSE lifecycle started) can
	// tell and stay closed instead of starting a GET nothing will stop.
	closeGen uint64
	// startMu makes Connect's start (marking the transport connected and
	// starting the inbound SSE lifecycle) and Close's teardown (stopping that
	// lifecycle and marking it disconnected) mutually exclusive. Without it a
	// Connect that started after Close bumped closeGen could finish before
	// Close cleared connected: it returned nil, and then Close marked the
	// transport disconnected while its inbound SSE GET kept running.
	startMu sync.Mutex

	// Configuration
	config TransportConfig

	// OAuth
	auth       *transportAuth
	oauth      *OAuthConfig
	refreshMu  sync.Mutex
	refreshCh  chan struct{}
	refreshErr error
	// refreshCanceled is set when the shared refresh failed because the
	// caller that ran it canceled its ctx; a waiter whose own ctx is live
	// runs the refresh again (as transportAuth.authorizeOnce does).
	refreshCanceled bool

	// Streamable HTTP session (hash 241a8c5): sessionID is captured from an
	// `mcp-session-id` response header and echoed on subsequent requests.
	sessionID               string
	onSessionIDChange       func(sessionID string)
	onSessionExpired        func(sessionID string)
	terminateSessionOnClose bool

	// onError receives non-fatal diagnostics from the background inbound SSE
	// listener, the send()/POST path (non-ok responses, fetch failures,
	// session expiry), and the POST-response SSE reader, matching TS
	// HttpMCPTransport's `onerror` callback (mcp-http-transport.ts): every
	// site that calls `this.onerror?.(...)` there has a matching call here.
	onError func(error)

	// sseLifecycleCtx/sseLifecycleCancel is the transport-lifetime context,
	// matching TS HttpMCPTransport's `this.abortController` (created once in
	// start(), aborted in close()). It is not only for the standing inbound
	// SSE GET listener below: every outbound Send() POST (and, when a POST
	// response is itself text/event-stream, the reader draining it) derives
	// its own per-call context by combining this one with the caller's ctx
	// (see deriveRequestContext), matching TS send()'s
	// `AbortSignal.any([transportSignal, options.signal])`. sseConnCancel
	// cancels just the current inbound GET/read, used when the negotiated
	// protocol switches to modern mid-flight. sseClosing gates every place
	// that would otherwise start a background goroutine after Close() stopped
	// waiting: startInboundSSE and the POST-response SSE reader.
	sseMu                sync.Mutex
	sseLifecycleCtx      context.Context
	sseLifecycleCancel   context.CancelFunc
	sseClosing           bool
	sseConnCancel        context.CancelFunc
	sseReconnectAttempts int
	// sseReconnectTimers holds every pending reconnect timer. Two inbound
	// GETs can be in flight at once (the one Connect opens and one a 202
	// starts before the first has a response), so more than one can be
	// scheduled; Close must stop all of them, not wait for one to fire.
	sseReconnectTimers map[*time.Timer]struct{}
	lastInboundEventID string

	// bg tracks the background goroutines (inbound SSE GETs, pending
	// reconnect timers, and readers draining a text/event-stream POST
	// response) so Close() can wait for them to exit rather than leak them
	// (TS has no equivalent: JS has no goroutines to leak).
	bg bgTracker
}

// bgTracker counts a transport's background goroutines for Close to wait on.
// A goroutine running a user callback (OnError, OnSessionIDChange,
// OnSessionExpired, or the inbound GET's OAuth authorization, which runs the
// AuthProvider's methods) is not waited for: TS lets onerror call close(), and
// Close waiting for the goroutine that called it would deadlock. Such a
// goroutine exits once its callback returns, as Close has canceled its
// context by then.
type bgTracker struct {
	mu         sync.Mutex
	running    int
	inCallback int
	changed    chan struct{}
}

func (b *bgTracker) notifyLocked() {
	if b.changed != nil {
		close(b.changed)
		b.changed = nil
	}
}

func (b *bgTracker) add() {
	b.mu.Lock()
	b.running++
	b.mu.Unlock()
}

func (b *bgTracker) done() {
	b.mu.Lock()
	b.running--
	b.notifyLocked()
	b.mu.Unlock()
}

// callback runs a user callback from a background goroutine.
func (b *bgTracker) callback(fn func()) {
	b.mu.Lock()
	b.inCallback++
	b.notifyLocked()
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.inCallback--
		b.mu.Unlock()
	}()
	fn()
}

// wait returns once every background goroutine has exited or is running a
// user callback.
func (b *bgTracker) wait() {
	for {
		b.mu.Lock()
		if b.running <= b.inCallback {
			b.mu.Unlock()
			return
		}
		if b.changed == nil {
			b.changed = make(chan struct{})
		}
		ch := b.changed
		b.mu.Unlock()
		<-ch
	}
}

// errMCPRequestTimeout is the cancellation cause of a POST that exceeded the
// transport's request timeout.
var errMCPRequestTimeout = errors.New("mcp: request timeout")

// HTTPTransportConfig contains configuration for HTTP transport
type HTTPTransportConfig struct {
	// URL is the URL of the MCP server
	URL string

	// Timeout is the HTTP request timeout
	TimeoutMS int

	// OAuth configuration (optional)
	OAuth *OAuthConfig

	// AuthProvider enables the MCP OAuth flow: its tokens are sent as a
	// bearer token, and a 401 response runs Auth once (shared by concurrent
	// requests) before the request is retried. Matches TS HttpMCPTransport's
	// authProvider. When Auth cannot complete without user interaction the
	// request fails with *UnauthorizedError (also reported through OnError).
	AuthProvider OAuthClientProvider `json:"-"`

	// AuthHTTPClient is the HTTP client used for the OAuth discovery,
	// registration and token requests Auth makes (TS passes the transport's
	// fetch). Nil uses Auth's default client.
	AuthHTTPClient *http.Client `json:"-"`

	// Config is the base transport configuration
	Config TransportConfig

	// HTTPClient is an optional custom HTTP client used for all MCP HTTP requests.
	// Useful for TLS customization, proxy settings, and custom dialers. The
	// transport uses a copy of it, so the request timeout and redirect policy
	// it applies do not change the client itself.
	HTTPClient *http.Client

	// SSEClient is an optional custom SSE-capable client used instead of
	// HTTPClient when supplied. It lets callers provide custom event-stream
	// transports, TLS settings, proxy behavior, or dialers.
	SSEClient SSEClient

	// InitialProtocolVersion is the MCP protocol version sent before the
	// client negotiates one (TS initialProtocolVersion). Empty uses
	// LatestProtocolVersion, as TS createMcpTransport does for an `http`
	// transport: no standing inbound SSE GET is opened and no session id is
	// sent until the handshake selects a legacy protocol version.
	InitialProtocolVersion string

	// InitialSessionID resumes a previously established streamable HTTP
	// session (hash 241a8c5), sent as `mcp-session-id` on every request until
	// the server issues a new one.
	InitialSessionID string

	// OnSessionIDChange is called whenever the server assigns or changes the
	// session id (from an `mcp-session-id` response header), and with "" when
	// an expired session id is cleared (TS calls it with undefined).
	OnSessionIDChange func(sessionID string) `json:"-"`

	// OnSessionExpired is called when the server responds 404 to a request
	// carrying a session id, indicating that session is no longer valid.
	OnSessionExpired func(sessionID string) `json:"-"`

	// TerminateSessionOnClose sends a best-effort DELETE with the session id
	// when Close is called. Default true.
	TerminateSessionOnClose *bool

	// OnError, when set, receives non-fatal diagnostics from the background
	// inbound SSE listener (GET reconnect failures, malformed messages,
	// etc.), the send()/POST path (non-2xx responses, fetch failures, OAuth
	// refresh failures, session expiry), and the POST-response SSE reader
	// (stream read failures, malformed messages), matching TS
	// HttpMCPTransport's `onerror` callback. Optional.
	OnError func(error) `json:"-"`
}

// SSEClient is the minimal interface needed by custom SSE-capable transports.
type SSEClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// OAuthConfig contains OAuth configuration
type OAuthConfig struct {
	// TokenURL is the OAuth token endpoint
	TokenURL string

	// ClientID is the OAuth client ID
	ClientID string

	// ClientSecret is the OAuth client secret
	ClientSecret string

	// Scopes are the OAuth scopes to request
	Scopes []string

	// AccessToken is the current access token
	AccessToken string

	// RefreshToken is the refresh token
	RefreshToken string

	// ExpiresAt is when the access token expires
	ExpiresAt time.Time

	// RefreshTokenFunc refreshes the OAuth token. When nil, refresh attempts
	// return an error and callers should provide a fresh access token manually.
	RefreshTokenFunc func(ctx context.Context, cfg *OAuthConfig) (accessToken string, expiresIn time.Duration, err error) `json:"-"`
}

// mcpFetchRedirectPolicy is net/http's default redirect policy (at most 10
// hops) plus fetch's rule that a redirect to another origin drops the
// Authorization, Proxy-Authorization and Cookie headers for the rest of the chain. net/http alone forwards
// it to the same host on another port and to subdomains. Used for
// MCPRedirectFollow when the caller's client has no redirect policy.
func mcpFetchRedirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	prev := via[0].URL.String()
	for _, hop := range append(via[1:len(via):len(via)], req) {
		next := hop.URL.String()
		if !fileutil.IsSameOrigin(next, prev) {
			// fetch httpRedirectFetch drops authorization,
			// proxy-authorization and cookie on a cross-origin hop
			// (core3-08); net/http keeps Proxy-Authorization always and
			// Cookie for the same host on another port or scheme.
			req.Header.Del("Authorization")
			req.Header.Del("Proxy-Authorization")
			req.Header.Del("Cookie")
			return nil
		}
		prev = next
	}
	return nil
}

// NewHTTPTransport creates a new HTTP transport
func NewHTTPTransport(config HTTPTransportConfig) *HTTPTransport {
	timeout := time.Duration(config.TimeoutMS) * time.Millisecond
	// No default: TS fetch has no request timeout, the caller's ctx governs.

	// A caller's client is copied, not modified: setting its timeout or
	// redirect policy would change every other use of it (http.DefaultClient,
	// for one) and race with them.
	var httpClient *http.Client
	if config.HTTPClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	} else {
		c := *config.HTTPClient
		httpClient = &c
		if httpClient.Timeout == 0 && timeout > 0 {
			httpClient.Timeout = timeout
		}
	}

	// Default redirect policy: error on redirect (security-first posture for MCP).
	// Callers can opt into following redirects by setting Redirect: MCPRedirectFollow.
	if config.Config.Redirect != MCPRedirectFollow {
		httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return fmt.Errorf("mcp: server returned redirect to %s; set Redirect: MCPRedirectFollow to allow redirects", req.URL)
		}
	} else if httpClient.CheckRedirect == nil {
		httpClient.CheckRedirect = mcpFetchRedirectPolicy
	}

	terminateSessionOnClose := true
	if config.TerminateSessionOnClose != nil {
		terminateSessionOnClose = *config.TerminateSessionOnClose
	}

	streamClient := *httpClient
	streamClient.Timeout = 0

	initialProtocolVersion := config.InitialProtocolVersion
	if initialProtocolVersion == "" {
		initialProtocolVersion = LatestProtocolVersion
	}

	return &HTTPTransport{
		url:                     config.URL,
		client:                  httpClient,
		streamClient:            &streamClient,
		requestTimeout:          httpClient.Timeout,
		sseClient:               config.SSEClient,
		receiveQueue:            make([]*MCPMessage, 0),
		config:                  config.Config,
		oauth:                   config.OAuth,
		auth:                    newTransportAuth(config.AuthProvider, config.URL, config.AuthHTTPClient).withOnError(guardOnError(config.OnError)),
		protocolVersion:         initialProtocolVersion,
		sessionID:               config.InitialSessionID,
		onSessionIDChange:       config.OnSessionIDChange,
		onSessionExpired:        config.OnSessionExpired,
		terminateSessionOnClose: terminateSessionOnClose,
		onError:                 guardOnError(config.OnError),
	}
}

// SessionID returns the current streamable HTTP session id, or "" if none
// has been established yet (hash 241a8c5).
func (t *HTTPTransport) SessionID() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sessionID
}

func (t *HTTPTransport) setSessionID(sessionID string) {
	t.setSessionIDVia(sessionID, runNow)
}

// runNow runs a user callback on the calling (foreground) goroutine.
func runNow(fn func()) { fn() }

// reportUserFault reports the fault of a session callback (these also run on
// the transport's background goroutines, where a panic would end the process)
// as a non-fatal error through OnError.
func (t *HTTPTransport) reportUserFault(f *guard.Fault) {
	if t.onError != nil {
		t.onError(NewTransportError(f.Error(), nil))
	}
}

// bgDone is the done of a background goroutine that runs the caller's OAuth
// provider, RefreshTokenFunc or response body (round 118): a fault (a panic, or
// a runtime.Goexit, which a recover cannot see) is reported through OnError
// (the caller's code: after the fault is known, and bg.done runs even when
// OnError ends the goroutine).
func (t *HTTPTransport) bgDone(f *guard.Fault) {
	defer t.bg.done()
	if f != nil {
		t.bgReportError(NewTransportError(f.Error(), nil))
	}
}

// setSessionIDVia records the session id, then runs OnSessionIDChange through
// run: bg.callback on a background goroutine, so that Close waits for the
// session id write and skips only the user callback.
func (t *HTTPTransport) setSessionIDVia(sessionID string, run func(func())) {
	t.mu.Lock()
	changed := t.sessionID != sessionID
	t.sessionID = sessionID
	onChange := t.onSessionIDChange
	t.mu.Unlock()
	if changed && onChange != nil {
		run(func() {
			if f := guard.Call("OnSessionIDChange callback", func() { onChange(sessionID) }); f != nil {
				t.reportUserFault(f)
			}
		})
	}
}

// expireSessionID handles a 404 to a request that carried the session id
// expired, matching TS HttpMCPTransport.expireSessionId: when expired is still
// the current session id it is cleared (so OnSessionIDChange
// fires with ""), and OnSessionExpired fires either way.
func (t *HTTPTransport) expireSessionID(expired string) {
	t.expireSessionIDVia(expired, runNow)
}

// expireSessionIDVia is expireSessionID with the user callbacks run through
// run (see setSessionIDVia).
func (t *HTTPTransport) expireSessionIDVia(expired string, run func(func())) {
	t.mu.Lock()
	cleared := t.sessionID == expired && expired != ""
	if cleared {
		t.sessionID = ""
	}
	onChange := t.onSessionIDChange
	onExpired := t.onSessionExpired
	t.mu.Unlock()
	if cleared && onChange != nil {
		run(func() {
			if f := guard.Call("OnSessionIDChange callback", func() { onChange("") }); f != nil {
				t.reportUserFault(f)
			}
		})
	}
	if onExpired != nil {
		run(func() {
			if f := guard.Call("OnSessionExpired callback", func() { onExpired(expired) }); f != nil {
				t.reportUserFault(f)
			}
		})
	}
}

// applyStandardHeaders sets the headers common to every streamable HTTP
// request, including the `mcp-session-id` header when a session is
// established, and returns the session id (if any) that was attached so the
// caller can detect a 404 session-expiry for this specific request.
//
// The session id is attached only when includeSessionID is true AND the
// negotiated protocol is not the modern (2026-07-28) one, matching TS
// commonHeaders' `!this.isModernProtocol() && includeSessionId &&
// this.sessionId`. Callers pass includeSessionID=false for an `initialize`
// request, matching TS send()'s `includeSessionId: !isInitializeRequest`
// (a fresh session has not been established yet, so nothing to echo).
func (t *HTTPTransport) applyStandardHeaders(req *http.Request, includeSessionID bool) (sentSessionID string) {
	// TS commonHeaders spreads the configured headers first, so the transport's
	// own content-type, accept and protocol-version headers win over them.
	for k, v := range t.config.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", mcpHTTPAcceptHeader)
	req.Header.Set("mcp-protocol-version", t.ProtocolVersion())
	if includeSessionID && !t.isModernProtocol() {
		if sessionID := t.SessionID(); sessionID != "" {
			req.Header.Set("mcp-session-id", sessionID)
			sentSessionID = sessionID
		}
	}
	return sentSessionID
}

// applyModernRequestHeaders adds the per-request headers that only the modern
// (2026-07-28) protocol era carries: the caller's extra headers (the
// `Mcp-Param-*` headers of a tools/call) and, for a request, the standard
// `Mcp-Method` and `Mcp-Name` routing headers (TS send() with
// getStandardRequestHeaders).
func (t *HTTPTransport) applyModernRequestHeaders(req *http.Request, message *MCPMessage, extraHeaders map[string]string) {
	if !t.isModernProtocol() {
		return
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	if !IsRequest(message) {
		return
	}
	req.Header.Set("Mcp-Method", message.Method)
	// TS reads params.uri / params.name by their exact names (a map keeps
	// key case). The params are the client's own request object, so no
	// prototype-key check applies: a tool argument named __proto__ keeps the
	// header.
	var params map[string]json.RawMessage
	if len(message.Params) > 0 {
		_ = json.Unmarshal(message.Params, &params)
	}
	var key string
	switch message.Method {
	case "resources/read":
		key = "uri"
	case "tools/call", "prompts/get", "events/subscribe", "events/unsubscribe", "events/poll", "events/stream":
		// SEP-3415: events requests that carry a name send it as Mcp-Name
		// (TS MCP_NAME_PARAM_METHODS); events/list sends none.
		key = "name"
	}
	var name string
	if raw, ok := params[key]; ok && key != "" && isJSONString(raw) && json.Unmarshal(raw, &name) == nil {
		req.Header.Set("Mcp-Name", EncodeMCPHeaderValue(name))
	}
}

// finishRequestHeaders applies what TS commonHeaders puts last: the protocol
// version header wins over the caller's per-request headers, and the
// `ai-sdk/VERSION` User-Agent suffix is appended to whatever User-Agent they
// leave (the configured headers' or the per-request one).
func (t *HTTPTransport) finishRequestHeaders(req *http.Request) {
	req.Header.Set("mcp-protocol-version", t.ProtocolVersion())
	setMCPUserAgent(req.Header)
}

// isInitializeMessage reports whether message is a JSON-RPC `initialize`
// request, matching TS send()'s `isInitializeRequest` check.
func isInitializeMessage(message *MCPMessage) bool {
	return message != nil && message.Method == "initialize"
}

// errHTTPTransportAlreadyStarted is TS HttpMCPTransport.start()'s error for a
// transport that is already started.
func errHTTPTransportAlreadyStarted() *MCPClientError {
	return NewMCPClientError(0, "MCP HTTP Transport Error: Transport already started. Note: client.connect() calls start() automatically.", nil)
}

// Connect establishes a connection to the HTTP server. Like TS start(),
// whose abortController close() never clears, a transport starts once:
// Connect after Close fails with the "already started" error too.
func (t *HTTPTransport) Connect(ctx context.Context) error {
	t.mu.Lock()
	if t.connected || t.started {
		t.mu.Unlock()
		return errHTTPTransportAlreadyStarted()
	}
	hasOAuth := t.oauth != nil
	closeGen := t.closeGen
	t.mu.Unlock()

	// If OAuth is configured, get access token
	if hasOAuth {
		if err := t.refreshOAuthToken(ctx); err != nil {
			return NewTransportError("failed to get OAuth token", err)
		}
	}

	// Test connection with a ping
	// For now, just mark as connected
	t.startMu.Lock()
	defer t.startMu.Unlock()
	t.mu.Lock()
	if t.connected || t.started {
		t.mu.Unlock()
		return errHTTPTransportAlreadyStarted()
	}
	if t.closeGen != closeGen {
		t.mu.Unlock()
		return errHTTPTransportClosedDuringStart()
	}
	t.connected = true
	t.started = true
	t.mu.Unlock()

	// Open the standing inbound SSE listener for the legacy protocol era,
	// matching TS HttpMCPTransport.start(): the transport-wide lifecycle is
	// created once here, and the initial GET is attempted unless the
	// negotiated protocol is already the modern (2026-07-28) one.
	t.startInboundSSELifecycle()
	if !t.isModernProtocol() {
		t.startInboundSSE(false, "")
	}
	// startMu keeps Close out until the lifecycle has started, so the Close
	// sees and stops it.
	return nil
}

// errHTTPTransportClosedDuringStart is what Connect returns when Close runs
// while it is starting. TS start() cannot interleave with close() (it has no
// await before creating its abortController); a Go Connect can.
func errHTTPTransportClosedDuringStart() *MCPClientError {
	return NewMCPClientError(0, "MCP HTTP Transport Error: Transport closed while starting", nil)
}

// sessionTerminateTimeout bounds the session-termination DELETE in Close when
// the caller's context has no earlier deadline (undici's 5 minute headers
// timeout is what bounds TS's close()). A variable so tests can shorten it.
var sessionTerminateTimeout = 5 * time.Minute

// Close closes the connection. When a streamable HTTP session is
// established and TerminateSessionOnClose is enabled (the default), it sends
// a best-effort DELETE with the session id before disconnecting (hash
// 241a8c5); a failure to terminate is ignored, matching TS's fire-and-forget
// session termination. Matching TS close()'s `!this.isModernProtocol() &&
// this.sessionId && ...`, no DELETE is sent for the modern (2026-07-28)
// protocol era.
func (t *HTTPTransport) Close() error {
	return t.CloseContext(context.Background())
}

// CloseContext is Close with a context that bounds the session-termination
// DELETE (TS close({ signal })). A context that is already done skips the
// DELETE, as TS throwIfAborted does. The client uses it to bound cleanup after
// a failed initialization by the initialization timeout.
func (t *HTTPTransport) CloseContext(ctx context.Context) error {
	// Cancel the transport-lifetime context (in-flight GET/POST requests, any
	// POST-response SSE reader, and any scheduled inbound-SSE reconnect) and
	// wait for every goroutine it owns to exit before proceeding, matching
	// TS's `this.inboundSseConnection?.close(); this.abortController?.abort();`
	// and guaranteeing Close() never leaks a goroutine. stopInboundSSE cancels
	// sseLifecycleCtx, which every in-flight Send()'s derived request context
	// (see deriveRequestContext) is also watching, so this unblocks in-flight
	// POST requests and POST-response SSE reads too, not just inbound SSE.
	t.startMu.Lock()
	t.sseMu.Lock()
	started := t.sseLifecycleCtx != nil
	t.sseMu.Unlock()
	t.mu.Lock()
	started = started || t.connected
	t.closeGen++
	t.mu.Unlock()
	t.stopInboundSSE()

	t.mu.Lock()
	t.connected = false
	t.mu.Unlock()
	t.startMu.Unlock()

	t.mu.Lock()
	sessionID := t.sessionID
	terminate := t.terminateSessionOnClose
	url := t.url
	httpClient := t.client
	sseClient := t.sseClient
	protocolVersion := t.protocolVersion
	t.mu.Unlock()

	// TS close() only terminates the session of a transport that was started
	// (`this.abortController`): closing one that never connected (for
	// example after Connect failed) leaves a resumable session alone.
	if started && terminate && sessionID != "" && !t.isModernProtocol() && ctx.Err() == nil {
		// A server that never answers the DELETE must not hang Close. TS has
		// no deadline of its own but Node's fetch (undici) gives up waiting
		// for response headers after 5 minutes, so that bounds TS's close();
		// the same bound applies here unless ctx ends sooner.
		ctx, cancel := context.WithTimeout(ctx, sessionTerminateTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, url, nil)
		if err == nil {
			// TS builds the DELETE with commonHeaders: the configured
			// headers, the protocol version and session id, and the bearer
			// token. A server that needs authentication rejects it without
			// them and the session stays open.
			for k, v := range t.config.Headers {
				req.Header.Set(k, v)
			}
			req.Header.Set("mcp-session-id", sessionID)
			if protocolVersion != "" {
				req.Header.Set("mcp-protocol-version", protocolVersion)
			}
			setMCPUserAgent(req.Header)
			if token, _, ok := t.oauthTokenSnapshot(); ok && token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			if authErr := t.auth.setBearer(ctx, req.Header); authErr != nil {
				// TS skips the DELETE when loading the tokens throws.
				req = nil
			}
		}
		if err == nil && req != nil {
			client := SSEClient(httpClient)
			if sseClient != nil {
				client = sseClient
			}
			if resp, doErr := client.Do(req); doErr == nil && resp != nil {
				if resp.Body != nil {
					drainBody(resp.Body)
					resp.Body.Close() //nolint:errcheck
				}
			}
		}
	}

	return nil
}

// Send sends a message to the MCP server
func (t *HTTPTransport) Send(ctx context.Context, message *MCPMessage) error {
	return t.send(ctx, message, nil)
}

// SendWithHeaders sends message with additional per-request HTTP headers
// merged in on top of the standard headers (hash 0c60a40), used to carry
// x-mcp-header-derived `Mcp-Param-*` headers on a `tools/call` request.
func (t *HTTPTransport) SendWithHeaders(ctx context.Context, message *MCPMessage, headers map[string]string) error {
	return t.send(ctx, message, headers)
}

func (t *HTTPTransport) send(ctx context.Context, message *MCPMessage, extraHeaders map[string]string) error {
	// TS send() starts with options.signal.throwIfAborted(): the abort
	// reason itself.
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	t.mu.Lock()
	connected := t.connected
	t.mu.Unlock()

	if !connected {
		return NewTransportError("not connected", nil)
	}

	// fail reports err via OnError before returning it as TS send()'s
	// attempt() does: its outer catch reports every error it throws
	// (`this.onerror?.(error); throw error;`) unless the caller's own signal
	// is aborted, and an attempt retried after a 401 (attempt(true)) runs
	// inside the first attempt's try, so the first attempt's catch reports
	// it once more. This deliberately checks the caller's own ctx, not
	// reqCtx below: TS's guard only looks at `options?.signal`, so an abort
	// caused solely by Close() (the transport-wide signal) is still
	// reported, exactly as TS's send() does.
	retried := false
	fail := func(err error) error {
		if ctx.Err() == nil {
			t.reportError(err)
			if retried {
				t.reportError(err)
			}
		}
		return err
	}
	// failReported is fail for the TS sites that also report the error
	// themselves before throwing it (a non-ok response, an unexpected or
	// bodiless content type, a failed 401 authorization): one report that
	// no signal suppresses, then fail's.
	failReported := func(err error) error {
		t.reportError(err)
		return fail(err)
	}

	// Marshal message to JSON
	data, err := jsonstr.Marshal(message)
	if err != nil {
		return fail(NewTransportError("failed to marshal message", err))
	}

	if t.config.EnableLogging {
		fmt.Printf("MCP HTTP Send: %s\n", string(data))
	}

	// reqCtx combines the caller's ctx with the transport-lifetime context
	// that Close cancels, matching TS send()'s
	// `AbortSignal.any([transportSignal, options.signal])`: it drives the
	// POST request itself and, for a text/event-stream response, the reader
	// draining it. release must run exactly once the derived context is no
	// longer needed; handedOff tracks whether that responsibility moved to a
	// background goroutine (the SSE-reader case) instead of happening here.
	reqCtx, lifecycleCtx, releaseBase := t.deriveRequestContext(ctx)
	// The request timeout (the http.Client timeout would also cut off a
	// streamed response body) is enforced by a timer that is disarmed once an
	// event-stream response starts.
	reqCtx, timeoutCancel := context.WithCancelCause(reqCtx)
	var timeoutTimer *time.Timer
	if t.requestTimeout > 0 && t.sseClient == nil {
		timeoutTimer = time.AfterFunc(t.requestTimeout, func() { timeoutCancel(errMCPRequestTimeout) })
	}
	release := func() {
		if timeoutTimer != nil {
			timeoutTimer.Stop()
		}
		timeoutCancel(nil)
		releaseBase()
	}
	handedOff := false
	defer func() {
		if !handedOff {
			release()
		}
	}()

	// Create HTTP request
	req, err := http.NewRequestWithContext(reqCtx, "POST", t.url, bytes.NewReader(data))
	if err != nil {
		return fail(NewTransportError("failed to create request", err))
	}

	// Set headers, including mcp-session-id when a session is established
	// (hash 241a8c5). The session id is never attached to an `initialize`
	// request, matching TS commonHeaders' `includeSessionId:
	// !isInitializeRequest`.
	includeSessionID := !isInitializeMessage(message)
	sentSessionID := t.applyStandardHeaders(req, includeSessionID)
	t.applyModernRequestHeaders(req, message, extraHeaders)
	t.finishRequestHeaders(req)

	// Set OAuth token if available
	if token, expired, ok := t.oauthTokenSnapshot(); ok {
		if expired {
			if err := t.refreshOAuthToken(ctx); err != nil {
				return fail(NewTransportError("failed to refresh OAuth token", err))
			}
			token, _, ok = t.oauthTokenSnapshot()
		}
		if ok && token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	if err := t.auth.setBearer(ctx, req.Header); err != nil {
		return fail(NewTransportError("failed to load OAuth tokens", err))
	}

	var resp *http.Response
	for attempt := 0; attempt < 2; attempt++ {
		client := SSEClient(t.streamClient)
		if t.sseClient != nil {
			client = t.sseClient
		}
		resp, err = client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				// TS: the aborted fetch rejects with options.signal.reason,
				// which send() rethrows unreported.
				return context.Cause(ctx)
			}
			if errors.Is(context.Cause(reqCtx), errMCPRequestTimeout) {
				return fail(NewTransportError("failed to send request", fmt.Errorf("request timed out after %s: %w", t.requestTimeout, context.DeadlineExceeded)))
			}
			return fail(NewTransportError("failed to send request", err))
		}
		if resp == nil {
			return fail(NewTransportError("failed to send request", fmt.Errorf("nil HTTP response")))
		}
		// TS applySessionIdFromResponse runs on every response, a 401 included,
		// before the retry, so the retried request carries a session id the
		// 401 assigned. It is a no-op for the modern (2026-07-28) protocol era.
		if !t.isModernProtocol() {
			// TS response.headers.get: repeated lines joined with ", ", the
			// bytes echoed back unchanged.
			if sessionID := providerutils.FetchHeaderValue(resp.Header, "mcp-session-id"); sessionID != "" {
				t.setSessionID(sessionID)
			}
		}
		if resp.StatusCode != http.StatusUnauthorized || attempt == 1 || (!t.oauthConfigured() && !t.auth.enabled()) {
			break
		}
		// A nil Body here is not the case this fix cares about (see the
		// text/event-stream check below): it's just defensive, since this
		// intermediate 401 response is discarded and retried regardless of
		// its body.
		if resp.Body != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, mcpMaxErrorBodyBytes))
			resp.Body.Close() //nolint:errcheck
		}
		if t.auth.enabled() {
			if err := t.auth.authorize(ctx, resp); err != nil {
				return failReported(err)
			}
		} else if err := t.refreshOAuthToken(ctx); err != nil {
			return failReported(NewTransportError("failed to refresh OAuth token", err))
		}
		retried = true
		req, err = http.NewRequestWithContext(reqCtx, "POST", t.url, bytes.NewReader(data))
		if err != nil {
			return fail(NewTransportError("failed to create request", err))
		}
		sentSessionID = t.applyStandardHeaders(req, includeSessionID)
		t.applyModernRequestHeaders(req, message, extraHeaders)
		t.finishRequestHeaders(req)
		if token, _, ok := t.oauthTokenSnapshot(); ok && token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if err := t.auth.setBearer(ctx, req.Header); err != nil {
			return fail(NewTransportError("failed to load OAuth tokens", err))
		}
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		var body []byte
		if resp.Body != nil {
			defer resp.Body.Close() //nolint:errcheck
			body = readErrorBody(resp.Body)
		}
		// Matches TS send() (d55f3cfc45): when the failed response to a
		// request carries a JSON-RPC error, the send rejects with an
		// MCPClientError carrying that error (code, data, cause) and the HTTP
		// status, URL and body. It is the caller's rejection, so it is not
		// reported through OnError. TS parses the body as one JSON-RPC message
		// (parseJSONRPCMessage), so an array body is an HTTP error.
		if message.ID != nil && len(body) > 0 {
			if msg, perr := parseMCPMessage(bytes.TrimSpace(body)); perr == nil && msg.Error != nil {
				return &MCPClientError{
					Message:      msg.Error.Message,
					Code:         msg.Error.Code,
					Data:         msg.Error.Data,
					StatusCode:   resp.StatusCode,
					URL:          t.url,
					ResponseBody: string(body),
					Cause:        msg.Error,
				}
			}
		}
		errMessage := fmt.Sprintf("MCP HTTP Transport Error: POSTing to endpoint (HTTP %d): %s", resp.StatusCode, string(body))
		// Matches TS send()'s two distinct 404 suffixes: a request that
		// carried a (now stale) session id gets the session-expired message,
		// while a 404 with no session id in play means the server likely
		// doesn't support this transport at all. Neither suffix applies (and
		// no session is expired) for the modern protocol era.
		if resp.StatusCode == http.StatusNotFound && !t.isModernProtocol() {
			if sentSessionID != "" {
				t.expireSessionID(sentSessionID)
				errMessage += ". The MCP session expired. Create a new client without `initialSessionId` to start a fresh session"
			} else {
				errMessage += ". This server does not support HTTP transport. Try using `sse` transport instead"
			}
		}
		return failReported(NewMCPClientError(0, errMessage, nil, WithMCPHTTPResponse(resp.StatusCode, t.url, string(body))))
	}
	if resp.StatusCode == http.StatusAccepted {
		// If the server accepted the message (e.g. the initialized
		// notification), optionally (re)start inbound SSE when it was not
		// available earlier (e.g. a 405 before init), matching TS's send()
		// 202 handling. Fire-and-forget: do not block Send() on it. TS never
		// reads response.body here either (it returns immediately), but Go
		// must still drain and close it to return the connection to the
		// client's pool -- JS's GC reclaims an unread body implicitly, Go's
		// http.Client does not.
		if resp.Body != nil {
			drainBody(resp.Body)
			resp.Body.Close() //nolint:errcheck
		}
		if !t.isModernProtocol() {
			t.sseMu.Lock()
			hasConn := t.sseConnCancel != nil
			t.sseMu.Unlock()
			if !hasConn {
				t.startInboundSSE(false, "")
			}
		}
		return nil
	}
	if IsNotification(message) {
		// Matching TS send()'s `if (isNotification) { return; }`: a
		// notification's response body is never inspected. Go must still
		// drain and close it to return the connection to the pool.
		if resp.Body != nil {
			drainBody(resp.Body)
			resp.Body.Close() //nolint:errcheck
		}
		return nil
	}

	// Content-type dispatch matches TS send()'s exact order: application/json
	// is parsed, text/event-stream is handed to a reader, and anything else
	// (including a missing content-type) is an "Unexpected content type"
	// error, reported via OnError and returned.
	contentType := providerutils.FetchHeaderValue(resp.Header, "content-type")
	switch {
	case strings.Contains(contentType, "application/json"):
		var body []byte
		if resp.Body != nil {
			defer resp.Body.Close() //nolint:errcheck
			var readErr error
			body, readErr = readResponseBody(resp.Body)
			if readErr != nil {
				return fail(NewTransportError("failed to read response", readErr))
			}
		}

		if t.config.EnableLogging {
			fmt.Printf("MCP HTTP Receive: %s\n", inboundLogText(body))
		}

		messages, err := parseMCPHTTPJSONMessages(body)
		if err != nil {
			return fail(NewTransportError("failed to unmarshal response", err))
		}

		t.queueReceivedMessages(messages)
		return nil

	case strings.Contains(contentType, "text/event-stream"):
		// Matches TS send()'s `if (!response.body) { throw ... }`: a
		// text/event-stream response with no body cannot be piped to the SSE
		// parser at all, unlike a Go http.Response's Body, which is normally
		// always non-nil (nil only occurs with a fake/custom RoundTripper, as
		// in tests). Reported via OnError like every other send() failure.
		if fetchNullBody(resp) {
			return failReported(NewMCPClientError(0, "MCP HTTP Transport Error: text/event-stream response without body", nil, WithMCPHTTPStatus(resp.StatusCode), WithMCPHTTPURL(t.url)))
		}
		// Guard the handoff with the same sseClosing flag (and sseMu lock)
		// startInboundSSE uses: a transport that is already closing drains
		// and discards the stream here instead of starting a goroutine
		// Close() might already have stopped waiting for.
		t.sseMu.Lock()
		closing := t.sseClosing
		if !closing {
			t.bg.add()
		}
		t.sseMu.Unlock()
		if closing {
			drainBody(resp.Body)
			resp.Body.Close() //nolint:errcheck
			return nil
		}
		handedOff = true
		if timeoutTimer != nil {
			timeoutTimer.Stop()
		}
		// The caller's SSEClient body is read on this goroutine and closed by its
		// done: a fault there is reported through OnError (round 118). The Close
		// is the caller's code, so it runs in done, not in a defer of the body.
		st := &mcpSSEResponse{}
		requestID := mcpSSERequestID(message)
		guard.Go("SSE response body callback", func() {
			t.readMCPHTTPSSEMessages(reqCtx, lifecycleCtx, resp.Body, requestID, st)
		}, func(f *guard.Fault) {
			t.finishMCPHTTPSSEMessages(reqCtx, lifecycleCtx, release, requestID, st, f)
		})
		return nil

	default:
		if resp.Body != nil {
			resp.Body.Close() //nolint:errcheck
		}
		return failReported(NewMCPClientError(0, fmt.Sprintf("MCP HTTP Transport Error: Unexpected content type: %s", contentType), nil, WithMCPHTTPStatus(resp.StatusCode), WithMCPHTTPURL(t.url)))
	}
}

// responseStatusText is fetch's Response.statusText: the reason phrase the
// server sent (resp.Status without the code, "" when it sent none), or the
// canonical text when resp.Status does not start with the code (a custom
// SSEClient).
// fetchNullBody is TS `!response.body`: fetch gives a 204 or 205 response
// (fetch null body statuses; the others are never ok) a null body, where
// net/http hands back http.NoBody. A nil Body (a custom SSEClient) is null
// too.
func fetchNullBody(resp *http.Response) bool {
	return resp.Body == nil || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusResetContent
}

func responseStatusText(resp *http.Response) string {
	code := strconv.Itoa(resp.StatusCode)
	switch {
	case strings.HasPrefix(resp.Status, code+" "):
		return strings.TrimPrefix(resp.Status, code+" ")
	case resp.Status == code:
		return ""
	default:
		return http.StatusText(resp.StatusCode)
	}
}

func (t *HTTPTransport) queueReceivedMessages(messages []*MCPMessage) {
	if len(messages) == 0 {
		return
	}
	t.receiveMu.Lock()
	t.receiveQueue = append(t.receiveQueue, messages...)
	t.receiveMu.Unlock()
}

func parseMCPHTTPJSONMessages(body []byte) ([]*MCPMessage, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		// TS response.json() rejects an empty body, so the request fails
		// instead of waiting for a response that never comes.
		return nil, errors.New("unexpected end of JSON input")
	}
	// TS validateJSONRPCMessage runs on the body, or on each element of an
	// array body, and throws on a message that is not JSON-RPC.
	if trimmed[0] == '[' {
		// TS response.json(): plain JSON.parse, so a __proto__ key is an
		// ordinary member (the event-stream paths use parseJSONRPCMessage,
		// which rejects it).
		if err := checkServerJSON(trimmed, false); err != nil {
			return nil, err
		}
		var batch []json.RawMessage
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			return nil, err
		}
		messages := make([]*MCPMessage, 0, len(batch))
		for _, raw := range batch {
			msg, err := parseMCPMessagePlain(raw)
			if err != nil {
				return nil, err
			}
			messages = append(messages, msg)
		}
		return messages, nil
	}
	msg, err := parseMCPMessagePlain(trimmed)
	if err != nil {
		return nil, err
	}
	return []*MCPMessage{msg}, nil
}

// closeBodyWhenDone closes body as soon as ctx ends, and at the latest when
// the returned func runs. body is closed exactly once. The close at ctx's end
// runs on a goroutine context.AfterFunc starts, where a panic in the caller's
// Body.Close would end the process and a runtime.Goexit would go unseen: a
// fault there is reported through report (round 118). The close from the
// returned func runs on the caller's goroutine, under that goroutine's guard.
func closeBodyWhenDone(ctx context.Context, body io.Closer, report func(error)) func() {
	var once sync.Once
	closeBody := func() { once.Do(func() { body.Close() }) } //nolint:errcheck
	stop := context.AfterFunc(ctx, func() {
		guard.Go("response body Close", closeBody, func(f *guard.Fault) {
			if f != nil {
				report(f)
			}
		})
	})
	return func() {
		stop()
		closeBody()
	}
}

// readMCPHTTPSSEMessages parses a text/event-stream response returned from a
// POST send() (as opposed to the standing inbound SSE GET listener), matching
// TS send()'s `processEvents()`. A clean end-of-stream (EOF) returns
// silently, matching TS's `if (done) return;`; a read error is reported via
// OnError and stops the loop, matching TS's outer catch
// (`this.onerror?.(error)`), except that report is skipped when ctx (the
// request context deriveRequestContext produced, combining the caller's ctx
// with the transport-lifetime one Close cancels) is already done, matching
// TS's `options?.signal?.aborted || error.name === 'AbortError'` check: TS
// checks the caller signal OR a generic AbortError (which fires for either
// signal in the merged `AbortSignal.any`), which is exactly what checking
// this combined ctx captures in one condition. A malformed message is
// reported via OnError but does not stop the loop, matching TS's inner catch
// around `parseJSONRPCMessage`. The body is closed, release (deriveRequestContext's
// cleanup func for ctx) is invoked and the request-specific error of a stream
// that ended without its response is queued by finishMCPHTTPSSEMessages, the done
// of the goroutine, once this reader is done with them.
//
// Once ctx or lifecycleCtx (the transport-lifetime context ctx derives from,
// nil before Connect) is done, no further event is delivered or reported: TS
// close() and a caller abort cancel the reader, which discards the events
// still buffered. lifecycleCtx is checked as well because ctx follows it only
// asynchronously, and an OnError that calls Close resumes this loop at once.
func (t *HTTPTransport) readMCPHTTPSSEMessages(ctx, lifecycleCtx context.Context, body io.ReadCloser, requestID interface{}, st *mcpSSEResponse) {
	// TS close() cancels the reader, which cancels the body. A body from a
	// custom SSEClient may not watch the request context, so close it when
	// ctx ends; otherwise Close would wait on this goroutine forever. The
	// close at the end of the read is finishMCPHTTPSSEMessages's.
	st.stopBody = closeBodyWhenDone(ctx, body, t.bgReportError)
	parser := streaming.NewSSEParser(body)
	for {
		event, err := parser.Next()
		if err == io.EOF {
			return
		}
		// ctx follows lifecycleCtx only asynchronously, so a read error right
		// after an OnError that called Close must check lifecycleCtx too: TS
		// close() aborts the reader, which ends it with an AbortError that is
		// not reported.
		aborted := ctx.Err() != nil || (lifecycleCtx != nil && lifecycleCtx.Err() != nil)
		if err != nil {
			if !aborted {
				t.bgReportError(NewTransportError("failed to read event-stream response", err))
			}
			return
		}
		if aborted {
			return
		}
		if event.Event != "" && event.Event != "message" {
			continue
		}
		msg, err := parseMCPMessage([]byte(event.Data))
		if err != nil {
			t.bgReportError(&MCPClientError{Message: "MCP HTTP Transport Error: Failed to parse message", Cause: err})
			continue
		}
		if msg.Method == "" && (msg.Result != nil || msg.Error != nil) && requestID != nil && mcpSSEIDsEqual(msg.ID, requestID) {
			st.receivedResponse = true
		}
		t.queueReceivedMessages([]*MCPMessage{msg})
	}
}

// mcpSSEResponse is what the reader of one POST's SSE response leaves for its
// done: written by the reader goroutine only, read by its done after the reader
// ended.
type mcpSSEResponse struct {
	receivedResponse bool
	stopBody         func() // stops the close-at-ctx-end watcher and closes the body (once)
}

// finishMCPHTTPSSEMessages is the done of the POST response reader: the order is
// the old defers' (the body's Close, the request-specific error, release),
// then the fault, if any, is reported (bgDone). The body belongs to the caller's
// SSEClient: its Close runs isolated, and a fault of it is reported like a fault
// of the reader when there is none.
func (t *HTTPTransport) finishMCPHTTPSSEMessages(ctx, lifecycleCtx context.Context, release context.CancelFunc, requestID interface{}, st *mcpSSEResponse, f *guard.Fault) {
	if st.stopBody != nil {
		if g := guard.CallIsolated(context.Background(), "SSE response Body.Close", st.stopBody, nil); g != nil && f == nil {
			f = g
		}
	}
	// TS (95b78c93e7): a request whose SSE response ends (cleanly or with a
	// read error) before its own JSON-RPC response arrives gets a
	// request-specific error, so the client rejects and cleans up the pending
	// call instead of waiting forever. Not for an aborted request.
	aborted := ctx.Err() != nil || (lifecycleCtx != nil && lifecycleCtx.Err() != nil)
	if requestID != nil && !st.receivedResponse && !aborted {
		t.queueReceivedMessages([]*MCPMessage{CreateErrorResponse(requestID, -32000,
			fmt.Sprintf("MCP HTTP Transport Error: SSE stream ended before the response for request %s", mcpSSERequestIDText(requestID)), nil)})
	}
	release()
	t.bgDone(f)
}

// mcpSSERequestID is TS `'method' in message ? message.id : undefined`: the
// id of a request being sent, nil for a notification or a response.
func mcpSSERequestID(message *MCPMessage) interface{} {
	if message == nil || message.Method == "" {
		return nil
	}
	return message.ID
}

// mcpSSENormalizeID folds the numeric id types into float64, the way JSON
// numbers compare in TS, and leaves strings alone.
func mcpSSENormalizeID(id interface{}) interface{} {
	switch v := id.(type) {
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case uint64:
		return float64(v)
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f
		}
	}
	return id
}

// mcpSSEIDsEqual is TS `===` on two JSON-RPC ids (number or string).
func mcpSSEIDsEqual(a, b interface{}) bool {
	return mcpSSENormalizeID(a) == mcpSSENormalizeID(b)
}

func mcpSSERequestIDText(id interface{}) string {
	if f, ok := mcpSSENormalizeID(id).(float64); ok {
		// A JS number in a template string (`${requestId}`).
		return providerutils.JSNumberString(f)
	}
	return cycleguard.Sprint(id)
}

// ---- Inbound SSE (legacy protocol era) ----
//
// Ports TS HttpMCPTransport's openInboundSse/startInboundSse/
// scheduleInboundSseReconnection (packages/mcp/src/tool/mcp-http-transport.ts):
// a standing background GET (Accept: text/event-stream) that receives
// server-initiated messages outside of a POST response. Only the legacy
// protocol era opens it; isModernProtocol() (2026-07-28) short-circuits it
// entirely, matching TS.

// isModernProtocol reports whether the negotiated protocol version is the
// modern (2026-07-28) one, matching TS's `isModernProtocol()`.
func (t *HTTPTransport) isModernProtocol() bool {
	return t.ProtocolVersion() == LatestProtocolVersion
}

// reportError forwards a non-fatal inbound-SSE diagnostic to OnError, if
// configured, matching TS's `this.onerror?.(error)`.
func (t *HTTPTransport) reportError(err error) {
	if t.onError != nil {
		t.onError(err)
	}
}

// bgReportError is reportError from a background goroutine (see bgTracker).
func (t *HTTPTransport) bgReportError(err error) {
	if t.onError != nil {
		t.bg.callback(func() { t.onError(err) })
	}
}

// deriveRequestContext derives the context.Context for a single outbound
// Send() POST request (and, when its response is itself a text/event-stream,
// the reader draining it) by combining the caller-supplied ctx with the
// transport-lifetime context Close cancels, matching TS send()'s
// `AbortSignal.any([transportSignal, options.signal])`. Before Connect has
// run (sseLifecycleCtx is nil, e.g. tests that set connected directly) there
// is no transport-lifetime context yet, so ctx is returned unchanged.
//
// The returned release func must be called exactly once, when the derived
// context is no longer needed, to stop the background watcher
// context.AfterFunc registers against the transport-lifetime context;
// otherwise that watcher would sit blocked until Close() finally cancels it,
// leaking one per Send() call for the life of the transport.
func (t *HTTPTransport) deriveRequestContext(ctx context.Context) (reqCtx, lifecycleCtx context.Context, release context.CancelFunc) {
	t.sseMu.Lock()
	lifecycleCtx = t.sseLifecycleCtx
	t.sseMu.Unlock()
	if lifecycleCtx == nil {
		return ctx, nil, func() {}
	}
	reqCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(lifecycleCtx, cancel)
	return reqCtx, lifecycleCtx, func() {
		stop()
		cancel()
	}
}

// startInboundSSELifecycle creates the long-lived context shared by every
// inbound SSE GET attempt (and its reconnects) for the life of the
// transport, matching TS's `this.abortController` (created once in
// start()). It is a no-op if already started.
func (t *HTTPTransport) startInboundSSELifecycle() {
	t.sseMu.Lock()
	defer t.sseMu.Unlock()
	if t.sseLifecycleCtx != nil && !t.sseClosing {
		return
	}
	// A Connect after Close starts a fresh lifecycle: the closed one is
	// canceled, and every request derived from it would fail at once.
	t.sseClosing = false
	t.sseConnCancel = nil
	t.sseReconnectAttempts = 0
	ctx, cancel := context.WithCancel(context.Background())
	t.sseLifecycleCtx = ctx
	t.sseLifecycleCancel = cancel
}

// stopInboundSSE tears down the inbound SSE lifecycle: it marks the
// transport as closing (so no new GET or reconnect can start), cancels any
// in-flight GET, stops a pending reconnect timer, and waits for every
// background goroutine to exit before returning. This guarantees Close()
// never leaks a goroutine, matching TS's
// `this.inboundSseConnection?.close(); this.abortController?.abort();`.
func (t *HTTPTransport) stopInboundSSE() {
	t.sseMu.Lock()
	t.sseClosing = true
	if t.sseLifecycleCancel != nil {
		t.sseLifecycleCancel()
	}
	timers := t.sseReconnectTimers
	t.sseReconnectTimers = nil
	t.sseMu.Unlock()

	for timer := range timers {
		if timer.Stop() {
			// The timer's callback (which would have called bg.done()
			// itself) will now never run, so account for its earlier
			// bg.add() here.
			t.bg.done()
		}
	}

	t.bg.wait()
}

// closeInboundSSEConnection cancels only the current inbound SSE connection,
// not the whole transport lifecycle, matching TS setProtocolVersion's
// `this.inboundSseConnection?.close(); this.inboundSseConnection = undefined;`
// used when the negotiated protocol switches to modern mid-flight.
func (t *HTTPTransport) closeInboundSSEConnection() {
	t.sseMu.Lock()
	cancel := t.sseConnCancel
	t.sseConnCancel = nil
	t.sseMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// startInboundSSE fires off a best-effort, resumable background GET for
// server-initiated messages, matching TS's `startInboundSse` (a
// fire-and-forget wrapper around `openInboundSse`). It is a no-op for the
// modern protocol, once the transport is closing, or before Connect has run.
func (t *HTTPTransport) startInboundSSE(triedAuth bool, resumeToken string) {
	if t.isModernProtocol() {
		return
	}
	t.sseMu.Lock()
	if t.sseClosing || t.sseLifecycleCtx == nil {
		t.sseMu.Unlock()
		return
	}
	lifecycleCtx := t.sseLifecycleCtx
	t.bg.add()
	t.sseMu.Unlock()

	guard.Go("inbound SSE callback", func() { t.openInboundSSE(lifecycleCtx, triedAuth, resumeToken) }, t.bgDone)
}

// nextInboundReconnectDelay computes the exponential backoff delay for the
// given (zero-based) reconnect attempt, matching TS's
// `getNextReconnectionDelay`.
func nextInboundReconnectDelay(attempt int) time.Duration {
	delay := float64(inboundSSEInitialReconnectionDelay) * math.Pow(inboundSSEReconnectionDelayGrowFactor, float64(attempt))
	if delay > float64(inboundSSEMaxReconnectionDelay) {
		return inboundSSEMaxReconnectionDelay
	}
	return time.Duration(delay)
}

// scheduleInboundSSEReconnection schedules a reconnect attempt after an
// exponential backoff delay, resuming from the last received event id via
// Last-Event-Id, matching TS's `scheduleInboundSseReconnection`. It gives up
// (reporting an error, matching TS) after inboundSSEMaxRetries attempts.
func (t *HTTPTransport) scheduleInboundSSEReconnection() {
	t.sseMu.Lock()
	if t.sseClosing {
		t.sseMu.Unlock()
		return
	}
	attempts := t.sseReconnectAttempts
	if inboundSSEMaxRetries > 0 && attempts >= inboundSSEMaxRetries {
		t.sseMu.Unlock()
		t.bgReportError(NewMCPClientError(0, fmt.Sprintf("MCP HTTP Transport Error: Maximum reconnection attempts (%d) exceeded.", inboundSSEMaxRetries), nil))
		return
	}
	delay := nextInboundReconnectDelay(attempts)
	t.sseReconnectAttempts = attempts + 1
	lifecycleCtx := t.sseLifecycleCtx
	t.bg.add()
	var timer *time.Timer
	// The callback takes sseMu before reading timer, and timer is assigned
	// below while sseMu is still held, so the callback always sees it.
	timer = time.AfterFunc(delay, func() {
		t.sseMu.Lock()
		delete(t.sseReconnectTimers, timer)
		closing := t.sseClosing
		// TS reads this.lastInboundEventId when the timer fires: another
		// inbound GET may have received events during the backoff.
		resumeToken := t.lastInboundEventID
		t.sseMu.Unlock()
		if closing || lifecycleCtx == nil || lifecycleCtx.Err() != nil {
			t.bg.done()
			return
		}
		guard.Go("inbound SSE callback", func() { t.openInboundSSE(lifecycleCtx, false, resumeToken) }, t.bgDone)
	})
	if t.sseReconnectTimers == nil {
		t.sseReconnectTimers = make(map[*time.Timer]struct{})
	}
	t.sseReconnectTimers[timer] = struct{}{}
	t.sseMu.Unlock()
}

// maybeScheduleInboundSSEReconnect schedules a reconnect unless the
// lifecycle context is already canceled (Close), matching TS's
// `if (!this.abortController?.signal.aborted) { this.scheduleInboundSseReconnection(); }`.
func (t *HTTPTransport) maybeScheduleInboundSSEReconnect(lifecycleCtx context.Context) {
	if lifecycleCtx.Err() != nil {
		return
	}
	t.scheduleInboundSSEReconnection()
}

// openInboundSSE performs a single inbound SSE GET attempt: it builds the
// request (Accept: text/event-stream, mcp-session-id when legacy, and
// Last-Event-Id when resuming), retries once on a 401 by refreshing the
// OAuth token (reusing the same refreshOAuthToken single-flight path as
// send()), returns silently on a 405 (server does not support GET, matching
// TS), expires the session id on a 404 (matching TS), and on success hands
// the response body to readInboundSSEStream. lifecycleCtx is the
// transport-wide inbound SSE context (canceled by Close); a per-connection
// child context is derived from it so a protocol-version switch to modern
// can close just this connection without aborting the whole transport.
func (t *HTTPTransport) openInboundSSE(lifecycleCtx context.Context, triedAuth bool, resumeToken string) {
	// Round 117: this runs on a goroutine the SDK started (and on the
	// reconnect timer), where the caller's OAuth provider and
	// RefreshTokenFunc would end the process with a panic. The panic is
	// reported through OnError; a runtime.Goexit, which Call cannot survive,
	// ends the goroutine guard.Go started and is reported by its done
	// (round 118).
	if f := guard.Call("inbound SSE callback", func() {
		if t.isModernProtocol() || lifecycleCtx.Err() != nil {
			return
		}

		sessionIDForRequest := t.SessionID()
		connCtx, connCancel := context.WithCancel(lifecycleCtx)

		req, err := http.NewRequestWithContext(connCtx, http.MethodGet, t.url, nil)
		if err != nil {
			connCancel()
			t.bgReportError(NewTransportError("failed to create inbound SSE request", err))
			// Matches TS: a thrown error while building the request/headers falls
			// into openInboundSse's outer catch, which schedules a reconnect.
			t.maybeScheduleInboundSSEReconnect(lifecycleCtx)
			return
		}
		for k, v := range t.config.Headers {
			req.Header.Set(k, v)
		}
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("mcp-protocol-version", t.ProtocolVersion())
		setMCPUserAgent(req.Header)
		if sessionIDForRequest != "" {
			req.Header.Set("mcp-session-id", sessionIDForRequest)
		}
		if resumeToken != "" {
			req.Header.Set("Last-Event-Id", resumeToken)
		}
		if token, expired, ok := t.oauthTokenSnapshot(); ok {
			if expired {
				if err := t.refreshOAuthToken(connCtx); err != nil {
					connCancel()
					t.bgReportError(NewTransportError("failed to refresh OAuth token", err))
					return
				}
				token, _, ok = t.oauthTokenSnapshot()
			}
			if ok && token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
		}
		if err := t.auth.setBearer(connCtx, req.Header); err != nil {
			connCancel()
			t.bgReportError(NewTransportError("failed to load OAuth tokens", err))
			t.maybeScheduleInboundSSEReconnect(lifecycleCtx)
			return
		}

		client := SSEClient(t.streamClient)
		if t.sseClient != nil {
			client = t.sseClient
		}

		resp, err := client.Do(req)
		if err != nil {
			aborted := connCtx.Err() != nil
			connCancel()
			if aborted {
				return
			}
			t.bgReportError(NewTransportError("failed to establish inbound SSE connection", err))
			t.maybeScheduleInboundSSEReconnect(lifecycleCtx)
			return
		}
		if resp == nil {
			connCancel()
			t.bgReportError(NewTransportError("failed to establish inbound SSE connection", fmt.Errorf("nil HTTP response")))
			t.maybeScheduleInboundSSEReconnect(lifecycleCtx)
			return
		}
		// TS applySessionIdFromResponse is a no-op for the modern protocol era,
		// which a SetProtocolVersion can switch to while this GET is in flight.
		if sessionID := providerutils.FetchHeaderValue(resp.Header, "mcp-session-id"); sessionID != "" && !t.isModernProtocol() {
			t.setSessionIDVia(sessionID, t.bg.callback)
		}

		// 401: run the OAuth refresh once (reusing the single-flight path used by
		// send()), then retry, matching TS's authorizeOnce()-guarded retry.
		if resp.StatusCode == http.StatusUnauthorized && (t.oauthConfigured() || t.auth.enabled()) && !triedAuth {
			if resp.Body != nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, mcpMaxErrorBodyBytes))
				resp.Body.Close() //nolint:errcheck
			}
			if t.auth.enabled() {
				// TS authorizeOnce is not tied to the abort signal: a Close during
				// the flow does not cancel it, and its failure is still reported
				// (a success then finds the transport aborted and stops). The flow
				// runs the provider's callbacks, so Close does not wait for it.
				var authErr error
				t.bg.callback(func() { authErr = t.auth.authorize(context.WithoutCancel(connCtx), resp) })
				if authErr != nil {
					connCancel()
					t.bgReportError(authErr)
					return
				}
			} else if err := t.refreshOAuthToken(connCtx); err != nil {
				connCancel()
				t.bgReportError(NewTransportError("failed to refresh OAuth token", err))
				return
			}
			connCancel()
			t.openInboundSSE(lifecycleCtx, true, resumeToken)
			return
		}

		// 405: the server does not support GET on this endpoint. Matching TS,
		// this is silent (no error reported, no reconnection scheduled).
		if resp.StatusCode == http.StatusMethodNotAllowed {
			if resp.Body != nil {
				drainBody(resp.Body)
				resp.Body.Close() //nolint:errcheck
			}
			connCancel()
			return
		}

		// Matches TS openInboundSse's `if (!response.ok || !response.body)`: a
		// missing body fails the same way a non-2xx status does, even when the
		// status itself is OK (only reachable via a custom SSEClient, since a
		// real net/http response body is never nil).
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices || fetchNullBody(resp) {
			if resp.Body != nil {
				drainBody(resp.Body)
				resp.Body.Close() //nolint:errcheck
			}
			if resp.StatusCode == http.StatusNotFound && sessionIDForRequest != "" {
				t.expireSessionIDVia(sessionIDForRequest, t.bg.callback)
			}
			message := fmt.Sprintf("MCP HTTP Transport Error: GET SSE failed: %d %s", resp.StatusCode, responseStatusText(resp))
			// TS reports only the status and URL here, not the response body.
			t.bgReportError(NewMCPClientError(0, message, nil, WithMCPHTTPStatus(resp.StatusCode), WithMCPHTTPURL(t.url)))
			connCancel()
			return
		}

		t.sseMu.Lock()
		t.sseConnCancel = connCancel
		t.sseReconnectAttempts = 0
		t.sseMu.Unlock()

		t.readInboundSSEStream(connCtx, connCancel, resp.Body)
	}); f != nil {
		t.bgReportError(NewTransportError(f.Error(), nil))
	}
}

// readInboundSSEStream parses the inbound SSE stream, tracking the last
// event id for resumption (Last-Event-Id) and queueing JSON-RPC messages for
// Receive, matching TS's processEvents(). A clean end-of-stream (EOF)
// returns without scheduling a reconnect (matching TS: only a read error
// does); a read error schedules a reconnect unless the connection was
// intentionally canceled (Close, or a switch to the modern protocol).
func (t *HTTPTransport) readInboundSSEStream(connCtx context.Context, connCancel context.CancelFunc, body io.ReadCloser) {
	defer connCancel()
	// TS inboundSseConnection.close() cancels the reader, which cancels the
	// body. A body from a custom SSEClient may not watch the request
	// context, so close it when connCtx ends (Close, or a switch to the
	// modern protocol); otherwise Close would wait on this goroutine forever.
	defer closeBodyWhenDone(connCtx, body, t.bgReportError)()
	parser := streaming.NewSSEParser(body)
	for {
		event, err := parser.Next()
		if err == io.EOF {
			return
		}
		if err != nil {
			if connCtx.Err() != nil {
				return
			}
			t.bgReportError(NewTransportError("failed to read inbound SSE event", err))
			// TS checks the abort signal after onerror, which may have
			// closed the transport.
			if connCtx.Err() != nil {
				return
			}
			t.scheduleInboundSSEReconnection()
			return
		}

		// TS close() (and a switch to the modern protocol) cancels the
		// reader, discarding the events still buffered: an OnError that
		// closed the transport must not see a later event delivered.
		if connCtx.Err() != nil {
			return
		}
		if event.ID != "" {
			t.sseMu.Lock()
			t.lastInboundEventID = event.ID
			t.sseMu.Unlock()
		}

		if event.Event != "" && event.Event != "message" {
			continue
		}
		msg, err := parseMCPMessage([]byte(event.Data))
		if err != nil {
			t.bgReportError(&MCPClientError{Message: "MCP HTTP Transport Error: Failed to parse message", Cause: err})
			continue
		}
		t.queueReceivedMessages([]*MCPMessage{msg})
	}
}

// Receive receives a message from the MCP server
// In HTTP transport, messages are queued from Send operations
func (t *HTTPTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	// Poll the receive queue
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		t.receiveMu.Lock()
		if len(t.receiveQueue) > 0 {
			msg := t.receiveQueue[0]
			t.receiveQueue = t.receiveQueue[1:]
			t.receiveMu.Unlock()
			return msg, nil
		}
		t.receiveMu.Unlock()

		// Sleep briefly before checking again
		time.Sleep(10 * time.Millisecond)
	}
}

// IsConnected returns true if the transport is connected
func (t *HTTPTransport) IsConnected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.connected
}

// SetProtocolVersion stores the negotiated MCP protocol version for outbound
// transport request headers. It also mirrors TS HttpMCPTransport's
// setProtocolVersion: once the inbound SSE lifecycle has started (Connect
// has run), switching to the modern protocol closes any standing inbound SSE
// connection, and switching (back) to a legacy protocol (re)opens one if
// none is active.
func (t *HTTPTransport) SetProtocolVersion(version string) {
	t.mu.Lock()
	t.protocolVersion = version
	t.mu.Unlock()

	t.sseMu.Lock()
	lifecycleStarted := t.sseLifecycleCtx != nil
	t.sseMu.Unlock()
	if !lifecycleStarted {
		return
	}

	if t.isModernProtocol() {
		t.closeInboundSSEConnection()
		return
	}

	t.sseMu.Lock()
	hasConn := t.sseConnCancel != nil
	t.sseMu.Unlock()
	if !hasConn {
		t.startInboundSSE(false, "")
	}
}

// SupportsProtocolVersionDiscovery reports that HTTPTransport (streamable
// HTTP) supports probing `server/discover` (hash e6a9927), matching TS
// StreamableHTTPClientTransport.supportsProtocolVersionDiscovery.
func (t *HTTPTransport) SupportsProtocolVersionDiscovery() bool { return true }

// WaitsForProtocolVersionDiscovery reports that the client waits for the
// `server/discover` response instead of falling back to `initialize` after
// the 1 s probe timeout (TS HttpMCPTransport.waitsForProtocolVersionDiscovery).
func (t *HTTPTransport) WaitsForProtocolVersionDiscovery() bool { return true }

// SupportsMCPToolParameterHeaders reports that HTTPTransport supports
// binding tool call arguments to HTTP headers via `x-mcp-header` (hash
// 0c60a40), matching TS StreamableHTTPClientTransport.supportsMcpToolParameterHeaders.
func (t *HTTPTransport) SupportsMCPToolParameterHeaders() bool { return true }

// ProtocolVersion returns the negotiated protocol version, or the latest
// supported version before initialization completes.
func (t *HTTPTransport) ProtocolVersion() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.protocolVersion != "" {
		return t.protocolVersion
	}
	return ProtocolVersion
}

// refreshOAuthToken refreshes the OAuth access token
func (t *HTTPTransport) refreshOAuthToken(ctx context.Context) error {
	if t.oauth == nil {
		return fmt.Errorf("OAuth not configured")
	}

	for {
		t.refreshMu.Lock()
		if t.refreshCh == nil {
			break // still holding refreshMu
		}
		ch := t.refreshCh
		t.refreshMu.Unlock()
		select {
		case <-ch:
			t.refreshMu.Lock()
			err, canceled := t.refreshErr, t.refreshCanceled
			t.refreshMu.Unlock()
			// A refresh that ended because the caller that ran it gave up
			// is not this caller's result: run it again.
			if canceled && ctx.Err() == nil {
				continue
			}
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	t.refreshCh = make(chan struct{})
	t.refreshMu.Unlock()

	// The refresh is released even when RefreshTokenFunc panics, so later
	// refreshes do not wait on it forever (see transportAuth.runFlight).
	err := errOAuthRefreshPanicked
	defer func() {
		t.refreshMu.Lock()
		t.refreshErr = err
		t.refreshCanceled = err != nil && ctx.Err() != nil
		close(t.refreshCh)
		t.refreshCh = nil
		t.refreshMu.Unlock()
	}()
	err = t.doRefreshOAuthToken(ctx)
	return err
}

func (t *HTTPTransport) doRefreshOAuthToken(ctx context.Context) error {
	t.mu.Lock()
	oauth := t.oauth
	t.mu.Unlock()
	if oauth == nil || oauth.RefreshTokenFunc == nil {
		return fmt.Errorf("OAuth refresh not yet implemented - please provide access token manually")
	}
	token, expiresIn, err := oauth.RefreshTokenFunc(ctx, oauth)
	if err != nil {
		return err
	}
	if token == "" {
		return fmt.Errorf("OAuth refresh returned empty access token")
	}
	if expiresIn <= 0 {
		expiresIn = time.Hour
	}
	t.mu.Lock()
	if t.oauth != nil {
		t.oauth.AccessToken = token
		t.oauth.ExpiresAt = time.Now().Add(expiresIn)
	}
	t.mu.Unlock()
	return nil
}

// SetAccessToken sets the OAuth access token manually
func (t *HTTPTransport) SetAccessToken(token string, expiresIn time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.oauth != nil {
		t.oauth.AccessToken = token
		t.oauth.ExpiresAt = time.Now().Add(expiresIn)
	}
}

func (t *HTTPTransport) oauthConfigured() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.oauth != nil
}

func (t *HTTPTransport) oauthTokenSnapshot() (token string, expired bool, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.oauth == nil || t.oauth.AccessToken == "" {
		return "", false, false
	}
	return t.oauth.AccessToken, time.Now().After(t.oauth.ExpiresAt), true
}
