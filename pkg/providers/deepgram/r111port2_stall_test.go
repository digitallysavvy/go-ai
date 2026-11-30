package deepgram

// Every socket write of the four new streams, and what bounds it when the peer
// stops reading (full TCP window). Deepgram streams (Nova, Flux, speech) here;
// AssemblyAI has the same table in its own package.
//
//	write                       held across / waits behind          bound
//	Nova/Flux audio chunk       nothing (pumpAudio goroutine)       wsutil.Send: ctx (Close, abort, run end)
//	Nova KeepAlive              nothing                             wsutil.Send: ctx
//	Flux keep-alive silence     closeMu                             wsutil.Send: ctx
//	Flux/Nova CloseStream       closeMu (Flux)                      wsutil.Send: ctx
//	Nova/Flux close frame       run's defer (Next waits on it)      CloseNormal: 2 s write deadline
//	Nova/Flux pong              reader goroutine (HandleFrame)      the deadline CloseNormal sets (run does not wait for the reader)
//	speech Speak/Flush/Close/   writeMu                             ctx cancel -> AfterFunc closeConn(false):
//	  Configure keep-alive                                          deadline in the past ends the write
//	speech clean close frame    connClose Once                      2 s write deadline
//	speech pong                 reader goroutine                    same deadline (Close waits for the reader)
//
// And the reverse: a reader blocked on a peer that never sends and never
// closes ends with the context (Close, abort), which closes the socket.

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r111port2Silent is an AudioStream that waits for its context.
type r111port2Silent struct{}

func (r111port2Silent) Next(ctx context.Context) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (r111port2Silent) Cancel(error) {}

type r111port2Stream struct {
	next  func() error
	close func() error
}

// r111port2Open starts a stream of the kind against base; audio is used by
// the transcription kinds.
func r111port2Open(t *testing.T, kind, base string, audio provider.AudioStream, abort context.Context) r111port2Stream {
	t.Helper()
	rate := 16000
	switch kind {
	case "speech":
		res, err := NewSpeechModel(New(Config{APIKey: "k", BaseURL: base}), "flux").DoStreamSpeech(context.Background(),
			&provider.SpeechStreamOptions{Text: r111port2HangText{}, Voice: "haley", AbortSignal: abort})
		if err != nil {
			t.Fatal(err)
		}
		return r111port2Stream{func() error { _, err := res.Stream.Next(); return err }, res.Stream.Close}
	default:
		id := map[string]string{"nova": "nova-3", "flux": "flux-general-en"}[kind]
		res, err := NewTranscriptionModel(New(Config{APIKey: "k", BaseURL: base}), id).DoStream(context.Background(),
			&provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}, AbortSignal: abort})
		if err != nil {
			t.Fatal(err)
		}
		return r111port2Stream{func() error { _, err := res.Stream.Next(); return err }, res.Stream.Close}
	}
}

// r111port2HangText is a text stream with no part: it waits for its context.
type r111port2HangText struct{}

func (r111port2HangText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (r111port2HangText) Cancel(error) {}

// r111port2Drain reads until the stream ends and reports whether that
// happened within the hang detector.
func r111port2Drain(t *testing.T, s r111port2Stream, what string) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for s.next() == nil {
		}
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatalf("%s: Next still blocked", what)
	}
}

// A reader blocked on a peer that completed the handshake and then sent
// nothing, ever, ends with an abort and with Close (no server help).
func TestR111port2SilentPeerEndsWithAbortAndClose(t *testing.T) {
	for _, kind := range []string{"nova", "flux", "speech"} {
		for _, how := range []string{"abort", "close"} {
			t.Run(kind+"/"+how, func(t *testing.T) {
				base, accepted := r111portDeaf(t)
				abort, cancel := context.WithCancel(context.Background())
				defer cancel()
				s := r111port2Open(t, kind, base, r111port2Silent{}, abort)
				r111port2Accept(t, accepted)
				if how == "abort" {
					time.AfterFunc(200*time.Millisecond, cancel)
					r111port2Drain(t, s, "abort")
				} else {
					time.AfterFunc(200*time.Millisecond, func() { _ = s.close() })
					r111port2Drain(t, s, "close")
				}
				done := make(chan struct{})
				go func() { _ = s.close(); close(done) }()
				select {
				case <-done:
				case <-time.After(15 * time.Second):
					t.Fatal("Close did not return")
				}
				r111port2Settle(t)
			})
		}
	}
}

