package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// tsFlowReq is one request the OAuth client sent.
type tsFlowReq struct {
	Method string
	URL    string
	Body   string
	Header http.Header
}

// tsFlowServer answers the requests of an Auth() flow with handle (a nil
// response is the TS `{ok: false, status: 404}` default) and records what the
// client SENT, in order.
type tsFlowServer struct {
	mu     sync.Mutex
	reqs   []tsFlowReq
	handle func(r tsFlowReq) *http.Response
}

func (s *tsFlowServer) client() *http.Client {
	return &http.Client{Transport: oauthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body string
		if req.Body != nil {
			b, _ := io.ReadAll(req.Body)
			body = string(b)
		}
		r := tsFlowReq{Method: req.Method, URL: req.URL.String(), Body: body, Header: req.Header.Clone()}
		s.mu.Lock()
		s.reqs = append(s.reqs, r)
		s.mu.Unlock()
		if resp := s.handle(r); resp != nil {
			return resp, nil
		}
		return jsonResponse(http.StatusNotFound, ``), nil
	})}
}

func (s *tsFlowServer) requests() []tsFlowReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]tsFlowReq(nil), s.reqs...)
}

func (s *tsFlowServer) urls() []string {
	var out []string
	for _, r := range s.requests() {
		out = append(out, r.URL)
	}
	return out
}

// posts returns the form (or JSON) bodies of the POST requests.
func (s *tsFlowServer) posts() []tsFlowReq {
	var out []tsFlowReq
	for _, r := range s.requests() {
		if r.Method == http.MethodPost {
			out = append(out, r)
		}
	}
	return out
}

func tsFlowProvider(t *testing.T, info *OAuthClientInformation) *fakeOAuthProvider {
	t.Helper()
	p := newFakeOAuthProvider()
	p.redirectURL = "http://localhost:3000/callback"
	p.clientMetadata = OAuthClientMetadata{RedirectURIs: []string{"http://localhost:3000/callback"}, ClientName: "Test Client"}
	p.clientInfo = info
	return p
}

func tsRedirectParam(t *testing.T, p *fakeOAuthProvider, key string) (string, bool) {
	t.Helper()
	if len(p.redirectedTo) != 1 {
		t.Fatalf("redirects = %v, want exactly one", p.redirectedTo)
	}
	u, err := url.Parse(p.redirectedTo[0])
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	return q.Get(key), q.Has(key)
}

func tsAuthRedirect(t *testing.T, p *fakeOAuthProvider, serverURL, scope string, client *http.Client) {
	t.Helper()
	got, err := Auth(context.Background(), p, AuthOptions{ServerURL: serverURL, Scope: scope, HTTPClient: client})
	if err != nil || got != AuthResultRedirect {
		t.Fatalf("Auth = %q, %v; want REDIRECT", got, err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > falls back to /.well-known/oauth-authorization-server when no protected-resource-metadata
func TestTSOAuthAuthFallsBackToAuthorizationServerMetadataWithoutPRM(t *testing.T) {
	srv := &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
		switch {
		case strings.Contains(r.URL, "/.well-known/oauth-protected-resource"):
			return jsonResponse(404, ``)
		case strings.Contains(r.URL, "/.well-known/oauth-authorization-server"):
			return jsonResponse(200, `{"issuer":"https://resource.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","registration_endpoint":"https://auth.example.com/register","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`)
		case strings.Contains(r.URL, "/register"):
			return jsonResponse(200, `{"client_id":"test-client-id","client_secret":"test-client-secret","client_id_issued_at":1612137600,"client_secret_expires_at":1612224000,"redirect_uris":["http://localhost:3000/callback"],"client_name":"Test Client"}`)
		}
		t.Errorf("unexpected fetch call: %s", r.URL)
		return nil
	}}
	p := tsFlowProvider(t, nil)
	tsAuthRedirect(t, p, "https://resource.example.com", "", srv.client())
	want := []string{
		"https://resource.example.com/.well-known/oauth-protected-resource",
		"https://resource.example.com/.well-known/oauth-authorization-server",
		"https://auth.example.com/register",
	}
	if got := srv.urls(); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests = %v\nwant       %v", got, want)
	}
}

