package deepgram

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
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r111portDeaf is a WebSocket server that completes the handshake and then
// never reads: once the socket buffers fill, the client's writes block.
func r111portDeaf(t *testing.T, greeting ...[]byte) (string, <-chan struct{}) {
	t.Helper()
	accepted := make(chan struct{}, 1)
	var mu sync.Mutex
	var conns []net.Conn
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // RFC 6455 requires SHA-1 for Sec-WebSocket-Accept
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(h[:]) + "\r\n"
		if p := strings.TrimSpace(strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",")[0]); p != "" {
			resp += "Sec-WebSocket-Protocol: " + p + "\r\n"
		}
		_, _ = rw.WriteString(resp + "\r\n")
		_ = rw.Flush()
		mu.Lock()
		conns = append(conns, conn)
		mu.Unlock()
		select {
		case accepted <- struct{}{}:
		default:
		}
		if len(greeting) > 0 {
			// Let the client's text write outgrow the socket buffers first;
			// the greeting is written from its own goroutine (it may block
			// when the client stops reading).
			go func() {
				time.Sleep(time.Second)
				for _, g := range greeting {
					if _, err := conn.Write(g); err != nil {
						return
					}
				}
			}()
		}
	}))
	t.Cleanup(func() {
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
		ts.Close()
	})
	return ts.URL, accepted
}

// r111portEndless is an AudioStream of 1 MiB chunks that never ends.
type r111portEndless struct {
	sent  chan struct{}
	calls atomic.Int64
}

func (a *r111portEndless) Next(ctx context.Context) ([]byte, error) {
	a.calls.Add(1)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case a.sent <- struct{}{}:
	default:
	}
	return make([]byte, 1<<20), nil
}
func (a *r111portEndless) Cancel(error) {}

// A peer that stops reading must not hold the stream's end hostage: an abort
// while the audio write is blocked ends the stream (Next returns) without a
// Close call.
func TestR111portFluxAbortWhileWriteBlocked(t *testing.T) {
	base, accepted := r111portDeaf(t)
	m := NewTranscriptionModel(New(Config{APIKey: "k", BaseURL: base}), "flux-general-en")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	audio := &r111portEndless{sent: make(chan struct{}, 1)}
	rate := 16000
	res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}, AbortSignal: ctx,
	})
	if err != nil {
		t.Fatal(err)
	}
	<-accepted
	if p, err := res.Stream.Next(); err != nil || p.Type != provider.TranscriptionStreamPartTypeStreamStart {
		t.Fatalf("first part %v %v", p, err)
	}
	// Let the sender fill the socket buffers and block.
	<-audio.sent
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

// r111portHugeText is a text stream of one 64 MiB part: the Speak write
// outgrows every socket buffer, so it blocks when the peer does not read.
type r111portHugeText struct{ done bool }

func (a *r111portHugeText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	if a.done {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	a.done = true
	return &provider.SpeechStreamTextPart{Text: strings.Repeat("a", 64<<20)}, nil
}
func (a *r111portHugeText) Cancel(error) {}

// The server ends the session (SessionMetadata) and stops reading while the
// text write is blocked: the clean close must not wait behind that write, and
// Close must return.
func TestR111portSpeechCleanCloseBehindBlockedWrite(t *testing.T) {
	base, accepted := r111portDeaf(t, r110s3Frame(0x1, []byte(`{"type":"SessionMetadata"}`)))
	m := NewSpeechModel(New(Config{APIKey: "k", BaseURL: base}), "flux")
	res, err := m.DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: &r111portHugeText{}, Voice: "haley"})
	if err != nil {
		t.Fatal(err)
	}
	<-accepted
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, err := res.Stream.Next(); err != nil {
				break
			}
		}
		_ = res.Stream.Close()
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("Next/Close still blocked 15 s after the server ended the session")
	}
}

// URLSearchParams serialization (application/x-www-form-urlencoded): only
// ASCII alphanumerics and *-._ stay, a space is +, every other byte is %XX
// (upper-case hex). The expected strings are the WHATWG results, not Go's.
func TestR111portFluxQueryEncodingIsURLSearchParams(t *testing.T) {
	warnings := []types.Warning{}
	got, err := fluxStreamingURL("https://api.deepgram.com", "flux-general-en", fluxEncodings["audio/pcm"], 16000,
		map[string]interface{}{"keyterm": "a~b!c(d)'e*f é&=#+%\x00/? 😀"}, &warnings)
	if err != nil {
		t.Fatal(err)
	}
	want := "wss://api.deepgram.com/v2/listen?model=flux-general-en&encoding=linear16&sample_rate=16000&keyterm=a%7Eb%21c%28d%29%27e*f+%C3%A9%26%3D%23%2B%25%00%2F%3F%C2%A0%F0%9F%98%80"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// TS warns for every streaming-speech option the socket rejects whose value is
// not null, an empty string included.
func TestR111portSpeechStreamWarnsForEmptyEncodingAndContainer(t *testing.T) {
	base, _ := r111portDeaf(t)
	for _, key := range []string{"encoding", "container"} {
		m := NewSpeechModel(New(Config{APIKey: "k", BaseURL: base}), "flux")
		res, err := m.DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{
			Text: &r111portHugeText{}, Voice: "haley",
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{key: ""}},
		})
		if err != nil {
			t.Fatal(err)
		}
		p, err := res.Stream.Next()
		if err != nil || p.Type != provider.SpeechStreamPartTypeStreamStart {
			t.Fatalf("%s: first part %v %v", key, p, err)
		}
		found := false
		for _, w := range p.Warnings {
			found = found || w.Feature == "providerOptions.deepgram."+key
		}
		if !found {
			t.Errorf("%s: no unsupported warning in %+v", key, p.Warnings)
		}
		_ = res.Stream.Close()
	}
}
