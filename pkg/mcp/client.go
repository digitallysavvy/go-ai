package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"io"
	"math"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/internal/retry"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// MCPClient represents an MCP client that can communicate with MCP servers
type MCPClient struct {
	transport   Transport
	idGen       *IDGenerator
	initialized bool

	// Pending requests (for matching responses)
	pendingMu sync.RWMutex
	pending   map[interface{}]chan *MCPMessage

	// Server info
	serverInfo         ServerInfo
	serverCapability   ServerCapabilities
	serverInstructions string

	// initializeResultMu guards initializeResult, which is written once by
	// Connect (from either the modern server/discover or legacy initialize
	// handshake) and read by InitializeResult, matching TS's cached
	// `get initializeResult()` (mcp-client.ts: `_initializeResult`).
	initializeResultMu sync.RWMutex
	initializeResult   InitializeResult

	// protocolEra is "legacy" (classic `initialize` handshake) or "modern"
	// (negotiated via `server/discover`, hash e6a9927). The zero value
	// ("") behaves as "legacy".
	protocolEra string
	// protocolVersion is the negotiated MCP protocol version, injected into
	// modern-era request `_meta` (hash e6a9927).
	protocolVersion string

	// toolHeaderBindings caches, per tool name, the x-mcp-header bindings
	// computed the last time tools were listed (hash 0c60a40). Only
	// populated in the modern protocol era on a transport that supports
	// per-tool parameter headers.
	toolHeaderBindingsMu sync.Mutex
	toolHeaderBindings   map[string][]MCPToolHeaderBinding

	// elicitationHandler, when set via OnElicitationRequest, handles
	// server->client `elicitation/create` requests (matching TS
	// DefaultMCPClient.elicitationRequestHandler). Only one handler may be
	// registered at a time.
	elicitationMu      sync.RWMutex
	elicitationHandler func(context.Context, ElicitationRequest) (ElicitResult, error)

	// Client info
	clientInfo ClientInfo

	// Context for operations
	ctx    context.Context
	cancel context.CancelFunc

	// Configuration
	config MCPClientConfig

	// events is the direct event surface; managedEvents is set when an
	// adapter is configured. eventsErr is a configuration error reported by
	// Connect before the transport starts.
	events        *MCPEvents
	managedEvents ManagedMCPEvents
	eventsErr     error

	// connLost is closed when the receive loop ends because the transport
	// failed or closed under the client (TS onClose: every pending request
	// is rejected with "Connection closed" instead of waiting for its
	// timeout).
	connLost     chan struct{}
	connLostOnce sync.Once
	// loopEndReported is set once the receive loop has reported why it ended,
	// so the loop's fault report does not report it a second time.
	loopEndReported atomic.Bool
}

// MCPClientConfig contains configuration for the MCP client
type MCPClientConfig struct {
	// ClientName is the name of the client
	ClientName string

	// Name is a deprecated alias for ClientName.
	//
	// Deprecated: use ClientName.
	Name string

	// ClientVersion is the version of the client
	ClientVersion string

	// Capabilities are optional client capabilities advertised during initialize.
	Capabilities ClientCapabilities

	// RequestTimeoutMS is the timeout for individual requests in milliseconds.
	// Default: 0, no timeout (TS has none; the call's context governs).
	RequestTimeoutMS int

	// InitializationOptions bounds Connect (TS initializationOptions):
	// TimeoutMS / MaxTotalTimeoutMS limit the whole handshake, which then fails
	// with "MCP client initialization timed out after <n>ms". A cancelled
	// Connect context fails with "MCP client initialization was aborted".
	InitializationOptions *RequestOptions `json:"-"`

	// EnableLogging enables client-level logging
	EnableLogging bool

	// MaxRetries is the maximum number of times a failed "tools/call" request
	// is retried with exponential backoff, matching TypeScript's
	// MCPClient maxRetries option (TS prepareMaxRetries). Default: 0 (no
	// retries). A negative value makes Connect return an error (TS throws
	// MCPClientError "maxRetries must be >= 0" from the constructor; Go has
	// no fallible constructor, so the check runs at Connect instead).
	//
	// Only transient failures are retried: HTTP status 408/409/429/>=500 and
	// transport-level connection errors (refused/reset/timeout/broken pipe/
	// closed). JSON-RPC application errors (a non-zero MCPClientError.Code)
	// and successful results with IsError=true are never retried.
	MaxRetries int

	// ProtocolVersionDiscovery controls whether the client probes the
	// 2026-07-28 `server/discover` method before falling back to the legacy
	// `initialize` handshake (hash e6a9927). Default true. Only takes effect
	// when the transport implements ProtocolVersionDiscoveryTransport and
	// reports support (HTTPTransport and StdioTransport).
	ProtocolVersionDiscovery *bool

	// OnError, when set, receives non-fatal diagnostics the client would
	// otherwise drop silently: a tool skipped because its x-mcp-header
	// annotation is invalid, a tool call whose header binding failed (hash
	// 0c60a40), or a registered OnElicitationRequest handler that returned
	// an error or an invalid ElicitResult (matching TS
	// DefaultMCPClient.onRequestMessage's this.onError(error) call).
	OnError func(error) `json:"-"`

	// InitialInitializeResult, when set, is reused as the server's initialize
	// result from a previous MCP session: Connect starts the transport and
	// applies it without sending an initialize request or the initialized
	// notification (TS initialInitializeResult).
	InitialInitializeResult *InitializeResult `json:"-"`

	// ExperimentalEvents configures experimental MCP events (webhook
	// subscriptions with a Store, or managed subscriptions with an Adapter).
	// Experimental: may change in any release.
	ExperimentalEvents *MCPEventsConfig `json:"-"`
}

// protocolVersionDiscoveryEnabled reports the effective value of
// ProtocolVersionDiscovery, defaulting to true when unset.
func (c MCPClientConfig) protocolVersionDiscoveryEnabled() bool {
	return c.ProtocolVersionDiscovery == nil || *c.ProtocolVersionDiscovery
}

// NewMCPClient creates a new MCP client with the given transport
func NewMCPClient(transport Transport, config MCPClientConfig) *MCPClient {
	// Set defaults
	if config.ClientName == "" {
		config.ClientName = config.Name
	}
	if config.ClientName == "" {
		config.ClientName = "ai-sdk-mcp-client"
	}
	if config.ClientVersion == "" {
		config.ClientVersion = "1.0.0"
	}
	// config.MaxRetries is intentionally left as given (even if negative):
	// Connect validates and rejects a negative value, matching TS's
	// constructor-time prepareMaxRetries throw as closely as Go's
	// non-fallible constructor allows.

	ctx, cancel := context.WithCancel(context.Background())

	client := &MCPClient{
		transport: transport,
		idGen:     NewIDGenerator(),
		pending:   make(map[interface{}]chan *MCPMessage),
		clientInfo: ClientInfo{
			Name:    config.ClientName,
			Version: config.ClientVersion,
		},
		// Matches TS's pre-connect default (`_initializeResult` field
		// initializer, mcp-client.ts): legacy protocol version, empty
		// capabilities, empty server info.
		initializeResult: InitializeResult{
			ProtocolVersion: LatestLegacyProtocolVersion,
		},
		ctx:    ctx,
		cancel: cancel,
		config: config,

		connLost: make(chan struct{}),
	}
	client.setupEvents(transport, config.ExperimentalEvents)
	return client
}

// setupEvents validates the events configuration and, for an adapter, binds
// its operations once before the transport starts (TS DefaultMCPClient
// constructor). Errors are reported by Connect.
func (c *MCPClient) setupEvents(transport Transport, cfg *MCPEventsConfig) {
	c.events = &MCPEvents{call: c.eventsCall}
	if cfg == nil {
		return
	}
	if cfg.Adapter != nil && (cfg.Store != nil || cfg.ValidateArguments != nil) {
		c.eventsErr = NewMCPClientError(0, "Configure experimental_events with either an adapter or a store, not both. Managed adapters own argument validation.", nil)
		return
	}
	c.events.store = cfg.Store
	c.events.validateArguments = cfg.ValidateArguments
	if cfg.Adapter == nil {
		return
	}
	info := MCPEventAdapterTransport{Type: MCPEventTransportCustom}
	switch t := transport.(type) {
	case *HTTPTransport:
		info = MCPEventAdapterTransport{Type: MCPEventTransportHTTP, URL: t.url}
	case *SSETransport:
		info = MCPEventAdapterTransport{Type: MCPEventTransportSSE, URL: t.url}
	}
	operations, err := cfg.Adapter.CreateAdapter(MCPEventAdapterContext{Transport: info})
	if err != nil {
		c.eventsErr = err
		return
	}
	// schema.IsNoneValue is the SDK's nil check for interface values: it also
	// sees a typed nil pointer, which would panic on the first operation.
	if schema.IsNoneValue(operations) {
		c.eventsErr = newMCPEventOperationsError()
		return
	}
	c.managedEvents = &managedMCPEvents{operations: operations, events: c.events}
}

