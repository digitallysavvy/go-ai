package anthropicaws

import (
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

func TestNewPreservesCallerHTTPClientFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	caller := &http.Client{
		Timeout:       11 * time.Second,
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	p, err := New(Config{
		Region:      "us-east-1",
		WorkspaceID: "ws-test",
		APIKey:      "test-key",
		HTTPClient:  caller,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if p == nil {
		t.Fatal("nil provider")
	}
	if caller.Transport != nil {
		t.Fatal("caller HTTPClient.Transport was mutated")
	}
	if got := cloneHTTPClient(nil); got.Transport == nil {
		t.Fatal("cloneHTTPClient(nil) lost DefaultHTTPClient.Transport")
	}
}
