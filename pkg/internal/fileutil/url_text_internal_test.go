package fileutil

import (
	"errors"
	"net/url"
	"testing"
)

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

// WithURLText keeps the net.Error view and wraps only a URL that needs it.
func TestWithURLTextShapes(t *testing.T) {
	clean := &url.Error{Op: "Get", URL: "https://api.test.com/v1", Err: timeoutErr{}}
	if WithURLText(clean) != error(clean) {
		t.Fatal("a URL without userinfo, query or fragment is wrapped")
	}
	if WithURLText(nil) != nil {
		t.Fatal("nil is wrapped")
	}
	plain := errors.New("x")
	if WithURLText(plain) != plain {
		t.Fatal("a non-url error is wrapped")
	}
	dirty := &url.Error{Op: "Get", URL: "https://api.test.com/v1?key=q-marker-7", Err: timeoutErr{}}
	got := WithURLText(dirty)
	var ne interface {
		Timeout() bool
		Temporary() bool
	}
	if !errors.As(got, &ne) || !ne.Timeout() || !ne.Temporary() {
		t.Fatalf("got %T, want the timeout view kept", got)
	}
	if got.Error() != `Get "https://api.test.com/v1": i/o timeout` {
		t.Fatalf("text = %q", got.Error())
	}
	var ue *url.Error
	if !errors.As(got, &ue) || ue != dirty {
		t.Fatal("the *url.Error is not reachable")
	}
	noTimeout := WithURLText(&url.Error{Op: "Get", URL: "https://a.test/?q=1", Err: errors.New("x")}).(interface {
		Timeout() bool
		Temporary() bool
	})
	if noTimeout.Timeout() || noTimeout.Temporary() {
		t.Fatal("a plain cause reports a timeout")
	}
	// an empty URL is left alone
	if s := ScrubURLText("t", &url.Error{Op: "Get", Err: errors.New("x")}); s != "t" {
		t.Fatalf("ScrubURLText = %q", s)
	}
}
