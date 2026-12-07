package anthropic

import (
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

func TestHTTPClientPreservesCallerFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	caller := &http.Client{
		Timeout:       12 * time.Second,
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	p := New(Config{Region: "us-east-1", BearerToken: "tok", HTTPClient: caller})
	wrapped := p.httpClient()
	if wrapped.Timeout != 12*time.Second || wrapped.Jar != jar || wrapped.CheckRedirect == nil {
		t.Fatalf("wrapped client dropped caller fields: %+v", wrapped)
	}
	if caller.Transport != nil {
		t.Fatal("caller HTTPClient.Transport was mutated")
	}
}
