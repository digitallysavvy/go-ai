package gateway

import (
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

func TestR110provfix2StartFrameEncodeError(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	bad := map[string]interface{}{"cycle": cyc, "chan": make(chan int), "func": func() {}}
	for name, v := range bad {
		t.Run(name, func(t *testing.T) {
			server := newGatewayTranscriptionTestServer(t)
			defer server.close()
			stream := newGatewayTranscriptionStream(context.Background(), gatewayTranscriptionStreamConfig{
				url:        "ws" + strings.TrimPrefix(server.ts.URL, "http"),
				startFrame: map[string]interface{}{"type": "start", "providerOptions": map[string]interface{}{"x": v}},
				audio:      newChanTestAudioStream([]byte{1}),
			})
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
			server.mu.Lock()
			defer server.mu.Unlock()
			if len(server.receivedText) != 0 || len(server.receivedAudio) != 0 {
				t.Fatalf("server received %v / %d audio frames, want none", server.receivedText, len(server.receivedAudio))
			}
		})
	}
}

func TestR110provfix2StartFrameOrdinaryBytes(t *testing.T) {
	server := newGatewayTranscriptionTestServer(t)
	defer server.close()
	stream := newGatewayTranscriptionStream(context.Background(), gatewayTranscriptionStreamConfig{
		url: "ws" + strings.TrimPrefix(server.ts.URL, "http"),
		startFrame: map[string]interface{}{
			"includeRawChunks": true,
			"providerOptions":  map[string]interface{}{"b": 1, "a": math.NaN()},
			"inputAudioFormat": map[string]interface{}{"rate": 16000, "type": "audio/pcm"},
			"type":             "start",
		},
		audio: newChanTestAudioStream(),
	})
	defer stream.Close() //nolint:errcheck
	server.waitForFrame(t, "start", 2*time.Second)
	want := `{"type":"start","inputAudioFormat":{"type":"audio/pcm","rate":16000},"providerOptions":{"a":null,"b":1},"includeRawChunks":true}`
	server.mu.Lock()
	defer server.mu.Unlock()
	if got := server.receivedText[0]; got != want {
		t.Fatalf("start frame\n got %s\nwant %s", got, want)
	}
}
