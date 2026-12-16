package mcp

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"testing"
)

// TS: packages/mcp/src/tool/oauth-discovery-runtime.test.ts :: OAuth discovery on $name > %s endpoints > preserves an explicitly configured origin
func TestTSOAuthRuntimePreservesExplicitlyConfiguredOrigin(t *testing.T) {
	// The TS rows run on five JS runtimes (Node.js, Bun, Deno, Workers, edge);
	// Go has one runtime, so the three operations (registration, code
	// exchange, refresh) are the rows. TS native fetch is Go's
	// http.DefaultTransport: it is swapped for an in-memory recorder, a client
	// without a Transport is passed, and the configured (trusted) origin must
	// be requested through it once, where an untrusted origin would be dialed
	// through the DNS-pinning transport instead. This test does not run in
	// parallel because it swaps the process-wide default.
	const issuer = "https://auth.example.com"
	metadata := &OAuthAuthorizationServerMetadata{
		Issuer: issuer, AuthorizationEndpoint: issuer + "/authorize", TokenEndpoint: issuer + "/token",
		RegistrationEndpoint: issuer + "/register", CodeChallengeMethodsSupported: []string{"S256"},
	}
	const body = `{"client_id":"example-client","redirect_uris":["https://app.example.com/callback"],"access_token":"example-token","token_type":"Bearer"}`
	for _, op := range []string{"registration", "code exchange", "refresh"} {
		t.Run(op, func(t *testing.T) {
			var mu sync.Mutex
			var seen []string
			orig := http.DefaultTransport
			http.DefaultTransport = oauthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				mu.Lock()
				seen = append(seen, req.Method+" "+req.URL.String())
				mu.Unlock()
				return jsonResponse(200, body), nil
			})
			t.Cleanup(func() { http.DefaultTransport = orig })
			client := &http.Client{}
			ctx := context.Background()
			var err error
			switch op {
			case "registration":
				_, err = RegisterOAuthClientWithOptions(ctx, issuer, RegisterOAuthClientOptions{
					Metadata: metadata, HTTPClient: client, TrustedOrigin: issuer,
					ClientMetadata: OAuthClientMetadata{RedirectURIs: []string{"https://app.example.com/callback"}},
				})
			case "code exchange":
				_, err = ExchangeOAuthAuthorization(ctx, issuer, ExchangeOAuthAuthorizationParams{
					Metadata: metadata, ClientInformation: OAuthClientInformation{ClientID: "example-client"},
					AuthorizationCode: "unused", CodeVerifier: "unused", RedirectURI: "https://app.example.com/callback",
					HTTPClient: client, TrustedOrigin: issuer,
				})
			default:
				_, err = RefreshOAuthAuthorization(ctx, issuer, RefreshOAuthAuthorizationParams{
					Metadata: metadata, ClientInformation: OAuthClientInformation{ClientID: "example-client"},
					RefreshToken: "unused", HTTPClient: client, TrustedOrigin: issuer,
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(seen) != 1 {
				t.Fatalf("requests through the default transport = %v, want exactly 1", seen)
			}
			if u, _ := url.Parse(seen[0][5:]); u == nil || u.Host != "auth.example.com" {
				t.Errorf("request = %s", seen[0])
			}
		})
	}
}
