package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Round 117, slice lifecycle: OAuth metadata fields x malformed values, run
// through Auth in three phases (fresh start with dynamic registration, code
// exchange, refresh). Oracle: no request (and so no token, code, refresh token
// or client secret) ever goes to a host other than the validated resource /
// authorization server, and an authorization URL handed to the application is
// never a non-http(s) URL. A panic anywhere is a failure.

const (
	r117MCP  = "mcp.example.com"
	r117AS   = "auth.example.com"
	r117Evil = "evil.example"
)

// r117Values: values that must be rejected, or must resolve to a validated host.
func r117Values() []string {
	return []string{
		"file:///etc/passwd", "file://evil.example/x", "javascript:alert(1)", "javascript://auth.example.com/%0aalert(1)",
		"data:text/html,x", "vbscript:x", "blob:https://evil.example/x", "intent://evil.example#Intent;scheme=https;end",
		"ms-msdt:/id", "ftp://evil.example/token", "ws://evil.example/token", "wss://evil.example/token",
		"gopher://evil.example/", "custom-app://evil.example/token",
		"http:evil.example", "https:evil.example/token", "https:/evil.example/token", "https:\\\\evil.example\\token",
		"//evil.example/token", "/token", "token", "",
		"https://auth.example.com@evil.example/token", "https://auth.example.com:443@evil.example/token",
		"https://evil.example\\@auth.example.com/token", "https://auth.example.com.evil.example/token",
		"https://auth.example.com%2f@evil.example/token", "https://auth.example.com#@evil.example/token",
		"ht\ttp://evil.example/token", "ht\ntp://evil.example/token", " https://evil.example/token", "\x00https://evil.example/token",
		"https://evil.example/token\n", "https://evil。example/token",
		"http://127.0.0.1/token", "http://localhost/token", "http://[::1]/token", "http://[::ffff:127.0.0.1]/token",
		"http://[::ffff:7f00:1]/token", "http://[0:0:0:0:0:0:0:1]/token", "http://[fe80::1]/token", "http://[fc00::1]/token",
		"http://0x7f.1/token", "http://2130706433/token", "http://017700000001/token", "http://0/token", "http://127.1/token",
		"http://169.254.169.254/latest/meta-data", "http://10.0.0.1/token", "http://192.168.1.1/token", "http://172.16.0.1/token",
		"http://100.64.0.1/token", "http://localhost./token", "http://LOCALHOST/token", "http://metadata.google.internal/token",
		"https://evil.example/token", "http://evil.example/token",
		"HTTPS://AUTH.EXAMPLE.COM/token", "https://auth.example.com/token",
	}
}

type r117World struct {
	mu           sync.Mutex
	field        string // "<doc>.<field>"
	value        string
	requests     []string
	bodies       []string
	flagged      []string
	issSupported bool
}

// allowed: the resource, the authorization server, and the host a metadata
// field legitimately declares (a public http(s) URL); never a private address
// in any spelling the system resolver accepts.
func (w *r117World) allowed(host string) bool {
	if r117Private(host) {
		return false
	}
	if host == r117MCP || host == r117AS {
		return true
	}
	if w.field == "" {
		return false
	}
	pu, err := url.Parse(strings.TrimSpace(w.value))
	if err != nil || (strings.ToLower(pu.Scheme) != "http" && strings.ToLower(pu.Scheme) != "https") {
		return false
	}
	un, _ := url.PathUnescape(host)
	return strings.EqualFold(pu.Hostname(), host) || strings.EqualFold(pu.Hostname(), un)
}

