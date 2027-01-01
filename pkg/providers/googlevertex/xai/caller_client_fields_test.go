package xai

import (
	"errors"
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

// The Vertex xAI client wraps the caller's client in the header and auth
// transports. It must keep the caller's Timeout, Jar and CheckRedirect (the
// redirect policy still runs after the SDK's fetch redirect rule) and must
// not change the caller's client.
func TestClientKeepsCallerClientFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	stop := errors.New("caller redirect policy")
	calls := 0
	caller := &http.Client{
		Timeout: 7 * time.Second,
		Jar:     jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			calls++
			return stop
		},
	}
	before := *caller
	p, err := New(Config{Project: "p", Location: "global", AccessToken: "token-FAKE", HTTPClient: caller})
	if err != nil {
		t.Fatal(err)
	}
	_, client, err := p.resolve()
	if err != nil {
		t.Fatal(err)
	}
	got := client.HTTPClient()
	if got.Timeout != 7*time.Second {
		t.Errorf("Timeout = %v, want 7s", got.Timeout)
	}
	if got.Jar != jar {
		t.Errorf("Jar = %v, want the caller's jar", got.Jar)
	}
	req, _ := http.NewRequest(http.MethodGet, "https://aiplatform.googleapis.com/b", nil)
	via, _ := http.NewRequest(http.MethodGet, "https://aiplatform.googleapis.com/a", nil)
	if got.CheckRedirect == nil || got.CheckRedirect(req, []*http.Request{via}) != stop || calls != 1 {
		t.Error("CheckRedirect does not run the caller's policy")
	}
	if caller.Timeout != before.Timeout || caller.Jar != before.Jar || caller.Transport != before.Transport {
		t.Error("the caller's client was changed")
	}
}
