package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// redirectSink is a server that must never be reached: it records every
// request it gets, with its body.
type redirectSink struct {
	*httptest.Server
	mu   sync.Mutex
	hits []string
}

func newRedirectSink(t *testing.T) *redirectSink {
	t.Helper()
	s := &redirectSink{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.hits = append(s.hits, r.Method+" "+r.URL.Path+" "+string(b))
		s.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *redirectSink) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.hits...)
}

// redirectingAS answers every request with a redirect (status) to target and
// counts what it got.
func redirectingAS(t *testing.T, status int, target string) (*httptest.Server, *int) {
	t.Helper()
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		mu.Unlock()
		w.Header().Set("Location", target)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

// TS asserts `redirect: 'error'` on the token exchange, the refresh and the
// registration POST (oauth.test.ts exchangeAuthorization, refreshAuthorization,
// registerClient): a redirect answer is refused and the authorization code,
// the PKCE verifier, the client secret and the refresh token never reach the
// redirect target, whatever the redirect status (307 and 308 keep the method
// and the body of a POST).
func TestOAuthCredentialPOSTsRefuseRedirects(t *testing.T) {
	const (
		code     = "FAKE-authorization-code"
		verifier = "FAKE-pkce-verifier"
		secret   = "FAKE-client-secret"
		refresh  = "FAKE-refresh-token"
	)
	operations := []struct {
		name string
		path string
		call func(ctx context.Context, as string, client *http.Client) error
	}{
		{"token exchange", "/token", func(ctx context.Context, as string, client *http.Client) error {
			_, err := ExchangeOAuthAuthorization(ctx, as, ExchangeOAuthAuthorizationParams{
				Metadata:          &OAuthAuthorizationServerMetadata{Issuer: as, TokenEndpoint: as + "/token"},
				ClientInformation: OAuthClientInformation{ClientID: "client", ClientSecret: secret},
				AuthorizationCode: code, CodeVerifier: verifier, RedirectURI: "http://localhost:3000/callback",
				HTTPClient: client,
			})
			return err
		}},
		{"token refresh", "/token", func(ctx context.Context, as string, client *http.Client) error {
			_, err := RefreshOAuthAuthorization(ctx, as, RefreshOAuthAuthorizationParams{
				Metadata:          &OAuthAuthorizationServerMetadata{Issuer: as, TokenEndpoint: as + "/token"},
				ClientInformation: OAuthClientInformation{ClientID: "client", ClientSecret: secret},
				RefreshToken:      refresh,
				HTTPClient:        &http.Client{},
			})
			return err
		}},
		{"client registration", "/register", func(ctx context.Context, as string, client *http.Client) error {
			_, err := RegisterOAuthClient(ctx, as,
				&OAuthAuthorizationServerMetadata{Issuer: as, RegistrationEndpoint: as + "/register"},
				OAuthClientMetadata{RedirectURIs: []string{"http://localhost:3000/callback"}, ClientName: secret},
				client)
			return err
		}},
	}
	// the credential POSTs refuse redirects whatever the caller's own client
	// policy says: a client whose CheckRedirect allows everything must not
	// make them follow one
	clients := map[string]func() *http.Client{
		"default client": func() *http.Client { return &http.Client{} },
		"client that follows redirects": func() *http.Client {
			return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
		},
	}
	for _, op := range operations {
		for cname, mk := range clients {
			for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
				t.Run(op.name+" "+http.StatusText(status)+" "+cname, func(t *testing.T) {
					sink := newRedirectSink(t)
					as, asRequests := redirectingAS(t, status, sink.URL+"/stolen")
					err := op.call(t.Context(), as.URL, mk())
					if err == nil {
						t.Fatal("the redirect answer was accepted, want an error")
					}
					if !strings.Contains(err.Error(), "redirect") {
						t.Errorf("err = %v, want it to say it refused a redirect", err)
					}
					if got := *asRequests; got != 1 {
						t.Errorf("authorization server requests = %d, want 1", got)
					}
					if got := sink.requests(); len(got) != 0 {
						t.Errorf("the redirect target received %v, want nothing (code, verifier, secret and refresh token must not follow a redirect)", got)
					}
				})
			}
		}
	}
}

// OAuth discovery follows at most 10 redirects (TS MAX_DOWNLOAD_REDIRECTS,
// fetchWithValidatedRedirects): the eleventh answer is "Too many redirects
// (max 10)" after exactly 11 requests.
func TestOAuthDiscoveryStopsAfterTenRedirects(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		http.Redirect(w, r, base+"/hop", http.StatusFound)
	}))
	defer srv.Close()
	base = srv.URL
	_, err := DiscoverOAuthProtectedResourceMetadata(t.Context(), srv.URL+"/mcp", OAuthDiscoveryOptions{HTTPClient: &http.Client{}})
	if err == nil || !strings.Contains(err.Error(), "Too many redirects (max 10)") {
		t.Fatalf("err = %v, want Too many redirects (max 10)", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 11 {
		t.Fatalf("requests = %d, want 11 (the first and ten redirects)", requests)
	}
}
