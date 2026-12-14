package http

import (
	"context"
	"errors"
	stdhttp "net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// A base URL that names no host fails every request of the client with an
// InvalidArgumentError on baseURL before anything is sent; the usual forms
// (loopback, dotless, IDN, userinfo, query, fragment, upper-case scheme, a
// proxy path prefix, unix, host.docker.internal) are sent to the right host.
func TestTransport2BaseURLWithoutHostFailsBeforeSending(t *testing.T) {
	type tc struct {
		base     string
		wantHost string // "" = rejected
	}
	rejected := []string{"https://", "https://:8080/v1", "/", "//", "https:///v1", "http://", "api.example.com/v1",
		"127.0.0.1:8080/v1", "localhost:11434", "https://api example.com/v1", "http://[::1", "http://[fe80::1%en0]:8080/v1"}
	accepted := []tc{
		{"http://localhost:11434/v1", "localhost:11434"},
		{"http://127.0.0.1:8080", "127.0.0.1:8080"},
		{"http://[::1]:1234/v1", "[::1]:1234"},
		{"http://dotless/v1", "dotless"},
		{"https://bücher.example/v1", "bücher.example"},
		{"https://user:pw@api.example.com/v1", "api.example.com"},
		{"https://api.example.com/v1?x=1", "api.example.com"},
		{"https://api.example.com/v1#frag", "api.example.com"},
		{"HTTPS://API.EXAMPLE.COM/v1", "API.EXAMPLE.COM"},
		{"https://proxy.example.com/prefix/openai/v1", "proxy.example.com"},
		{"http://unix/v1", "unix"},
		{"http://host.docker.internal:8000/v1", "host.docker.internal:8000"},
		{"//api.example.com/v1", "api.example.com"},
	}
	var sentTo []string
	var sent atomic.Int32
	rt := roundTripFunc(func(r *stdhttp.Request) (*stdhttp.Response, error) {
		sent.Add(1)
		sentTo = append(sentTo, r.URL.Host)
		return &stdhttp.Response{StatusCode: 200, Header: stdhttp.Header{}, Body: stdhttp.NoBody, Request: r}, nil
	})
	do := func(c *Client, which int) error {
		switch which {
		case 0:
			_, err := c.Do(context.Background(), Request{Method: stdhttp.MethodPost, Path: "/x"})
			return err
		case 1:
			_, err := c.DoStream(context.Background(), Request{Method: stdhttp.MethodPost, Path: "/x"})
			return err
		}
		return c.DoJSON(context.Background(), Request{Method: stdhttp.MethodGet, Path: "/x"}, &map[string]any{})
	}
	for _, base := range rejected {
		for which := 0; which < 3; which++ {
			sent.Store(0)
			c := NewClient(Config{BaseURL: base, HTTPClient: &stdhttp.Client{Transport: rt}, Headers: map[string]string{"X-Api-Key": "k"}})
			err := do(c, which)
			var ia *providererrors.InvalidArgumentError
			if !errors.As(err, &ia) || ia.Field != "baseURL" {
				t.Errorf("%q (call %d): err = %v, want an InvalidArgumentError on baseURL", base, which, err)
			}
			if sent.Load() != 0 {
				t.Errorf("%q (call %d): %d request(s) sent", base, which, sent.Load())
			}
		}
	}
	for _, a := range accepted {
		sentTo = nil
		c := NewClient(Config{BaseURL: a.base, HTTPClient: &stdhttp.Client{Transport: rt}})
		if err := do(c, 0); err != nil {
			t.Errorf("%q: %v", a.base, err)
			continue
		}
		if len(sentTo) != 1 || !strings.EqualFold(sentTo[0], a.wantHost) {
			t.Errorf("%q: sent to %v, want host %q", a.base, sentTo, a.wantHost)
		}
	}
	// an empty base URL keeps today's behaviour (the request path is the URL)
	sent.Store(0)
	c := NewClient(Config{HTTPClient: &stdhttp.Client{Transport: rt}})
	_, _ = c.Do(context.Background(), Request{Method: stdhttp.MethodGet, Path: "http://empty.example/x"})
	if sent.Load() != 1 {
		t.Errorf("empty base URL: %d requests, want 1", sent.Load())
	}
	// SetBaseURL is checked too
	c = NewClient(Config{BaseURL: "https://ok.example", HTTPClient: &stdhttp.Client{Transport: rt}})
	c.SetBaseURL("https://")
	sent.Store(0)
	if err := do(c, 0); err == nil || sent.Load() != 0 {
		t.Errorf("SetBaseURL(\"https://\"): err = %v, sent %d", err, sent.Load())
	}
}

func TestBaseURLFieldPreflight(t *testing.T) {
	const validBase = "https://configured.example/v1/"
	const noHostMessage = "baseURL must be an absolute URL that names a host (for example https://api.example.com/v1)"
	for _, tc := range []struct {
		name, field, base, wantField, wantMessage string
		setBaseURL, wantParseCause                bool
	}{
		{name: "default", base: "https://", wantField: "baseURL", wantMessage: noHostMessage},
		{name: "named", field: "videoBaseURL", base: "https://", wantField: "videoBaseURL", wantMessage: noHostMessage},
		{name: "parse cause", field: "modelURL", base: "http://[::1", wantField: "modelURL", wantMessage: "Invalid URL", wantParseCause: true},
		{name: "updated", field: "speechBaseURL", base: "https://", wantField: "speechBaseURL", wantMessage: noHostMessage, setBaseURL: true},
		{name: "valid", field: "embeddingBaseURL", base: validBase},
	} {
		for _, stream := range []bool{false, true} {
			mode := "/request"
			if stream {
				mode = "/stream"
			}
			t.Run(tc.name+mode, func(t *testing.T) {
				var headers, credentials, sent int
				cfg := Config{
					BaseURL:      tc.base,
					BaseURLField: tc.field,
					HeadersFunc: func() (map[string]string, error) {
						headers++
						return nil, nil
					},
					HeadersFuncCtx: func(context.Context) (map[string]string, error) {
						credentials++
						return nil, nil
					},
					HTTPClient: &stdhttp.Client{Transport: roundTripFunc(func(r *stdhttp.Request) (*stdhttp.Response, error) {
						sent++
						if r.URL.String() != validBase+"api/x" {
							return nil, errors.New("unexpected request URL")
						}
						return &stdhttp.Response{StatusCode: 200, Body: stdhttp.NoBody}, nil
					})},
				}
				if tc.setBaseURL {
					cfg.BaseURL = validBase
				}
				c := NewClient(cfg)
				if tc.setBaseURL {
					c.SetBaseURL(tc.base)
				}
				ctx := context.Background()
				req := Request{Method: stdhttp.MethodGet, Path: "api/x"}
				var err error
				if stream {
					var resp *stdhttp.Response
					resp, err = c.DoStream(ctx, req)
					if resp != nil {
						_ = resp.Body.Close()
					}
				} else {
					_, err = c.Do(ctx, req)
				}
				if tc.wantField == "" {
					if err != nil || headers != 1 || credentials != 1 || sent != 1 {
						t.Fatalf("valid request: err = %v, headers = %d, credentials = %d, sent = %d", err, headers, credentials, sent)
					}
					return
				}
				if headers != 0 || credentials != 0 || sent != 0 {
					t.Errorf("invalid request reached callbacks: headers = %d, credentials = %d, sent = %d", headers, credentials, sent)
				}
				var arg *providererrors.InvalidArgumentError
				if !errors.As(err, &arg) || arg.Field != tc.wantField || arg.Message != tc.wantMessage || err.Error() != tc.wantMessage {
					t.Fatalf("err = %v (%#v), want InvalidArgumentError on %q with message %q", err, arg, tc.wantField, tc.wantMessage)
				}
				if tc.wantParseCause {
					var parseErr *url.Error
					if !errors.As(arg, &parseErr) || parseErr.URL != tc.base {
						t.Fatalf("cause = %v, want parse error for %q", arg.Cause, tc.base)
					}
				} else if arg.Cause != nil {
					t.Errorf("cause = %v, want nil", arg.Cause)
				}
			})
		}
	}
}

type roundTripFunc func(*stdhttp.Request) (*stdhttp.Response, error)

func (f roundTripFunc) RoundTrip(r *stdhttp.Request) (*stdhttp.Response, error) { return f(r) }
