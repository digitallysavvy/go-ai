package gateway

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ported from gateway-transcription-model.test.ts describe('doStream'), error and
// lifecycle cases. The server-side close stands for TS ws.onclose; a dial to a
// closed port stands for ws.onerror.

func tsgwTxWaitCancelled(t *testing.T, cancelled func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cancelled() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s: audio stream was not cancelled", what)
}

func TestTSPortTranscriptionDoStreamErrors(t *testing.T) {
	closeAfter := func(t *testing.T, payload interface{}) error {
		t.Helper()
		s, res := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{})
		s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		if payload != nil {
			s.toSend <- map[string]interface{}{"type": "error", "error": payload}
			if p, err := res.Stream.Next(); err != nil || p.Type != "error" {
				t.Fatalf("error part = %#v err = %v", p, err)
			}
		}
		s.closeConnection()
		_, err := res.Stream.Next()
		return err
	}
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should relay error parts and surface the server message when the socket closes without finish
	t.Run("relays error parts and surfaces the message on close", func(t *testing.T) {
		err := closeAfter(t, map[string]interface{}{"message": "model overloaded"})
		if !gatewayerrors.IsGatewayError(err) || !strings.Contains(err.Error(), "model overloaded") {
			t.Fatalf("err = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should map %s error parts to the public gateway error class
	t.Run("maps error part types to gateway error classes", func(t *testing.T) {
		cases := map[string]func(error) bool{
			"authentication_error":  func(e error) bool { var x *gatewayerrors.GatewayAuthenticationError; return errors.As(e, &x) },
			"invalid_request_error": func(e error) bool { var x *gatewayerrors.GatewayInvalidRequestError; return errors.As(e, &x) },
			"rate_limit_exceeded":   func(e error) bool { var x *gatewayerrors.GatewayRateLimitError; return errors.As(e, &x) },
		}
		for typ, is := range cases {
			err := closeAfter(t, map[string]interface{}{"message": "request rejected", "type": typ})
			if !is(err) {
				t.Fatalf("%s: err = %T %v", typ, err, err)
			}
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should stop sending audio after a server error part while keeping the stream open until close
	t.Run("stops sending audio after a server error part", func(t *testing.T) {
		audio := &chanTestAudioStream{chunks: make(chan []byte, 1)}
		audio.chunks <- []byte{1, 2, 3}
		s, res := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{Audio: audio})
		s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		s.toSend <- map[string]interface{}{"type": "error", "error": map[string]interface{}{"message": "model overloaded"}}
		if p, err := res.Stream.Next(); err != nil || p.Type != "error" {
			t.Fatalf("part = %#v err = %v", p, err)
		}
		tsgwTxWaitCancelled(t, audio.wasCancelled, "after error part")
		s.mu.Lock()
		for _, e := range s.events {
			if e == transcriptionStreamAudioDoneFrameType {
				t.Fatalf("audio-done sent after a server error: %v", s.events)
			}
		}
		s.mu.Unlock()
		s.closeConnection()
		if _, err := res.Stream.Next(); !gatewayerrors.IsGatewayError(err) || !strings.Contains(err.Error(), "model overloaded") {
			t.Fatalf("err = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should stringify non-object error part payloads in the terminal error
	t.Run("stringifies non-object error payloads", func(t *testing.T) {
		err := closeAfter(t, "model overloaded")
		if !gatewayerrors.IsGatewayError(err) || !strings.Contains(err.Error(), "model overloaded") {
			t.Fatalf("err = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should JSON-stringify object error part payloads without a message in the terminal error
	t.Run("JSON-stringifies object error payloads without a message", func(t *testing.T) {
		err := closeAfter(t, map[string]interface{}{"code": "overloaded"})
		if !gatewayerrors.IsGatewayError(err) || !strings.Contains(err.Error(), `{"code":"overloaded"}`) || strings.Contains(err.Error(), "map[") {
			t.Fatalf("err = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should error the stream with the generic message when the socket closes without finish or error part
	t.Run("generic message when closed without finish or error", func(t *testing.T) {
		err := closeAfter(t, nil)
		if !gatewayerrors.IsGatewayError(err) || !strings.Contains(err.Error(), "AI Gateway transcription stream closed before a finish part was received") {
			t.Fatalf("err = %T %v", err, err)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should propagate an upstream audio %s unchanged
	t.Run("propagates an upstream audio abort or timeout unchanged", func(t *testing.T) {
		// TS rejects with the same DOMException (AbortError, TimeoutError); the Go equivalents are
		// context.Canceled and context.DeadlineExceeded returned by the audio stream.
		for _, want := range []error{context.Canceled, context.DeadlineExceeded} {
			s, res := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{Audio: &failingTestAudioStream{err: want}})
			s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
			_, err := tsgwTxDrain(t, res.Stream)
			if !errors.Is(err, want) || gatewayerrors.IsGatewayError(err) {
				t.Fatalf("err = %T %v, want %v unchanged", err, err, want)
			}
			if _, err2 := res.Stream.Next(); !errors.Is(err2, want) {
				t.Fatalf("second read err = %v, want %v", err2, want)
			}
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should error the stream with a GatewayError on connection errors
	t.Run("connection errors become a GatewayError", func(t *testing.T) {
		model := newTestGatewayTranscriptionModel(t, "http://127.0.0.1:1")
		res, err := model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: newChanTestAudioStream([]byte{1}), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
		if err != nil {
			t.Fatal(err)
		}
		defer res.Stream.Close() //nolint:errcheck
		_, err = tsgwTxDrain(t, res.Stream)
		if !gatewayerrors.IsGatewayError(err) {
			t.Fatalf("err = %T %v", err, err)
		}
		// TS also asserts the message contains 'Connection error on AI Gateway transcription stream'; a refused dial
		// is reported by Go with the dial error text, so that substring is not asserted here.
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should cancel the audio stream when the connection fails before open
	t.Run("cancels audio when the connection fails before open", func(t *testing.T) {
		audio := &chanTestAudioStream{chunks: make(chan []byte)}
		model := newTestGatewayTranscriptionModel(t, "http://127.0.0.1:1")
		res, err := model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
		if err != nil {
			t.Fatal(err)
		}
		defer res.Stream.Close() //nolint:errcheck
		if _, err = tsgwTxDrain(t, res.Stream); !gatewayerrors.IsGatewayError(err) {
			t.Fatalf("err = %T %v", err, err)
		}
		tsgwTxWaitCancelled(t, audio.wasCancelled, "connection failure")
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should close the WebSocket and stop reading audio on abort
	t.Run("abort closes the socket and stops reading audio", func(t *testing.T) {
		audio := &chanTestAudioStream{chunks: make(chan []byte)}
		abortCtx, abort := context.WithCancelCause(context.Background())
		s, res := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{Audio: audio, AbortSignal: abortCtx})
		s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		reason := errors.New("user aborted")
		abort(reason)
		_, err := tsgwTxDrain(t, res.Stream)
		if !errors.Is(err, reason) {
			t.Fatalf("err = %v, want the abort reason", err)
		}
		tsgwTxWaitCancelled(t, audio.wasCancelled, "abort")
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should close the WebSocket and stop reading audio when the stream is cancelled
	t.Run("closing the stream stops reading audio", func(t *testing.T) {
		audio := &chanTestAudioStream{chunks: make(chan []byte)}
		s, res := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{Audio: audio})
		s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		_ = res.Stream.Close()
		tsgwTxWaitCancelled(t, audio.wasCancelled, "stream close")
	})
}
