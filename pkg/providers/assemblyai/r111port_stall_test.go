package assemblyai

import (
	"context"
	"crypto/sha1" //nolint:gosec // WebSocket accept key
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r111portDeaf is a WebSocket server that completes the handshake, sends one
// text frame, and then never reads: once the socket buffers fill, the
// client's writes block.
func r111portDeaf(t *testing.T, greeting []byte) string {
	t.Helper()
	var mu sync.Mutex
	var conns []net.Conn
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // RFC 6455 requires SHA-1 for Sec-WebSocket-Accept
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(h[:]) + "\r\n\r\n")
		_ = rw.Flush()
		frame := append([]byte{0x81, byte(len(greeting))}, greeting...)
		_, _ = conn.Write(frame)
		mu.Lock()
		conns = append(conns, conn)
		mu.Unlock()
	}))
	t.Cleanup(func() {
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
		ts.Close()
	})
	return strings.Replace(ts.URL, "http://", "ws://", 1)
}

type r111portEndless struct{ calls atomic.Int64 }

func (a *r111portEndless) Next(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.calls.Add(1)
	return make([]byte, 1<<20), nil
}
func (a *r111portEndless) Cancel(error) {}

// An abort while the audio write is blocked on a peer that stopped reading
// ends the stream without a Close call.
func TestR111portAbortWhileWriteBlocked(t *testing.T) {
	base := r111portDeaf(t, []byte(`{"type":"Begin","id":"s"}`))
	m := NewTranscriptionModel(New(Config{APIKey: "k", StreamingBaseURL: base}), ModelUniversal36Pro)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	audio := &r111portEndless{}
	rate := 16000
	res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}, AbortSignal: ctx,
	})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := res.Stream.Next(); err != nil || p.Type != provider.TranscriptionStreamPartTypeStreamStart {
		t.Fatalf("first part %v %v", p, err)
	}
	for last := int64(-1); last != audio.calls.Load(); {
		last = audio.calls.Load()
		time.Sleep(300 * time.Millisecond)
	}
	cancel()
	done := make(chan error, 1)
	go func() {
		for {
			if _, err := res.Stream.Next(); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Next still blocked 10 s after the abort")
	}
	_ = res.Stream.Close()
}

// A caller-controlled StreamingBaseURL only ever dials wss, or ws to a
// loopback host; userinfo is rejected, whatever the WHATWG parser makes of the
// spelling. Rejected means an error and no dial.
func TestR111portStreamingBaseURLRules(t *testing.T) {
	cases := []struct {
		base string
		ok   bool
	}{
		{"wss://streaming.assemblyai.com", true},
		{"https://streaming.assemblyai.com", true},
		{"ws://127.0.0.1:9", true},
		{"http://127.0.0.1:9", true},
		{"ws://[::1]:9", true},
		{"ws://[::ffff:127.0.0.1]:9", true},
		{"ws://localhost:9", true},
		{"ws://127.1:9", true},
		{"ws://2130706433:9", true},
		{"ws://evil.example", false},
		{"http://evil.example", false},
		{"ws://0.0.0.0:9", false},
		{"ws://127.0.0.1.evil.example", false},
		{"ws://127.0.0.1@evil.example", false},
		{"ws://evil.example#@127.0.0.1", false},
		{"ws://evil.example\\@127.0.0.1", false},
		{"ws://evil.example?@127.0.0.1", false},
		{"ws://user:pw@127.0.0.1:9", false},
		{"wss://user@streaming.assemblyai.com", false},
		{"ws://127.0.0.1\t.evil.example", false},
		{"ws://localhost%2eevil.example", false},
		{"ws://localhost.:9", false},
		{"ftp://127.0.0.1", false},
		{"file:///etc/passwd", false},
		{"//127.0.0.1", false},
		{"127.0.0.1:9", false},
	}
	for _, c := range cases {
		u, err := New(Config{APIKey: "k", StreamingBaseURL: c.base}).streamingWebSocketURL()
		if c.ok != (err == nil) {
			t.Errorf("%q: ok=%v err=%v url=%v", c.base, c.ok, err, u)
			continue
		}
		if err != nil && strings.Contains(err.Error(), "evil") {
			t.Errorf("%q: error repeats the URL: %v", c.base, err)
		}
		if err == nil && u.User != nil {
			t.Errorf("%q: userinfo kept", c.base)
		}
	}
}
