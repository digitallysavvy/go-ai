package xai

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

func TestResolvePreservesCallerHTTPClientFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	caller := &http.Client{
		Timeout:       19 * time.Second,
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	p, err := New(Config{
		Project:    "test-project",
		Location:   "global",
		HTTPClient: caller,
		AuthToken:  func(context.Context) (string, error) { return "tok", nil },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, client, err := p.resolve()
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	hc := client.HTTPClient()
	if hc.Timeout != 19*time.Second {
		t.Fatalf("Timeout = %v, want 19s", hc.Timeout)
	}
	if hc.Jar != jar {
		t.Fatal("Jar was dropped by googlevertex/xai")
	}
	if hc.CheckRedirect == nil {
		t.Fatal("CheckRedirect was dropped by googlevertex/xai")
	}
	if caller.Transport != nil {
		t.Fatal("caller HTTPClient.Transport was mutated")
	}
}
