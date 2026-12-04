package mcp

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

type r118transportRT struct {
	n        atomic.Int32
	redirect string // if set, the first request answers 302 to it
	urls     []string
}

func (r *r118transportRT) RoundTrip(req *http.Request) (*http.Response, error) {
	i := r.n.Add(1)
	r.urls = append(r.urls, req.URL.String())
	h := http.Header{}
	status := 200
	if r.redirect != "" && i == 1 {
		status = 302
		h.Set("Location", r.redirect)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader("{}")), Request: req}, nil
}

// reference: an OAuth URL may be requested only if net/url parses it with a
// scheme of http or https (any case).
func r118transportHTTPish(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	sc := strings.ToLower(u.Scheme)
	return sc == "http" || sc == "https"
}

func r118transportSpellings() []string {
	schemes := []string{"javascript", "file", "data", "ftp", "gopher", "ws", "wss", "blob", "chrome", "about", "vbscript", "http+evil", "ht tp", "", "https+x"}
	var out []string
	for _, sc := range schemes {
		for _, rest := range []string{"//as.example/token", "//user:pw@as.example/token", ":as.example/x", "alert(1)", "text/plain,hi", "///etc/passwd", "//8.8.8.8/x", "//127.0.0.1/x"} {
			if sc == "" {
				out = append(out, rest, "//as.example/token")
				continue
			}
			out = append(out, sc+":"+rest)
			out = append(out, strings.ToUpper(sc)+":"+rest)
		}
	}
	// scheme spellings of http(s) that are or are not http(s)
	for _, p := range []string{"", " ", "\t", "\n", "\r", "\x00", "\x01", "\x7f", " ", " ", "\xef\xbb\xbf"} {
		for _, sc := range []string{"http", "https", "HTTP", "HtTpS"} {
			out = append(out, p+sc+"://as.example/x", sc+p+"://as.example/x", sc+"://"+p+"as.example/x", sc+"://as.example/"+p+"x", sc+"://as.example"+p)
		}
	}
	out = append(out, "http://user:pw@as.example/x", "https://as.example:99999/x", "https://%61s.example/x", "http:as.example", "https:/as.example/x", "https:\\\\as.example\\x", "//", "", "http://", "https://[::1", "https://[2002:7f00:1::]/x", "http://[64:ff9b::7f00:1]/x")
	return out
}

