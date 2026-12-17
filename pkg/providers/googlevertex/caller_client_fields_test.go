package googlevertex

import (
	"errors"
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

// The ADC (OAuth) branch wraps the caller's client in the auth transport. It
// must keep the caller's Timeout, Jar and CheckRedirect, as the express
// branches do, and must not change the caller's client.
func TestADCClientKeepsCallerClientFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	stop := errors.New("caller redirect policy")
	caller := &http.Client{
		Timeout:       7 * time.Second,
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return stop },
	}
	before := *caller
	p, err := New(Config{Project: "p", Location: "us-central1", AccessToken: "token-FAKE", HTTPClient: caller})
	if err != nil {
		t.Fatal(err)
	}
	got := p.httpClient
	if got == caller {
		t.Fatal("the caller's client was used as is (no auth transport)")
	}
	if got.Timeout != 7*time.Second {
		t.Errorf("Timeout = %v, want 7s", got.Timeout)
	}
	if got.Jar != jar {
		t.Errorf("Jar = %v, want the caller's jar", got.Jar)
	}
	if got.CheckRedirect == nil || got.CheckRedirect(nil, nil) != stop {
		t.Error("CheckRedirect is not the caller's")
	}
	if caller.Timeout != before.Timeout || caller.Jar != before.Jar || caller.Transport != before.Transport {
		t.Error("the caller's client was changed")
	}
}