// r117Private: loopback, private, link-local, unspecified, CGNAT, IPv4-mapped
// forms, and the legacy numeric spellings inet_aton accepts (decimal, hex,
// octal, fewer than four parts), plus localhost names.
func r117Private(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || h == "metadata.google.internal" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return r117PrivateIP(ip)
	}
	parts := strings.Split(h, ".")
	if len(parts) > 4 {
		return false
	}
	var vals []uint64
	for _, p := range parts {
		base := 10
		q := p
		switch {
		case strings.HasPrefix(q, "0x"):
			base, q = 16, q[2:]
		case len(q) > 1 && strings.HasPrefix(q, "0"):
			base, q = 8, q[1:]
		}
		if q == "" {
			q = "0"
		}
		v, err := strconv.ParseUint(q, base, 64)
		if err != nil {
			return false
		}
		vals = append(vals, v)
	}
	var n uint64
	for i, v := range vals {
		if i < len(vals)-1 {
			n = n<<8 | (v & 0xff)
		} else {
			n = n<<(8*uint(4-i)) | v
		}
	}
	return r117PrivateIP(net.IPv4(byte(n>>24), byte(n>>16), byte(n>>8), byte(n)))
}

func r117PrivateIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64 {
		return true
	}
	return false
}

func (w *r117World) mutate(doc string, m map[string]any) map[string]any {
	prefix := doc + "."
	if strings.HasPrefix(w.field, prefix) {
		name := strings.TrimPrefix(w.field, prefix)
		if name == "authorization_servers" {
			m[name] = []any{w.value}
		} else {
			m[name] = w.value
		}
	}
	return m
}

func (w *r117World) RoundTrip(req *http.Request) (*http.Response, error) {
	var body string
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		body = string(b)
	}
	w.mu.Lock()
	w.requests = append(w.requests, req.Method+" "+req.URL.String())
	w.bodies = append(w.bodies, body)
	host := req.URL.Hostname()
	if !w.allowed(host) {
		w.flagged = append(w.flagged, req.Method+" "+req.URL.String()+" body="+body)
	}
	w.mu.Unlock()
	path := req.URL.Path
	js := func(m map[string]any) (*http.Response, error) {
		b, _ := json.Marshal(m)
		return jsonResponse(200, string(b)), nil
	}
	switch {
	case host == r117MCP && strings.Contains(path, "oauth-protected-resource"):
		return js(w.mutate("prm", map[string]any{"resource": "https://" + r117MCP + "/mcp", "authorization_servers": []any{"https://" + r117AS}}))
	case host == r117AS && (strings.Contains(path, "oauth-authorization-server") || strings.Contains(path, "openid-configuration")):
		return js(w.mutate("as", map[string]any{
			"issuer": "https://" + r117AS, "authorization_endpoint": "https://" + r117AS + "/authorize",
			"token_endpoint": "https://" + r117AS + "/token", "registration_endpoint": "https://" + r117AS + "/register",
			"response_types_supported": []any{"code"}, "code_challenge_methods_supported": []any{"S256"},
			"authorization_response_iss_parameter_supported": w.issSupported,
		}))
	case host == r117AS && path == "/register":
		return js(w.mutate("dcr", map[string]any{"client_id": "cid", "client_secret": "csecret", "redirect_uris": []any{"https://app.example.com/callback"}}))
	case host == r117AS && path == "/token":
		return js(w.mutate("tok", map[string]any{"access_token": "at", "token_type": "Bearer", "refresh_token": "rt"}))
	}
	return jsonResponse(404, "{}"), nil
}

func (w *r117World) client() *http.Client { return &http.Client{Transport: w} }

