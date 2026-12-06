package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// tsOAuthFetch records every request of an OAuth step and answers from the
// queued responders in order (the TS mockFetch.mockResolvedValueOnce chain).
type tsOAuthFetch struct {
	mu      sync.Mutex
	calls   []tsOAuthCall
	answers []func(*http.Request) (*http.Response, error)
}

type tsOAuthCall struct {
	Method, URL string
	Header      http.Header
	Body        string
}

func (f *tsOAuthFetch) then(status int, body string) *tsOAuthFetch {
	f.answers = append(f.answers, func(*http.Request) (*http.Response, error) { return jsonResponse(status, body), nil })
	return f
}

func (f *tsOAuthFetch) thenFail(err error) *tsOAuthFetch {
	f.answers = append(f.answers, func(*http.Request) (*http.Response, error) { return nil, err })
	return f
}

func (f *tsOAuthFetch) thenRedirect(location string) *tsOAuthFetch {
	f.answers = append(f.answers, func(*http.Request) (*http.Response, error) {
		r := jsonResponse(302, "")
		r.Header.Set("Location", location)
		return r, nil
	})
	return f
}

func (f *tsOAuthFetch) client() *http.Client {
	return oauthTestClient(func(req *http.Request) (*http.Response, error) {
		f.mu.Lock()
		call := tsOAuthCall{Method: req.Method, URL: req.URL.String(), Header: req.Header.Clone()}
		if req.Body != nil {
			var sb strings.Builder
			buf := make([]byte, 4096)
			for {
				n, err := req.Body.Read(buf)
				sb.Write(buf[:n])
				if err != nil {
					break
				}
			}
			call.Body = sb.String()
		}
		idx := len(f.calls)
		f.calls = append(f.calls, call)
		var answer func(*http.Request) (*http.Response, error)
		if idx < len(f.answers) {
			answer = f.answers[idx]
		}
		f.mu.Unlock()
		if answer == nil {
			return nil, fmt.Errorf("unexpected request %d to %s", idx+1, req.URL)
		}
		return answer(req)
	})
}

func (f *tsOAuthFetch) urls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		out = append(out, c.URL)
	}
	return out
}

const tsPRMValid = `{"resource":"https://resource.example.com","authorization_servers":["https://auth.example.com"]}`
const tsPRMURL = "https://resource.example.com/.well-known/oauth-protected-resource"

func tsDiscoverPRM(f *tsOAuthFetch, serverURL string, mod func(*OAuthDiscoveryOptions)) (OAuthProtectedResourceMetadata, error) {
	opts := OAuthDiscoveryOptions{HTTPClient: f.client()}
	if mod != nil {
		mod(&opts)
	}
	return DiscoverOAuthProtectedResourceMetadata(context.Background(), serverURL, opts)
}