// Contract: whatever the entry point, a URL that is not http(s) (after net/url
// parsing, the parse the HTTP stack uses) is refused with an error and no
// request is made on the caller's client.
func TestR118transportOAuthSchemeCrossProduct(t *testing.T) {
	ctx := context.Background()
	spellings := r118transportSpellings()
	checked := 0
	for _, s := range spellings {
		if r118transportHTTPish(s) || s == "" { // "" means "unset": the endpoint defaults
			continue
		}
		type entry struct {
			name string
			run  func(rt *r118transportRT) error
		}
		client := func(rt *r118transportRT) *http.Client { return &http.Client{Transport: rt} }
		entries := []entry{
			{"assertSafe", func(*r118transportRT) error { return assertSafeOAuthEndpoint(s, false) }},
			{"assertSafe-loopback", func(*r118transportRT) error { return assertSafeOAuthEndpoint(s, true) }},
			{"metadataGET", func(rt *r118transportRT) error {
				resp, err := oauthMetadataGET(ctx, client(rt), s, "2025-06-18", "")
				if resp != nil {
					_ = resp.Body.Close()
				}
				return err
			}},
			{"metadataGET-trusted-same-string", func(rt *r118transportRT) error {
				resp, err := oauthMetadataGET(ctx, client(rt), s, "2025-06-18", s)
				if resp != nil {
					_ = resp.Body.Close()
				}
				return err
			}},
			{"metadataGET-trusted-origin", func(rt *r118transportRT) error {
				o := ""
				if u, err := url.Parse(s); err == nil {
					o = u.Scheme + "://" + u.Host
				}
				resp, err := oauthMetadataGET(ctx, client(rt), s, "", o)
				if resp != nil {
					_ = resp.Body.Close()
				}
				return err
			}},
			{"exchange-metadata", func(rt *r118transportRT) error {
				_, err := ExchangeOAuthAuthorization(ctx, "https://as.example", ExchangeOAuthAuthorizationParams{
					Metadata: &OAuthAuthorizationServerMetadata{TokenEndpoint: s}, HTTPClient: client(rt), AuthorizationCode: "c", CodeVerifier: "v", RedirectURI: "https://app.example/cb",
					ClientInformation: OAuthClientInformation{ClientID: "id", ClientSecret: "sec"}})
				return err
			}},
			{"exchange-trusted", func(rt *r118transportRT) error {
				_, err := ExchangeOAuthAuthorization(ctx, "https://as.example", ExchangeOAuthAuthorizationParams{
					Metadata: &OAuthAuthorizationServerMetadata{TokenEndpoint: s}, HTTPClient: client(rt), AuthorizationCode: "c", CodeVerifier: "v", RedirectURI: "https://app.example/cb", TrustedOrigin: s,
					ClientInformation: OAuthClientInformation{ClientID: "id", ClientSecret: "sec"}})
				return err
			}},
			{"exchange-asurl", func(rt *r118transportRT) error {
				_, err := ExchangeOAuthAuthorization(ctx, s, ExchangeOAuthAuthorizationParams{HTTPClient: client(rt), AuthorizationCode: "c", CodeVerifier: "v", RedirectURI: "https://app.example/cb",
					ClientInformation: OAuthClientInformation{ClientID: "id", ClientSecret: "sec"}})
				return err
			}},
			{"refresh-metadata", func(rt *r118transportRT) error {
				_, err := RefreshOAuthAuthorization(ctx, "https://as.example", RefreshOAuthAuthorizationParams{
					Metadata: &OAuthAuthorizationServerMetadata{TokenEndpoint: s}, HTTPClient: client(rt), RefreshToken: "r",
					ClientInformation: OAuthClientInformation{ClientID: "id", ClientSecret: "sec"}})
				return err
			}},
			{"refresh-asurl", func(rt *r118transportRT) error {
				_, err := RefreshOAuthAuthorization(ctx, s, RefreshOAuthAuthorizationParams{HTTPClient: client(rt), RefreshToken: "r",
					ClientInformation: OAuthClientInformation{ClientID: "id", ClientSecret: "sec"}})
				return err
			}},
			{"register-metadata", func(rt *r118transportRT) error {
				_, err := RegisterOAuthClientWithOptions(ctx, "https://as.example", RegisterOAuthClientOptions{
					Metadata: &OAuthAuthorizationServerMetadata{RegistrationEndpoint: s}, HTTPClient: client(rt), ClientMetadata: OAuthClientMetadata{RedirectURIs: []string{"https://app.example/cb"}}})
				return err
			}},
			{"register-asurl", func(rt *r118transportRT) error {
				_, err := RegisterOAuthClientWithOptions(ctx, s, RegisterOAuthClientOptions{HTTPClient: client(rt), ClientMetadata: OAuthClientMetadata{RedirectURIs: []string{"https://app.example/cb"}}})
				return err
			}},
			{"discover-as", func(rt *r118transportRT) error {
				_, err := DiscoverAuthorizationServerMetadata(ctx, s, OAuthDiscoveryOptions{HTTPClient: client(rt)})
				return err
			}},
			{"discover-prm", func(rt *r118transportRT) error {
				_, err := DiscoverOAuthProtectedResourceMetadata(ctx, s, OAuthDiscoveryOptions{HTTPClient: client(rt)})
				return err
			}},
			{"discover-prm-url", func(rt *r118transportRT) error {
				_, err := DiscoverOAuthProtectedResourceMetadata(ctx, "https://as.example/mcp", OAuthDiscoveryOptions{HTTPClient: client(rt), ResourceMetadataURL: s})
				return err
			}},
			{"start-authorization", func(rt *r118transportRT) error {
				_, _, err := StartOAuthAuthorization("https://as.example", StartOAuthAuthorizationParams{
					Metadata:          &OAuthAuthorizationServerMetadata{AuthorizationEndpoint: s, ResponseTypesSupported: []string{"code"}, CodeChallengeMethodsSupported: []string{"S256"}},
					ClientInformation: OAuthClientInformation{ClientID: "id"}, RedirectURL: "https://app.example/cb"})
				return err
			}},
		}
		for _, e := range entries {
			rt := &r118transportRT{}
			err := e.run(rt)
			checked++
			if n := rt.n.Load(); n != 0 {
				t.Errorf("%s %q: %d request(s) sent: %v (err=%v)", e.name, s, n, rt.urls, err)
			}
			if err == nil {
				// metadataGET returns nil,nil only for a transport failure; a refusal must be an error
				t.Errorf("%s %q: no error", e.name, s)
			}
		}
	}
	t.Logf("%d spellings, %d cells", len(spellings), checked)
}

