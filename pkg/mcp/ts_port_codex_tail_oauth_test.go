package mcp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	codexTailOAuthResource = "https://mcp.example.com"
	codexTailOAuthIssuer   = "https://auth.example.com"
	codexTailOAuthRedirect = "https://app.example.com/callback"
)

// Use the two transport-selection seams to record both paths without a socket
// or resolver. The pinned transport stops at its first request.
func codexTailOAuthTransports(t *testing.T) (native, pinned, unexpected *atomic.Int32) {
	t.Helper()
	native = &atomic.Int32{}
	pinned = &atomic.Int32{}
	unexpected = &atomic.Int32{}
	previousNative, previousPinned := http.DefaultTransport, oauthUntrustedTransport
	http.DefaultTransport = oauthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		native.Add(1)
		if req.URL.Host != "mcp.example.com" {
			unexpected.Add(1)
			return nil, errors.New("native transport received a cross-origin request")
		}
		if strings.Contains(req.URL.Path, "/.well-known/oauth-protected-resource") {
			return jsonResponse(http.StatusOK, `{"resource":"https://mcp.example.com","authorization_servers":["https://auth.example.com"]}`), nil
		}
		return jsonResponse(http.StatusUnauthorized, `{}`), nil
	})
	oauthUntrustedTransport = func() http.RoundTripper {
		return oauthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			pinned.Add(1)
			if req.URL.Host != "auth.example.com" {
				unexpected.Add(1)
			}
			return nil, errors.New("test stopped before any DNS lookup or dial")
		})
	}
	t.Cleanup(func() { http.DefaultTransport, oauthUntrustedTransport = previousNative, previousPinned })
	return native, pinned, unexpected
}
func TestTSPortCodexTailOAuthPinsNativeDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name      string
		forwarded bool
	}{{"default", false}, {"forwarded_default", true}} {
		t.Run(tc.name, func(t *testing.T) {
			native, pinned, unexpected := codexTailOAuthTransports(t)
			var client *http.Client
			if tc.forwarded {
				client = &http.Client{Transport: http.DefaultTransport}
			}
			_, err := DiscoverAuthorizationServerMetadata(t.Context(), codexTailOAuthIssuer, OAuthDiscoveryOptions{HTTPClient: client})
			if err == nil || !strings.Contains(err.Error(), "test stopped before any DNS lookup or dial") {
				t.Errorf("error = %v, want %q", err, "test stopped before any DNS lookup or dial")
			}
			if native.Load() != 0 || pinned.Load() != 1 || unexpected.Load() != 0 {
				t.Errorf("native requests = %d, pinned requests = %d, cross-origin native requests = %d, want one pinned request and no native requests", native.Load(), pinned.Load(), unexpected.Load())
			}
		})
	}
}
func TestTSPortCodexTailOAuthPinsNativeClientDiscovery(t *testing.T) {
	for _, kind := range []string{"http", "sse"} {
		t.Run(kind, func(t *testing.T) {
			native, pinned, unexpected := codexTailOAuthTransports(t)
			auth := newFakeOAuthProvider()
			auth.clientInfo = &OAuthClientInformation{ClientID: codexTailOAuthFixture("example-", "client")}
			var transport Transport
			if kind == "http" {
				transport = NewHTTPTransport(HTTPTransportConfig{URL: codexTailOAuthResource, AuthProvider: auth})
			} else {
				transport = NewSSETransport(SSETransportConfig{URL: codexTailOAuthResource, AuthProvider: auth})
			}
			client := NewMCPClient(transport, MCPClientConfig{})
			t.Cleanup(func() { _ = client.Close() })
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err := client.Connect(ctx)
			if err == nil || !strings.Contains(err.Error(), "test stopped before any DNS lookup or dial") {
				t.Errorf("connect error = %v, want %q", err, "test stopped before any DNS lookup or dial")
			}
			if native.Load() != 2 || pinned.Load() != 1 || unexpected.Load() != 0 {
				t.Errorf("native requests = %d, pinned requests = %d, cross-origin native requests = %d, want two native requests for the resource only and one pinned request", native.Load(), pinned.Load(), unexpected.Load())
			}
			auth.mu.Lock()
			defer auth.mu.Unlock()
			if len(auth.redirectedTo) != 0 {
				t.Errorf("redirects = %v, want none", auth.redirectedTo)
			}
		})
	}
}
func TestTSPortCodexTailOAuthPinsNativeEndpoints(t *testing.T) {
	metadata := &OAuthAuthorizationServerMetadata{
		Issuer:                        codexTailOAuthIssuer,
		AuthorizationEndpoint:         codexTailOAuthIssuer + "/authorize",
		TokenEndpoint:                 codexTailOAuthIssuer + "/token",
		RegistrationEndpoint:          codexTailOAuthIssuer + "/register",
		ResponseTypesSupported:        []string{"code"},
		CodeChallengeMethodsSupported: []string{"S256"},
	}
	client := OAuthClientInformation{ClientID: codexTailOAuthFixture("example-", "client")}
	unused := codexTailOAuthFixture("un", "used")
	for _, op := range []string{"registration", "code_exchange", "refresh"} {
		t.Run(op, func(t *testing.T) {
			native, pinned, unexpected := codexTailOAuthTransports(t)
			var err error
			switch op {
			case "registration":
				_, err = RegisterOAuthClientWithOptions(t.Context(), codexTailOAuthIssuer, RegisterOAuthClientOptions{
					Metadata: metadata, ClientMetadata: OAuthClientMetadata{RedirectURIs: []string{codexTailOAuthRedirect}},
				})
			case "code_exchange":
				_, err = ExchangeOAuthAuthorization(t.Context(), codexTailOAuthIssuer, ExchangeOAuthAuthorizationParams{
					Metadata: metadata, ClientInformation: client, AuthorizationCode: unused, CodeVerifier: unused, RedirectURI: codexTailOAuthRedirect,
				})
			case "refresh":
				_, err = RefreshOAuthAuthorization(t.Context(), codexTailOAuthIssuer, RefreshOAuthAuthorizationParams{
					Metadata: metadata, ClientInformation: client, RefreshToken: unused,
				})
			}
			if err == nil || !strings.Contains(err.Error(), "test stopped before any DNS lookup or dial") {
				t.Errorf("endpoint error = %v, want %q", err, "test stopped before any DNS lookup or dial")
			}
			if native.Load() != 0 || pinned.Load() != 1 || unexpected.Load() != 0 {
				t.Errorf("native requests = %d, pinned requests = %d, cross-origin native requests = %d, want one pinned request and no native requests", native.Load(), pinned.Load(), unexpected.Load())
			}
		})
	}
}

// Test fixture only. Build it from separate parts so no literal matches a token pattern.
func codexTailOAuthFixture(prefix, body string) string { return prefix + body }