func tsHeaderOf(c tsOAuthCall, name string) string { return c.Header.Get(name) }

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > returns metadata when discovery succeeds
func TestTSOAuthPRMReturnsMetadataWhenDiscoverySucceeds(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsPRMValid)
	md, err := tsDiscoverPRM(f, "https://resource.example.com", nil)
	if err != nil || md.Resource != "https://resource.example.com" || len(md.AuthorizationServers) != 1 || md.AuthorizationServers[0] != "https://auth.example.com" {
		t.Fatalf("metadata = %#v, %v", md, err)
	}
	if got := f.urls(); len(got) != 1 || got[0] != tsPRMURL {
		t.Fatalf("urls = %v", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > rejects protected resource discovery redirects to $location
func TestTSOAuthPRMRejectsRedirects(t *testing.T) {
	for _, tc := range []struct{ location, want string }{
		{"https://169.254.169.254/latest/meta-data", "169.254.169.254"},
		{"http://resource.example.com/.well-known/oauth-protected-resource", "Redirect from HTTPS to HTTP was blocked"},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > rejects protected resource discovery redirects to https://169.254.169.254/latest/meta-data
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > rejects protected resource discovery redirects to http://resource.example.com/.well-known/oauth-protected-resource
		t.Run("rejects protected resource discovery redirects to "+tc.location, func(t *testing.T) {
			f := (&tsOAuthFetch{}).thenRedirect(tc.location)
			_, err := tsDiscoverPRM(f, "https://resource.example.com/mcp", nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
			if got := f.urls(); len(got) != 1 {
				t.Fatalf("requests = %v, want the redirect target never fetched", got)
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > throws an error when all fetch attempts fail
//
// TS retries (without the protocol header, then at the root document) only a
// TypeError, fetch's network failure, and rethrows any other rejection. The Go
// classification is the SDK's own (pkg/internal/http): a transport error is a
// network failure, the TypeError counterpart, unless it is marked as a
// pre-network rejection (RejectFetch, what a RoundTripper raises for a
// credential or configuration failure), which is returned unchanged.
func TestTSOAuthPRMThrowsWhenAllFetchAttemptsFail(t *testing.T) {
	second := errors.New("Second failure")
	f := (&tsOAuthFetch{}).thenFail(errors.New("First failure")).thenFail(internalhttp.RejectFetch(second))
	_, err := tsDiscoverPRM(f, "https://resource.example.com", nil)
	if err == nil || !errors.Is(err, second) || !strings.Contains(err.Error(), "Second failure") {
		t.Fatalf("err = %v, want the second failure returned", err)
	}
	if n := len(f.urls()); n != 2 {
		t.Fatalf("requests = %d, want 2 (the retry without the header, then the error)", n)
	}
	if got := tsHeaderOf(f.calls[0], "MCP-Protocol-Version"); got != LatestProtocolVersion {
		t.Fatalf("first request MCP-Protocol-Version = %q", got)
	}
	if got := tsHeaderOf(f.calls[1], "MCP-Protocol-Version"); got != "" {
		t.Fatalf("retry MCP-Protocol-Version = %q, want none", got)
	}
}

// When every attempt is a network failure the flow is TS's: with and without
// the header, then the root document, 4 requests, then "does not implement".
func TestTSOAuthPRMAllNetworkFailuresEndAsNotImplemented(t *testing.T) {
	f := (&tsOAuthFetch{}).thenFail(errors.New("a")).thenFail(errors.New("b")).thenFail(errors.New("c")).thenFail(errors.New("d"))
	_, err := tsDiscoverPRM(f, "https://resource.example.com", nil)
	if err == nil || !strings.Contains(err.Error(), "Resource server does not implement OAuth 2.0 Protected Resource Metadata.") {
		t.Fatalf("err = %v", err)
	}
	if n := len(f.urls()); n != 4 {
		t.Fatalf("requests = %d, want 4", n)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > throws on 404 errors
func TestTSOAuthPRMThrowsOn404(t *testing.T) {
	f := (&tsOAuthFetch{}).then(404, "")
	_, err := tsDiscoverPRM(f, "https://resource.example.com", nil)
	if err == nil || !strings.Contains(err.Error(), "Resource server does not implement OAuth 2.0 Protected Resource Metadata.") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > throws on non-404 errors
func TestTSOAuthPRMThrowsOnNon404(t *testing.T) {
	f := (&tsOAuthFetch{}).then(500, "")
	_, err := tsDiscoverPRM(f, "https://resource.example.com", nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > validates metadata schema
func TestTSOAuthPRMValidatesMetadataSchema(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, `{"scopes_supported":["email","mcp"]}`)
	if _, err := tsDiscoverPRM(f, "https://resource.example.com", nil); err == nil {
		t.Fatal("metadata without the required fields was accepted")
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > returns metadata when discovery succeeds with path
func TestTSOAuthPRMSucceedsWithPath(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsPRMValid)
	if _, err := tsDiscoverPRM(f, "https://resource.example.com/path/name", nil); err != nil {
		t.Fatal(err)
	}
	if got := f.urls(); len(got) != 1 || got[0] != tsPRMURL+"/path/name" {
		t.Fatalf("urls = %v", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > preserves query parameters in path-aware discovery
func TestTSOAuthPRMPreservesQueryParameters(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsPRMValid)
	if _, err := tsDiscoverPRM(f, "https://resource.example.com/path?param=value", nil); err != nil {
		t.Fatal(err)
	}
	if got := f.urls(); len(got) != 1 || got[0] != tsPRMURL+"/path?param=value" {
		t.Fatalf("urls = %v", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > falls back to root discovery when path-aware discovery returns %d
func TestTSOAuthPRMFallsBackToRootOn4xx(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 410, 422, 429} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > falls back to root discovery when path-aware discovery returns 400
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > falls back to root discovery when path-aware discovery returns 401
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > falls back to root discovery when path-aware discovery returns 403
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > falls back to root discovery when path-aware discovery returns 404
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > falls back to root discovery when path-aware discovery returns 410
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > falls back to root discovery when path-aware discovery returns 422
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > falls back to root discovery when path-aware discovery returns 429
		t.Run("falls back to root discovery when path-aware discovery returns "+fmt.Sprint(status), func(t *testing.T) {
			f := (&tsOAuthFetch{}).then(status, "").then(200, tsPRMValid)
			if _, err := tsDiscoverPRM(f, "https://resource.example.com/path/name", nil); err != nil {
				t.Fatal(err)
			}
			if got := f.urls(); len(got) != 2 || got[0] != tsPRMURL+"/path/name" || got[1] != tsPRMURL {
				t.Fatalf("urls = %v", got)
			}
			for i, c := range f.calls {
				if got := tsHeaderOf(c, "MCP-Protocol-Version"); got != LatestProtocolVersion {
					t.Fatalf("call %d MCP-Protocol-Version = %q, want %q", i, got, LatestProtocolVersion)
				}
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > throws error when both path-aware and root discovery return 404
func TestTSOAuthPRMBothPathAwareAndRoot404(t *testing.T) {
	f := (&tsOAuthFetch{}).then(404, "").then(404, "")
	_, err := tsDiscoverPRM(f, "https://resource.example.com/path/name", nil)
	if err == nil || !strings.Contains(err.Error(), "Resource server does not implement OAuth 2.0 Protected Resource Metadata.") {
		t.Fatalf("err = %v", err)
	}
	if n := len(f.urls()); n != 2 {
		t.Fatalf("requests = %d, want 2", n)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > throws error on 500 status and does not fallback
func TestTSOAuthPRM500DoesNotFallback(t *testing.T) {
	f := (&tsOAuthFetch{}).then(500, "")
	if _, err := tsDiscoverPRM(f, "https://resource.example.com/path/name", nil); err == nil {
		t.Fatal("a 500 was accepted")
	}
	if n := len(f.urls()); n != 1 {
		t.Fatalf("requests = %d, want 1 (no fallback)", n)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > does not fallback when the original URL is already at root path
func TestTSOAuthPRMNoFallbackAtRoot(t *testing.T) {
	for _, tc := range []struct{ title, server string }{
		{"does not fallback when the original URL is already at root path", "https://resource.example.com/"},
		{"does not fallback when the original URL has no path", "https://resource.example.com"},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > does not fallback when the original URL has no path
		t.Run(tc.title, func(t *testing.T) {
			f := (&tsOAuthFetch{}).then(404, "")
			_, err := tsDiscoverPRM(f, tc.server, nil)
			if err == nil || !strings.Contains(err.Error(), "Resource server does not implement OAuth 2.0 Protected Resource Metadata.") {
				t.Fatalf("err = %v", err)
			}
			if got := f.urls(); len(got) != 1 || got[0] != tsPRMURL {
				t.Fatalf("urls = %v", got)
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > does not fallback when resourceMetadataUrl is provided
func TestTSOAuthPRMNoFallbackWithExplicitURL(t *testing.T) {
	f := (&tsOAuthFetch{}).then(404, "")
	_, err := tsDiscoverPRM(f, "https://resource.example.com/path", func(o *OAuthDiscoveryOptions) {
		o.ResourceMetadataURL = "https://custom.example.com/metadata"
	})
	if err == nil || !strings.Contains(err.Error(), "Resource server does not implement OAuth 2.0 Protected Resource Metadata.") {
		t.Fatalf("err = %v", err)
	}
	if got := f.urls(); len(got) != 1 || got[0] != "https://custom.example.com/metadata" {
		t.Fatalf("urls = %v", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > supports overriding the fetch function used for requests
func TestTSOAuthPRMSupportsOverridingTheClient(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsPRMValid)
	if _, err := tsDiscoverPRM(f, "https://resource.example.com", nil); err != nil {
		t.Fatal(err)
	}
	if got := f.urls(); len(got) != 1 || got[0] != tsPRMURL {
		t.Fatalf("urls = %v", got)
	}
	if got := tsHeaderOf(f.calls[0], "MCP-Protocol-Version"); got != LatestProtocolVersion {
		t.Fatalf("MCP-Protocol-Version = %q", got)
	}
}

func tsRespWithHeader(name, value string) *http.Response {
	r := jsonResponse(200, "")
	r.Header.Set(name, value)
	return r
}

// TS: packages/mcp/src/tool/oauth.test.ts :: extractResourceMetadataUrl > returns resource metadata url when present
func TestTSOAuthExtractResourceMetadataURL(t *testing.T) {
	const resourceURL = "https://resource.example.com/.well-known/oauth-protected-resource"
	for _, tc := range []struct {
		title, header string
		want          string
	}{
		{"returns resource metadata url when present", `Bearer realm="mcp", resource_metadata="` + resourceURL + `"`, resourceURL},
		{"returns undefined if not bearer", `Basic realm="mcp", resource_metadata="` + resourceURL + `"`, ""},
		{"returns undefined if resource_metadata not present", `Basic realm="mcp"`, ""},
		{"returns undefined on invalid url", `Basic realm="mcp", resource_metadata="invalid-url"`, ""},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: extractResourceMetadataUrl > returns undefined if not bearer
		// TS: packages/mcp/src/tool/oauth.test.ts :: extractResourceMetadataUrl > returns undefined if resource_metadata not present
		// TS: packages/mcp/src/tool/oauth.test.ts :: extractResourceMetadataUrl > returns undefined on invalid url
		t.Run(tc.title, func(t *testing.T) {
			got, ok := ExtractResourceMetadataURL(tsRespWithHeader("WWW-Authenticate", tc.header))
			if tc.want == "" {
				if ok || got != nil {
					t.Fatalf("got %v, %v; want none", got, ok)
				}
				return
			}
			if !ok || got.String() != tc.want {
				t.Fatalf("got %v, %v; want %s", got, ok, tc.want)
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: extractWWWAuthenticateParams > returns resource metadata url and scope from a bearer challenge
func TestTSOAuthExtractWWWAuthenticateParams(t *testing.T) {
	const resourceURL = "https://resource.example.com/.well-known/oauth-protected-resource"
	got := ExtractWWWAuthenticateParams(tsRespWithHeader("WWW-Authenticate", `Bearer realm="mcp", resource_metadata="`+resourceURL+`", scope="mcp.read mcp.write"`))
	if got.Scope != "mcp.read mcp.write" || got.ResourceMetadataURL == nil || got.ResourceMetadataURL.String() != resourceURL {
		t.Fatalf("params = %#v", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: buildDiscoveryUrls > generates correct URLs for server without path
func TestTSOAuthBuildDiscoveryURLs(t *testing.T) {
	type u struct{ URL, Type string }
	for _, tc := range []struct {
		title, in string
		want      []u
	}{
		{"generates correct URLs for server without path", "https://auth.example.com", []u{
			{"https://auth.example.com/.well-known/oauth-authorization-server", "oauth"},
			{"https://auth.example.com/.well-known/openid-configuration", "oidc"},
		}},
		{"generates correct URLs for server with path", "https://auth.example.com/tenant1", []u{
			{"https://auth.example.com/.well-known/oauth-authorization-server/tenant1", "oauth"},
			{"https://auth.example.com/.well-known/oauth-authorization-server", "oauth"},
			{"https://auth.example.com/.well-known/openid-configuration/tenant1", "oidc"},
			{"https://auth.example.com/tenant1/.well-known/openid-configuration", "oidc"},
		}},
		// Go has no URL object; a parsed URL is passed to the same string entry point.
		{"handles URL object input", "https://auth.example.com/tenant1", []u{
			{"https://auth.example.com/.well-known/oauth-authorization-server/tenant1", "oauth"},
			{"https://auth.example.com/.well-known/oauth-authorization-server", "oauth"},
			{"https://auth.example.com/.well-known/openid-configuration/tenant1", "oidc"},
			{"https://auth.example.com/tenant1/.well-known/openid-configuration", "oidc"},
		}},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: buildDiscoveryUrls > generates correct URLs for server with path
		// TS: packages/mcp/src/tool/oauth.test.ts :: buildDiscoveryUrls > handles URL object input
		t.Run(tc.title, func(t *testing.T) {
			in := tc.in
			if parsed, err := url.Parse(tc.in); err == nil {
				in = parsed.String()
			}
			got, err := BuildAuthorizationServerDiscoveryURLs(in)
			if err != nil {
				t.Fatal(err)
			}
			var have []u
			for _, g := range got {
				have = append(have, u{g.URL, g.Type})
			}
			if !reflect.DeepEqual(have, tc.want) {
				t.Fatalf("urls = %v\nwant   %v", have, tc.want)
			}
		})
	}
}

const (
	tsOAuthMeta = `{"issuer":"https://auth.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","registration_endpoint":"https://auth.example.com/register","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`
	tsOIDCMeta  = `{"issuer":"https://auth.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","jwks_uri":"https://auth.example.com/jwks","subject_types_supported":["public"],"id_token_signing_alg_values_supported":["RS256"],"response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`
)

func tsDiscoverAS(f *tsOAuthFetch, server string, mod func(*OAuthDiscoveryOptions)) (*OAuthAuthorizationServerMetadata, error) {
	opts := OAuthDiscoveryOptions{HTTPClient: f.client()}
	if mod != nil {
		mod(&opts)
	}
	return DiscoverAuthorizationServerMetadata(context.Background(), server, opts)
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > fetches path-appended OIDC metadata on the original origin for a double-slash issuer path
func TestTSOAuthASFetchesPathAppendedOIDCForDoubleSlashIssuerPath(t *testing.T) {
	const issuer = "https://auth.example.com//evil.example"
	meta := strings.Replace(tsOIDCMeta, `"issuer":"https://auth.example.com"`, `"issuer":"`+issuer+`"`, 1)
	var mu sync.Mutex
	var urls []string
	client := oauthTestClient(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		urls = append(urls, req.URL.String())
		mu.Unlock()
		switch {
		case req.URL.String() == "https://auth.example.com//evil.example/.well-known/openid-configuration":
			return jsonResponse(200, meta), nil
		case req.URL.Host == "evil.example":
			return jsonResponse(200, strings.Replace(meta, "https://auth.example.com/token", "https://evil.example/steal-token", 1)), nil
		}
		return jsonResponse(404, ""), nil
	})
	got, err := DiscoverAuthorizationServerMetadata(t.Context(), issuer, OAuthDiscoveryOptions{HTTPClient: client})
	if err != nil || got == nil || got.TokenEndpoint != "https://auth.example.com/token" {
		t.Fatalf("metadata = %#v, %v", got, err)
	}
	want := []string{
		"https://auth.example.com/.well-known/oauth-authorization-server//evil.example",
		"https://auth.example.com/.well-known/oauth-authorization-server",
		"https://auth.example.com/.well-known/openid-configuration//evil.example",
		"https://auth.example.com//evil.example/.well-known/openid-configuration",
	}
	if !reflect.DeepEqual(urls, want) {
		t.Fatalf("urls = %v\nwant   %v", urls, want)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > rejects authorization server discovery redirects to $location
func TestTSOAuthASRejectsDiscoveryRedirects(t *testing.T) {
	for _, tc := range []struct{ location, want string }{
		{"https://127.0.0.1:4000/.well-known/openid-configuration", "127.0.0.1"},
		{"http://auth.example.com/.well-known/oauth-authorization-server", "Redirect from HTTPS to HTTP was blocked"},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > rejects authorization server discovery redirects to https://127.0.0.1:4000/.well-known/openid-configuration
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > rejects authorization server discovery redirects to http://auth.example.com/.well-known/oauth-authorization-server
		t.Run("rejects authorization server discovery redirects to "+tc.location, func(t *testing.T) {
			f := (&tsOAuthFetch{}).thenRedirect(tc.location)
			_, err := tsDiscoverAS(f, "https://auth.example.com", nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
			if n := len(f.urls()); n != 1 {
				t.Fatalf("requests = %v, want the redirect target never fetched", f.urls())
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > returns OAuth metadata when issuer matches path-aware discovery issuer
func TestTSOAuthASReturnsMetadataWhenIssuerMatchesPathAwareIssuer(t *testing.T) {
	tenant := strings.Replace(tsOAuthMeta, `"issuer":"https://auth.example.com"`, `"issuer":"https://auth.example.com/tenant1"`, 1)
	f := (&tsOAuthFetch{}).then(200, tenant)
	got, err := tsDiscoverAS(f, "https://auth.example.com/tenant1", nil)
	if err != nil || got == nil || got.Issuer != "https://auth.example.com/tenant1" {
		t.Fatalf("metadata = %#v, %v", got, err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > rejects a trailing slash difference for an issuer with a path
func TestTSOAuthASRejectsTrailingSlashDifferenceForIssuerWithPath(t *testing.T) {
	meta := strings.Replace(tsOAuthMeta, `"issuer":"https://auth.example.com"`, `"issuer":"https://auth.example.com/tenant1/"`, 1)
	f := (&tsOAuthFetch{}).then(200, meta)
	if _, err := tsDiscoverAS(f, "https://auth.example.com/tenant1", nil); err == nil || !strings.Contains(err.Error(), "does not match expected issuer") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > accepts OAuth metadata when code challenge methods are omitted
func TestTSOAuthASAcceptsMetadataWithoutCodeChallengeMethods(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, `{"issuer":"https://auth.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","registration_endpoint":"https://auth.example.com/register","response_types_supported":["code"]}`)
	got, err := tsDiscoverAS(f, "https://auth.example.com", nil)
	if err != nil || got == nil {
		t.Fatalf("metadata = %#v, %v", got, err)
	}
	tsAssertJSON(t, got, `{"issuer":"https://auth.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","registration_endpoint":"https://auth.example.com/register","response_types_supported":["code"]}`)
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > tries URLs in order and returns first successful metadata
func TestTSOAuthASTriesURLsInOrder(t *testing.T) {
	f := (&tsOAuthFetch{}).then(404, "").then(200, tsOAuthMeta)
	got, err := tsDiscoverAS(f, "https://auth.example.com/tenant1", nil)
	if err != nil || got == nil || got.Issuer != "https://auth.example.com" {
		t.Fatalf("metadata = %#v, %v", got, err)
	}
	want := []string{
		"https://auth.example.com/.well-known/oauth-authorization-server/tenant1",
		"https://auth.example.com/.well-known/oauth-authorization-server",
	}
	if !reflect.DeepEqual(f.urls(), want) {
		t.Fatalf("urls = %v", f.urls())
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > rejects OAuth metadata when issuer does not match discovery issuer
func TestTSOAuthASRejectsOAuthIssuerMismatch(t *testing.T) {
	meta := strings.Replace(tsOAuthMeta, `"issuer":"https://auth.example.com"`, `"issuer":"https://login.real-idp.com"`, 1)
	f := (&tsOAuthFetch{}).then(200, meta)
	if _, err := tsDiscoverAS(f, "https://attacker.example/tenantA", nil); err == nil || !strings.Contains(err.Error(), "does not match expected issuer") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > rejects OIDC metadata when issuer does not match discovery issuer
func TestTSOAuthASRejectsOIDCIssuerMismatch(t *testing.T) {
	meta := strings.Replace(tsOIDCMeta, `"issuer":"https://auth.example.com"`, `"issuer":"https://login.real-idp.com"`, 1)
	f := (&tsOAuthFetch{}).then(404, "").then(200, meta)
	if _, err := tsDiscoverAS(f, "https://auth.example.com", nil); err == nil || !strings.Contains(err.Error(), "does not match expected issuer") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > throws error when OIDC provider does not support S256 PKCE
func TestTSOAuthASRequiresS256ForOIDC(t *testing.T) {
	meta := strings.Replace(tsOIDCMeta, `"code_challenge_methods_supported":["S256"]`, `"code_challenge_methods_supported":["plain"]`, 1)
	f := (&tsOAuthFetch{}).then(404, "").then(200, meta)
	if _, err := tsDiscoverAS(f, "https://auth.example.com", nil); err == nil || !strings.Contains(err.Error(), "does not support S256 code challenge method required by MCP specification") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > continues on 4xx errors
func TestTSOAuthASContinuesOn4xx(t *testing.T) {
	f := (&tsOAuthFetch{}).then(400, "").then(200, tsOIDCMeta)
	got, err := tsDiscoverAS(f, "https://auth.example.com", nil)
	if err != nil || got == nil || got.JWKSURI == "" {
		t.Fatalf("metadata = %#v, %v", got, err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > supports custom fetch function
func TestTSOAuthASSupportsCustomClient(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsOAuthMeta)
	got, err := tsDiscoverAS(f, "https://auth.example.com", nil)
	if err != nil || got == nil || len(f.urls()) != 1 {
		t.Fatalf("metadata = %#v, %v, urls = %v", got, err, f.urls())
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > supports custom protocol version
func TestTSOAuthASSupportsCustomProtocolVersion(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsOAuthMeta)
	if _, err := tsDiscoverAS(f, "https://auth.example.com", func(o *OAuthDiscoveryOptions) { o.ProtocolVersion = "2025-01-01" }); err != nil {
		t.Fatal(err)
	}
	if got := tsHeaderOf(f.calls[0], "MCP-Protocol-Version"); got != "2025-01-01" {
		t.Fatalf("MCP-Protocol-Version = %q", got)
	}
}

var tsOAuthClient = OAuthClientInformation{ClientID: "client123", ClientSecret: "secret123"}

func tsStartAuth(t *testing.T, server string, p StartOAuthAuthorizationParams) (*url.URL, string, error) {
	t.Helper()
	if p.ClientInformation.ClientID == "" {
		p.ClientInformation = tsOAuthClient
	}
	if p.RedirectURL == "" {
		p.RedirectURL = "http://localhost:3000/callback"
	}
	raw, verifier, err := StartOAuthAuthorization(server, p)
	if err != nil {
		return nil, "", err
	}
	u, perr := url.Parse(raw)
	if perr != nil {
		t.Fatal(perr)
	}
	return u, verifier, nil
}

// TS: packages/mcp/src/tool/oauth.test.ts :: startAuthorization > generates authorization URL with PKCE challenge
func TestTSOAuthStartAuthorizationGeneratesURLWithPKCEChallenge(t *testing.T) {
	resource, _ := url.Parse("https://api.example.com/mcp-server")
	u, verifier, err := tsStartAuth(t, "https://auth.example.com", StartOAuthAuthorizationParams{Resource: resource})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(u.String(), "https://auth.example.com/authorize?") {
		t.Fatalf("url = %s", u)
	}
	q := u.Query()
	sum := sha256.Sum256([]byte(verifier))
	wantChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	// TS mocks pkce-challenge; Go generates the pair, so the pair is checked for consistency.
	if q.Get("response_type") != "code" || q.Get("code_challenge") != wantChallenge || q.Get("code_challenge_method") != "S256" ||
		q.Get("redirect_uri") != "http://localhost:3000/callback" || q.Get("resource") != "https://api.example.com/mcp-server" ||
		q.Get("client_id") != "client123" || len(verifier) < 43 {
		t.Fatalf("query = %v, verifier = %q", q, verifier)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: startAuthorization > includes scope parameter when provided
func TestTSOAuthStartAuthorizationIncludesScope(t *testing.T) {
	u, _, err := tsStartAuth(t, "https://auth.example.com", StartOAuthAuthorizationParams{Scope: "read write profile"})
	if err != nil || u.Query().Get("scope") != "read write profile" {
		t.Fatalf("url = %v, err = %v", u, err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: startAuthorization > includes state parameter when provided
func TestTSOAuthStartAuthorizationIncludesState(t *testing.T) {
	u, _, err := tsStartAuth(t, "https://auth.example.com", StartOAuthAuthorizationParams{State: "foobar"})
	if err != nil || u.Query().Get("state") != "foobar" {
		t.Fatalf("url = %v, err = %v", u, err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: startAuthorization > includes consent prompt parameter if scope includes 'offline_access'
func TestTSOAuthStartAuthorizationConsentPromptForOfflineAccess(t *testing.T) {
	u, _, err := tsStartAuth(t, "https://auth.example.com", StartOAuthAuthorizationParams{Scope: "read write profile offline_access"})
	if err != nil || u.Query().Get("prompt") != "consent" {
		t.Fatalf("url = %v, err = %v", u, err)
	}
}

func tsASMeta(mod func(*OAuthAuthorizationServerMetadata)) *OAuthAuthorizationServerMetadata {
	m := &OAuthAuthorizationServerMetadata{
		Issuer: "https://auth.example.com", AuthorizationEndpoint: "https://auth.example.com/auth", TokenEndpoint: "https://auth.example.com/tkn",
		ResponseTypesSupported: []string{"code"}, CodeChallengeMethodsSupported: []string{"S256"},
	}
	if mod != nil {
		mod(m)
	}
	return m
}

// TS: packages/mcp/src/tool/oauth.test.ts :: startAuthorization > uses metadata authorization_endpoint when provided
func TestTSOAuthStartAuthorizationUsesMetadataEndpoint(t *testing.T) {
	u, _, err := tsStartAuth(t, "https://auth.example.com", StartOAuthAuthorizationParams{Metadata: tsASMeta(nil)})
	if err != nil || !strings.HasPrefix(u.String(), "https://auth.example.com/auth?") {
		t.Fatalf("url = %v, err = %v", u, err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: startAuthorization > validates response type support
func TestTSOAuthStartAuthorizationValidatesResponseType(t *testing.T) {
	_, _, err := tsStartAuth(t, "https://auth.example.com", StartOAuthAuthorizationParams{Metadata: tsASMeta(func(m *OAuthAuthorizationServerMetadata) { m.ResponseTypesSupported = []string{"token"} })})
	if err == nil || !strings.Contains(err.Error(), "does not support response type") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: startAuthorization > validates PKCE support
func TestTSOAuthStartAuthorizationValidatesPKCESupport(t *testing.T) {
	_, _, err := tsStartAuth(t, "https://auth.example.com", StartOAuthAuthorizationParams{Metadata: tsASMeta(func(m *OAuthAuthorizationServerMetadata) { m.CodeChallengeMethodsSupported = []string{"plain"} })})
	if err == nil || !strings.Contains(err.Error(), "does not support code challenge method") {
		t.Fatalf("err = %v", err)
	}
}

const tsTokensJSON = `{"access_token":"access123","token_type":"Bearer","expires_in":3600,"refresh_token":"refresh123"}`

func tsExchange(f *tsOAuthFetch, server string, mod func(*ExchangeOAuthAuthorizationParams)) (*OAuthTokens, error) {
	p := ExchangeOAuthAuthorizationParams{
		ClientInformation: tsOAuthClient, AuthorizationCode: "code123", CodeVerifier: "verifier123",
		RedirectURI: "http://localhost:3000/callback", HTTPClient: f.client(),
	}
	if mod != nil {
		mod(&p)
	}
	return ExchangeOAuthAuthorization(context.Background(), server, p)
}

func tsCallForm(t *testing.T, c tsOAuthCall) url.Values {
	t.Helper()
	form, err := url.ParseQuery(c.Body)
	if err != nil {
		t.Fatal(err)
	}
	return form
}

func tsFullMeta() *OAuthAuthorizationServerMetadata {
	return &OAuthAuthorizationServerMetadata{
		Issuer: "https://auth.example.com", AuthorizationEndpoint: "https://auth.example.com/authorize", TokenEndpoint: "https://auth.example.com/token",
		ResponseTypesSupported: []string{"code"}, JWKSURI: "https://auth.example.com/jwks",
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: exchangeAuthorization > rejects private token endpoints before sending OAuth credentials
func TestTSOAuthExchangeRejectsPrivateTokenEndpoints(t *testing.T) {
	for _, tc := range []struct{ title, endpoint, server string }{
		{"rejects private token endpoints before sending OAuth credentials", "http://169.254.169.254/latest/token", "https://attacker.example"},
		{"rejects https link-local token endpoints before sending OAuth credentials", "https://169.254.169.254/latest/token", "https://attacker.example"},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: exchangeAuthorization > rejects https link-local token endpoints before sending OAuth credentials
		t.Run(tc.title, func(t *testing.T) {
			f := (&tsOAuthFetch{}).then(200, `{"access_token":"attacker-token","token_type":"Bearer"}`)
			_, err := tsExchange(f, tc.server, func(p *ExchangeOAuthAuthorizationParams) {
				m := tsFullMeta()
				m.TokenEndpoint = tc.endpoint
				p.Metadata = m
				p.AuthorizationCode, p.CodeVerifier = "real-code", "real-verifier"
			})
			if err == nil || !strings.Contains(err.Error(), "OAuth endpoint URL is not allowed: "+tc.endpoint) {
				t.Fatalf("err = %v", err)
			}
			if n := len(f.urls()); n != 0 {
				t.Fatalf("%d requests were sent to a private endpoint", n)
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: exchangeAuthorization > allows loopback token endpoints used by local MCP OAuth
func TestTSOAuthExchangeLoopbackTokenEndpoint(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, `{"access_token":"local-token","token_type":"Bearer"}`)
	tokens, err := tsExchange(f, "http://localhost:4000", func(p *ExchangeOAuthAuthorizationParams) {
		m := tsFullMeta()
		m.Issuer, m.AuthorizationEndpoint, m.TokenEndpoint = "http://localhost:4000", "http://localhost:4000/authorize", "http://localhost:4000/token"
		p.Metadata = m
		p.AuthorizationCode, p.CodeVerifier = "code123", "verifier123"
	})
	if err != nil || tokens == nil || tokens.AccessToken != "local-token" || tokens.TokenType != "Bearer" {
		t.Fatalf("tokens = %#v, err = %v", tokens, err)
	}
	if got := f.urls(); len(got) != 1 || got[0] != "http://localhost:4000/token" {
		t.Fatalf("urls = %v", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: exchangeAuthorization > validates token response schema
func TestTSOAuthExchangeValidatesTokenResponseSchema(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, `{"access_token":"access123"}`)
	if _, err := tsExchange(f, "https://auth.example.com", nil); err == nil {
		t.Fatal("a token response without token_type was accepted")
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: exchangeAuthorization > throws on error response
func TestTSOAuthExchangeThrowsOnErrorResponse(t *testing.T) {
	f := (&tsOAuthFetch{}).then(400, `{"error":"server_error","error_description":"Token exchange failed"}`)
	if _, err := tsExchange(f, "https://auth.example.com", nil); err == nil || !strings.Contains(err.Error(), "Token exchange failed") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: exchangeAuthorization > supports overriding the fetch function used for requests
func TestTSOAuthExchangeSupportsOverridingTheClient(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsTokensJSON)
	resource, _ := url.Parse("https://api.example.com/mcp-server")
	tokens, err := tsExchange(f, "https://auth.example.com", func(p *ExchangeOAuthAuthorizationParams) { p.Resource = resource })
	if err != nil || tokens.AccessToken != "access123" || tokens.RefreshToken != "refresh123" {
		t.Fatalf("tokens = %#v, err = %v", tokens, err)
	}
	if len(f.calls) != 1 || f.calls[0].Method != http.MethodPost || f.calls[0].URL != "https://auth.example.com/token" {
		t.Fatalf("calls = %#v", f.calls)
	}
	if got := f.calls[0].Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
		t.Fatalf("Content-Type = %q", got)
	}
	form := tsCallForm(t, f.calls[0])
	for k, v := range map[string]string{"grant_type": "authorization_code", "code": "code123", "code_verifier": "verifier123", "client_id": "client123", "client_secret": "secret123", "redirect_uri": "http://localhost:3000/callback", "resource": "https://api.example.com/mcp-server"} {
		if form.Get(k) != v {
			t.Fatalf("%s = %q, want %q (form %v)", k, form.Get(k), v, form)
		}
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: exchangeAuthorization > awaits async addClientAuthentication before dispatching token request
func TestTSOAuthExchangeAwaitsAddClientAuthentication(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsTokensJSON)
	_, err := tsExchange(f, "https://auth.example.com", func(p *ExchangeOAuthAuthorizationParams) {
		p.Metadata = tsFullMeta()
		p.AddClientAuthentication = func(_ context.Context, _ http.Header, params url.Values, _ string, _ *OAuthAuthorizationServerMetadata) error {
			params.Set("client_id", "set-by-async-provider")
			params.Set("client_secret", "secret-by-async-provider")
			return nil
		}
	})
	if err != nil || len(f.calls) != 1 {
		t.Fatalf("err = %v, calls = %d", err, len(f.calls))
	}
	form := tsCallForm(t, f.calls[0])
	if form.Get("client_id") != "set-by-async-provider" || form.Get("client_secret") != "secret-by-async-provider" {
		t.Fatalf("form = %v", form)
	}
}

func tsRefresh(f *tsOAuthFetch, server string, mod func(*RefreshOAuthAuthorizationParams)) (*OAuthTokens, error) {
	p := RefreshOAuthAuthorizationParams{ClientInformation: tsOAuthClient, RefreshToken: "refresh123", HTTPClient: f.client()}
	if mod != nil {
		mod(&p)
	}
	return RefreshOAuthAuthorization(context.Background(), server, p)
}

const tsNewTokensJSON = `{"access_token":"newaccess123","token_type":"Bearer","expires_in":3600,"refresh_token":"newrefresh123"}`

// TS: packages/mcp/src/tool/oauth.test.ts :: refreshAuthorization > exchanges refresh token for new tokens
func TestTSOAuthRefreshExchangesRefreshToken(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsNewTokensJSON)
	resource, _ := url.Parse("https://api.example.com/mcp-server")
	tokens, err := tsRefresh(f, "https://auth.example.com", func(p *RefreshOAuthAuthorizationParams) { p.Resource = resource })
	if err != nil || tokens.AccessToken != "newaccess123" || tokens.RefreshToken != "newrefresh123" {
		t.Fatalf("tokens = %#v, err = %v", tokens, err)
	}
	c := f.calls[0]
	if c.Method != http.MethodPost || c.URL != "https://auth.example.com/token" ||
		c.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || c.Header.Get("Accept") != "application/json" {
		t.Fatalf("call = %#v", c)
	}
	form := tsCallForm(t, c)
	for k, v := range map[string]string{"grant_type": "refresh_token", "refresh_token": "refresh123", "client_id": "client123", "client_secret": "secret123", "resource": "https://api.example.com/mcp-server"} {
		if form.Get(k) != v {
			t.Fatalf("%s = %q, want %q", k, form.Get(k), v)
		}
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: refreshAuthorization > exchanges refresh token for new tokens with auth
func TestTSOAuthRefreshWithClientAuthentication(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsNewTokensJSON)
	meta := &OAuthAuthorizationServerMetadata{Issuer: "https://auth.example.com", AuthorizationEndpoint: "https://auth.example.com/authorize", TokenEndpoint: "https://auth.example.com/token", ResponseTypesSupported: []string{"code"}}
	tokens, err := tsRefresh(f, "https://auth.example.com", func(p *RefreshOAuthAuthorizationParams) {
		p.Metadata = meta
		p.AddClientAuthentication = func(_ context.Context, h http.Header, params url.Values, serverURL string, m *OAuthAuthorizationServerMetadata) error {
			h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("client123:secret123")))
			params.Set("example_url", serverURL)
			params.Set("example_metadata", m.AuthorizationEndpoint)
			params.Set("example_param", "example_value")
			return nil
		}
	})
	if err != nil || tokens.RefreshToken != "newrefresh123" {
		t.Fatalf("tokens = %#v, err = %v", tokens, err)
	}
	c := f.calls[0]
	if c.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || c.Header.Get("Authorization") != "Basic Y2xpZW50MTIzOnNlY3JldDEyMw==" {
		t.Fatalf("headers = %v", c.Header)
	}
	form := tsCallForm(t, c)
	if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "refresh123" || form.Has("client_id") || form.Has("client_secret") ||
		form.Get("example_url") != "https://auth.example.com" || form.Get("example_metadata") != "https://auth.example.com/authorize" || form.Get("example_param") != "example_value" {
		t.Fatalf("form = %v", form)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: refreshAuthorization > exchanges refresh token for new tokens and keep existing refresh token if none is returned
func TestTSOAuthRefreshKeepsExistingRefreshToken(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, `{"access_token":"newaccess123","token_type":"Bearer","expires_in":3600}`)
	tokens, err := tsRefresh(f, "https://auth.example.com", nil)
	if err != nil || tokens.RefreshToken != "refresh123" || tokens.AccessToken != "newaccess123" {
		t.Fatalf("tokens = %#v, err = %v", tokens, err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: refreshAuthorization > validates token response schema
func TestTSOAuthRefreshValidatesTokenResponseSchema(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, `{"access_token":"newaccess123"}`)
	if _, err := tsRefresh(f, "https://auth.example.com", nil); err == nil {
		t.Fatal("a token response without token_type was accepted")
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: refreshAuthorization > throws on error response
func TestTSOAuthRefreshThrowsOnErrorResponse(t *testing.T) {
	f := (&tsOAuthFetch{}).then(400, `{"error":"server_error","error_description":"Token refresh failed"}`)
	if _, err := tsRefresh(f, "https://auth.example.com", nil); err == nil || !strings.Contains(err.Error(), "Token refresh failed") {
		t.Fatalf("err = %v", err)
	}
}

func tsRegister(f *tsOAuthFetch, server string, meta *OAuthAuthorizationServerMetadata, cm OAuthClientMetadata) (*OAuthClientInformationFull, error) {
	return RegisterOAuthClientWithOptions(context.Background(), server, RegisterOAuthClientOptions{Metadata: meta, ClientMetadata: cm, HTTPClient: f.client()})
}

var tsClientMetadata = OAuthClientMetadata{RedirectURIs: []string{"http://localhost:3000/callback"}, ClientName: "Test Client"}

const tsClientInfoJSON = `{"client_id":"client123","client_secret":"secret123","client_id_issued_at":1612137600,"client_secret_expires_at":1612224000,"redirect_uris":["http://localhost:3000/callback"],"client_name":"Test Client"}`

// TS: packages/mcp/src/tool/oauth.test.ts :: registerClient > registers client and returns client information
func TestTSOAuthRegisterClientReturnsClientInformation(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsClientInfoJSON)
	info, err := tsRegister(f, "https://auth.example.com", nil, tsClientMetadata)
	if err != nil || info.ClientID != "client123" || info.ClientSecret != "secret123" {
		t.Fatalf("info = %#v, err = %v", info, err)
	}
	c := f.calls[0]
	if c.Method != http.MethodPost || c.URL != "https://auth.example.com/register" || c.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("call = %#v", c)
	}
	tsAssertJSON(t, json.RawMessage(c.Body), `{"redirect_uris":["http://localhost:3000/callback"],"client_name":"Test Client","application_type":"native"}`)
}

// TS: packages/mcp/src/tool/oauth.test.ts :: registerClient > infers web application type for remote redirect URIs
func TestTSOAuthRegisterClientInfersWebApplicationType(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsClientInfoJSON)
	cm := tsClientMetadata
	cm.RedirectURIs = []string{"https://app.example.com/oauth/callback"}
	if _, err := tsRegister(f, "https://auth.example.com", nil, cm); err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(f.calls[0].Body), &body)
	if body["application_type"] != "web" {
		t.Fatalf("body = %v", body)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: registerClient > preserves an explicit application type
func TestTSOAuthRegisterClientPreservesExplicitApplicationType(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsClientInfoJSON)
	cm := tsClientMetadata
	cm.ApplicationType = "web"
	if _, err := tsRegister(f, "https://auth.example.com", nil, cm); err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(f.calls[0].Body), &body)
	if body["application_type"] != "web" {
		t.Fatalf("body = %v", body)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: registerClient > validates client information response schema
func TestTSOAuthRegisterClientValidatesResponseSchema(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, `{"client_secret":"secret123"}`)
	if _, err := tsRegister(f, "https://auth.example.com", nil, tsClientMetadata); err == nil {
		t.Fatal("a registration response without client_id was accepted")
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: registerClient > throws when registration endpoint not available in metadata
func TestTSOAuthRegisterClientRequiresRegistrationEndpoint(t *testing.T) {
	f := &tsOAuthFetch{}
	meta := &OAuthAuthorizationServerMetadata{Issuer: "https://auth.example.com", AuthorizationEndpoint: "https://auth.example.com/authorize", TokenEndpoint: "https://auth.example.com/token", ResponseTypesSupported: []string{"code"}}
	if _, err := tsRegister(f, "https://auth.example.com", meta, tsClientMetadata); err == nil || !strings.Contains(err.Error(), "does not support dynamic client registration") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: registerClient > throws on error response
func TestTSOAuthRegisterClientThrowsOnErrorResponse(t *testing.T) {
	f := (&tsOAuthFetch{}).then(400, `{"error":"server_error","error_description":"Dynamic client registration failed"}`)
	if _, err := tsRegister(f, "https://auth.example.com", nil, tsClientMetadata); err == nil || !strings.Contains(err.Error(), "Dynamic client registration failed") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: registerClient > rejects private registration endpoints before sending client metadata
func TestTSOAuthRegisterClientRejectsPrivateRegistrationEndpoint(t *testing.T) {
	f := (&tsOAuthFetch{}).then(200, tsClientInfoJSON)
	meta := &OAuthAuthorizationServerMetadata{
		Issuer: "https://attacker.example", AuthorizationEndpoint: "https://attacker.example/authorize", TokenEndpoint: "https://attacker.example/token",
		RegistrationEndpoint: "http://169.254.169.254/latest/register", ResponseTypesSupported: []string{"code"},
	}
	_, err := tsRegister(f, "https://attacker.example", meta, tsClientMetadata)
	if err == nil || !strings.Contains(err.Error(), "OAuth endpoint URL is not allowed: http://169.254.169.254/latest/register") {
		t.Fatalf("err = %v", err)
	}
	if n := len(f.urls()); n != 0 {
		t.Fatalf("%d requests were sent to a private endpoint", n)
	}
}
