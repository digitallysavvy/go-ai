package elevenlabs

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func r110provfix2SpeechServer() (*httptest.Server, func() []string) {
	var mu sync.Mutex
	var raw []string
	ts := httptest.NewServer(websocket.Server{Handler: func(c *websocket.Conn) {
		for {
			var s string
			if websocket.Message.Receive(c, &s) != nil {
				return
			}
			mu.Lock()
			raw = append(raw, s)
			mu.Unlock()
		}
	}})
	return ts, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), raw...) }
}

func r110provfix2SpeechStream(t *testing.T, serverURL string, init map[string]interface{}) *elevenLabsSpeechStream {
	t.Helper()
	u, err := url.Parse("ws" + strings.TrimPrefix(serverURL, "http"))
	if err != nil {
		t.Fatal(err)
	}
	text := speechTexts()
	text.block = true
	return newElevenLabsSpeechStream(context.Background(), speechStreamConfig{
		url: u, protocol: &singleContextProtocol{init: init, voice: "v"}, text: text,
	})
}

// An init message with a value that cannot be encoded fails the stream and
// sends no frame; an ordinary one is byte-identical to the unchecked encoder.
func TestR110provfix2SpeechInitMessageEncodeError(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	bad := map[string]interface{}{"cycle": cyc, "chan": make(chan int), "func": func() {}}
	for name, v := range bad {
		t.Run(name, func(t *testing.T) {
			ts, frames := r110provfix2SpeechServer()
			defer ts.Close()
			stream := r110provfix2SpeechStream(t, ts.URL, map[string]interface{}{"voice_settings": map[string]interface{}{"x": v}})
			defer stream.Close() //nolint:errcheck
			done := make(chan error, 1)
			go func() {
				for {
					if _, err := stream.Next(); err != nil {
						done <- err
						return
					}
				}
			}()
			select {
			case err := <-done:
				if err == nil || errors.Is(err, io.EOF) {
					t.Fatalf("Next error = %v, want an encode error", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("stream did not end")
			}
			time.Sleep(50 * time.Millisecond)
			if got := frames(); len(got) != 0 {
				t.Fatalf("server received %v, want no frames", got)
			}
		})
	}
}

func TestR110provfix2SpeechInitMessageOrdinaryBytes(t *testing.T) {
	ts, frames := r110provfix2SpeechServer()
	defer ts.Close()
	stream := r110provfix2SpeechStream(t, ts.URL, map[string]interface{}{"voice_settings": map[string]interface{}{"b": 1, "a": math.NaN()}})
	defer stream.Close() //nolint:errcheck
	go func() {
		for {
			if _, err := stream.Next(); err != nil {
				return
			}
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for len(frames()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	got := frames()
	if len(got) == 0 {
		t.Fatal("no init frame")
	}
	want := `{"voice_settings":{"a":null,"b":1}}`
	if got[0] != want {
		t.Fatalf("init frame\n got %s\nwant %s", got[0], want)
	}
}
