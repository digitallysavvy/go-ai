package gmicloud

import (
	stdhttp "net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

func TestWithGmicloudIncludeUsagePreservesCallerFields(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	caller := &stdhttp.Client{
		Timeout:       18 * time.Second,
		Jar:           jar,
		CheckRedirect: func(*stdhttp.Request, []*stdhttp.Request) error { return stdhttp.ErrUseLastResponse },
	}
	wrapped := withGmicloudIncludeUsage(caller)
	if wrapped.Timeout != 18*time.Second || wrapped.Jar != jar || wrapped.CheckRedirect == nil {
		t.Fatalf("wrapped client dropped caller fields: %+v", wrapped)
	}
	if caller.Transport != nil {
		t.Fatal("caller HTTPClient.Transport was mutated")
	}
}