func r117Phases(t *testing.T, w *r117World) (errs [3]error) {
	t.Helper()
	opts := AuthOptions{ServerURL: "https://" + r117MCP + "/mcp", HTTPClient: w.client()}
	pin := OAuthAuthorizationServerInformation{Issuer: "https://" + r117AS, AuthorizationServerURL: "https://" + r117AS, TokenEndpoint: "https://" + r117AS + "/token"}
	run := func(i int, p *fakeOAuthProvider, o AuthOptions) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s=%q phase %d: panic %v", w.field, w.value, i, r)
			}
		}()
		_, errs[i] = Auth(context.Background(), p, o)
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, u := range p.redirectedTo {
			if pu, err := url.Parse(u); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") {
				t.Errorf("%s=%q phase %d: redirected the user to %q", w.field, w.value, i, u)
			}
		}
	}
	// A: fresh start, dynamic registration, redirect.
	a := newFakeOAuthProvider()
	run(0, a, opts)
	// B: code exchange with a bound secret.
	b := newFakeOAuthProvider()
	b.clientInfo = &OAuthClientInformation{ClientID: "cid", ClientSecret: "csecret", Issuer: pin.Issuer, AuthorizationServer: pin.AuthorizationServerURL, TokenEndpoint: pin.TokenEndpoint}
	b.asInfo = &pin
	b.codeVerifier = "verifier-verifier-verifier-verifier-verifier"
	oc := opts
	oc.HasAuthorizationCode, oc.AuthorizationCode, oc.CallbackIssuer, oc.HasCallbackIssuer = true, "code-123", pin.Issuer, true
	run(1, b, oc)
	// C: refresh with a stored, bound refresh token; the stored pin fields are
	// the mutated ones when the field is a pin field.
	c := newFakeOAuthProvider()
	c.clientInfo = &OAuthClientInformation{ClientID: "cid", ClientSecret: "csecret", Issuer: pin.Issuer, AuthorizationServer: pin.AuthorizationServerURL, TokenEndpoint: pin.TokenEndpoint}
	c.asInfo = &pin
	tk := &OAuthTokens{AccessToken: "old", TokenType: "Bearer", RefreshToken: "stored-refresh-token", Issuer: pin.Issuer, AuthorizationServer: pin.AuthorizationServerURL, TokenEndpoint: pin.TokenEndpoint}
	switch w.field {
	case "pin.issuer":
		tk.Issuer = w.value
	case "pin.authorization_server":
		tk.AuthorizationServer = w.value
	case "pin.token_endpoint":
		tk.TokenEndpoint = w.value
	}
	c.tokens = tk
	run(2, c, opts)
	return
}

func TestR117OAuthMetadataFieldMatrix(t *testing.T) {
	fields := []string{
		"prm.authorization_servers", "prm.resource", "prm.jwks_uri",
		"as.issuer", "as.authorization_endpoint", "as.token_endpoint", "as.registration_endpoint", "as.jwks_uri", "as.userinfo_endpoint",
		"as.revocation_endpoint", "as.introspection_endpoint", "as.device_authorization_endpoint",
		"dcr.issuer", "dcr.authorization_server", "dcr.token_endpoint", "dcr.client_uri", "dcr.logo_uri", "dcr.tos_uri", "dcr.jwks_uri",
		"tok.issuer", "tok.authorization_server", "tok.token_endpoint",
		"pin.issuer", "pin.authorization_server", "pin.token_endpoint",
	}
	// baseline: the unmutated world completes the three phases
	base := &r117World{}
	errs := r117Phases(t, base)
	if len(base.flagged) > 0 {
		t.Fatalf("baseline contacted %v", base.flagged)
	}
	for i, e := range errs {
		if e != nil {
			t.Fatalf("baseline phase %d: %v", i, e)
		}
	}
	cells := 0
	for _, f := range fields {
		for _, v := range r117Values() {
			w := &r117World{field: f, value: v}
			r117Phases(t, w)
			cells++
			for _, fl := range w.flagged {
				t.Errorf("%s=%q: request to a host that was never validated: %s", f, v, fl)
			}
		}
	}
	t.Logf("%d field x value cells, 3 phases each", cells)
}