// An http(s) spelling that net/url refuses must send nothing either; one it
// accepts with a blocked host must send nothing on an untrusted endpoint.
func TestR118transportOAuthRedirects(t *testing.T) {
	ctx := context.Background()
	hops := []string{"http://as.example/x", "HTTP://as.example/x", "javascript:alert(1)", "data:text/plain,x", "file:///etc/passwd", "ftp://as.example/x",
		"//127.0.0.1/x", "https://127.0.0.1/x", "https://[::ffff:7f00:1]/x", "https://[2002:7f00:1::]/x", "https://[64:ff9b::a00:1]/x", "https://169.254.169.254/x", "https://localhost/x", " https://as.example/x", "https://as.example\x00/x"}
	for _, trusted := range []string{"", "https://as.example"} {
		for _, hop := range hops {
			rt := &r118transportRT{redirect: hop}
			resp, err := oauthMetadataGET(ctx, &http.Client{Transport: rt}, "https://as.example/start", "", trusted)
			if resp != nil {
				_ = resp.Body.Close()
			}
			sent := rt.n.Load()
			if sent > 1 {
				t.Errorf("trusted=%q hop %q: %d requests: %v err=%v", trusted, hop, sent, rt.urls, err)
			}
		}
	}
}

// http(s) spellings: on an untrusted endpoint a request is sent only when the
// download guard accepts the URL (reference: assertSafeOAuthEndpoint == guard).
func TestR118transportOAuthHTTPSpellingsFollowGuard(t *testing.T) {
	ctx := context.Background()
	for _, s := range r118transportSpellings() {
		if !r118transportHTTPish(s) {
			continue
		}
		want := fileutil.ValidateDownloadURL(s) == nil
		if got := assertSafeOAuthEndpoint(s, false) == nil; got != want {
			t.Errorf("assertSafe(%q)=%v guard=%v", s, got, want)
		}
		rt := &r118transportRT{}
		_, _ = ExchangeOAuthAuthorization(ctx, "https://as.example", ExchangeOAuthAuthorizationParams{
			Metadata: &OAuthAuthorizationServerMetadata{TokenEndpoint: s}, HTTPClient: &http.Client{Transport: rt}, AuthorizationCode: "c", CodeVerifier: "v", RedirectURI: "https://app.example/cb",
			ClientInformation: OAuthClientInformation{ClientID: "id", ClientSecret: "sec"}})
		if (rt.n.Load() > 0) != want {
			t.Errorf("exchange(%q): sent=%d guard-accepts=%v", s, rt.n.Load(), want)
		}
		if want {
			// what is sent goes to the host the guard judged
			if u, err := url.Parse(s); err != nil || len(rt.urls) != 1 || rt.urls[0] != u.String() {
				t.Errorf("exchange(%q): sent %v", s, rt.urls)
			}
		}
	}
}
