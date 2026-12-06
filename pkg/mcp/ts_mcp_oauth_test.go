package mcp

import (
	"context"
	"errors"
	"fmt"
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
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > rejects protected resource discovery redirects to <location>
		t.Run(tc.location, func(t *testing.T) {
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
// Known difference (reported to the docs owner): TS retries only a TypeError
// (fetch's network failure) and rethrows any other error, so the second
// failure ("Second failure") surfaces. A Go http.Client cannot tell a network
// failure from another error returned by a custom Transport (same class as
// known-differences.mdx on custom HTTPClient transports), so every Do error is
// a network failure: the request is retried once without the protocol header
// and, failing again, falls back to the root document (the TS flow when both
// attempts are TypeErrors), and the second pair fails the same way: four
// requests, then "does not implement".
func TestTSOAuthPRMThrowsWhenAllFetchAttemptsFail(t *testing.T) {
	f := (&tsOAuthFetch{}).thenFail(errors.New("First failure")).thenFail(errors.New("Second failure"))
	_, err := tsDiscoverPRM(f, "https://resource.example.com", nil)
	if err == nil || !strings.Contains(err.Error(), "Resource server does not implement OAuth 2.0 Protected Resource Metadata.") {
		t.Fatalf("err = %v", err)
	}
	if n := len(f.urls()); n != 4 {
		t.Fatalf("requests = %d, want 4", n)
	}
	for i, c := range f.calls {
		want := LatestProtocolVersion
		if i%2 == 1 {
			want = ""
		}
		if got := tsHeaderOf(c, "MCP-Protocol-Version"); got != want {
			t.Fatalf("request %d MCP-Protocol-Version = %q, want %q", i, got, want)
		}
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
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > falls back to root discovery when path-aware discovery returns <status>
		t.Run(fmt.Sprint(status), func(t *testing.T) {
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
// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > does not fallback when the original URL has no path
func TestTSOAuthPRMNoFallbackAtRoot(t *testing.T) {
	for _, tc := range []struct{ title, server string }{
		{"does not fallback when the original URL is already at root path", "https://resource.example.com/"},
		{"does not fallback when the original URL has no path", "https://resource.example.com"},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > <title>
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
// TS: packages/mcp/src/tool/oauth.test.ts :: extractResourceMetadataUrl > returns undefined if not bearer
// TS: packages/mcp/src/tool/oauth.test.ts :: extractResourceMetadataUrl > returns undefined if resource_metadata not present
// TS: packages/mcp/src/tool/oauth.test.ts :: extractResourceMetadataUrl > returns undefined on invalid url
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
		// TS: packages/mcp/src/tool/oauth.test.ts :: extractResourceMetadataUrl > <title>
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
// TS: packages/mcp/src/tool/oauth.test.ts :: buildDiscoveryUrls > generates correct URLs for server with path
// TS: packages/mcp/src/tool/oauth.test.ts :: buildDiscoveryUrls > handles URL object input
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
		// TS: packages/mcp/src/tool/oauth.test.ts :: buildDiscoveryUrls > <title>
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
		// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > rejects authorization server discovery redirects to <location>
		t.Run(tc.location, func(t *testing.T) {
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
