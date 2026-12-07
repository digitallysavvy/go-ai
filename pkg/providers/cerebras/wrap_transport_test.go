package cerebras

import (
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

func TestWithCerebrasTransformPreservesCallerFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	caller := &http.Client{
		Timeout:       15 * time.Second,
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	wrapped := withCerebrasTransform(caller)
	if wrapped.Timeout != 15*time.Second || wrapped.Jar != jar || wrapped.CheckRedirect == nil {
		t.Fatalf("wrapped client dropped caller fields: %+v", wrapped)
	}
	if caller.Transport != nil {
		t.Fatal("caller HTTPClient.Transport was mutated")
	}
}
