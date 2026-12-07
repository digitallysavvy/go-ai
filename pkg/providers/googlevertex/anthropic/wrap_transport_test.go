package anthropic

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

func TestGoogleVertexAnthropicHTTPClientPreservesCallerFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	caller := &http.Client{
		Timeout:       21 * time.Second,
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	p := CreateGoogleVertexAnthropic(Options{
		Project:    "test-project",
		Location:   "us-east5",
		HTTPClient: caller,
		AuthToken:  func(context.Context) (string, error) { return "tok", nil },
	})
	wrapped := p.httpClient("https://us-east5-aiplatform.googleapis.com/v1")
	if wrapped.Timeout != 21*time.Second || wrapped.Jar != jar || wrapped.CheckRedirect == nil {
		t.Fatalf("wrapped client dropped caller fields: %+v", wrapped)
	}
	if caller.Transport != nil {
		t.Fatal("caller HTTPClient.Transport was mutated")
	}
}
