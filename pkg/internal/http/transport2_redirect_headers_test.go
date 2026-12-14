package http

import (
	"crypto/tls"
	"io"
	stdhttp "net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// transport2FakeSecret builds a visibly fake credential from a prefix and a
// body. Generated test fixture, not a credential. Built from parts so that no
// source literal matches a token pattern.
func transport2FakeSecret(prefix, body string) string { return prefix + body }

// transport2Seen records the headers of the last request a server received.
type transport2Seen struct {
	mu   sync.Mutex
	hdr  stdhttp.Header
	body string
	n    int
}

func (s *transport2Seen) handler(redirectTo func(r *stdhttp.Request) string, code int) stdhttp.Handler {
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.hdr, s.body = r.Header.Clone(), string(b)
		s.n++
		s.mu.Unlock()
		if to := redirectTo(r); to != "" {
			stdhttp.Redirect(w, r, to, code)
			return
		}
		w.WriteHeader(200)
	})
}

// Which headers reach the second origin of a followed redirect: nothing the SDK
// or the provider configuration added (provider key headers, Config.Headers,
// Cookie, Authorization) survives a cross-origin hop; the fixed safelist does;
// a same-origin hop is unchanged.
func TestTransport2CrossOriginRedirectHeaderMatrix(t *testing.T) {
	key := transport2FakeSecret("sk-", "FAKEredirectmatrixkey")
	sent := stdhttp.Header{
		"X-Api-Key":       {key},             // anthropic, minimax
		"Api-Key":         {key},             // azure
		"X-Tenant-Auth":   {key},             // Config.Headers credential
		"Cookie":          {"s=" + key},      // fetch also drops it
		"Authorization":   {"Bearer " + key}, // fetch also drops it
		"Anthropic-Beta":  {"beta-x"},        // SDK-added, not a credential
		"Accept":          {"application/json"},
		"Accept-Language": {"en"},
		"Accept-Encoding": {"identity"},
		"User-Agent":      {"go-ai-test"},
		"Content-Type":    {"application/json"},
	}
	safelist := []string{"Accept", "Accept-Language", "Accept-Encoding", "User-Agent"}

	var seenTLS, seenA, seenB transport2Seen
	target := ""
	first := func(r *stdhttp.Request) string {
		if r.URL.Path == "/a" {
			return target
		}
		return ""
	}

	for _, status := range []int{301, 302, 303, 307, 308} {
		plainB := httptest.NewServer(seenB.handler(func(*stdhttp.Request) string { return "" }, status))
		plainA := httptest.NewServer(seenA.handler(first, status))
		tlsSrv := httptest.NewTLSServer(seenTLS.handler(first, status))
		client := &stdhttp.Client{Transport: &stdhttp.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // loopback test server
		cases := []struct {
			name   string
			start  func() string
			to     string
			cross  bool
			seenAt *transport2Seen
		}{
			{"same origin", func() string { return plainA.URL + "/a" }, plainA.URL + "/b", false, &seenA},
			{"other port", func() string { return plainA.URL + "/a" }, plainB.URL + "/b", true, &seenB},
			{"other host", func() string { return plainA.URL + "/a" }, "http://localhost:" + portOf(t, plainB.URL) + "/b", true, &seenB},
			{"https to http", func() string { return tlsSrv.URL + "/a" }, plainB.URL + "/b", true, &seenB},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name+"/"+strconv.Itoa(status), func(t *testing.T) {
				seenA, seenB, seenTLS = transport2Seen{}, transport2Seen{}, transport2Seen{}
				target = tc.to
				req, _ := stdhttp.NewRequest(stdhttp.MethodPost, tc.start(), strings.NewReader(`{"p":1}`))
				for k, v := range sent {
					req.Header[k] = v
				}
				resp, err := WithFetchRedirects(client).Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				tc.seenAt.mu.Lock()
				got := tc.seenAt.hdr
				tc.seenAt.mu.Unlock()
				if got == nil {
					t.Fatal("second origin was not reached")
				}
				resent := status == 307 || status == 308
				for name, want := range sent {
					present := got.Get(name) != ""
					var expect bool
					switch {
					case !tc.cross:
						// Go drops the entity headers when a POST turns into a GET
						expect = name != "Content-Type" || resent
					case name == "Content-Type":
						expect = resent
					default:
						expect = contains(safelist, name)
					}
					if present != expect {
						t.Errorf("header %s at the second origin: present=%v, want %v", name, present, expect)
					}
					if present && got.Get(name) != want[0] {
						t.Errorf("header %s changed: %q", name, got.Get(name))
					}
				}
				if tc.cross && got.Get("Referer") != "" {
					t.Errorf("Referer reached the other origin: %q", got.Get("Referer"))
				}
			})
		}
		plainA.Close()
		plainB.Close()
		tlsSrv.Close()
	}
}

func portOf(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port()
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// The caller's own CheckRedirect still runs after the SDK rule and can only be
// stricter; the chain A -> B -> A keeps the headers stripped on the way back.
func TestTransport2CallerCheckRedirectRunsAfterAndChainStaysStripped(t *testing.T) {
	var seen transport2Seen
	a := httptest.NewUnstartedServer(nil)
	b := httptest.NewUnstartedServer(nil)
	a.Config.Handler = seen.handler(func(r *stdhttp.Request) string {
		if r.URL.Path == "/start" {
			return b.URL + "/hop"
		}
		return ""
	}, 307)
	b.Config.Handler = stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		stdhttp.Redirect(w, r, a.URL+"/back", stdhttp.StatusTemporaryRedirect)
	})
	a.Start()
	b.Start()
	defer a.Close()
	defer b.Close()
	var calledWith stdhttp.Header
	client := &stdhttp.Client{CheckRedirect: func(req *stdhttp.Request, via []*stdhttp.Request) error {
		calledWith = req.Header.Clone()
		return nil
	}}
	req, _ := stdhttp.NewRequest(stdhttp.MethodGet, a.URL+"/start", nil)
	req.Header.Set("X-Api-Key", transport2FakeSecret("sk-", "FAKEchain"))
	resp, err := WithFetchRedirects(client).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if calledWith == nil || calledWith.Get("X-Api-Key") != "" {
		t.Errorf("the caller's CheckRedirect saw %v, want the stripped headers", calledWith)
	}
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if seen.hdr.Get("X-Api-Key") != "" {
		t.Error("the key came back to the first origin after a cross-origin hop")
	}
}
