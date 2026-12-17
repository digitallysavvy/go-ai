//go:build tsportred

package http

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Red port (finding): when the server drops the connection while the source
// read for the next chunk is pending, net/http waits for its write loop,
// which is blocked in multipartBody.Read, so Client.DoJSON does not return
// and the source is not released; TS cancels the pending read and rejects.
// Fix: pkg/internal/http/multipart_stream.go should end the body when the
// request fails (for example by watching the request context or the
// transport's connection loss and closing the pipe and the source parts).

// TS case (red, no directive until fixed): packages/provider-utils/src/post-multipart-stream-to-api.test.ts :: postMultipartStreamToApi > cancels an in-flight source read when the request is abandoned mid-body
//
// A loopback server reads the preamble and the first file chunk, then drops
// the connection while the source read for the next chunk is pending.
func TestTSPortUT1MultipartReleasesSourceWhenAbandonedMidBody(t *testing.T) {
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	go func() { _, _ = pw.Write([]byte("first-chunk")) }() // one chunk, then the source stays open
	src := &closeTrackingReader{PipeReader: pr, closed: make(chan struct{})}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got []byte
		buf := make([]byte, 4096)
		for !bytes.Contains(got, []byte("first-chunk")) {
			n, err := r.Body.Read(buf)
			got = append(got, buf[:n]...)
			if err != nil {
				return
			}
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	srv.Start()
	defer srv.Close()
	client := NewClient(Config{BaseURL: srv.URL, HTTPClient: &http.Client{Transport: &http.Transport{}}})
	body, ct, err := NewMultipartStreamBody([]MultipartStreamPart{{IsFile: true, Name: "file", Filename: "batch.jsonl", Content: src}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		var out map[string]any
		done <- client.DoJSON(context.Background(), Request{Method: http.MethodPost, Path: "/files", Headers: map[string]string{"Content-Type": ct}, Body: body}, &out)
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("err = nil, want the dropped connection")
		}
	case <-time.After(10 * time.Second): // watchdog
		t.Fatal("the request did not return after the server dropped the connection mid-body (the transport waits for the stalled source read)")
	}
	ut1WaitClosed(t, src.closed)
}
