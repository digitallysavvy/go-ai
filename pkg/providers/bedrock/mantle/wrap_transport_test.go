package mantle

import (
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

func TestWithAuthTransportPreservesCallerFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	caller := &http.Client{
		Timeout:       14 * time.Second,
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	wrapped := withAuthTransport(caller, ProviderSettings{APIKey: "tok"}, "us-east-1")
	if wrapped.Timeout != 14*time.Second || wrapped.Jar != jar || wrapped.CheckRedirect == nil {
		t.Fatalf("wrapped client dropped caller fields: %+v", wrapped)
	}
	if caller.Transport != nil {
		t.Fatal("caller HTTPClient.Transport was mutated")
	}
}
