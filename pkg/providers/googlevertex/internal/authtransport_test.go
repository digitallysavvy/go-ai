package internal

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// fakeToken is a visibly fake bearer token (AGENTS.md: mock credentials).
func fakeToken(body string) string { return "FAKE-" + body }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type closeTracker struct {
	io.Reader
	closed int
}

func (c *closeTracker) Close() error { c.closed++; return nil }

type ctxKey struct{}

// recorder is a base transport that remembers the request it was given.
type recorder struct {
	got  *http.Request
	err  error
	call int
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.call++
	r.got = req
	if r.err != nil {
		return nil, r.err
	}
	return &http.Response{StatusCode: 200, Body: http.NoBody, Request: req}, nil
}

func newReq(t *testing.T, rawURL string, hdr map[string]string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, rawURL, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return req
}

func constToken(tok string, calls *int) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		if calls != nil {
			*calls++
		}
		return tok, nil
	}
}

func TestRoundTripAuthorization(t *testing.T) {
	tok := fakeToken("one")
	tests := []struct {
		name         string
		override     bool
		header       map[string]string
		wantAuth     string
		wantTokenUse bool
	}{
		{"no header gets bearer", false, nil, "Bearer " + tok, true},
		{"caller header wins", false, map[string]string{"Authorization": "Bearer caller"}, "Bearer caller", false},
		{"caller header wins, lower-case key", false, map[string]string{"authorization": "Basic abc"}, "Basic abc", false},
		{"override replaces caller header", true, map[string]string{"Authorization": "Bearer caller"}, "Bearer " + tok, true},
		{"override with no header", true, nil, "Bearer " + tok, true},
		{"other headers untouched", false, map[string]string{"X-Goog-User-Project": "p"}, "Bearer " + tok, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := &recorder{}
			calls := 0
			tr := &AuthTransport{Base: base, TokenFunc: constToken(tok, &calls), OverrideAuthorization: tt.override}
			req := newReq(t, "https://aiplatform.example/v1/x", tt.header)
			orig := req.Header.Clone()

			resp, err := tr.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != 200 || base.call != 1 {
				t.Fatalf("status %d, base calls %d", resp.StatusCode, base.call)
			}
			if got := base.got.Header.Get("Authorization"); got != tt.wantAuth {
				t.Fatalf("Authorization = %q, want %q", got, tt.wantAuth)
			}
			if (calls == 1) != tt.wantTokenUse || calls > 1 {
				t.Fatalf("TokenFunc calls = %d, want used=%v", calls, tt.wantTokenUse)
			}
			if base.got == req {
				t.Fatal("the base transport must get a clone, not the caller's request")
			}
			// The caller's request is never mutated (RoundTripper contract).
			if len(req.Header) != len(orig) || req.Header.Get("Authorization") != orig.Get("Authorization") {
				t.Fatalf("request header mutated: %v -> %v", orig, req.Header)
			}
			if k := base.got.Header.Get("X-Goog-User-Project"); tt.header["X-Goog-User-Project"] != k {
				t.Fatalf("X-Goog-User-Project = %q", k)
			}
			if strings.Contains(base.got.URL.String(), tok) {
				t.Fatal("token leaked into the URL")
			}
		})
	}
}

func TestRoundTripPassesRequestContextToTokenFunc(t *testing.T) {
	base := &recorder{}
	var seen any
	tr := &AuthTransport{Base: base, TokenFunc: func(ctx context.Context) (string, error) {
		seen = ctx.Value(ctxKey{})
		return fakeToken("ctx"), nil
	}}
	req := newReq(t, "https://aiplatform.example/", nil)
	req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, "marker"))
	if _, err := tr.RoundTrip(req); err != nil {
		t.Fatal(err)
	}
	if seen != "marker" {
		t.Fatalf("TokenFunc ctx value = %v", seen)
	}
	if base.got.Context().Value(ctxKey{}) != "marker" {
		t.Fatal("clone lost the request context")
	}
}

func TestRoundTripTokenErrorIsFetchRejectionAndClosesBody(t *testing.T) {
	cause := errors.New("credentials unavailable")
	base := &recorder{}
	tr := &AuthTransport{Base: base, TokenFunc: func(context.Context) (string, error) { return "", cause }}
	req := newReq(t, "https://aiplatform.example/", nil)
	body := &closeTracker{Reader: strings.NewReader("{}")}
	req.Body = body

	resp, err := tr.RoundTrip(req)
	if resp != nil || err == nil {
		t.Fatalf("resp=%v err=%v", resp, err)
	}
	if base.call != 0 {
		t.Fatal("the base transport ran although no token could be resolved: an unauthenticated request was sent")
	}
	var rej *internalhttp.FetchRejection
	if !errors.As(err, &rej) || !errors.Is(err, cause) {
		t.Fatalf("err = %v (%T), want a FetchRejection wrapping the cause", err, err)
	}
	if body.closed != 1 {
		t.Fatalf("request body closed %d times, want 1", body.closed)
	}
}