// eventsCall sends an events/* request after checking the server's events
// capability.
func (c *MCPClient) eventsCall(ctx context.Context, method string, params interface{}, result interface{}) error {
	if !c.initialized {
		return errClosedClient()
	}
	return c.call(ctx, method, params, result)
}

// ExperimentalEvents returns the experimental direct event API: catalog
// discovery plus webhook subscriptions backed by MCPEventsConfig.Store.
// When an Adapter is configured, use ExperimentalManagedEvents instead.
// Experimental: may change in any release.
func (c *MCPClient) ExperimentalEvents() *MCPEvents {
	return c.events
}

// ExperimentalManagedEvents returns the managed event API when
// MCPEventsConfig.Adapter is configured, or nil otherwise.
// Experimental: may change in any release.
func (c *MCPClient) ExperimentalManagedEvents() ManagedMCPEvents {
	return c.managedEvents
}

// Connect connects to the MCP server and initializes the connection. When
// the transport supports it (hash e6a9927), it first probes the 2026-07-28
// `server/discover` method with a short timeout; on any failure other than a
// hard modern-protocol error it falls back to the legacy `initialize`
// handshake.
func (c *MCPClient) Connect(ctx context.Context) error {
	// TS createMCPClient rejects a transport that is neither a config nor an
	// MCPTransport; a nil Transport is the Go counterpart.
	if c.transport == nil {
		return NewMCPClientError(0, "Unsupported or invalid transport configuration. If you are using a custom transport, make sure it implements the MCPTransport interface.", nil)
	}
	// TS prepareMaxRetries throws synchronously from the constructor when
	// maxRetries is negative; Go's constructor can't fail, so this is the
	// first fallible call instead.
	if c.config.MaxRetries < 0 {
		return NewMCPClientError(0, "maxRetries must be >= 0", nil)
	}

	if c.eventsErr != nil {
		return c.eventsErr
	}

	// TS initializationOptions: the timeout bounds the whole handshake,
	// including the initialize request itself.
	var initTimeout time.Duration
	if o := c.config.InitializationOptions; o != nil {
		initTimeout = o.effectiveTimeout()
	}
	parent := ctx
	if initTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, initTimeout, errInitTimeout)
		defer cancel()
	}
	fail := func(err error) error {
		// TS init() closes the transport and the client when the handshake
		// fails, so a failed Connect never leaves a live subprocess,
		// connection or receive goroutine behind.
		_ = c.closeWith(ctx)
		// The initialize request carries the same timeout, so its own timer can
		// win the race with the handshake context's; either way the handshake
		// deadline has passed.
		if deadline, ok := ctx.Deadline(); initTimeout > 0 && parent.Err() == nil &&
			(errors.Is(context.Cause(ctx), errInitTimeout) || (ok && !time.Now().Before(deadline))) {
			return &MCPClientError{Message: fmt.Sprintf("MCP client initialization timed out after %dms", initTimeout/time.Millisecond), Cause: err}
		}
		if parent.Err() != nil {
			// TS cause: externalSignal.reason.
			return &MCPClientError{Message: "MCP client initialization was aborted", Cause: context.Cause(parent)}
		}
		return err
	}

	// Connect transport
	if err := c.transport.Connect(ctx); err != nil {
		return fail(err)
	}

	// Start message receiver
	c.runReceiveLoop()

	if err := c.handshake(ctx); err != nil {
		return fail(err)
	}
	c.initialized = true
	return nil
}

// handshake negotiates the protocol with the server (or applies a cached
// initialize result).
func (c *MCPClient) handshake(ctx context.Context) error {
	if c.config.InitialInitializeResult != nil {
		result := *c.config.InitialInitializeResult
		if !isSupportedProtocolVersion(result.ProtocolVersion) {
			return unsupportedProtocolVersionError(result.ProtocolVersion)
		}
		c.applyInitializeResult(result)
		return nil
	}

	if c.supportsProtocolVersionDiscovery() {
		discovered, err := c.tryProtocolDiscovery(ctx)
		if err != nil {
			return err
		}
		if discovered {
			return nil
		}
	}

	c.protocolEra = "legacy"
	c.protocolVersion = LatestLegacyProtocolVersion
	// TS setTransportProtocolVersion(legacy): a failed server/discover probe
	// left the transport on the modern version, which must not be sent as
	// MCP-Protocol-Version on the initialize request.
	if versionTransport, ok := c.transport.(ProtocolVersionTransport); ok {
		versionTransport.SetProtocolVersion(c.protocolVersion)
	}

	// Send initialize request
	return c.initialize(ctx)
}

// applyInitializeResult records a validated initialize result and tells the
// transport which protocol version was negotiated (TS applyInitializeResult).
func (c *MCPClient) applyInitializeResult(result InitializeResult) {
	c.serverInfo = result.ServerInfo
	c.serverCapability = result.Capabilities
	c.serverInstructions = result.Instructions
	c.protocolEra = "legacy"
	c.protocolVersion = result.ProtocolVersion
	c.setInitializeResult(result)
	if versionTransport, ok := c.transport.(ProtocolVersionTransport); ok {
		versionTransport.SetProtocolVersion(result.ProtocolVersion)
	}
}

// supportsProtocolVersionDiscovery reports whether protocol-version
// discovery should be attempted: the config option is enabled (default
// true) and the transport implements ProtocolVersionDiscoveryTransport and
// reports support.
func (c *MCPClient) supportsProtocolVersionDiscovery() bool {
	if !c.config.protocolVersionDiscoveryEnabled() {
		return false
	}
	transport, ok := c.transport.(ProtocolVersionDiscoveryTransport)
	return ok && transport.SupportsProtocolVersionDiscovery()
}

// tryProtocolDiscovery probes `server/discover`, matching TS
// MCPClient.tryProtocolDiscovery (mcp-client.ts, hash e6a9927). It returns
// (true, nil) when modern-era negotiation succeeded; (false, nil) when the
// server does not support server/discover (or its result doesn't match, in
// which case the caller should fall back to the legacy initialize
// handshake); and (false, err) when the server reported a hard
// modern-protocol error (a JSON-RPC error whose code is in
// ModernProtocolErrorCodes) or, on a transport that waits for discovery,
// the request failed without an MCPClientError (a network error or an
// abort; TS 6141e6fefb).
func (c *MCPClient) tryProtocolDiscovery(ctx context.Context) (bool, error) {
	c.protocolEra = "modern"
	c.protocolVersion = LatestProtocolVersion
	if versionTransport, ok := c.transport.(ProtocolVersionTransport); ok {
		versionTransport.SetProtocolVersion(c.protocolVersion)
	}

	// Transports that always answer (Streamable HTTP) are waited on: a slow
	// modern server is not a legacy signal (TS #22042).
	discoverCtx := ctx
	waiter, ok := c.transport.(ProtocolVersionDiscoveryWaiter)
	waits := ok && waiter.WaitsForProtocolVersionDiscovery()
	if !waits {
		var cancel context.CancelFunc
		discoverCtx, cancel = context.WithTimeout(ctx, time.Duration(DefaultProtocolDiscoveryTimeoutMS)*time.Millisecond)
		defer cancel()
	}

	var result DiscoverResult
	if err := c.call(discoverCtx, "server/discover", map[string]interface{}{}, &result); err != nil {
		var mcpErr *MCPClientError
		if errors.As(err, &mcpErr) && intSliceContains(ModernProtocolErrorCodes, mcpErr.Code) {
			if guided := c.legacyVersionGuidanceError(mcpErr); guided != nil {
				return false, guided
			}
			return false, err
		}
		// A request that never got a response (a network error, an abort)
		// says nothing about the server's protocol version: a waited-on
		// transport does not fall back to initialize (TS 6141e6fefb).
		if waits && !errors.As(err, &mcpErr) {
			return false, err
		}
		return false, nil
	}

	if err := c.applyDiscoverResult(result); err != nil {
		return false, nil
	}
	return true, nil
}