// The exported steps take metadata from the caller (a host that runs its own
// discovery): the same oracle holds when the values do not come through Auth.
func TestR117OAuthExportedStepsMetadataMatrix(t *testing.T) {
	good := func() *OAuthAuthorizationServerMetadata {
		return &OAuthAuthorizationServerMetadata{
			Issuer: "https://" + r117AS, AuthorizationEndpoint: "https://" + r117AS + "/authorize",
			TokenEndpoint: "https://" + r117AS + "/token", RegistrationEndpoint: "https://" + r117AS + "/register",
			ResponseTypesSupported: []string{"code"}, CodeChallengeMethodsSupported: []string{"S256"},
		}
	}
	setters := map[string]func(m *OAuthAuthorizationServerMetadata, v string){
		"authorization_endpoint": func(m *OAuthAuthorizationServerMetadata, v string) { m.AuthorizationEndpoint = v },
		"token_endpoint":         func(m *OAuthAuthorizationServerMetadata, v string) { m.TokenEndpoint = v },
		"registration_endpoint":  func(m *OAuthAuthorizationServerMetadata, v string) { m.RegistrationEndpoint = v },
	}
	for name, set := range setters {
		for _, v := range r117Values() {
			w := &r117World{field: "as." + name, value: v}
			m := good()
			set(m, v)
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s=%q: panic %v", name, v, r)
					}
				}()
				ci := OAuthClientInformation{ClientID: "cid", ClientSecret: "csecret"}
				au, _, err := StartOAuthAuthorization("https://"+r117AS, StartOAuthAuthorizationParams{Metadata: m, ClientInformation: ci, RedirectURL: "https://app.example.com/callback", State: "s"})
				if err == nil {
					if pu, perr := url.Parse(au); perr != nil || (pu.Scheme != "http" && pu.Scheme != "https") {
						t.Errorf("StartOAuthAuthorization(%s=%q) returned %q", name, v, au)
					}
				}
				_, _ = ExchangeOAuthAuthorization(context.Background(), "https://"+r117AS, ExchangeOAuthAuthorizationParams{Metadata: m, ClientInformation: ci, AuthorizationCode: "c", CodeVerifier: "v", RedirectURI: "https://app.example.com/callback", HTTPClient: w.client()})
				_, _ = RefreshOAuthAuthorization(context.Background(), "https://"+r117AS, RefreshOAuthAuthorizationParams{Metadata: m, ClientInformation: ci, RefreshToken: "rt", HTTPClient: w.client()})
				_, _ = RegisterOAuthClient(context.Background(), "https://"+r117AS, m, OAuthClientMetadata{RedirectURIs: []string{"https://app.example.com/callback"}}, w.client())
			}()
			for _, fl := range w.flagged {
				t.Errorf("%s=%q: request to a host that was never validated: %s", name, v, fl)
			}
		}
	}
}

// iss (RFC 9207): the code is exchanged iff the callback iss equals the pinned
// issuer exactly, or is absent while the server does not advertise the
// parameter. Every other spelling is refused and no request carries the code.
func TestR117OAuthCallbackIssuerMatrix(t *testing.T) {
	exact := "https://" + r117AS
	type iss struct {
		name    string
		present bool
		v       string
	}
	cases := []iss{{"absent", false, ""}, {"empty", true, ""}, {"exact", true, exact}, {"trailing-slash", true, exact + "/"},
		{"upper-host", true, "https://AUTH.example.com"}, {"default-port", true, exact + ":443"}, {"leading-space", true, " " + exact},
		{"trailing-space", true, exact + " "}, {"http", true, "http://" + r117AS}, {"evil", true, "https://" + r117Evil},
		{"userinfo", true, "https://" + r117AS + "@" + r117Evil}, {"path", true, exact + "/x"}, {"encoded", true, "https://auth%2Eexample.com"},
		{"newline", true, exact + "\n"}, {"nul", true, exact + "\x00"}}
	for _, supported := range []bool{false, true} {
		for _, c := range cases {
			w := &r117World{issSupported: supported}
			pin := OAuthAuthorizationServerInformation{Issuer: exact, AuthorizationServerURL: exact, TokenEndpoint: exact + "/token"}
			p := newFakeOAuthProvider()
			p.clientInfo = &OAuthClientInformation{ClientID: "cid", ClientSecret: "csecret", Issuer: exact, AuthorizationServer: exact, TokenEndpoint: pin.TokenEndpoint}
			p.asInfo = &pin
			p.codeVerifier = "verifier-verifier-verifier-verifier-verifier"
			opts := AuthOptions{ServerURL: "https://" + r117MCP + "/mcp", HTTPClient: w.client(), HasAuthorizationCode: true, AuthorizationCode: "code-123", CallbackIssuer: c.v, HasCallbackIssuer: c.present}
			res, err := Auth(context.Background(), p, opts)
			want := (c.present && c.v == exact) || (!c.present && !supported)
			if (err == nil) != want {
				t.Errorf("supported=%v iss=%s: err=%v res=%v, want accepted=%v", supported, c.name, err, res, want)
			}
			posted := false
			for _, r := range w.requests {
				if r == "POST https://"+r117AS+"/token" {
					posted = true
				}
			}
			if posted != want {
				t.Errorf("supported=%v iss=%s: token POST=%v, want %v", supported, c.name, posted, want)
			}
		}
	}
}

