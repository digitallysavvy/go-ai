package assemblyai

// Every socket write of the AssemblyAI transcription stream and what bounds it
// when the peer stops reading (full TCP window):
//
//	audio chunk (pumpAudio)   websocket.Message.Send, no ctx     nothing but the write deadline that run's defer sets
//	                                                              (2.6 s after the run loop ends); nobody waits on the
//	                                                              pump goroutine: Next waits for run, and run ends on ctx
//	Terminate after the audio pumpAudio, same                     same
//	Terminate on cancel/abort run's defer, after SetWriteDeadline 2.6 s write deadline
//	pong                      reader goroutine (HandleFrame)      the same deadline (run does not wait for the reader)
//
// And the reverse: a reader blocked on a peer that never sends and never
// closes ends with the context (Close, abort), which closes the socket.

import (
	"context"
	"crypto/sha1" //nolint:gosec // WebSocket accept key
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r111port2Server completes the handshake, writes the frames from its own
// goroutine after a second (so the client's writes can outgrow the buffers),
// and never reads.
func r111port2Server(t *testing.T, frames ...[]byte) string {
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
		_, _ = conn.Write(append([]byte{0x81, byte(len(`{"type":"Begin","id":"s"}`))}, `{"type":"Begin","id":"s"}`...))
		mu.Lock()
		conns = append(conns, conn)
		mu.Unlock()
		go func() {
			time.Sleep(time.Second)
			for _, f := range frames {
				if _, err := conn.Write(f); err != nil {
					return
				}
			}
		}()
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

type r111port2Silent struct{}

func (r111port2Silent) Next(ctx context.Context) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (r111port2Silent) Cancel(error) {}

func r111port2Open(t *testing.T, base string, audio provider.AudioStream, abort context.Context) provider.TranscriptionStream {
	t.Helper()
	rate := 16000
	res, err := NewTranscriptionModel(New(Config{APIKey: "k", StreamingBaseURL: base}), ModelUniversal36Pro).DoStream(context.Background(),
		&provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}, AbortSignal: abort})
	if err != nil {
		t.Fatal(err)
	}
	return res.Stream
}

func r111port2Finish(t *testing.T, s provider.TranscriptionStream, closeIt bool) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if closeIt {
			_ = s.Close()
		}
		for {
			if _, err := s.Next(); err != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("Next / Close still blocked")
	}
	end := make(chan struct{})
	go func() { _ = s.Close(); close(end) }()
	select {
	case <-end:
	case <-time.After(15 * time.Second):
		t.Fatal("Close did not return")
	}
}

func TestR111port2SilentPeerEndsWithAbortAndClose(t *testing.T) {
	for _, how := range []string{"abort", "close"} {
		t.Run(how, func(t *testing.T) {
			abort, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := r111port2Open(t, r111port2Server(t), r111port2Silent{}, abort)
			if p, err := s.Next(); err != nil || p.Type != provider.TranscriptionStreamPartTypeStreamStart {
				t.Fatalf("first part %v %v", p, err)
			}
			if how == "abort" {
				cancel()
			}
			r111port2Finish(t, s, how == "close")
		})
	}
}

func TestR111port2CloseWhileAudioWriteBlocked(t *testing.T) {
	audio := &r111portEndless{}
	s := r111port2Open(t, r111port2Server(t), audio, nil)
	if p, err := s.Next(); err != nil || p.Type != provider.TranscriptionStreamPartTypeStreamStart {
		t.Fatalf("first part %v %v", p, err)
	}
	for last := int64(-1); last != audio.calls.Load(); {
		last = audio.calls.Load()
		time.Sleep(300 * time.Millisecond)
	}
	r111port2Finish(t, s, true)
}

func TestR111port2PongWriteBlocked(t *testing.T) {
	for _, how := range []string{"abort", "close"} {
		t.Run(how, func(t *testing.T) {
			ping := append([]byte{0x89, 125}, make([]byte, 125)...)
			var pings [][]byte
			for i := 0; i < 30000; i++ {
				pings = append(pings, ping)
			}
			abort, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := r111port2Open(t, r111port2Server(t, pings...), r111port2Silent{}, abort)
			if p, err := s.Next(); err != nil || p.Type != provider.TranscriptionStreamPartTypeStreamStart {
				t.Fatalf("first part %v %v", p, err)
			}
			time.Sleep(2500 * time.Millisecond)
			if how == "abort" {
				cancel()
			}
			r111port2Finish(t, s, how == "close")
		})
	}
}