// legacyVersionGuidanceError is TS ade2a33f55: a -32022 discovery error
// whose `data.supported` (all strings) excludes the requested version but
// names a supported legacy version becomes an error that explains why the
// client does not fall back to initialize, keeping the original code, data,
// status, URL and body, with the original error as cause.
func (c *MCPClient) legacyVersionGuidanceError(err *MCPClientError) *MCPClientError {
	if err.Code != -32022 {
		return nil
	}
	data, ok := err.Data.(map[string]interface{})
	if !ok {
		return nil
	}
	list, ok := data["supported"].([]interface{})
	if !ok {
		return nil
	}
	supported := make([]string, 0, len(list))
	for _, v := range list {
		version, ok := v.(string)
		if !ok {
			return nil
		}
		supported = append(supported, version)
	}
	hasLegacy := false
	for _, version := range supported {
		if version == c.protocolVersion {
			return nil
		}
		if version <= LatestLegacyProtocolVersion && isSupportedProtocolVersion(version) {
			hasLegacy = true
		}
	}
	if !hasLegacy {
		return nil
	}
	return &MCPClientError{
		Message: "MCP server rejected protocol version " + c.protocolVersion + " during discovery. " +
			"Server-supported versions: " + strings.Join(supported, ", ") + ". " +
			"The client does not automatically switch to legacy initialization after this error. " +
			"If this is a known legacy server, set protocolVersionDiscovery: false to use initialize.",
		Code:         err.Code,
		Data:         err.Data,
		StatusCode:   err.StatusCode,
		URL:          err.URL,
		ResponseBody: err.ResponseBody,
		Cause:        err,
	}
}

// applyDiscoverResult validates and applies a `server/discover` result,
// matching TS applyDiscoverResult (mcp-client.ts).
func (c *MCPClient) applyDiscoverResult(result DiscoverResult) error {
	if !containsOAuthString(result.SupportedVersions, c.protocolVersion) {
		return fmt.Errorf("server does not support the requested protocol version: %s", c.protocolVersion)
	}
	if info, ok := DiscoverResultServerInfo(result); ok {
		c.serverInfo = info
	}
	c.serverCapability = result.Capabilities
	c.serverInstructions = result.Instructions
	c.setInitializeResult(InitializeResult{
		ProtocolVersion: c.protocolVersion,
		Capabilities:    result.Capabilities,
		ServerInfo:      c.serverInfo,
		Instructions:    result.Instructions,
	})
	return nil
}

// setInitializeResult caches result for InitializeResult, matching TS's
// `this._initializeResult = ...` assignments in applyDiscoverResult and
// applyInitializeResult (mcp-client.ts).
func (c *MCPClient) setInitializeResult(result InitializeResult) {
	c.initializeResultMu.Lock()
	c.initializeResult = result
	c.initializeResultMu.Unlock()
}

// InitializeResult returns the cached result of the handshake that
// established the connection — either the legacy `initialize` response or
// the fields synthesized from a modern `server/discover` response — matching
// TS's `get initializeResult()` (mcp-client.ts). Before Connect succeeds, it
// returns the same pre-connect default TS does: legacy protocol version,
// empty capabilities, and empty server info.
func (c *MCPClient) InitializeResult() InitializeResult {
	c.initializeResultMu.RLock()
	defer c.initializeResultMu.RUnlock()
	return c.initializeResult
}

// Close closes the connection to the MCP server
func (c *MCPClient) Close() error {
	return c.closeWith(context.Background())
}

// contextCloser is implemented by transports whose Close does network I/O
// that a context can bound (the streamable HTTP session DELETE).
type contextCloser interface {
	CloseContext(ctx context.Context) error
}

// closeWith closes the client; ctx bounds transport cleanup that waits on the
// server (TS transport.close({ signal })).
func (c *MCPClient) closeWith(ctx context.Context) error {
	c.cancel()

	// Pending calls observe the cancelled client context and return; their
	// channels are never closed here because the receive loop may still be
	// sending a response on one of them.
	c.pendingMu.Lock()
	c.pending = make(map[interface{}]chan *MCPMessage)
	c.pendingMu.Unlock()

	if c.transport == nil {
		return nil
	}
	if cc, ok := c.transport.(contextCloser); ok {
		return cc.CloseContext(ctx)
	}
	return c.transport.Close()
}

// initialize sends the initialize request to the server
func (c *MCPClient) initialize(ctx context.Context) error {
	params := InitializeParams{
		ProtocolVersion: c.protocolVersion,
		Capabilities:    c.config.Capabilities,
		ClientInfo:      c.clientInfo,
	}

	var result InitializeResult
	if err := c.call(ctx, "initialize", params, &result); err != nil {
		return err
	}
	if !isSupportedProtocolVersion(result.ProtocolVersion) {
		return unsupportedProtocolVersionError(result.ProtocolVersion)
	}

	c.applyInitializeResult(result)

	// Send initialized notification
	if err := c.notify(ctx, "notifications/initialized", nil); err != nil {
		return err
	}

	return nil
}

// ListTools lists all available tools from the MCP server
func (c *MCPClient) ListTools(ctx context.Context) ([]MCPTool, error) {
	result, err := c.ListToolsWithCursor(ctx, "")
	if err != nil {
		return nil, err
	}

	// ListTools intentionally returns the current page's tools only, matching
	// the TypeScript SDK's listTools behavior. Use GetSerializableTools when the
	// pagination cursor needs to be preserved by the caller.
	return result.Tools, nil
}

// ListToolsWithCursor lists one page of tools from the MCP server, honoring
// an explicit pagination cursor (empty string requests the first page). It
// returns the full ListToolsResult (including NextCursor) so callers can
// paginate manually.
func (c *MCPClient) ListToolsWithCursor(ctx context.Context, cursor string) (*ListToolsResult, error) {
	if !c.initialized {
		return nil, errClosedClient()
	}

	// TS listTools({params}) sends no params key for the first page
	// (tools-04).
	var params interface{}
	if cursor != "" {
		params = ListToolsParams{Cursor: cursor}
	}
	var result ListToolsResult
	if err := c.call(ctx, "tools/list", params, &result); err != nil {
		return nil, err
	}
	c.prepareToolDefinitions(&result, cursor == "")
	return &result, nil
}

// prepareToolDefinitions computes and caches x-mcp-header bindings for each
// tool (hash 0c60a40), filtering out any tool whose input schema has an
// invalid x-mcp-header annotation (reported via MCPClientConfig.OnError,
// when set). Matches TS MCPClient.prepareToolDefinitions. Only applies in
// the modern protocol era, and only when the transport supports per-tool
// parameter headers. resetHeaderBindings clears the previously cached
// bindings first, matching TS's behavior of resetting the cache on an
// unpaginated (cursor-less) listing.
func (c *MCPClient) prepareToolDefinitions(result *ListToolsResult, resetHeaderBindings bool) {
	if c.protocolEra != "modern" {
		return
	}
	transport, ok := c.transport.(MCPToolParameterHeadersTransport)
	if !ok || !transport.SupportsMCPToolParameterHeaders() {
		return
	}

	c.toolHeaderBindingsMu.Lock()
	if resetHeaderBindings || c.toolHeaderBindings == nil {
		c.toolHeaderBindings = map[string][]MCPToolHeaderBinding{}
	}
	c.toolHeaderBindingsMu.Unlock()

	tools := make([]MCPTool, 0, len(result.Tools))
	for _, tool := range result.Tools {
		bindings, err := GetMCPToolHeaderBindings(tool.InputSchema)
		if err != nil {
			if c.config.OnError != nil {
				c.config.OnError(NewMCPClientError(0, "Ignoring MCP tool \""+tool.Name+"\": "+err.Error(), nil))
			}
			continue
		}
		c.toolHeaderBindingsMu.Lock()
		c.toolHeaderBindings[tool.Name] = bindings
		c.toolHeaderBindingsMu.Unlock()
		tools = append(tools, tool)
	}
	result.Tools = tools
}

