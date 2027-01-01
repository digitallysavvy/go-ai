package vercel

import (
	"context"
	"strings"
	"testing"
)

// A sandbox file is an HTTP response stream from the Vercel API, so the read
// is bounded like every other response body the SDK buffers. The limit is
// lowered here so the test does not move 2 GiB.
func TestSessionReadBinaryFileIsBounded(t *testing.T) {
	prev := maxSandboxFileReadBytes
	maxSandboxFileReadBytes = 4
	t.Cleanup(func() { maxSandboxFileReadBytes = prev })

	f := newFakeServer()
	defer f.Close()
	session := NewSession(newTestSandbox(t, f, "sbx_bound"))
	ctx := context.Background()
	if err := session.WriteBinaryFile(ctx, "/work/at", []byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	if err := session.WriteBinaryFile(ctx, "/work/over", []byte{1, 2, 3, 4, 5}); err != nil {
		t.Fatal(err)
	}

	got, err := session.ReadBinaryFile(ctx, "/work/at")
	if err != nil || string(got) != string([]byte{1, 2, 3, 4}) {
		t.Fatalf("file at the limit: %v, %v", got, err)
	}
	got, err = session.ReadBinaryFile(ctx, "/work/over")
	if err == nil {
		t.Fatalf("file over the limit read as %v", got)
	}
	if got != nil {
		t.Fatalf("over-limit read returned data %v", got)
	}
	if want := "Sandbox file /work/over exceeded maximum size of 4 bytes."; !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
}
