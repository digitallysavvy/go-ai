package testseam

import "testing"

func TestVertexLiveOriginHookAndRestore(t *testing.T) {
	if got := VertexLiveOrigin("http://x"); got != "" {
		t.Fatalf("no hook: %q", got)
	}
	restore := SetVertexLiveOrigin(func(b string) string { return "ws" + b[len("http"):] })
	if got := VertexLiveOrigin("http://127.0.0.1:1"); got != "ws://127.0.0.1:1" {
		t.Fatalf("hook: %q", got)
	}
	inner := SetVertexLiveOrigin(nil)
	if got := VertexLiveOrigin("http://x"); got != "" {
		t.Fatalf("nil hook: %q", got)
	}
	inner()
	if got := VertexLiveOrigin("http://y"); got != "ws://y" {
		t.Fatalf("restored outer hook: %q", got)
	}
	restore()
	if got := VertexLiveOrigin("http://x"); got != "" {
		t.Fatalf("restored: %q", got)
	}
}
