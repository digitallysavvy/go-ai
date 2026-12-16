package mcp

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tsBatchWatchdog bounds every wait of the ports in this file.
const tsBatchWatchdog = 10 * time.Second

func tsBatchRecv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(tsBatchWatchdog):
		t.Fatalf("watchdog: %s did not happen within %v", what, tsBatchWatchdog)
		var zero T
		return zero
	}
}

// TS: packages/mcp/src/tool/json-rpc-message.test.ts :: validateJSONRPCMessage > does not export JSON-RPC schemas
func TestTSValidateJSONRPCMessageDoesNotExportSchemas(t *testing.T) {
	// Go idiom: `'X' in mcp` is the package's exported top-level names,
	// read from the package's own (non-test) source files.
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	exported := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name.IsExported() {
					exported[d.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						exported[s.Name.Name] = s.Name.IsExported()
					case *ast.ValueSpec:
						for _, n := range s.Names {
							if n.IsExported() {
								exported[n.Name] = true
							}
						}
					}
				}
			}
		}
	}
	if !exported["ValidateJSONRPCMessage"] {
		t.Fatal("sanity: ValidateJSONRPCMessage is not among the exported names read")
	}
	for _, name := range []string{"JSONRPCMessageSchema", "JSONRPCRequestSchema", "JSONRPCResponseSchema"} {
		if exported[name] {
			t.Errorf("%s is exported", name)
		}
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should not retry tool calls by default
func TestTSMCPClientDoesNotRetryToolCallsByDefault(t *testing.T) {
	attempts := 0
	_, tools := tsTools(t, tsRetryTransport("transient-http", &attempts), MCPClientConfig{})
	_, err := tools["retry-tool"].Execute(t.Context(), map[string]interface{}{"value": "test"}, types.ToolExecutionOptions{ToolCallID: "1"})
	var e *MCPClientError
	if !errors.As(err, &e) {
		t.Fatalf("err = %T %v, want *MCPClientError", err, err)
	}
	if attempts != 1 {
		t.Fatalf("tool call attempts = %d, want 1", attempts)
	}
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > should throw if transport is missing required methods
func TestTSMCPClientRejectsInvalidTransport(t *testing.T) {
	// Go idiom: a Transport missing methods does not compile; the nearest Go
	// input a caller can pass is a nil Transport, which must fail Connect
	// with an error rather than a panic.
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = nil
				t.Fatalf("Connect panicked: %v", r)
			}
		}()
		c := NewMCPClient(nil, MCPClientConfig{})
		err = c.Connect(t.Context())
		if cerr := c.Close(); cerr != nil {
			t.Errorf("Close after the failed Connect = %v, want nil", cerr)
		}
	}()
	var e *MCPClientError
	if !errors.As(err, &e) || !strings.Contains(e.Message, "Unsupported or invalid transport configuration") {
		t.Fatalf("Connect err = %v, want the TS invalid-transport MCPClientError", err)
	}
}

// tsGetterOnlyProtocolVersionTransport is TS GetterOnlyProtocolVersionTransport:
// the negotiated version is readable only through a getter and written only
// through SetProtocolVersion.
type tsGetterOnlyProtocolVersionTransport struct {
	*tsMockTransport
	mu                sync.Mutex
	negotiatedVersion string
}

func (g *tsGetterOnlyProtocolVersionTransport) SetProtocolVersion(v string) {
	g.mu.Lock()
	g.negotiatedVersion = v
	g.mu.Unlock()
}

func (g *tsGetterOnlyProtocolVersionTransport) ProtocolVersion() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.negotiatedVersion
}

// TS: packages/mcp/src/tool/mcp-client.test.ts :: MCPClient > protocol version negotiation > should support transports with getter-only protocolVersion and setProtocolVersion
func TestTSMCPClientSupportsGetterOnlyProtocolVersionTransport(t *testing.T) {
	inner := newTSMockTransport()
	inner.initializeResult = map[string]interface{}{
		"protocolVersion": "2025-06-18",
		"serverInfo":      map[string]interface{}{"name": "mock-mcp-server", "version": "1.0.0"},
		"capabilities":    map[string]interface{}{"tools": map[string]interface{}{}},
	}
	tr := &tsGetterOnlyProtocolVersionTransport{tsMockTransport: inner}
	tsConnect(t, tr, MCPClientConfig{})
	if got := tr.ProtocolVersion(); got != "2025-06-18" {
		t.Fatalf("protocolVersion = %q, want 2025-06-18", got)
	}
}

