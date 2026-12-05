package deepgram

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
)

// TestStreamCloseContractFlux runs the shared Close / Next / cancel contract
// (pkg/internal/streamcontract) over the Flux transcription stream, the second
// stream type of this package. Reproduce it with
// go test -race -run 'StreamCloseContractFlux/fluxTranscriptionStream' ./pkg/providers/deepgram/
func TestStreamCloseContractFlux(t *testing.T) {
	streamcontract.Run(t, "fluxTranscriptionStream", func(t *testing.T) streamcontract.Subject {
		s := &fluxTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](context.Background())}
		go func() { defer s.CloseParts(); <-s.Context().Done() }()
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Release: func() { _ = s.Close() }}
	})
}

// waitGoroutinesAtMost yields until the goroutine count is back to base; the
// loop ends by the 10 s hang detector of the test, never by a sleep.
func r110s2WaitGoroutines(t *testing.T, base int) {
	t.Helper()
	for i := 0; runtime.NumGoroutine() > base; i++ {
		if i > 2_000_000 {
			buf := make([]byte, 1<<16)
			t.Fatalf("goroutines = %d, want <= %d\n%s", runtime.NumGoroutine(), base, buf[:runtime.Stack(buf, true)])
		}
		runtime.Gosched()
	}
}

// TestR110s2FluxStreamLeavesNoGoroutines closes 200 Flux streams in five
// different states (before the handshake completes, blocked in Next, during
// a keepalive, while audio is being sent, after a clean finish) and checks
// that every goroutine of the streams is gone, and that Err and Next answer
// after Close.
func TestR110s2FluxStreamLeavesNoGoroutines(t *testing.T) {
	timers := r110s2UseFakeTimers(t)
	stall := r110s2StallServer(t)
	base := runtime.NumGoroutine()
	for i := 0; i < 200; i++ {
		switch i % 5 {
		case 0: // Close before the handshake completes
			m := NewTranscriptionModel(New(Config{APIKey: "k", BaseURL: stall}), "flux-general-en")
			res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: r110s2NewAudio(), InputAudioFormat: r110s2PCM})
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Stream.Close()
			_ = res.Stream.Close()
			// Since r111 wsclose (stream contract, WS-4) the consumer's own
			// Close is not reported back as context.Canceled: Next ends and
			// Err stays nil. What must hold is that the closed stream never
			// looks finished: no part at all, and no Canceled error.
			parts, err := r110s2Drain(res.Stream)
			if len(parts) != 0 || errors.Is(err, context.Canceled) {
				t.Fatalf("a stream closed before the handshake gave parts %+v, err %v; want none and no Canceled", parts, err)
			}
		case 1: // Close while Next is blocked
			s := r110s2NewWS(t)
			res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{Audio: r110s2NewAudio()})
			<-timers
			if p, err := res.Stream.Next(); err != nil || p.Type != provider.TranscriptionStreamPartTypeStreamStart {
				t.Fatalf("first part = %+v, %v", p, err)
			}
			done := make(chan error, 1)
			go func() { _, err := res.Stream.Next(); done <- err }()
			_ = res.Stream.Close()
			if err := <-done; err == nil {
				t.Fatal("Next must fail after Close")
			}
			if _, err := res.Stream.Next(); err == nil {
				t.Fatal("Next after Close must fail")
			}
			_ = res.Stream.Err()
			s.close()
		case 2: // Close during a keepalive
			s := r110s2NewWS(t)
			res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{Audio: r110s2NewAudio()})
			fake := <-timers
			fake.fire()
			s.waitFrames(t, 1)
			_ = res.Stream.Close()
			fake.fire()
			s.close()
		case 3: // Close while audio is being sent
			s := r110s2NewWS(t)
			audio := r110s2NewAudio(make([]byte, 64), make([]byte, 64))
			res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{Audio: audio})
			<-timers
			s.waitFrames(t, 1)
			_ = res.Stream.Close()
			audio.waitCancelled(t)
			s.close()
		case 4: // a clean finish
			s := r110s2NewWS(t)
			res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{})
			<-timers
			parts := r110s2FinishAfterInput(t, s, res, nil)
			if last := parts[len(parts)-1]; last.Type != provider.TranscriptionStreamPartTypeFinish {
				t.Fatalf("last = %+v", last)
			}
			_ = res.Stream.Close()
			s.close()
		}
	}
	r110s2WaitGoroutines(t, base)
}