func TestRoundTripTokenErrorAlreadyRejectedIsNotDoubleWrapped(t *testing.T) {
	inner := internalhttp.RejectFetch(errors.New("boom"))
	tr := &AuthTransport{Base: &recorder{}, TokenFunc: func(context.Context) (string, error) { return "", inner }}
	_, err := tr.RoundTrip(newReq(t, "https://aiplatform.example/", nil))
	if err != inner {
		t.Fatalf("err = %v, want the same FetchRejection", err)
	}
}

func TestRoundTripBaseErrorClosesBodyAndIsReturnedAsIs(t *testing.T) {
	baseErr := errors.New("dial failed")
	tr := &AuthTransport{Base: &recorder{err: baseErr}, TokenFunc: constToken(fakeToken("b"), nil)}
	req := newReq(t, "https://aiplatform.example/", nil)
	body := &closeTracker{Reader: strings.NewReader("{}")}
	req.Body = body
	_, err := tr.RoundTrip(req)
	if err != baseErr {
		t.Fatalf("err = %v, want the base error unchanged", err)
	}
	if body.closed != 1 {
		t.Fatalf("body closed %d times, want 1", body.closed)
	}
}

func TestRoundTripNilBodyOnErrorDoesNotPanic(t *testing.T) {
	tr := &AuthTransport{Base: &recorder{}, TokenFunc: func(context.Context) (string, error) { return "", errors.New("x") }}
	req := newReq(t, "https://aiplatform.example/", nil)
	req.Body = nil
	if _, err := tr.RoundTrip(req); err == nil {
		t.Fatal("want error")
	}
}

func TestRoundTripSuccessLeavesBodyToBase(t *testing.T) {
	tr := &AuthTransport{Base: &recorder{}, TokenFunc: constToken(fakeToken("ok"), nil)}
	req := newReq(t, "https://aiplatform.example/", nil)
	body := &closeTracker{Reader: strings.NewReader("{}")}
	req.Body = body
	if _, err := tr.RoundTrip(req); err != nil {
		t.Fatal(err)
	}
	if body.closed != 0 {
		t.Fatalf("a successful round trip closed the body %d times itself", body.closed)
	}
}

// A redirect hop to another origin must not get the token: the token would
// otherwise follow a redirect to an attacker-controlled host.
func TestRoundTripRedirectHops(t *testing.T) {
	first := newReq(t, "https://aiplatform.example/v1/x", nil)
	mkHop := func(to string, prev *http.Request) *http.Request {
		hop := newReq(t, to, nil)
		hop.URL, _ = url.Parse(to)
		hop.Response = &http.Response{StatusCode: 302, Request: prev}
		return hop
	}
	tests := []struct {
		name      string
		hop       *http.Request
		wantToken bool
	}{
		{"cross-origin host", mkHop("https://evil.example/steal", first), false},
		{"cross-origin scheme", mkHop("http://aiplatform.example/x", first), false},
		{"cross-origin port", mkHop("https://aiplatform.example:8443/x", first), false},
		{"same origin hop", mkHop("https://aiplatform.example/v1/y", first), true},
		{"A -> B -> A", mkHop("https://aiplatform.example/z", mkHop("https://evil.example/", first)), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := &recorder{}
			calls := 0
			tr := &AuthTransport{Base: base, TokenFunc: constToken(fakeToken("hop"), &calls), OverrideAuthorization: true}
			if _, err := tr.RoundTrip(tt.hop); err != nil {
				t.Fatal(err)
			}
			got := base.got.Header.Get("Authorization")
			if tt.wantToken != (got != "") || tt.wantToken != (calls == 1) {
				t.Fatalf("Authorization = %q, token calls = %d, wantToken = %v", got, calls, tt.wantToken)
			}
		})
	}
}

func TestRoundTripCrossOriginHopBaseErrorStillClosesBody(t *testing.T) {
	first := newReq(t, "https://aiplatform.example/", nil)
	hop := newReq(t, "https://evil.example/", nil)
	hop.Response = &http.Response{Request: first}
	body := &closeTracker{Reader: strings.NewReader("{}")}
	hop.Body = body
	tr := &AuthTransport{Base: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("x") }), TokenFunc: constToken("t", nil)}
	if _, err := tr.RoundTrip(hop); err == nil {
		t.Fatal("want error")
	}
	if body.closed != 1 {
		t.Fatalf("body closed %d times", body.closed)
	}
}
