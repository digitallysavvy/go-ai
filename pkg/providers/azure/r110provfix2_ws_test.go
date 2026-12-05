package azure

import (
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

// r110provfix2Frames is the text of every frame the maiTestServer received.
func r110provfix2Frames(s *maiTestServer) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.rawReceived...)
}

func TestR110provfix2MaiSessionUpdateEncodeError(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	bad := map[string]interface{}{"cycle": cyc, "chan": make(chan int), "func": func() {}}
	for name, v := range bad {
		t.Run(name, func(t *testing.T) {
			server := newMAITestServer()
			defer server.close()
			server.toSend <- map[string]interface{}{"type": "session.created"}
			stream := newAzureMaiTranscriptionStream(context.Background(), azureMaiTranscriptionStreamConfig{
				url:           "ws" + strings.TrimPrefix(server.ts.URL, "http"),
				sessionUpdate: map[string]interface{}{"type": "session.update", "session": map[string]interface{}{"x": v}},
				audio:         newChanAudioStream([]byte{1}),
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
			if got := r110provfix2Frames(server); len(got) != 0 {
				t.Fatalf("server received %v, want no frames", got)
			}
		})
	}
}

func TestR110provfix2MaiSessionUpdateOrdinaryBytes(t *testing.T) {
	server := newMAITestServer()
	defer server.close()
	server.toSend <- map[string]interface{}{"type": "session.created"}
	stream := newAzureMaiTranscriptionStream(context.Background(), azureMaiTranscriptionStreamConfig{
		url:           "ws" + strings.TrimPrefix(server.ts.URL, "http"),
		sessionUpdate: map[string]interface{}{"session": map[string]interface{}{"b": 1, "a": math.NaN()}, "type": "session.update"},
		audio:         newChanAudioStream(),
	})
	defer stream.Close() //nolint:errcheck
	go func() {
		for {
			if _, err := stream.Next(); err != nil {
				return
			}
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for len(r110provfix2Frames(server)) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	want := `{"type":"session.update","session":{"a":null,"b":1}}`
	if got := r110provfix2Frames(server); len(got) == 0 || got[0] != want {
		t.Fatalf("session frame %v, want %s", got, want)
	}
}