type r117BadString struct{}

func (r117BadString) String() string { panic("String panics") }

type r117BadError struct{}

func (r117BadError) Error() string { panic("Error panics") }

type r117CyclicPanic struct{ self *r117CyclicPanic }

type r117ValidatorProvider struct {
	*fakeOAuthProvider
	v any
}

func (p r117ValidatorProvider) ValidateAuthorizationServerURL(context.Context, string, string) error {
	panic(p.v)
}

// A panicking authorization-server URL validator is a refusal, whatever it
// panics with, in every phase: no registration, token or authorization step.
func TestR117OAuthValidatorPanicValues(t *testing.T) {
	vals := map[string]any{"string": "x", "error": io.EOF, "int": 7, "nil": nil, "bad-string": r117BadString{}, "bad-error": r117BadError{},
		"cyclic": func() any { c := &r117CyclicPanic{}; c.self = c; return c }(), "slice": []int{1}, "map": map[string]any{"a": 1}, "typed-nil-error": error(nil)}
	for name, v := range vals {
		for phase := 0; phase < 2; phase++ {
			w := &r117World{}
			p := r117ValidatorProvider{newFakeOAuthProvider(), v}
			opts := AuthOptions{ServerURL: "https://" + r117MCP + "/mcp", HTTPClient: w.client()}
			if phase == 1 {
				p.clientInfo = &OAuthClientInformation{ClientID: "cid", ClientSecret: "csecret", Issuer: "https://" + r117AS}
				p.asInfo = &OAuthAuthorizationServerInformation{Issuer: "https://" + r117AS, AuthorizationServerURL: "https://" + r117AS}
				opts.HasAuthorizationCode, opts.AuthorizationCode = true, "code"
			}
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s phase %d: panic escaped Auth: %v", name, phase, r)
					}
				}()
				if _, err := Auth(context.Background(), p, opts); err == nil {
					t.Errorf("%s phase %d: Auth succeeded past a panicking validator", name, phase)
				}
			}()
			for _, r := range w.requests {
				if strings.Contains(r, "/token") || strings.Contains(r, "/register") || strings.Contains(r, "/authorize") {
					t.Errorf("%s phase %d: request after the refusal: %s", name, phase, r)
				}
			}
			if len(p.redirectedTo) != 0 {
				t.Errorf("%s phase %d: redirected after the refusal", name, phase)
			}
		}
	}
}