// TS: packages/mcp/src/tool/mcp-input-required.test.ts :: paces state-only retries and stops after ten rounds
func TestTSInputRequiredPacesStateOnlyRetriesAndStopsAfterTenRounds(t *testing.T) {
	// TS vi.useFakeTimers is the synctest bubble's fake clock: time.Sleep
	// advances it, no real time passes.
	synctest.Test(t, func(t *testing.T) {
		c, tr := r85toolsSetup(t, `{"resultType":"input_required","requestState":""}`)
		errCh := make(chan error, 1)
		go func() {
			_, err := c.CallTool(context.Background(), "deploy", nil)
			errCh <- err
		}()
		time.Sleep(249 * time.Millisecond)
		synctest.Wait()
		if n := len(tr.recorded()); n != 1 {
			t.Fatalf("requests after 249 ms = %d, want 1", n)
		}
		time.Sleep(2251 * time.Millisecond)
		synctest.Wait()
		var err error
		select {
		case err = <-errCh:
		default:
			t.Fatal("the call had not rejected after 2500 ms")
		}
		if err == nil || !strings.Contains(err.Error(), "10 rounds") {
			t.Fatalf("err = %v, want the 10 rounds rejection", err)
		}
		reqs := tr.recorded()
		if len(reqs) != 11 {
			t.Fatalf("requests = %d, want 11", len(reqs))
		}
		want := r85toolsParams(t, reqs[0])
		want["requestState"] = ""
		if got := r85toolsParams(t, reqs[1]); !reflect.DeepEqual(got, want) {
			t.Fatalf("retry params = %v, want %v", got, want)
		}
	})
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should handle invalid JSON-RPC messages
func TestTSSSETransportHandlesInvalidJSONRPCMessages(t *testing.T) {
	errs := newTSErrors()
	_, _, w := tsSSEConnect(t, SSETransportConfig{OnError: errs.report})
	_, _ = w.Write([]byte("event: message\ndata: {\"foo\":\"bar\"}\n\n"))
	err := tsBatchRecv(t, errs.ch, "the OnError report")
	var e *MCPClientError
	if !errors.As(err, &e) {
		t.Fatalf("reported = %T %v, want *MCPClientError", err, err)
	}
	if !strings.Contains(e.Error(), "Failed to parse message") {
		t.Fatalf("message = %q, want it to contain Failed to parse message", e.Error())
	}
}

// TS: packages/mcp/src/tool/mcp-sse-transport.test.ts :: SseMCPTransport > should abort a hanging POST with the request signal
func TestTSSSETransportAbortsHangingPOSTWithRequestContext(t *testing.T) {
	// Go idiom: the request signal is the Send context; its cancel cause is
	// the abort reason, returned as is (TS rejects.toBe(abortReason)).
	pr, pw := io.Pipe()
	defer pw.Close() //nolint:errcheck
	postStarted := make(chan struct{})
	var startOnce sync.Once
	var postAborted atomic.Bool
	f := &tsFetch{fn: func(req *http.Request, c tsFetchCall) (*http.Response, error) {
		if c.Method != http.MethodPost {
			go func() { _, _ = io.WriteString(pw, "event: endpoint\ndata: http://localhost:3000/messages\n\n") }()
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: pr}, nil
		}
		startOnce.Do(func() { close(postStarted) })
		select {
		case <-req.Context().Done():
			postAborted.Store(true)
			return nil, req.Context().Err()
		case <-time.After(tsBatchWatchdog):
			return nil, errors.New("watchdog: the POST was never aborted")
		}
	}}
	tr := NewSSETransport(SSETransportConfig{URL: "http://localhost:3000/sse", HTTPClient: f.client()})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck

	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	abortReason := errors.New("stop POST")
	msg, _ := CreateRequest("1", "test", map[string]interface{}{})
	sendDone := make(chan error, 1)
	go func() { sendDone <- tr.Send(ctx, msg) }()
	tsBatchRecv(t, postStarted, "the POST")
	cancel(abortReason)
	if err := tsBatchRecv(t, sendDone, "Send returning"); err != abortReason { //nolint:errorlint // TS rejects.toBe: the reason itself
		t.Fatalf("Send err = %v, want the abort reason itself", err)
	}
	if !postAborted.Load() {
		t.Fatal("the POST was not aborted")
	}
}

