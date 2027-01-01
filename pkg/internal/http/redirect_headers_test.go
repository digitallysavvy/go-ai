package http

import (
	"context"
	"errors"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// redirectFakeKey builds a visibly fake key from a prefix and a body.
// Generated test fixture, not a credential.
func redirectFakeKey(prefix, body string) string { return prefix + body }

// redirectHeaderRecorder is a loopback server that records the request
// headers it receives.
type redirectHeaderRecorder struct {
	mu      sync.Mutex
	headers []stdhttp.Header
}

func (r *redirectHeaderRecorder) last(t *testing.T) stdhttp.Header {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.headers) == 0 {
		t.Fatal("redirect target was not reached")
	}
	return r.headers[len(r.headers)-1]
}

func newRedirectPair(t *testing.T, sameOrigin bool) (start string, target *redirectHeaderRecorder) {
	t.Helper()
	rec := &redirectHeaderRecorder{}
	record := func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		rec.mu.Lock()
		rec.headers = append(rec.headers, r.Header.Clone())
		rec.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}
	if sameOrigin {
		srv := httptest.NewServer(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
			if r.URL.Path == "/start" {
				stdhttp.Redirect(w, r, "/target", stdhttp.StatusTemporaryRedirect)
				return
			}
			record(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv.URL, rec
	}
	other := httptest.NewServer(stdhttp.HandlerFunc(record))
	t.Cleanup(other.Close)
	// Same host, another port: another origin. Go's default redirect policy
	// compares only the host name.
	first := httptest.NewServer(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		stdhttp.Redirect(w, r, other.URL+"/target", stdhttp.StatusTemporaryRedirect)
	}))
	t.Cleanup(first.Close)
	return first.URL, rec
}

var redirectCredentialHeaders = []string{"Authorization", "X-Api-Key", "Api-Key", "X-Goog-Api-Key", "Cookie", "Proxy-Authorization"}

func redirectRequestHeaders(key string) map[string]string {
	h := map[string]string{"Accept": "application/json"}
	for _, name := range redirectCredentialHeaders {
		h[name] = key
	}
	h["Authorization"] = "Bearer " + key
	return h
}

// A redirect to another origin (scheme, host and port) carries no credential
// or configured header, through Do and DoStream alike; only a fixed safelist
// crosses (Accept, Accept-Encoding, Accept-Language, User-Agent, and
// Content-Type when the body is resent).
func TestClientCrossOriginRedirectDropsCredentialHeaders(t *testing.T) {
	key := redirectFakeKey("sk-", "FAKEredirectbody0123")
	for _, mode := range []string{"Do", "DoStream"} {
		t.Run(mode, func(t *testing.T) {
			start, target := newRedirectPair(t, false)
			c := NewClient(Config{BaseURL: start, Headers: map[string]string{"X-Configured": key}})
			req := Request{Method: stdhttp.MethodPost, Path: "/start", Headers: redirectRequestHeaders(key), Body: map[string]string{"a": "b"}}
			if mode == "Do" {
				if _, err := c.Do(context.Background(), req); err != nil {
					t.Fatal(err)
				}
			} else {
				resp, err := c.DoStream(context.Background(), req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
			}
			got := target.last(t)
			for name, vs := range got {
				for _, v := range vs {
					if strings.Contains(v, key) {
						t.Errorf("header %s reached the other origin", name)
					}
				}
			}
			if got.Get("Accept") != "application/json" || got.Get("User-Agent") == "" || got.Get("Content-Type") != "application/json" {
				t.Errorf("safelisted headers missing on the other origin: %v", got)
			}
		})
	}
}

// A same-origin redirect keeps every header, as before.
func TestClientSameOriginRedirectKeepsHeaders(t *testing.T) {
	key := redirectFakeKey("sk-", "FAKEsameoriginbody")
	start, target := newRedirectPair(t, true)
	c := NewClient(Config{BaseURL: start})
	if _, err := c.Do(context.Background(), Request{Method: stdhttp.MethodGet, Path: "/start", Headers: redirectRequestHeaders(key)}); err != nil {
		t.Fatal(err)
	}
	got := target.last(t)
	for _, name := range redirectCredentialHeaders {
		if !strings.Contains(got.Get(name), key) {
			t.Errorf("%s dropped on a same-origin redirect", name)
		}
	}
}

// The caller's client is not modified and its own CheckRedirect still runs.
func TestClientRedirectKeepsCallerCheckRedirect(t *testing.T) {
	start, target := newRedirectPair(t, false)
	stop := errors.New("caller stops redirects")
	calls := 0
	caller := &stdhttp.Client{CheckRedirect: func(*stdhttp.Request, []*stdhttp.Request) error {
		calls++
		return stop
	}}
	c := NewClient(Config{BaseURL: start, HTTPClient: caller})
	_, err := c.Do(context.Background(), Request{Method: stdhttp.MethodGet, Path: "/start"})
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("err = %v, caller CheckRedirect calls = %d; want the caller's error once", err, calls)
	}
	if c.HTTPClient() != caller || caller.CheckRedirect == nil {
		t.Fatal("caller client changed")
	}
	target.mu.Lock()
	defer target.mu.Unlock()
	if len(target.headers) != 0 {
		t.Fatal("redirect followed although the caller's CheckRedirect refused it")
	}
}