// Close (not only an abort) ends a transcription stream whose audio write is
// blocked on a peer that stopped reading.
func TestR111port2CloseWhileAudioWriteBlocked(t *testing.T) {
	for _, kind := range []string{"nova", "flux"} {
		t.Run(kind, func(t *testing.T) {
			base, accepted := r111portDeaf(t)
			audio := &r111portEndless{sent: make(chan struct{}, 1)}
			s := r111port2Open(t, kind, base, audio, nil)
			r111port2Accept(t, accepted)
			<-audio.sent
			for last := int64(-1); last != audio.calls.Load(); {
				last = audio.calls.Load()
				time.Sleep(300 * time.Millisecond)
			}
			done := make(chan struct{})
			go func() { _ = s.close(); close(done) }()
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("Close blocked behind the audio write")
			}
			if err := s.next(); err == nil || err == io.ErrUnexpectedEOF {
				// Next after Close ends the stream (error or EOF), never hangs.
				_ = err
			}
		})
	}
}

// The speech stream's blocked Speak write (writeMu held) does not hold up
// Close, an abort, a server Error message or a server close frame.
func TestR111port2SpeechBlockedSpeak(t *testing.T) {
	events := map[string][]byte{
		"close":      nil,
		"abort":      nil,
		"error":      r110s3Frame(0x1, []byte(`{"type":"Error","description":"boom"}`)),
		"closeFrame": r110s3Frame(0x8, append([]byte{0x03, 0xf3}, "bye"...)),
	}
	for name, frame := range events {
		t.Run(name, func(t *testing.T) {
			var greeting [][]byte
			if frame != nil {
				greeting = [][]byte{frame}
			}
			base, accepted := r111portDeaf(t, greeting...)
			abort, cancel := context.WithCancel(context.Background())
			defer cancel()
			res, err := NewSpeechModel(New(Config{APIKey: "k", BaseURL: base}), "flux").DoStreamSpeech(context.Background(),
				&provider.SpeechStreamOptions{Text: &r111portHugeText{}, Voice: "haley", AbortSignal: abort})
			if err != nil {
				t.Fatal(err)
			}
			r111port2Accept(t, accepted)
			time.Sleep(500 * time.Millisecond) // the 64 MiB Speak is now blocked in the kernel buffers
			switch name {
			case "close":
				go func() { _ = res.Stream.Close() }()
			case "abort":
				cancel()
			}
			s := r111port2Stream{func() error { _, err := res.Stream.Next(); return err }, res.Stream.Close}
			r111port2Drain(t, s, name)
			done := make(chan struct{})
			go func() { _ = res.Stream.Close(); close(done) }()
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("Close did not return")
			}
			r111port2Settle(t)
		})
	}
}

// A peer that sends pings and never reads: the client's pongs fill the
// socket and the reader blocks in a pong write (no deadline of its own).
// Close and abort must still end the stream.
func TestR111port2PongWriteBlocked(t *testing.T) {
	for _, kind := range []string{"nova", "flux", "speech"} {
		for _, how := range []string{"abort", "close"} {
			t.Run(kind+"/"+how, func(t *testing.T) {
				var pings [][]byte
				ping := r110s3Frame(0x9, make([]byte, 125))
				for i := 0; i < 30000; i++ {
					pings = append(pings, ping)
				}
				base, accepted := r111portDeaf(t, pings...)
				abort, cancel := context.WithCancel(context.Background())
				defer cancel()
				s := r111port2Open(t, kind, base, r111port2Silent{}, abort)
				r111port2Accept(t, accepted)
				time.Sleep(2500 * time.Millisecond) // after the greeting delay: the pings flow, the pongs fill the buffers
				if how == "abort" {
					cancel()
				} else {
					go func() { _ = s.close() }()
				}
				r111port2Drain(t, s, how)
				done := make(chan struct{})
				go func() { _ = s.close(); close(done) }()
				select {
				case <-done:
				case <-time.After(15 * time.Second):
					t.Fatal("Close did not return")
				}
				r111port2Settle(t)
			})
		}
	}
}

func r111port2Accept(t *testing.T, accepted <-chan struct{}) {
	t.Helper()
	select {
	case <-accepted:
	case <-time.After(15 * time.Second):
		t.Fatal("the stream never connected")
	}
}