// tsPRMAndASServer serves PRM and AS metadata for resource, with scopes, and
// records a registration body.
func tsPRMAndASServer(resource string, resourceScopes []string, register bool, extra func(tsFlowReq) *http.Response) *tsFlowServer {
	prm := map[string]any{"resource": resource, "authorization_servers": []string{"https://auth.example.com"}}
	if resourceScopes != nil {
		prm["scopes_supported"] = resourceScopes
	}
	prmJSON, _ := json.Marshal(prm)
	as := map[string]any{
		"issuer": "https://auth.example.com", "authorization_endpoint": "https://auth.example.com/authorize",
		"token_endpoint": "https://auth.example.com/token", "response_types_supported": []string{"code"},
		"code_challenge_methods_supported": []string{"S256"},
	}
	if register {
		as["registration_endpoint"] = "https://auth.example.com/register"
	}
	asJSON, _ := json.Marshal(as)
	return &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
		switch {
		case strings.Contains(r.URL, "/.well-known/oauth-protected-resource"):
			return jsonResponse(200, string(prmJSON))
		case strings.Contains(r.URL, "/.well-known/oauth-authorization-server"):
			return jsonResponse(200, string(asJSON))
		case r.URL == "https://auth.example.com/register":
			var body map[string]any
			_ = json.Unmarshal([]byte(r.Body), &body)
			body["client_id"] = "test-client"
			out, _ := json.Marshal(body)
			return jsonResponse(200, string(out))
		}
		if extra != nil {
			return extra(r)
		}
		return nil
	}}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > passes resource parameter through authorization flow
func TestTSOAuthAuthPassesResourceParameterThroughAuthorizationFlow(t *testing.T) {
	srv := tsPRMAndASServer("https://api.example.com/mcp-server", nil, false, nil)
	p := tsFlowProvider(t, &OAuthClientInformation{ClientID: "test-client", ClientSecret: "test-secret", AuthorizationServer: "https://auth.example.com/", TokenEndpoint: "https://auth.example.com/token"})
	tsAuthRedirect(t, p, "https://api.example.com/mcp-server", "", srv.client())
	if got, _ := tsRedirectParam(t, p, "resource"); got != "https://api.example.com/mcp-server" {
		t.Fatalf("authorization URL resource = %q", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > uses $name for authorization
func TestTSOAuthAuthUsesScopeForAuthorization(t *testing.T) {
	for _, tc := range []struct{ name, scope, want string }{
		{"protected resource metadata scopes", "", "mcp.read mcp.write"},
		{"provided scope before protected resource metadata scopes", "mcp.challenge", "mcp.challenge"},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > uses $name for authorization
		t.Run("uses "+tc.name+" for authorization", func(t *testing.T) {
			srv := tsPRMAndASServer("https://resource.example.com", []string{"mcp.read", "mcp.write"}, false, nil)
			p := tsFlowProvider(t, &OAuthClientInformation{ClientID: "test-client", ClientSecret: "test-secret", Issuer: "https://auth.example.com"})
			tsAuthRedirect(t, p, "https://resource.example.com", tc.scope, srv.client())
			if got, _ := tsRedirectParam(t, p, "scope"); got != tc.want {
				t.Fatalf("authorization URL scope = %q, want %q", got, tc.want)
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > uses $name for dynamic registration and authorization
func TestTSOAuthAuthUsesScopeForDynamicRegistrationAndAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name           string
		scope          string
		resourceScopes []string
		want           string
		wantSet        bool
	}{
		{"provided challenge scope", "mcp.challenge", []string{"mcp.read", "mcp.write"}, "mcp.challenge", true},
		{"protected resource metadata scopes", "", []string{"mcp.read", "mcp.write"}, "mcp.read mcp.write", true},
		{"no discovered scope", "", nil, "", false},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > uses $name for dynamic registration and authorization
		t.Run("uses "+tc.name+" for dynamic registration and authorization", func(t *testing.T) {
			srv := tsPRMAndASServer("https://resource.example.com", tc.resourceScopes, true, nil)
			p := tsFlowProvider(t, nil)
			tsAuthRedirect(t, p, "https://resource.example.com", tc.scope, srv.client())
			posts := srv.posts()
			if len(posts) != 1 || posts[0].URL != "https://auth.example.com/register" {
				t.Fatalf("POSTs = %v", posts)
			}
			var reg map[string]any
			if err := json.Unmarshal([]byte(posts[0].Body), &reg); err != nil {
				t.Fatal(err)
			}
			gotScope, hasScope := reg["scope"]
			if tc.wantSet != hasScope || (hasScope && gotScope != tc.want) {
				t.Fatalf("registration scope = %v (present %v), want %q (present %v)", gotScope, hasScope, tc.want, tc.wantSet)
			}
			if got, has := tsRedirectParam(t, p, "scope"); got != tc.want || has != tc.wantSet {
				t.Fatalf("authorization URL scope = %q (present %v), want %q (present %v)", got, has, tc.want, tc.wantSet)
			}
		})
	}
}
