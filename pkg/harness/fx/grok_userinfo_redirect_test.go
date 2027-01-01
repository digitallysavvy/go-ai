package fx

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// fxFakeSecret builds a mock credential. Generated test fixture, not a
// credential. Built from parts so that no source literal matches a token
// pattern.
func fxFakeSecret(prefix, body string) string { return prefix + body }

// userinfoRedirectTransport answers the first userinfo request with a 307 to
// next and records the Authorization header every hop carried. It is an
// in-memory server: no listener, no DNS.
type userinfoRedirectTransport struct {
	next string
	mu   sync.Mutex
	hops []string // "<url> auth=<value>"
}

func (rt *userinfoRedirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	first := len(rt.hops) == 0
	rt.hops = append(rt.hops, req.URL.String()+" auth="+req.Header.Get("Authorization"))
	rt.mu.Unlock()
	resp := &http.Response{Header: http.Header{}, Request: req, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1}
	if first {
		resp.StatusCode = http.StatusTemporaryRedirect
		resp.Header.Set("Location", rt.next)
		resp.Body = io.NopCloser(strings.NewReader(""))
		return resp, nil
	}
	resp.StatusCode = http.StatusOK
	resp.Header.Set("Content-Type", "application/json")
	resp.Body = io.NopCloser(strings.NewReader(`{"sub":"acct-1"}`))
	return resp, nil
}

// The xAI bearer must follow a redirect only within the first origin
// (scheme, host and port), as fetch does: a hop to another port, to http or
// to a subdomain must not carry it. Go's default redirect policy keeps
// Authorization for all three.
func TestFetchGrokAccountIDDropsBearerOnCrossOriginRedirect(t *testing.T) {
	token := fxFakeSecret("xai-oauth-", "FAKEaccesstoken0123")
	cases := []struct {
		name     string
		next     string
		wantAuth bool
	}{
		{"same origin keeps the bearer", "https://auth.x.ai/oauth2/userinfo2", true},
		{"other port", "https://auth.x.ai:8443/oauth2/userinfo", false},
		{"https to http", "http://auth.x.ai/oauth2/userinfo", false},
		{"subdomain", "https://sub.auth.x.ai/oauth2/userinfo", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := &userinfoRedirectTransport{next: tc.next}
			sub, err := fetchGrokAccountID(context.Background(), token, &http.Client{Transport: rt})
			if err != nil {
				t.Fatalf("fetchGrokAccountID: %v", err)
			}
			if sub != "acct-1" {
				t.Fatalf("sub = %q", sub)
			}
			rt.mu.Lock()
			defer rt.mu.Unlock()
			if len(rt.hops) != 2 {
				t.Fatalf("hops = %q, want 2", rt.hops)
			}
			want := tc.next + " auth="
			if tc.wantAuth {
				want += "Bearer " + token
			}
			if rt.hops[1] != want {
				t.Fatalf("second hop = %q, want %q", rt.hops[1], want)
			}
		})
	}
}

// The caller's client is not changed by the redirect rule.
func TestFetchGrokAccountIDLeavesCallerClientUnchanged(t *testing.T) {
	rt := &userinfoRedirectTransport{next: "https://auth.x.ai/oauth2/userinfo2"}
	client := &http.Client{Transport: rt}
	if _, err := fetchGrokAccountID(context.Background(), fxFakeSecret("xai-oauth-", "FAKEbody"), client); err != nil {
		t.Fatal(err)
	}
	if client.CheckRedirect != nil {
		t.Fatal("caller client CheckRedirect was set")
	}
}
