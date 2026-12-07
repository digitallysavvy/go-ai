package googlevertex

import (
	"context"
	stdhttp "net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

func TestNewPreservesCallerHTTPClientFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	caller := &stdhttp.Client{
		Timeout:       13 * time.Second,
		Jar:           jar,
		CheckRedirect: func(*stdhttp.Request, []*stdhttp.Request) error { return stdhttp.ErrUseLastResponse },
	}
	p, err := New(Config{
		Project:    "test-project",
		Location:   "us-central1",
		HTTPClient: caller,
		AuthToken:  func(context.Context) (string, error) { return "tok", nil },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if p.httpClient.Timeout != 13*time.Second {
		t.Fatalf("Timeout = %v, want 13s", p.httpClient.Timeout)
	}
	if p.httpClient.Jar != jar {
		t.Fatal("Jar was dropped by googlevertex.New")
	}
	if p.httpClient.CheckRedirect == nil {
		t.Fatal("CheckRedirect was dropped by googlevertex.New")
	}
	if caller.Transport != nil {
		t.Fatal("caller HTTPClient.Transport was mutated")
	}
}