// toolCallHeaders computes the x-mcp-header-derived request headers for a
// `tools/call` invocation, matching TS getToolRequestHeaders (mcp-client.ts,
// hash 0c60a40). Returns nil outside the modern era, for any other method,
// or when the tool has no header bindings. It returns an error when an
// argument does not match its binding's declared type.
func (c *MCPClient) toolCallHeaders(method string, params interface{}) (map[string]string, error) {
	if c.protocolEra != "modern" || method != "tools/call" {
		return nil, nil
	}
	if retry, ok := params.(inputRequiredRetryParams); ok {
		params = retry.base
	}
	callParams, ok := params.(CallToolParams)
	if !ok {
		return nil, nil
	}
	c.toolHeaderBindingsMu.Lock()
	bindings := c.toolHeaderBindings[callParams.Name]
	c.toolHeaderBindingsMu.Unlock()
	if len(bindings) == 0 {
		return nil, nil
	}
	headers, err := CreateMCPToolHeaders(bindings, callParams.Arguments)
	if err != nil {
		// TS getToolRequestHeaders throws inside request(), so the call is
		// rejected rather than sent without its routing headers.
		return nil, &MCPClientError{Message: "Failed to create MCP headers for tool \"" + callParams.Name + "\"", Cause: err}
	}
	return headers, nil
}

// ListAllTools fetches every page of tools from the MCP server, following
// NextCursor until exhausted. This matches TypeScript's MCPClient.tools()
// (mcp-client.ts, hash 1175434), which is used by ConvertToGoAITools /
// ConvertToGoAIToolsWithSchemas so the resulting tool set is complete even
// when the server paginates tools/list.
func (c *MCPClient) ListAllTools(ctx context.Context) ([]MCPTool, error) {
	var allTools []MCPTool
	var cursor *string
	for {
		result, next, err := c.listToolsPage(ctx, cursor)
		if err != nil {
			return nil, err
		}
		allTools = append(allTools, result.Tools...)
		// TS loops while nextCursor != null, so an empty-string cursor
		// continues (and is sent back as cursor: "").
		if next == nil {
			break
		}
		cursor = next
	}
	return allTools, nil
}

// listToolsPage lists one page of tools. A nil cursor omits the param (TS
// params undefined); a non-nil cursor, even "", is sent. It returns the
// decoded nextCursor with presence (nil when absent or null).
func (c *MCPClient) listToolsPage(ctx context.Context, cursor *string) (*ListToolsResult, *string, error) {
	if !c.initialized {
		return nil, nil, errClosedClient()
	}
	var params interface{}
	if cursor != nil {
		params = struct {
			Cursor string `json:"cursor"`
		}{*cursor}
	}
	var page listToolsPageResult
	if err := c.call(ctx, "tools/list", params, &page); err != nil {
		return nil, nil, err
	}
	result := page.Result
	if page.NextCursor != nil {
		result.NextCursor = *page.NextCursor
	}
	c.prepareToolDefinitions(&result, cursor == nil)
	return &result, page.NextCursor, nil
}

// listToolsPageResult decodes a tools/list result together with the presence of
// its nextCursor (ListToolsResult.NextCursor cannot tell absent from empty).
type listToolsPageResult struct {
	Result     ListToolsResult
	NextCursor *string
}

// UnmarshalJSON decodes the result and its nextCursor.
func (p *listToolsPageResult) UnmarshalJSON(data []byte) error {
	if err := jsonexact.UnmarshalPlain(data, &p.Result); err != nil {
		return err
	}
	var probe struct {
		NextCursor *string `json:"nextCursor"`
	}
	if err := jsonexact.UnmarshalPlain(data, &probe); err != nil {
		return err
	}
	p.NextCursor = probe.NextCursor
	return nil
}

// GetSerializableTools returns tool definitions in a format that can be stored or transmitted.
// Unlike ListTools, this returns the complete ListToolsResult including pagination support.
// The result is JSON-serializable and can be used for caching, storage, or transmission.
//
// Example usage:
//
//	tools := server.GetSerializableTools(ctx)
//	// Store tools for later use
//	data, _ := json.Marshal(tools)
//	cache.Set("tools", data)
func (c *MCPClient) GetSerializableTools(ctx context.Context) (*ListToolsResult, error) {
	if !c.initialized {
		return nil, errClosedClient()
	}

	var result ListToolsResult

	if err := c.call(ctx, "tools/list", nil, &result); err != nil {
		return nil, err
	}
	c.prepareToolDefinitions(&result, true)

	return &result, nil
}

// CallTool calls a tool on the MCP server. Failed calls are retried with
// exponential backoff up to MCPClientConfig.MaxRetries times (mirrors
// TypeScript mcp-client.ts callToolWithRetry / DEFAULT_MAX_TOOL_CALL_RETRIES).
func (c *MCPClient) CallTool(ctx context.Context, name string, arguments map[string]interface{}) (*CallToolResult, error) {
	if !c.initialized {
		return nil, errClosedClient()
	}

	return c.callToolWithRetry(ctx, func() (*CallToolResult, error) {
		params := CallToolParams{
			Name:      name,
			Arguments: arguments,
		}

		var result CallToolResult
		if err := c.call(ctx, "tools/call", params, &result); err != nil {
			return nil, err
		}
		if err := validateCallToolResult(&result); err != nil {
			// TS CallToolResultSchema.parse: in requestOnce (legacy era)
			// "Failed to parse server response"; in the modern-era
			// multi-round-trip loop the ZodError is caught by request() and
			// wrapped as "Failed to process server response".
			message := "Failed to parse server response"
			if c.protocolEra == "modern" {
				message = "Failed to process server response"
			}
			return nil, &MCPClientError{Message: message, Cause: err}
		}

		return &result, nil
	})
}

// mcpToolCallRetryConfig is TS retryWithExponentialBackoff for tools/call:
// 2s initial delay, factor 2 and no cap (the 6th retry waits 64s; tools-05).
func mcpToolCallRetryConfig(maxRetries int) retry.Config {
	return retry.Config{
		MaxRetries:   maxRetries,
		InitialDelay: 2 * time.Second,
		MaxDelay:     0, // no cap
		Multiplier:   2.0,
		ShouldRetry:  isRetryableMCPToolCallError,
	}
}

// callToolWithRetry mirrors TypeScript's MCPClient.callToolWithRetry: with
// MaxRetries==0 (the default) it just executes once; otherwise it retries
// transient failures with exponential backoff.
func (c *MCPClient) callToolWithRetry(ctx context.Context, execute func() (*CallToolResult, error)) (*CallToolResult, error) {
	if c.config.MaxRetries <= 0 {
		return execute()
	}

	var result *CallToolResult
	cfg := mcpToolCallRetryConfig(c.config.MaxRetries)

	err := retry.Do(ctx, cfg, func(ctx context.Context) error {
		r, err := execute()
		if err != nil {
			return err
		}
		result = r
		return nil
	})
	if err != nil {
		var retryErr *providererrors.RetryError
		if errors.As(err, &retryErr) {
			// TS createRetryError: MCPClientError with the last error as cause.
			return nil, &MCPClientError{Message: retryErr.Message, Cause: retryErr.LastError}
		}
		return nil, err
	}
	return result, nil
}

// isRetryableMCPToolCallError mirrors TypeScript's isRetryableMCPToolCallError
// in mcp-client.ts: HTTP status 408/409/429/>=500 is retryable; a JSON-RPC
// application error (non-zero MCPClientError.Code) is never retryable;
// otherwise fall back to transport-level connection error detection (the Go
// analogue of TS's DEFAULT_RETRY_ERROR_CODES string codes).
func isRetryableMCPToolCallError(err error) bool {
	if err == nil {
		return false
	}
	var mcpErr *MCPClientError
	if errors.As(err, &mcpErr) {
		if mcpErr.StatusCode != 0 {
			return mcpErr.StatusCode == 408 || mcpErr.StatusCode == 409 || mcpErr.StatusCode == 429 || mcpErr.StatusCode >= 500
		}
		if mcpErr.Code != 0 {
			return false
		}
	}
	return isRetryableMCPTransportError(err)
}