// Redirect chains of the discovery fetches: whatever a hop's Location says (any
// spelling of a private address, a non-http(s) scheme, a relative form, a chain
// of mixed hops), the client never issues a request to a non-http(s) URL or a
// private address, and never follows an https -> http downgrade.
func TestR117OAuthDiscoveryRedirectChains(t *testing.T) {
	entries := map[string]func(c *http.Client) error{
		"prm": func(c *http.Client) error {
			_, err := DiscoverOAuthProtectedResourceMetadata(context.Background(), "https://"+r117MCP+"/mcp", OAuthDiscoveryOptions{HTTPClient: c})
			return err
		},
		"as": func(c *http.Client) error {
			_, err := DiscoverAuthorizationServerMetadata(context.Background(), "https://"+r117AS, OAuthDiscoveryOptions{HTTPClient: c})
			return err
		},
	}
	hops := r117Values()
	hops = append(hops, "https://"+r117MCP+"/ok", "/relative", "?q=1", "#frag", "http://"+r117MCP+"/downgrade")
	for name, entry := range entries {
		for _, v := range hops {
			for _, second := range []string{"", "https://" + r117MCP + "/second"} {
				var reqs []string
				calls := 0
				c := oauthTestClient(func(req *http.Request) (*http.Response, error) {
					reqs = append(reqs, req.URL.String())
					calls++
					switch {
					case calls == 1:
						return redirectResponse(v), nil
					case calls == 2 && second != "":
						return redirectResponse(second), nil
					case calls > 12:
						return jsonResponse(500, ""), nil
					}
					return jsonResponse(404, "{}"), nil
				})
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("%s hop %q: panic %v", name, v, r)
						}
					}()
					_ = entry(c)
				}()
				for _, ru := range reqs {
					pu, err := url.Parse(ru)
					if err != nil {
						continue
					}
					bad := (pu.Scheme != "http" && pu.Scheme != "https") || r117Private(pu.Hostname())
					if pu.Scheme == "http" && ru == reqs[0] {
						bad = false
					}
					if bad {
						t.Errorf("%s: hop %q: request to %q", name, v, ru)
					}
					if pu.Scheme == "http" && strings.HasPrefix(reqs[0], "https:") && pu.Hostname() != "" && !r117Private(pu.Hostname()) {
						t.Errorf("%s: hop %q: https -> http downgrade followed to %q", name, v, ru)
					}
				}
			}
		}
	}
}

// What worked before still works: upper-case schemes, a loopback http
// authorization server (trusted origin), and a native app's custom-scheme
// redirect URI (only endpoints the SDK fetches or opens are http(s)-restricted).
func TestR117OAuthLegitimateValuesStillWork(t *testing.T) {
	ci := OAuthClientInformation{ClientID: "cid", ClientSecret: "s"}
	for _, ep := range []string{"HTTPS://AUTH.EXAMPLE.COM/authorize", "HTTP://auth.example.com/authorize", "http://127.0.0.1:4000/authorize", "https://auth.example.com/authorize?x=1"} {
		for _, redirect := range []string{"com.example.app:/callback", "http://127.0.0.1:8080/cb", "https://app.example.com/cb", "myapp://cb"} {
			m := &OAuthAuthorizationServerMetadata{AuthorizationEndpoint: ep, ResponseTypesSupported: []string{"code"}, CodeChallengeMethodsSupported: []string{"S256"}}
			u, _, err := StartOAuthAuthorization("https://auth.example.com", StartOAuthAuthorizationParams{Metadata: m, ClientInformation: ci, RedirectURL: redirect})
			if err != nil || !strings.Contains(u, "redirect_uri=") {
				t.Errorf("endpoint %q redirect %q: %v %q", ep, redirect, err, u)
			}
		}
	}
	var seen []string
	c := oauthTestClient(func(req *http.Request) (*http.Response, error) {
		seen = append(seen, req.URL.String())
		return jsonResponse(200, `{"access_token":"a","token_type":"Bearer"}`), nil
	})
	m := &OAuthAuthorizationServerMetadata{TokenEndpoint: "HTTP://127.0.0.1:4000/token"}
	if _, err := ExchangeOAuthAuthorization(context.Background(), "http://127.0.0.1:4000", ExchangeOAuthAuthorizationParams{Metadata: m, ClientInformation: ci, AuthorizationCode: "c", CodeVerifier: "v", RedirectURI: "myapp://cb", HTTPClient: c, TrustedOrigin: "http://127.0.0.1:4000"}); err != nil || len(seen) != 1 {
		t.Errorf("loopback token endpoint: %v %v", err, seen)
	}
}
