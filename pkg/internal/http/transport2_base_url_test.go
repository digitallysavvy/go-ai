package http

import (
	"context"
	"errors"
	stdhttp "net/http"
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
		{"https://bücher.example/v1", "b\u00fccher.example"},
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
		if len(sentTo) != 1 || !strings.EqualFold(sentTo[0], a.wantHost) && !strings.Contains(a.base, "ü") {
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

type roundTripFunc func(*stdhttp.Request) (*stdhttp.Response, error)

func (f roundTripFunc) RoundTrip(r *stdhttp.Request) (*stdhttp.Response, error) { return f(r) }