// TestR110s2FluxFailures covers the peer-side failures of the stream
// contract: a normal close before the input ends, an oversize frame, a
// malformed or mistyped JSON message and a server error message each end the
// stream with an error (and Err reports it after Close).
func TestR110s2FluxFailures(t *testing.T) {
	cases := []struct {
		name   string
		script func(t *testing.T, s *r110s2WS)
		want   string
	}{
		{"normal close before the input ends", func(t *testing.T, s *r110s2WS) { s.closeFrame(t, 1000, "bye") }, "closed unexpectedly (1000): bye"},
		{"abnormal close", func(t *testing.T, s *r110s2WS) { s.closeFrame(t, 1011, "boom") }, "closed unexpectedly (1011): boom"},
		{"oversize frame", func(t *testing.T, s *r110s2WS) {
			// A text frame header that claims 64 MiB (the limit is 32 MiB).
			s.write(t, []byte{0x81, 127, 0, 0, 0, 0, 0x04, 0, 0, 0})
		}, "Deepgram streaming WebSocket error."},
		{"malformed JSON", func(t *testing.T, s *r110s2WS) { s.text(t, "{not json") }, "{not json"},
		{"missing type", func(t *testing.T, s *r110s2WS) { s.message(t, map[string]interface{}{"kind": "x"}) }, "Type validation failed"},
		{"mistyped TurnInfo", func(t *testing.T, s *r110s2WS) {
			s.message(t, map[string]interface{}{"type": "TurnInfo", "event": "Update", "turn_index": "0"})
		}, "Type validation failed"},
		{"server error message", func(t *testing.T, s *r110s2WS) {
			s.message(t, map[string]interface{}{"type": "Error", "code": "SERVER_BUSY"})
		}, "SERVER_BUSY"},
		{"server error without text", func(t *testing.T, s *r110s2WS) { s.message(t, map[string]interface{}{"type": "Error"}) }, "Deepgram Flux streaming transcription failed."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := r110s2NewWS(t)
			audio := r110s2NewAudio()
			res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{Audio: audio})
			s.wait(t)
			tc.script(t, s)
			_, err := r110s2Drain(res.Stream)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			audio.waitCancelled(t)
			_ = res.Stream.Close()
			if res.Stream.Err() == nil {
				t.Fatal("Err must keep the failure after Close")
			}
			s.waitEnded(t)
		})
	}
}

// TestR110s2FluxCredentialNeverInTextOrURL builds the API key from parts and
// checks that it reaches the server only as the authorization header and the
// subprotocol, never in the dial URL, the request body, a warning or an error
// text (the failure paths: bad scheme, server error, abnormal close, refused
// connection).
func TestR110s2FluxCredentialNeverInTextOrURL(t *testing.T) {
	key := strings.Join([]string{"sk", "r110", "s2", "secret"}, "-")
	var observed []string
	record := func(label string, v interface{}) {
		b, _ := json.Marshal(v)
		observed = append(observed, label+": "+string(b))
	}

	s := r110s2NewWS(t)
	model := r110s2Model(s, "flux-general-multi", Config{APIKey: key})
	res, err := model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio: r110s2OneSecond(), InputAudioFormat: r110s2PCM,
		ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"smartFormat": true, "streaming": map[string]interface{}{"interimResults": true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	req, protocols := s.firstRequest(t)
	if req.Header.Get("Authorization") != "Token "+key || len(protocols) != 2 || protocols[1] != key {
		t.Fatalf("the key must reach the server in the header and the subprotocol: %v %v", req.Header, protocols)
	}
	record("request body", res.RequestBody)
	record("request url", req.URL.String())
	s.waitFor(t, r110s2CloseStreamSent)
	s.message(t, map[string]interface{}{"type": "Error", "description": "rejected"})
	parts, err := r110s2Drain(res.Stream)
	record("warnings", parts[0].Warnings)
	record("server error", errString(err))

	// A bad scheme in the call headers.
	_, err = model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio: r110s2NewAudio(), InputAudioFormat: r110s2PCM, Headers: map[string]string{"Authorization": "Basic " + key},
	})
	if err == nil {
		t.Fatal("a Basic authorization header must be rejected")
	}
	record("bad scheme", errString(err))

	// An abnormal close.
	s2 := r110s2NewWS(t)
	res2 := r110s2Start(t, s2, "flux-general-en", provider.TranscriptionStreamOptions{})
	_ = res2
	s2.waitFor(t, r110s2CloseStreamSent)
	s2.closeFrame(t, 1011, "")
	_, err = r110s2Drain(res2.Stream)
	record("abnormal close", errString(err))

	// A refused connection.
	dead := r110s2NewWS(t)
	deadModel := r110s2Model(dead, "flux-general-en", Config{APIKey: key})
	dead.close()
	res3, err := deadModel.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: r110s2NewAudio(), InputAudioFormat: r110s2PCM})
	if err == nil {
		_, err = r110s2Drain(res3.Stream)
	}
	if err == nil {
		t.Fatal("a refused connection must fail")
	}
	record("refused", errString(err))

	for _, text := range observed {
		if strings.Contains(text, key) {
			t.Errorf("the credential appears in %s", text)
		}
	}
	if len(observed) != 7 {
		t.Fatalf("observed %d values", len(observed))
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	var wrapped interface{ Unwrap() error }
	if errors.As(err, &wrapped) && wrapped.Unwrap() != nil {
		return err.Error() + " | " + wrapped.Unwrap().Error()
	}
	return err.Error()
}
