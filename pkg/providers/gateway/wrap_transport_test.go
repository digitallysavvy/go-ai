package gateway

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

func TestNewGatewayHTTPClientPreservesCallerFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	caller := &http.Client{
		Timeout:       16 * time.Second,
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	wrapped := newGatewayHTTPClient(caller, func(context.Context) (string, string, error) { return "tok", "api-key", nil })
	if wrapped.Timeout != 16*time.Second || wrapped.Jar != jar || wrapped.CheckRedirect == nil {
		t.Fatalf("wrapped client dropped caller fields: %+v", wrapped)
	}
	if caller.Transport != nil {
		t.Fatal("caller HTTPClient.Transport was mutated")
	}
}
