package mcp

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

// Go twins of TS packages/mcp/src/tool/oauth-discovery-runtime.test.ts, the
// cases about an untrusted OAuth host. TS refuses it with "requires a custom
// fetch with connect-time DNS validation" before the runtime's native fetch
// runs. Go has one runtime and always dials an untrusted hop through the
// DNS-pinned transport (known-differences.mdx: "Go always dials untrusted MCP
// OAuth discovery, token and registration hops through the DNS-pinned
// transport"), so the twin assertion is the same property: the native default
// transport (TS: the stubbed global fetch) is never used for the untrusted
// host, and a host that resolves to a private address is never connected to.

const (
	naportsResource = "https://mcp.example.com"
	naportsIssuer   = "https://auth.example.com"
)

// naportsOAuthEnv replaces the process-wide http.DefaultTransport (the TS
// stubbed global fetch) and the pinned transport used for untrusted hops.
// The default transport serves the resource origin in memory and records
// every host it is asked for. The pinned transport resolves the issuer to a
// private address and refuses (and counts) any dial. Tests that use it do
// not run in parallel.
type naportsOAuthEnv struct {
	mu          sync.Mutex
	nativeHosts []string
	nativeURLs  []string
	lookups     atomic.Int32
	dials       atomic.Int32
}

func newNaportsOAuthEnv(t *testing.T, issuerAnswer string) *naportsOAuthEnv {
	t.Helper()
	e := &naportsOAuthEnv{}
	pinned := fileutil.NewSafeTransport(fileutil.SafeDialOptions{
		Resolver: resolverFunc(func(_ context.Context, host string) ([]net.IPAddr, error) {
			e.lookups.Add(1)
			if host != "auth.example.com" {
				return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
			}
			return []net.IPAddr{{IP: net.ParseIP(issuerAnswer)}}, nil
		}),
		Dialer: &net.Dialer{Timeout: time.Second, Control: func(string, string, syscall.RawConn) error {
			e.dials.Add(1)
			return errors.New("test: pinned dial refused")
		}},
	})
	oldPinned := oauthUntrustedTransport
	oauthUntrustedTransport = func() http.RoundTripper { return pinned }
	oldDefault := http.DefaultTransport
	http.DefaultTransport = oauthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		e.mu.Lock()
		e.nativeHosts = append(e.nativeHosts, req.URL.Host)
		e.nativeURLs = append(e.nativeURLs, req.URL.String())
		e.mu.Unlock()
		if req.URL.Host == "mcp.example.com" && strings.Contains(req.URL.Path, "/.well-known/oauth-protected-resource") {
			return jsonResponse(200, `{"resource":"`+naportsResource+`","authorization_servers":["`+naportsIssuer+`"]}`), nil
		}
		return &http.Response{StatusCode: 401, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	t.Cleanup(func() {
		oauthUntrustedTransport = oldPinned
		http.DefaultTransport = oldDefault
	})
	return e
}

func (e *naportsOAuthEnv) nativeCalls() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.nativeURLs...)
}

// requireUntrustedHostRefusedBeforeNativeTransport is the shared assertion:
// the error is the pinned dialer's refusal of the private address, the native
// default transport saw nothing for the untrusted host, and nothing was dialed.
func (e *naportsOAuthEnv) requireUntrustedHostRefused(t *testing.T, err error, label string) {
	t.Helper()
	requireOAuthDisallowedAddress(t, err)
	for _, u := range e.nativeCalls() {
		if strings.Contains(u, "auth.example.com") {
			t.Errorf("%s: the native default transport was used for the untrusted host: %s", label, u)
		}
	}
	if e.dials.Load() != 0 {
		t.Errorf("%s: %d dials reached the connect step", label, e.dials.Load())
	}
	if e.lookups.Load() == 0 {
		t.Errorf("%s: the untrusted host was not checked at connect time", label)
	}
}