// isRetryableMCPTransportError detects connection-level failures equivalent
// to TS DEFAULT_RETRY_ERROR_CODES: ConnectionRefused, ConnectionClosed,
// FailedToOpenSocket, ECONNRESET, ECONNREFUSED, ETIMEDOUT, EPIPE.
func isRetryableMCPTransportError(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{"connection refused", "connection reset", "broken pipe", "connection closed", "i/o timeout"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// ListResources lists the first page of resources from the MCP server. Use
// ListResourcesWithCursor to follow NextCursor.
func (c *MCPClient) ListResources(ctx context.Context) ([]MCPResource, error) {
	result, err := c.ListResourcesWithCursor(ctx, "")
	if err != nil {
		return nil, err
	}
	return result.Resources, nil
}

// ListResourcesWithCursor lists one page of resources, honoring an explicit
// pagination cursor (empty requests the first page), and returns the full
// result including NextCursor (TS listResources({ params: { cursor } })).
func (c *MCPClient) ListResourcesWithCursor(ctx context.Context, cursor string) (*ListResourcesResult, error) {
	if !c.initialized {
		return nil, errClosedClient()
	}

	var params interface{}
	if cursor != "" {
		params = ListResourcesParams{Cursor: cursor}
	}
	var result ListResourcesResult

	if err := c.call(ctx, "resources/list", params, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// ReadResource reads a resource from the MCP server
func (c *MCPClient) ReadResource(ctx context.Context, uri string) (*ReadResourceResult, error) {
	if !c.initialized {
		return nil, errClosedClient()
	}

	params := ReadResourceParams{
		URI: uri,
	}

	var result ReadResourceResult
	if err := c.call(ctx, "resources/read", params, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// ListResourceTemplates lists resource templates from the MCP server via
// `resources/templates/list`, matching TS
// MCPClient.listResourceTemplates (mcp-client.ts).
func (c *MCPClient) ListResourceTemplates(ctx context.Context) (*ListResourceTemplatesResult, error) {
	if !c.initialized {
		return nil, errClosedClient()
	}

	var result ListResourceTemplatesResult
	if err := c.call(ctx, "resources/templates/list", nil, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// ListPrompts lists the first page of prompts from the MCP server. Use
// ListPromptsWithCursor to follow NextCursor.
func (c *MCPClient) ListPrompts(ctx context.Context) ([]MCPPrompt, error) {
	result, err := c.ListPromptsWithCursor(ctx, "")
	if err != nil {
		return nil, err
	}
	return result.Prompts, nil
}

// ListPromptsWithCursor lists one page of prompts, honoring an explicit
// pagination cursor (empty requests the first page), and returns the full
// result including NextCursor (TS listPrompts({ params }); the experimental_
// name is a deprecated alias since 1afa510dcd).
func (c *MCPClient) ListPromptsWithCursor(ctx context.Context, cursor string) (*ListPromptsResult, error) {
	if !c.initialized {
		return nil, errClosedClient()
	}

	var params interface{}
	if cursor != "" {
		params = ListPromptsParams{Cursor: cursor}
	}
	var result ListPromptsResult

	if err := c.call(ctx, "prompts/list", params, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// GetPrompt gets a prompt from the MCP server
func (c *MCPClient) GetPrompt(ctx context.Context, name string, arguments map[string]interface{}) (*GetPromptResult, error) {
	if !c.initialized {
		return nil, errClosedClient()
	}

	params := GetPromptParams{
		Name:      name,
		Arguments: arguments,
	}

	var result GetPromptResult
	if err := c.call(ctx, "prompts/get", params, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// Complete requests argument autocompletion suggestions from the server for
// a prompt or resource template reference (hash 68a739a). It errors if the
// server did not advertise the completions capability.
func (c *MCPClient) Complete(ctx context.Context, params CompleteRequestParams) (*CompleteResult, error) {
	if !c.initialized {
		return nil, errClosedClient()
	}
	var result CompleteResult
	if err := c.call(ctx, "completion/complete", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// OnElicitationRequest registers handler for server->client
// `elicitation/create` requests (interactive user-input requests), matching
// TS MCPClient.onElicitationRequest (mcp-client.ts). Registering a new
// handler replaces any previously registered one. When no handler is
// registered, an incoming elicitation/create request is answered with a
// "Method not found" (-32601) error, matching TS. The handler takes a
// context.Context, following the rest of pkg/mcp's callback signatures (e.g.
// MCPToolConfig.Execute); it runs on its own goroutine (not the transport's
// receive loop), so it may safely make further calls on the client.
func (c *MCPClient) OnElicitationRequest(handler func(context.Context, ElicitationRequest) (ElicitResult, error)) {
	c.elicitationMu.Lock()
	c.elicitationHandler = handler
	c.elicitationMu.Unlock()
}

// ServerInfo returns information about the connected server
func (c *MCPClient) ServerInfo() ServerInfo {
	return c.serverInfo
}

// ServerCapabilities returns the capabilities of the connected server
func (c *MCPClient) ServerCapabilities() ServerCapabilities {
	return c.serverCapability
}

// ServerInstructions returns the server-provided instructions from the
// initialize response, if the server supplied them.
func (c *MCPClient) ServerInstructions() string {
	return c.serverInstructions
}

// errClosedClient is TS request()'s error for a client that is not connected
// (TS isClosed starts true and is cleared by init).
func errClosedClient() *MCPClientError {
	return NewMCPClientError(0, "Attempted to send a request from a closed client", nil)
}

// call makes a JSON-RPC call and waits for the response. A modern-era
// tools/call, prompts/get or resources/read goes through the multi-round-trip
// loop (TS request(), c3af430640).
func (c *MCPClient) call(ctx context.Context, method string, params interface{}, result interface{}) error {
	if c.protocolEra == "modern" && (method == "tools/call" || method == "prompts/get" || method == "resources/read") {
		return c.callWithInputRequired(ctx, method, params, result)
	}
	return c.callOnce(ctx, method, params, result, callOnceOptions{})
}

// callOnceOptions adjusts one JSON-RPC round trip.
type callOnceOptions struct {
	// allowInputRequired lets an `input_required` result through (TS
	// requestOnce allowInputRequired).
	allowInputRequired bool
	// timeoutSet replaces the request timeout with timeout (0: none); the
	// multi-round-trip loop bounds each round itself.
	timeoutSet bool
	timeout    time.Duration
}

// callOnce is one JSON-RPC request/response (TS requestOnce).
func (c *MCPClient) callOnce(ctx context.Context, method string, params interface{}, result interface{}, opts callOnceOptions) error {
	select {
	case <-c.ctx.Done():
		return errClosedClient()
	case <-c.connLost:
		return errClosedClient()
	default:
	}
	if err := c.assertCapability(method); err != nil {
		return err
	}
	// TS signal.throwIfAborted(): an already aborted request rejects with
	// the abort reason itself (tools-01).
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	id := c.idGen.Next()
	preparedParams, err := c.prepareRequestParams(method, params)
	if err != nil {
		return err
	}
	msg, err := CreateRequest(id, method, preparedParams)
	if err != nil {
		return err
	}
	headers, err := c.toolCallHeaders(method, params)
	if err != nil {
		return err
	}

	// Create response channel
	responseCh := make(chan *MCPMessage, 1)
	c.pendingMu.Lock()
	c.pending[id] = responseCh
	c.pendingMu.Unlock()

	// Ensure cleanup
	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
	}()

	// The timeout starts before the request is sent and also aborts the send
	// (TS arms its timer and passes the timeout signal to transport.send), so
	// a server that holds the POST open cannot outlast it.
	timeout := time.Duration(c.config.RequestTimeoutMS) * time.Millisecond
	if ro, ok := requestOptionsFrom(ctx); ok {
		if t := ro.effectiveTimeout(); t > 0 {
			timeout = t
		}
	}
	if opts.timeoutSet {
		timeout = opts.timeout
	}
	sendCtx := ctx
	if timeout > 0 {
		var cancelSend context.CancelFunc
		sendCtx, cancelSend = context.WithTimeoutCause(ctx, timeout, errRequestTimeout)
		defer cancelSend()
	}
	timedOut := func() bool {
		return timeout > 0 && ctx.Err() == nil && errors.Is(context.Cause(sendCtx), errRequestTimeout)
	}

	// Send request, attaching x-mcp-header-derived headers for a modern-era
	// tools/call when the transport supports per-request headers (hash
	// 0c60a40).
	if err := c.sendMessage(sendCtx, msg, headers); err != nil {
		if timedOut() {
			return newRequestTimeoutError(method, timeout)
		}
		// TS onAbort rejects a request aborted mid-flight with "Request was
		// aborted" before the send rejection arrives (tools-01).
		if ctx.Err() != nil {
			return &MCPClientError{Message: "Request was aborted", Cause: context.Cause(ctx)}
		}
		// TS sendPromise.catch(rejectAndCleanup(error)) passes the
		// transport's error through: an MCPClientError (HTTP 4xx/5xx) or
		// UnauthorizedError unwrapped, a transport error not wrapped twice.
		var mcpErr *MCPClientError
		if errors.As(err, &mcpErr) {
			return mcpErr
		}
		var unauthorized *UnauthorizedError
		if errors.As(err, &unauthorized) {
			return unauthorized
		}
		var transportErr *TransportError
		if errors.As(err, &transportErr) {
			return err
		}
		return NewTransportError("failed to send request", err)
	}

	select {
	case response := <-responseCh:
		if response == nil {
			return NewMCPClientError(0, "Connection closed", nil)
		}

		// Check for error
		if response.Error != nil {
			return GetError(response)
		}

		if err := c.validateModernResult(method, response.Result); err != nil {
			if !opts.allowInputRequired || !isInputRequiredResult(response.Result) {
				return err
			}
			if raw, ok := result.(*json.RawMessage); ok {
				*raw = append(json.RawMessage(nil), response.Result...)
			}
			return nil
		}
		if raw, ok := result.(*json.RawMessage); ok && opts.allowInputRequired {
			// The multi-round-trip loop validates the final result itself.
			*raw = append(json.RawMessage(nil), response.Result...)
			return nil
		}
		if err := validateMCPResultShape(method, response.Result); err != nil {
			return err
		}

		// Parse result
		if result != nil && response.Result != nil {
			if err := unmarshalPlainJSON(response.Result, result); err != nil {
				return &MCPClientError{Message: "Failed to parse server response", Cause: err}
			}
		}

		return nil

	case <-sendCtx.Done():
		if timedOut() {
			return newRequestTimeoutError(method, timeout)
		}
		// TS: "Request was aborted" with the abort reason as cause.
		return &MCPClientError{Message: "Request was aborted", Cause: context.Cause(ctx)}

	case <-c.connLost:
		return NewMCPClientError(0, "Connection closed", nil)

	case <-c.ctx.Done():
		// TS close() runs onClose, which rejects every pending request
		// with "Connection closed".
		return NewMCPClientError(0, "Connection closed", nil)
	}
}

// assertCapability rejects a request for a feature the server did not
// advertise, with the TS error text (mcp-client.ts assertCapability).
func (c *MCPClient) assertCapability(method string) error {
	var missing string
	// TS requestOnce checks the closed client first, then the capability
	// (tools-06), so completions and events are checked here too.
	switch method {
	case "completion/complete":
		if c.serverCapability.Completions == nil {
			missing = "completions"
		}
	case "events/list", "events/subscribe", "events/unsubscribe":
		// SEP-3415: events support is declared under
		// capabilities.extensions; the legacy top-level key is the fallback
		// (TS `== null` covers an absent and a null extension entry).
		if c.serverCapability.Events == nil &&
			c.serverCapability.Extensions[MCPEventsExtensionName] == nil {
			missing = "events"
		}
	case "tools/list", "tools/call":
		if c.serverCapability.Tools == nil {
			missing = "tools"
		}
	case "resources/list", "resources/read", "resources/templates/list":
		if c.serverCapability.Resources == nil {
			missing = "resources"
		}
	case "prompts/list", "prompts/get":
		if c.serverCapability.Prompts == nil {
			missing = "prompts"
		}
	}
	if missing != "" {
		return NewMCPClientError(0, "Server does not support "+missing, nil)
	}
	return nil
}

// notify sends a JSON-RPC notification (no response expected)
func (c *MCPClient) notify(ctx context.Context, method string, params interface{}) error {
	msg, err := CreateNotification(method, params)
	if err != nil {
		return err
	}

	return c.transport.Send(ctx, msg)
}

// runReceiveLoop starts the receive goroutine: a fault of the caller's code
// that the loop's own Call does not cover (a runtime.Goexit in
// Transport.Receive or OnError, which a recover cannot see) is reported through
// OnError, and the connection is treated as lost, so no call waits for a
// response the dead loop would have delivered (round 118).
func (c *MCPClient) runReceiveLoop() {
	guard.Go("MCP receive loop", c.receiveLoop, func(f *guard.Fault) {
		if f == nil || c.loopEndReported.Load() {
			return
		}
		// the lost connection first: OnError is the caller's code, and a
		// runtime.Goexit in it would skip whatever follows, leaving every
		// waiting call on a dead loop (round 119)
		if c.ctx.Err() == nil {
			c.connLostOnce.Do(func() { close(c.connLost) })
		}
		c.reportError(NewMCPClientError(0, f.Error(), nil))
	})
}

// receiveLoop continuously receives messages from the transport
func (c *MCPClient) receiveLoop() {
	for {
		select {
		case <-c.ctx.Done():
			return
		default:
		}

		// the caller's Transport.Receive: a panic is the error the loop reports
		// (round 117), so the connection is treated as lost instead of the
		// process ending; a Goexit ends the loop and reaches the done of runReceiveLoop
		var msg *MCPMessage
		var err error
		fault := guard.Call("MCP transport Receive", func() { msg, err = c.transport.Receive(c.ctx) })
		if fault != nil || err != nil {
			// Connection closed or error
			if c.config.EnableLogging {
				if fault != nil {
					fmt.Printf("MCP receive error: %s\n", inboundLogText([]byte(fault.Error())))
				} else {
					fmt.Printf("MCP receive error: %s\n", inboundLogText([]byte(err.Error())))
				}
			}
			// The connection is lost first: OnError is the caller's code, and
			// one that blocks must not stall the calls waiting for a response.
			if c.ctx.Err() == nil {
				c.connLostOnce.Do(func() { close(c.connLost) })
			}
			// TS transport.onerror -> client onError (-> onUncaughtError): a
			// Receive failure that is not the transport closing is reported
			// once, through the guarded OnError path. A panic is reported with
			// its fault text. The loop's end is already reported: a Goexit
			// inside OnError must not report a second time (runReceiveLoop).
			c.loopEndReported.Store(true)
			if fault == nil && c.ctx.Err() == nil && !isTransportClosedError(err) {
				c.reportError(err)
			}
			if fault != nil {
				c.reportError(NewMCPClientError(0, fault.Error(), nil))
			}
			return
		}

		// Handle message
		if msg.Method == "" && msg.ID == nil && (msg.Result != nil || msg.Error != nil) {
			// TS onResponse: a response without a message ID is a protocol
			// error reported through onError; it cannot match a request.
			raw, _ := jsonstr.Marshal(msg)
			c.reportError(NewMCPClientError(0, "Protocol error: Received a response without a message ID: "+string(raw), nil))
			continue
		}
		if IsResponse(msg) {
			// Response to a request
			c.pendingMu.RLock()
			ch, ok := c.pending[pendingKey(msg.ID)]
			c.pendingMu.RUnlock()

			if ok {
				select {
				case ch <- msg:
				default:
					// Channel full or closed
				}
			} else if c.ctx.Err() == nil {
				// TS onResponse: a response for an id with no waiting request.
				raw, _ := jsonstr.Marshal(msg)
				c.reportError(NewMCPClientError(0, "Protocol error: Received a response for an unknown message ID: "+string(raw), nil))
			}
		} else if IsNotification(msg) {
			// Handle notification (server -> client)
			c.handleNotification(msg)
		} else if IsRequest(msg) {
			// Handle request (server -> client) on its own goroutine, matching
			// TS's non-awaited `this.onRequestMessage(message)` dispatch
			// (mcp-client.ts transport.onmessage). handleRequest can call a
			// registered OnElicitationRequest handler, which may itself issue
			// further client calls (e.g. list/read) whose responses are only
			// delivered by this very receive loop; running it inline here
			// would deadlock any such nested call against its own response.
			rc := &requestCall{c: c, msg: msg}
			guard.Go("MCP server request handler", rc.run, rc.fault)
		}
	}
}

// isTransportClosedError reports whether a Receive error only says the
// transport is closed (end of stream or a closed or cancelled connection), as
// opposed to a failure TS would deliver through onerror.
func isTransportClosedError(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, os.ErrClosed) || errors.Is(err, context.Canceled)
}

// reportError hands a non-fatal error to MCPClientConfig.OnError (TS onError).
// sendReply sends a reply to a server request and reports a send failure to
// OnError (TS onRequestMessage's outer catch: this.onError(error)). It
// reports whether the send succeeded.
func (c *MCPClient) sendReply(response *MCPMessage) bool {
	if err := c.transport.Send(c.ctx, response); err != nil {
		c.reportError(err)
		return false
	}
	return true
}

func (c *MCPClient) reportError(err error) {
	if c.config.OnError != nil {
		// A panicking callback must not kill the receive goroutine (the
		// process with it): the error is already being reported, drop it.
		_ = guard.Call("OnError", func() { c.config.OnError(err) })
	}
}

// callElicitationHandler runs the caller's handler; a panic becomes an error
// so the server's request is still answered (TS: a throw is answered with
// -32603).
func callElicitationHandler(handler func(context.Context, ElicitationRequest) (ElicitResult, error), ctx context.Context, request ElicitationRequest) (result ElicitResult, err error) {
	if f := guard.Call("elicitation handler", func() { result, err = handler(ctx, request) }); f != nil {
		return ElicitResult{}, errors.New(f.Error())
	}
	return result, err
}

// pendingKey converts a response ID decoded from JSON into the uint64 key
// IDGenerator uses for c.pending. encoding/json decodes numbers into
// interface{} as float64 and ParseMessage as int64; neither equals a uint64
// map key, so without this conversion responses never reach their caller.
func pendingKey(id interface{}) interface{} {
	switch v := id.(type) {
	case float64:
		return uint64(v)
	case int64:
		return uint64(v)
	case int:
		return uint64(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return uint64(n)
		}
	case string:
		// TS onResponse looks the handler up by Number(response.id), so a
		// numeric string id ("1", " 1 ", "1e0") answers request 1.
		if f, ok := providerutils.JSNumber(v); ok && f >= 0 && f == math.Trunc(f) && f < 1<<63 {
			return uint64(f)
		}
	case bool:
		// Number(true) is 1 and Number(false) is 0.
		if v {
			return uint64(1)
		}
		return uint64(0)
	}
	return id
}

// handleNotification handles notifications from the server
func (c *MCPClient) handleNotification(msg *MCPMessage) {
	// TS transport.onmessage: a message with a method and no id is not
	// supported and is reported through onError (the notification itself is
	// otherwise ignored).
	c.reportError(NewMCPClientError(0, "Unsupported message type", nil))
	if c.config.EnableLogging {
		fmt.Printf("MCP notification: %s\n", msg.Method)
	}
}

// handleRequest handles requests from the server. Matches TS
// DefaultMCPClient.onRequestMessage (mcp-client.ts): `ping` is answered
// directly; `elicitation/create` is dispatched to a registered
// OnElicitationRequest handler (validating params before, and the result
// after, the handler call); every other method is rejected with "Method not
// found".
// handleRequest is the entry of the goroutine that answers one server request.
// Whatever a caller hook below does (Transport.Send, the elicitation handler,
// OnError, a MarshalJSON of the handler's result) is reported through OnError,
// not the end of the process: a panic (round 117) and a runtime.Goexit (round
// 118, which no recover sees). A request not yet answered when the fault hits
// is answered with an error, as a handler error is, so the server does not
// wait for it.
func (c *MCPClient) handleRequest(msg *MCPMessage) {
	rc := &requestCall{c: c, msg: msg}
	if f := guard.Call("MCP server request handler", rc.run); f != nil {
		rc.fault(f)
	}
}

// requestCall is one server request being answered: the receive loop starts
// it with guard.Go (run is the body, fault the done); handleRequest is the
// synchronous form on the calling goroutine.
type requestCall struct {
	c       *MCPClient
	msg     *MCPMessage
	replied atomic.Bool
}

func (rc *requestCall) reply(r *MCPMessage) bool {
	rc.replied.Store(true)
	return rc.c.sendReply(r)
}

func (rc *requestCall) run() { rc.c.handleRequestReplying(rc.msg, rc.reply) }

// fault is the done of the request goroutine: the server's answer first
// (OnError is the caller's code, and a runtime.Goexit in it would skip the
// reply the server waits for: round 119), then OnError.
func (rc *requestCall) fault(f *guard.Fault) {
	if f == nil {
		return
	}
	if !rc.replied.Load() && rc.msg.ID != nil {
		rc.reply(CreateErrorResponse(rc.msg.ID, ErrorCodeInternalError, f.Error(), nil))
	}
	rc.c.reportError(NewMCPClientError(0, f.Error(), nil))
}

func (c *MCPClient) handleRequestReplying(msg *MCPMessage, reply func(*MCPMessage) bool) {
	if msg.Method == "ping" {
		response, err := CreateResponse(msg.ID, map[string]interface{}{})
		if err != nil {
			response = CreateErrorResponse(msg.ID, ErrorCodeInternalError, err.Error(), nil)
		}
		reply(response)
		return
	}

	if msg.Method != "elicitation/create" {
		response := CreateErrorResponse(msg.ID, ErrorCodeMethodNotFound, fmt.Sprintf("Unsupported request method: %s", msg.Method), nil)
		reply(response)
		return
	}

	c.handleElicitationRequest(msg, reply)
}

// handleElicitationRequest dispatches a server->client `elicitation/create`
// request to the registered OnElicitationRequest handler, matching TS
// DefaultMCPClient.onRequestMessage's `elicitation/create` branch
// (mcp-client.ts): no handler registered -> -32601; invalid params -> -32602;
// handler error or an invalid ElicitResult (Action not one of
// accept/decline/cancel) -> -32603, and the error is also reported via
// MCPClientConfig.OnError, matching TS's this.onError(error).
func (c *MCPClient) handleElicitationRequest(msg *MCPMessage, reply func(*MCPMessage) bool) {
	c.elicitationMu.RLock()
	handler := c.elicitationHandler
	c.elicitationMu.RUnlock()

	if handler == nil {
		response := CreateErrorResponse(msg.ID, ErrorCodeMethodNotFound, "No elicitation handler registered on client", nil)
		reply(response)
		return
	}

	request, invalid, issues := parseElicitationRequestParams(msg.Params)
	if invalid != "" {
		response := CreateErrorResponse(msg.ID, ErrorCodeInvalidParams, "Invalid elicitation request: "+invalid, issues)
		reply(response)
		return
	}

	result, err := callElicitationHandler(handler, c.ctx, request)
	if err == nil {
		// TS ElicitResultSchema.parse: the ZodError message.
		encoded, encErr := json.Marshal(result)
		if encErr != nil {
			err = encErr
		} else if message, _ := zodIssues(elicitResultSchema, encoded); message != "" {
			err = errors.New(message)
		}
	}
	if err != nil {
		// Matches TS: `error instanceof Error ? error.message : 'Failed to
		// handle elicitation request'` — Go errors always carry a message,
		// so the actual error text is always sent (never the generic
		// fallback, which TS only reaches for a non-Error throw).
		response := CreateErrorResponse(msg.ID, ErrorCodeInternalError, err.Error(), nil)
		// TS: a failed send rejects inside the catch, so the outer catch
		// reports the send error instead of the handler error.
		if reply(response) {
			c.reportError(err)
		}
		return
	}

	response, respErr := CreateResponse(msg.ID, result)
	if respErr != nil {
		response = CreateErrorResponse(msg.ID, ErrorCodeInternalError, respErr.Error(), nil)
	}
	reply(response)
}

// elicitationRequestIssues is TS ElicitationRequestSchema.safeParse({method,
// params}) for elicitation/create: params is a loose object with an
// optional object _meta, a string message and a requestedSchema that may be
// anything but must be present (z.unknown() is non-optional in a zod 4
// object). It returns the zod issues in zod's key order, nil when valid.
func elicitationRequestIssues(params interface{}, present bool) []interface{} {
	// zod 4 names a non-finite number by its value ("received Infinity").
	jsType := zodlite.JSType
	issue := func(expected string, v interface{}, present bool, path ...string) interface{} {
		o := jsonorder.New()
		o.Set("expected", expected)
		o.Set("code", "invalid_type")
		p := make([]interface{}, len(path))
		for i, s := range path {
			p[i] = s
		}
		o.Set("path", p)
		o.Set("message", "Invalid input: expected "+expected+", received "+jsType(v, present))
		return o
	}
	obj, ok := params.(map[string]interface{})
	if !ok {
		return []interface{}{issue("object", params, present, "params")}
	}
	var issues []interface{}
	if meta, has := obj["_meta"]; has {
		if _, isObj := meta.(map[string]interface{}); !isObj {
			issues = append(issues, issue("object", meta, true, "params", "_meta"))
		}
	}
	message, has := obj["message"]
	if _, isString := message.(string); !isString {
		issues = append(issues, issue("string", message, has, "params", "message"))
	}
	if _, has := obj["requestedSchema"]; !has {
		o := jsonorder.New()
		o.Set("code", "invalid_type")
		o.Set("expected", "nonoptional")
		o.Set("path", []interface{}{"params", "requestedSchema"})
		o.Set("message", "Invalid input: expected nonoptional, received undefined")
		issues = append(issues, o)
	}
	return issues
}

// zodErrorMessage is zod's ZodError.message: JSON.stringify(issues, null, 2).
func zodErrorMessage(issues []interface{}) string {
	var b bytes.Buffer
	raw := []byte(jsonorder.Stringify(issues))
	if json.Indent(&b, raw, "", "  ") != nil {
		return string(raw)
	}
	return b.String()
}

// elicitResultSchema is TS ElicitResultSchema (loose).
var elicitResultSchema = zodlite.Object(
	zodlite.F("_meta", zodlite.Optional(zodlite.Object())),
	zodlite.F("resultType", zodlite.Optional(zodlite.String)),
	zodlite.F("action", zodlite.Union(zodlite.Literal("accept"), zodlite.Literal("decline"), zodlite.Literal("cancel"))),
	zodlite.F("content", zodlite.Optional(zodlite.RecordOf(zodlite.Unknown))),
)

// zodIssues returns zod's error.message (the issue list as
// JSON.stringify(issues, null, 2)) and the issues for value, or "" when it
// matches schema.
func zodIssues(schema zodlite.Node, value []byte) (string, interface{}) {
	// The value is the caller's own result object (TS ElicitResultSchema.parse
	// on it, no JSON parse): a `__proto__` key is an ordinary property.
	message := zodlite.ValidationMessagePlain(schema, string(value))
	if message == "" {
		return "", nil
	}
	text := zodlite.IssueText(message)
	var issues interface{}
	_ = json.Unmarshal([]byte(text), &issues)
	return text, issues
}

// parseElicitationRequestParams validates and extracts an ElicitationRequest
// from raw JSON-RPC params, matching TS's
// `ElicitationRequestSchema.safeParse({method, params})`: params must be a
// JSON object with a string "message" field, a present "requestedSchema"
// (any value) and, when present, an object "_meta" (null fails). Every other
// key goes to Extra (a loose object). A failure returns zod's
// error message and issues (tools-07).
func parseElicitationRequestParams(raw json.RawMessage) (ElicitationRequest, string, interface{}) {
	var params interface{}
	present := len(raw) > 0
	// TS validates the parsed message object: the transport has applied the
	// prototype check where TS secure-parses, and an input request inside an
	// application/json result (response.json()) keeps a __proto__ key.
	if present && jsonexact.UnmarshalPlain(raw, &params) != nil {
		return ElicitationRequest{}, "params must be JSON", nil
	}
	if issues := elicitationRequestIssues(params, present); issues != nil {
		var data interface{}
		_ = json.Unmarshal([]byte(jsonorder.Stringify(issues)), &data)
		return ElicitationRequest{}, zodErrorMessage(issues), data
	}
	fields, _ := params.(map[string]interface{})
	request := ElicitationRequest{RequestedSchema: fields["requestedSchema"]}
	request.Message, _ = fields["message"].(string)
	request.Meta, _ = fields["_meta"].(map[string]interface{})
	for k, v := range fields {
		if k == "message" || k == "requestedSchema" || k == "_meta" {
			continue
		}
		if request.Extra == nil {
			request.Extra = map[string]interface{}{}
		}
		request.Extra[k] = v
	}
	return request, "", nil
}

// unsupportedProtocolVersionError is TS applyInitializeResult's error.
func unsupportedProtocolVersionError(version string) error {
	return NewMCPClientError(0, "Server's protocol version is not supported: "+version, nil)
}

func isSupportedProtocolVersion(version string) bool {
	for _, supported := range SupportedProtocolVersions {
		if version == supported {
			return true
		}
	}
	return false
}

// prepareRequestParams injects the modern-era `_meta` protocol/capabilities/
// client-info fields into params, matching TS's request() preparedRequest
// (mcp-client.ts, hash e6a9927). Legacy-era requests and `initialize` itself
// are left unchanged.
func (c *MCPClient) prepareRequestParams(method string, params interface{}) (interface{}, error) {
	if c.protocolEra != "modern" || method == "initialize" {
		return params, nil
	}

	// TS {...request.params, _meta: {...request.params?._meta, pv, caps,
	// info}}: the original keys keep their order, _meta follows them (or
	// keeps its place), and the three _meta keys follow the caller's ones
	// (tools-04).
	paramObj := jsonorder.New()
	if params != nil {
		data, err := jsonstr.Marshal(params)
		if err != nil {
			return nil, err
		}
		if len(data) > 0 && string(data) != "null" {
			parsed, ok := jsonorder.Parse(data)
			obj, isObj := parsed.(*jsonorder.Object)
			if !ok || !isObj {
				// params did not marshal to a JSON object (e.g. a bare
				// array/string); there is nowhere to attach _meta, so send
				// it unmodified rather than losing the original params.
				return params, nil
			}
			paramObj = obj
		}
	}

	existing, _ := paramObj.Get("_meta")
	meta, _ := existing.(*jsonorder.Object)
	if meta == nil {
		meta = jsonorder.New()
	}
	meta.Set("io.modelcontextprotocol/protocolVersion", c.protocolVersion)
	meta.Set("io.modelcontextprotocol/clientCapabilities", c.config.Capabilities)
	meta.Set("io.modelcontextprotocol/clientInfo", c.clientInfo)
	paramObj.Set("_meta", meta)
	return paramObj, nil
}

// validateModernResult enforces the modern-era result invariant: every
// result must carry a `resultType`, and `input_required` is rejected outside
// the multi-round-trip loop (tools/call, prompts/get, resources/read in the
// modern era). Matches TS's generic response handler (mcp-client.ts, hash
// e6a9927, c3af430640).
func (c *MCPClient) validateModernResult(method string, rawResult json.RawMessage) error {
	if string(bytes.TrimSpace(rawResult)) == "null" {
		// TS reads response.result.resultType inside the parse try: a null
		// result throws a TypeError there.
		return &MCPClientError{Message: "Failed to parse server response", Cause: errors.New("Cannot read properties of null (reading 'resultType')")} //nolint:staticcheck // matches the TS TypeError text
	}
	var probe struct {
		ResultType json.RawMessage `json:"resultType"`
	}
	if len(rawResult) > 0 {
		// TS reads response.result.resultType on the parsed object (no
		// prototype check here; an application/json body keeps __proto__).
		_ = jsonexact.UnmarshalPlain(rawResult, &probe)
	}
	// TS checks `input_required` in every era, the missing resultType
	// (`resultType == null`) only in the modern one. A resultType that is
	// present but not a string is left to the result schema ("Failed to
	// parse server response").
	if len(probe.ResultType) == 0 || string(probe.ResultType) == "null" {
		if c.protocolEra != "modern" {
			return nil
		}
		return NewMCPClientError(0, "Modern MCP result is missing resultType", nil)
	}
	var resultType string
	if json.Unmarshal(probe.ResultType, &resultType) == nil && resultType == "input_required" {
		return NewMCPClientError(0, fmt.Sprintf("Input-required results are not supported for %s on protocol %s", method, c.protocolVersion), nil)
	}
	return nil
}

func isInputRequiredResult(raw json.RawMessage) bool {
	var probe struct {
		ResultType *string `json:"resultType"`
	}
	return jsonexact.UnmarshalPlain(raw, &probe) == nil && probe.ResultType != nil && *probe.ResultType == "input_required"
}

// sendMessage sends msg via the transport, attaching headers through
// HeaderedSendTransport when the transport supports it and headers is
// non-empty (hash 0c60a40).
func (c *MCPClient) sendMessage(ctx context.Context, msg *MCPMessage, headers map[string]string) error {
	if len(headers) > 0 {
		if headered, ok := c.transport.(HeaderedSendTransport); ok {
			return headered.SendWithHeaders(ctx, msg, headers)
		}
	}
	return c.transport.Send(ctx, msg)
}

func intSliceContains(values []int, want int) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