// TS: packages/mcp/src/tool/oauth-credential-invalidation.test.ts :: OAuth credential invalidation > snapshots the attempted tokens even when the provider mutates its token object
func TestTSOAuthInvalidationSnapshotsAttemptedTokens(t *testing.T) {
	// Go idiom: the provider's token object is the *OAuthTokens its Tokens
	// returns; the token endpoint mutates it in place (TS Object.assign).
	tokens := tsInvOldTokens()
	store := tsInvStore(&tokens)
	p := tsInvProviderFor(store)
	attempts := 0
	client := tsInvClient(t, func(url.Values) *http.Response {
		attempts++
		if attempts == 1 {
			store.mu.Lock()
			tokens = tsInvNewTokens()
			store.mu.Unlock()
			return tsInvInvalidGrant()
		}
		return jsonResponse(200, `{"access_token":"new-access","refresh_token":"new-refresh","token_type":"Bearer"}`)
	})
	res, err := Auth(t.Context(), p, AuthOptions{ServerURL: tsInvServerURL, HTTPClient: client})
	if err != nil || res != AuthResultAuthorized {
		t.Fatalf("Auth = %v, %v; want AUTHORIZED", res, err)
	}
	p.mu.Lock()
	invalidated, unconditional := append([]OAuthTokens(nil), p.invalidateForTokens...), append([]OAuthCredentialInvalidationScope(nil), p.invalidateCalls...)
	p.mu.Unlock()
	if len(invalidated) != 1 || len(unconditional) != 0 {
		t.Fatalf("invalidations = %#v, unconditional = %v; want exactly one, with the attempted tokens", invalidated, unconditional)
	}
	if invalidated[0].AccessToken != "old-access" || invalidated[0].RefreshToken != "old-refresh" || invalidated[0].TokenType != "Bearer" {
		t.Fatalf("invalidated tokens = %#v, want the old generation", invalidated[0])
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.tokens == nil || store.tokens.AccessToken != "new-access" || store.tokens.RefreshToken != "new-refresh" || store.tokens.TokenType != "Bearer" {
		t.Fatalf("stored tokens = %#v, want the new generation", store.tokens)
	}
}

// TS: packages/mcp/src/tool/oauth-credential-invalidation.test.ts :: OAuth credential invalidation > includes the stored generation when invalidating tokens without an authorization server pin
func TestTSOAuthInvalidationIncludesStoredGenerationWithoutAuthorizationServerPin(t *testing.T) {
	// The TS tokens carry no issuer/authorization_server/token_endpoint and
	// the provider has no authorizationServerInformation.
	store := tsInvStore(&OAuthTokens{AccessToken: "old-access", RefreshToken: "old-refresh", TokenType: "Bearer"})
	p := &concurrentInvalidationOAuthProvider{store: store, clientInfo: &OAuthClientInformation{ClientID: "shared-client"}}
	calls := 0
	client := tsInvClient(t, func(url.Values) *http.Response {
		calls++
		return jsonResponse(200, `{"access_token":"new-access","refresh_token":"new-refresh","token_type":"Bearer"}`)
	})
	res, err := Auth(t.Context(), p, AuthOptions{ServerURL: tsInvServerURL, HTTPClient: client})
	if err != nil || res != AuthResultRedirect {
		t.Fatalf("Auth = %v, %v; want REDIRECT", res, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.invalidateForTokens) != 1 || len(p.invalidateCalls) != 0 {
		t.Fatalf("invalidations = %#v, unconditional = %v; want exactly one with the stored generation", p.invalidateForTokens, p.invalidateCalls)
	}
	if got := p.invalidateForTokens[0]; got.AccessToken != "old-access" || got.RefreshToken != "old-refresh" || got.TokenType != "Bearer" {
		t.Fatalf("invalidated tokens = %#v, want the stored generation", got)
	}
	if calls != 0 {
		t.Fatalf("token endpoint calls = %d, want none", calls)
	}
	if store.tokens != nil {
		t.Fatalf("stored tokens = %#v, want none", store.tokens)
	}
}