// TS: packages/mcp/src/tool/oauth-discovery-runtime.test.ts :: OAuth discovery on $name > %s endpoints > blocks the untrusted endpoint before native fetch
func TestTSPortNaportsOAuthUntrustedEndpointBlockedBeforeNativeTransport(t *testing.T) {
	metadata := &OAuthAuthorizationServerMetadata{
		Issuer: naportsIssuer, AuthorizationEndpoint: naportsIssuer + "/authorize", TokenEndpoint: naportsIssuer + "/token",
		RegistrationEndpoint: naportsIssuer + "/register", ResponseTypesSupported: []string{"code"}, CodeChallengeMethodsSupported: []string{"S256"},
	}
	for _, op := range []string{"registration", "code exchange", "refresh"} {
		t.Run(op, func(t *testing.T) {
			env := newNaportsOAuthEnv(t, "10.0.0.5")
			ctx := context.Background()
			var err error
			switch op {
			case "registration":
				_, err = RegisterOAuthClientWithOptions(ctx, naportsIssuer, RegisterOAuthClientOptions{
					Metadata:       metadata,
					ClientMetadata: OAuthClientMetadata{RedirectURIs: []string{"https://app.example.com/callback"}},
				})
			case "code exchange":
				_, err = ExchangeOAuthAuthorization(ctx, naportsIssuer, ExchangeOAuthAuthorizationParams{
					Metadata: metadata, ClientInformation: OAuthClientInformation{ClientID: "example-client"},
					AuthorizationCode: "unused", CodeVerifier: "unused", RedirectURI: "https://app.example.com/callback",
				})
			default:
				_, err = RefreshOAuthAuthorization(ctx, naportsIssuer, RefreshOAuthAuthorizationParams{
					Metadata: metadata, ClientInformation: OAuthClientInformation{ClientID: "example-client"}, RefreshToken: "unused",
				})
			}
			env.requireUntrustedHostRefused(t, err, op)
			if n := len(env.nativeCalls()); n != 0 {
				t.Errorf("native default transport calls = %v, want none", env.nativeCalls())
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth-discovery-runtime.test.ts :: OAuth discovery on $name > blocks an untrusted discovery host before native fetch (forwarded global: %s)
func TestTSPortNaportsOAuthUntrustedDiscoveryHostBlockedBeforeNativeTransport(t *testing.T) {
	// "forwarded global" is the caller handing the runtime's own fetch to the
	// call: in Go, an http.Client whose Transport is http.DefaultTransport.
	clients := map[string]func() *http.Client{
		"false": func() *http.Client { return nil },
		"true":  func() *http.Client { return &http.Client{Transport: http.DefaultTransport} },
	}
	for name, mk := range clients {
		t.Run("forwarded global "+name, func(t *testing.T) {
			env := newNaportsOAuthEnv(t, "10.0.0.5")
			_, err := DiscoverAuthorizationServerMetadata(context.Background(), naportsIssuer, OAuthDiscoveryOptions{HTTPClient: mk()})
			env.requireUntrustedHostRefused(t, err, name)
			if n := len(env.nativeCalls()); n != 0 {
				t.Errorf("native default transport calls = %v, want none", env.nativeCalls())
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth-discovery-runtime.test.ts :: OAuth discovery on $name > preserves the native default distinction through the %s transport
func TestTSPortNaportsOAuthNativeDefaultDistinctionThroughTransports(t *testing.T) {
	for _, kind := range []string{"http", "sse"} {
		t.Run(kind, func(t *testing.T) {
			env := newNaportsOAuthEnv(t, "10.0.0.5")
			provider := newFakeOAuthProvider()
			server := &authServerSSEClient{want: "Bearer never"}
			var transport Transport
			var reported []error
			var mu sync.Mutex
			onError := func(err error) {
				mu.Lock()
				reported = append(reported, err)
				mu.Unlock()
			}
			if kind == "http" {
				transport = NewHTTPTransport(HTTPTransportConfig{URL: naportsResource, SSEClient: server, AuthProvider: provider, OnError: onError})
			} else {
				transport = NewSSETransport(SSETransportConfig{URL: naportsResource, SSEClient: server, AuthProvider: provider, OnError: onError})
			}
			client, err := CreateMCPClient(MCPClientConfig{ClientName: "test", ClientVersion: "1.0.0"}, transport)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			connectErr := client.Connect(ctx)
			_ = client.Close()
			env.requireUntrustedHostRefused(t, connectErr, kind)
			// Every request that reached the native transport is for the
			// resource origin (TS: fetchMock.calls.every(origin === resource)).
			for _, u := range env.nativeCalls() {
				if !strings.HasPrefix(u, naportsResource) {
					t.Errorf("native default transport request outside the resource origin: %s", u)
				}
			}
			provider.mu.Lock()
			redirected := append([]string(nil), provider.redirectedTo...)
			provider.mu.Unlock()
			if len(redirected) != 0 {
				t.Errorf("RedirectToAuthorization was called: %v", redirected)
			}
		})
	}
}
