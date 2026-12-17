package cartesia

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"golang.org/x/net/websocket"
)

// ctFrame is a client frame as the server saw it.
type ctFrame struct {
	text bool
	data []byte
}

type ctConn struct {
	uri     string
	frames  chan ctFrame
	send    chan interface{}
	closeIt chan struct{}
}

type ctTokenReq struct {
	body   string
	header http.Header
}

// ctServer is a loopback Cartesia endpoint: POST /access-token plus a
// WebSocket at /stt/websocket and /stt/turns/websocket. Everything the tests
// wait on arrives through a channel, never through a sleep.
type ctServer struct {
	ts     *httptest.Server
	tokens chan ctTokenReq
	conns  chan *ctConn
	count  int32
}

func newCTServer(t *testing.T) *ctServer {
	t.Helper()
	s := &ctServer{tokens: make(chan ctTokenReq, 8), conns: make(chan *ctConn, 8)}
	ws := websocket.Handler(func(conn *websocket.Conn) {
		c := &ctConn{uri: conn.Request().RequestURI, frames: make(chan ctFrame, 64), send: make(chan interface{}, 16), closeIt: make(chan struct{})}
		s.conns <- c
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				fr, err := conn.NewFrameReader()
				if err != nil {
					return
				}
				data, _ := io.ReadAll(fr)
				c.frames <- ctFrame{text: fr.PayloadType() == websocket.TextFrame, data: data}
			}
		}()
		for {
			select {
			case v := <-c.send:
				b, _ := json.Marshal(v)
				if websocket.Message.Send(conn, string(b)) != nil {
					return
				}
			case <-c.closeIt:
				return
			case <-done:
				return
			}
		}
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/access-token", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&s.count, 1)
		b, _ := io.ReadAll(r.Body)
		s.tokens <- ctTokenReq{body: string(b), header: r.Header.Clone()}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"test-access-token"}`))
	})
	mux.Handle("/stt/websocket", ws)
	mux.Handle("/stt/turns/websocket", ws)
	s.ts = httptest.NewServer(mux)
	t.Cleanup(s.ts.Close)
	return s
}

func ctWait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func (s *ctServer) model(modelID string) *TranscriptionModel {
	p := New(Config{APIKey: "test-api-key", BaseURL: s.ts.URL, APIVersion: "2026-03-01"})
	m, _ := p.TranscriptionModel(modelID)
	return m.(*TranscriptionModel)
}

// ctAudio is an AudioStream of fixed chunks that records cancellation.
type ctAudio struct {
	chunks    [][]byte
	block     bool
	cancelled chan struct{}
	once      sync.Once
}

func newCTAudio(block bool, chunks ...[]byte) *ctAudio {
	return &ctAudio{chunks: chunks, block: block, cancelled: make(chan struct{})}
}

func (a *ctAudio) Next(ctx context.Context) ([]byte, error) {
	if len(a.chunks) > 0 {
		c := a.chunks[0]
		a.chunks = a.chunks[1:]
		return c, nil
	}
	if a.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, io.EOF
}

func (a *ctAudio) Cancel(error) { a.once.Do(func() { close(a.cancelled) }) }

func ctOpts(audio provider.AudioStream, format provider.AudioFormat, co *TranscriptionModelOptions) *provider.TranscriptionStreamOptions {
	o := &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: format}
	if co != nil {
		o.ProviderOptions = map[string]interface{}{"cartesia": *co}
	}
	return o
}

func ctPCM(rate int) provider.AudioFormat {
	return provider.AudioFormat{Type: "audio/pcm", Rate: &rate}
}

// ctStart opens a stream and returns it with the connection and the first part.
func ctStart(t *testing.T, s *ctServer, modelID string, o *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, *ctConn, *provider.TranscriptionStreamPart) {
	t.Helper()
	res, err := s.model(modelID).DoStream(context.Background(), o)
	if err != nil {
		t.Fatalf("DoStream: %v", err)
	}
	t.Cleanup(func() { _ = res.Stream.Close() })
	first, err := res.Stream.Next()
	if err != nil {
		t.Fatalf("first part: %v", err)
	}
	return res, ctWait(t, s.conns, "the WebSocket connection"), first
}

func ctQuery(t *testing.T, uri string) (string, url.Values) {
	t.Helper()
	u, err := url.Parse(uri)
	if err != nil {
		t.Fatal(err)
	}
	return u.Path, u.Query()
}

func ctReadParts(t *testing.T, st provider.TranscriptionStream) []*provider.TranscriptionStreamPart {
	t.Helper()
	var parts []*provider.TranscriptionStreamPart
	for {
		p, err := st.Next()
		if err == io.EOF {
			return parts
		}
		if err != nil {
			t.Fatalf("stream error: %v", err)
		}
		parts = append(parts, p)
		if p.Type == provider.TranscriptionStreamPartTypeFinish {
			return parts
		}
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > streams Ink 2 turn-detected transcription over WebSocket
func TestTSPortTranscriptionStreamTurnDetected(t *testing.T) {
	s := newCTServer(t)
	before := time.Now()
	res, c, first := ctStart(t, s, "ink-2", ctOpts(newCTAudio(false, []byte{1, 2, 3}), ctPCM(16000), &TranscriptionModelOptions{Language: "en"}))
	after := time.Now()

	tok := ctWait(t, s.tokens, "the token request")
	if tok.body != `{"grants":{"stt":true}}` || tok.header.Get("Authorization") != "Bearer test-api-key" || tok.header.Get("Cartesia-Version") != "2026-03-01" {
		t.Fatalf("token request = %q %v", tok.body, tok.header)
	}
	if want := "/stt/turns/websocket?model=ink-2&encoding=pcm_s16le&sample_rate=16000&cartesia_version=2026-03-01&access_token=test-access-token"; c.uri != want {
		t.Fatalf("ws uri = %q, want %q", c.uri, want)
	}
	f1, f2 := ctWait(t, c.frames, "audio frame"), ctWait(t, c.frames, "close frame")
	if f1.text || string(f1.data) != "\x01\x02\x03" || !f2.text || string(f2.data) != `{"type":"close"}` {
		t.Fatalf("frames = %+v %+v", f1, f2)
	}
	c.send <- map[string]interface{}{"type": "turn.update", "request_id": "turn-1", "transcript": "Hello"}
	c.send <- map[string]interface{}{"type": "turn.end", "request_id": "turn-1", "transcript": "Hello world"}
	c.send <- map[string]interface{}{"type": "turn.end", "request_id": "turn-1", "transcript": "How are you?"}
	c.send <- map[string]interface{}{"type": "done"}

	parts := append([]*provider.TranscriptionStreamPart{first}, ctReadParts(t, res.Stream)...)
	type brief struct{ Type, ID, Text string }
	var got []brief
	for _, p := range parts {
		b := brief{Type: p.Type, ID: p.ID, Text: p.Text}
		if p.Type == provider.TranscriptionStreamPartTypeFinish {
			b.Text = p.FinishText
		}
		got = append(got, b)
	}
	want := []brief{
		{provider.TranscriptionStreamPartTypeStreamStart, "", ""},
		{provider.TranscriptionStreamPartTypePartial, "turn-1", "Hello"},
		{provider.TranscriptionStreamPartTypeFinal, "turn-1", "Hello world"},
		{provider.TranscriptionStreamPartTypeFinal, "turn-1", "How are you?"},
		{provider.TranscriptionStreamPartTypeFinish, "", "Hello world How are you?"},
	}
	fin := parts[len(parts)-1]
	if !reflect.DeepEqual(got, want) || len(first.Warnings) != 0 || len(fin.Segments) != 0 || fin.Language != "en" {
		t.Fatalf("parts = %+v, finish = %+v", got, fin)
	}
	if body, _ := res.RequestBody.(string); !strings.HasSuffix(body, "/stt/turns/websocket?model=ink-2&encoding=pcm_s16le&sample_rate=16000&cartesia_version=2026-03-01") {
		t.Fatalf("request body = %v", res.RequestBody)
	}
	if res.Response == nil || res.Response.ModelID != "ink-2" || res.Response.Timestamp.Before(before) || res.Response.Timestamp.After(after) {
		t.Fatalf("response = %+v", res.Response)
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > supports manual finalization when turn detection is disabled
func TestTSPortTranscriptionStreamManualFinalization(t *testing.T) {
	s := newCTServer(t)
	off := false
	res, c, _ := ctStart(t, s, "ink-2", ctOpts(newCTAudio(false, []byte{1, 2, 3}), provider.AudioFormat{Type: "audio/pcmu", Rate: func() *int { r := 8000; return &r }()}, &TranscriptionModelOptions{Language: "en", Streaming: &StreamingOptions{TurnDetection: &off}}))
	if !strings.HasPrefix(c.uri, "/stt/websocket?model=ink-2&encoding=pcm_mulaw&sample_rate=8000") || !strings.Contains(c.uri, "&language=en") {
		t.Fatalf("ws uri = %q", c.uri)
	}
	f1, f2 := ctWait(t, c.frames, "audio frame"), ctWait(t, c.frames, "finalize frame")
	if string(f1.data) != "\x01\x02\x03" || !f2.text || string(f2.data) != "finalize" {
		t.Fatalf("frames = %+v %+v", f1, f2)
	}
	c.send <- map[string]interface{}{"type": "transcript", "request_id": "request-1", "text": "Hello ", "is_final": true, "duration": 0.5}
	c.send <- map[string]interface{}{"type": "transcript", "request_id": "request-1", "text": "world", "is_final": true, "duration": 0.4}
	c.send <- map[string]interface{}{"type": "flush_done", "request_id": "request-1"}
	c.send <- map[string]interface{}{"type": "done", "request_id": "request-1"}
	// Emission blocks until the stream is drained, so drain before waiting on the close reply.
	parts := ctReadParts(t, res.Stream)
	if f3 := ctWait(t, c.frames, "close frame"); !f3.text || string(f3.data) != "close" {
		t.Fatalf("third frame = %+v", f3)
	}
	fin := parts[len(parts)-1]
	if fin.Type != provider.TranscriptionStreamPartTypeFinish || fin.FinishText != "Hello world" || len(fin.Segments) != 0 || fin.Language != "en" ||
		fin.DurationInSeconds == nil || *fin.DurationInSeconds != 0.9 {
		t.Fatalf("finish = %+v", fin)
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > routes %s through streaming transcription instead of the batch endpoint
func TestTSPortTranscriptionRoutesStreamingModels(t *testing.T) {
	for _, modelID := range []string{"ink-3", "new-streaming-model"} {
		t.Run(modelID, func(t *testing.T) {
			s := newCTServer(t)
			m := s.model(modelID)
			_, err := m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{}, MimeType: "audio/wav"})
			if !providererrors.IsUnsupportedFunctionalityError(err) || atomic.LoadInt32(&s.count) != 0 {
				t.Fatalf("DoTranscribe err = %v, token requests = %d", err, s.count)
			}
			audio := newCTAudio(true)
			res, err := m.DoStream(context.Background(), ctOpts(audio, ctPCM(16000), nil))
			if err != nil {
				t.Fatal(err)
			}
			_ = ctWait(t, s.tokens, "the token request")
			c := ctWait(t, s.conns, "the WebSocket connection")
			path, q := ctQuery(t, c.uri)
			if path != "/stt/turns/websocket" || q.Get("model") != modelID {
				t.Fatalf("ws uri = %q", c.uri)
			}
			if err := res.Stream.Close(); err != nil {
				t.Fatal(err)
			}
			ctWait(t, audio.cancelled, "audio cancellation")
		})
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > rejects %s before creating a connection
func TestTSPortTranscriptionRejectsStreamingOptionsBeforeConnecting(t *testing.T) {
	terms := make([]string, 101)
	for i := range terms {
		terms[i] = "term" + string(rune('a'+i%26))
	}
	half := 800.5
	for name, raw := range map[string]map[string]interface{}{
		"more than 100 keyterms":    {"streaming": map[string]interface{}{"keyterms": terms}},
		"a fractional turn timeout": {"streaming": map[string]interface{}{"turnEndTimeoutMs": half}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newCTServer(t)
			o := ctOpts(newCTAudio(false), ctPCM(24000), nil)
			o.ProviderOptions = map[string]interface{}{"cartesia": raw}
			_, err := s.model("ink-2").DoStream(context.Background(), o)
			var ia *providererrors.InvalidArgumentError
			if !errors.As(err, &ia) || atomic.LoadInt32(&s.count) != 0 || len(s.conns) != 0 {
				t.Fatalf("err = %v, token requests = %d, connections = %d", err, s.count, len(s.conns))
			}
		})
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > sends keyterms as repeated query parameters
func TestTSPortTranscriptionKeytermsRepeated(t *testing.T) {
	s := newCTServer(t)
	_, c, _ := ctStart(t, s, "ink-2", ctOpts(newCTAudio(true), ctPCM(24000), &TranscriptionModelOptions{Streaming: &StreamingOptions{Keyterms: []string{"Cartesia", "Sonic 3"}}}))
	path, q := ctQuery(t, c.uri)
	if path != "/stt/turns/websocket" || !reflect.DeepEqual(q["keyterm"], []string{"Cartesia", "Sonic 3"}) {
		t.Fatalf("ws uri = %q", c.uri)
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > sends keyterms when turn detection is disabled
func TestTSPortTranscriptionKeytermsWithoutTurnDetection(t *testing.T) {
	s := newCTServer(t)
	off := false
	_, c, _ := ctStart(t, s, "ink-2", ctOpts(newCTAudio(true), ctPCM(24000), &TranscriptionModelOptions{Streaming: &StreamingOptions{TurnDetection: &off, Keyterms: []string{"Cartesia"}}}))
	path, q := ctQuery(t, c.uri)
	if path != "/stt/websocket" || !reflect.DeepEqual(q["keyterm"], []string{"Cartesia"}) {
		t.Fatalf("ws uri = %q", c.uri)
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > sends turn thresholds with turn detection enabled
func TestTSPortTranscriptionTurnThresholds(t *testing.T) {
	s := newCTServer(t)
	a, b, cth, ms := 0.5, 0.4, 0.3, int64(800)
	_, c, first := ctStart(t, s, "ink-2", ctOpts(newCTAudio(true), ctPCM(24000), &TranscriptionModelOptions{Streaming: &StreamingOptions{TurnStartThreshold: &a, TurnEagerEndThreshold: &b, TurnEndThreshold: &cth, TurnEndTimeoutMs: &ms}}))
	_, q := ctQuery(t, c.uri)
	if q.Get("turn_start_threshold") != "0.5" || q.Get("turn_eager_end_threshold") != "0.4" || q.Get("turn_end_threshold") != "0.3" || q.Get("turn_end_timeout_ms") != "800" {
		t.Fatalf("ws uri = %q", c.uri)
	}
	if first.Type != provider.TranscriptionStreamPartTypeStreamStart || len(first.Warnings) != 0 {
		t.Fatalf("first = %+v", first)
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > omits turn thresholds and warns when turn detection is disabled
func TestTSPortTranscriptionThresholdsOmittedWhenDisabled(t *testing.T) {
	s := newCTServer(t)
	off, a, b, cth, ms := false, 0.5, 0.4, 0.3, int64(800)
	_, c, first := ctStart(t, s, "ink-2", ctOpts(newCTAudio(true), ctPCM(24000), &TranscriptionModelOptions{Streaming: &StreamingOptions{TurnDetection: &off, TurnStartThreshold: &a, TurnEagerEndThreshold: &b, TurnEndThreshold: &cth, TurnEndTimeoutMs: &ms}}))
	_, q := ctQuery(t, c.uri)
	for _, k := range []string{"turn_start_threshold", "turn_eager_end_threshold", "turn_end_threshold", "turn_end_timeout_ms"} {
		if q.Has(k) {
			t.Errorf("query has %s", k)
		}
	}
	var want []types.Warning
	for _, f := range []string{"turnStartThreshold", "turnEagerEndThreshold", "turnEndThreshold", "turnEndTimeoutMs"} {
		want = append(want, types.Warning{Type: "unsupported", Feature: "providerOptions.cartesia.streaming." + f, Details: "Turn thresholds require turnDetection to be enabled."})
	}
	if !reflect.DeepEqual(first.Warnings, want) {
		t.Fatalf("warnings = %+v", first.Warnings)
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > supports the %s streaming PCM encoding without a warning
func TestTSPortTranscriptionPCMEncodingsNoWarning(t *testing.T) {
	for _, enc := range []string{"pcm_f16le", "pcm_f32le", "pcm_s32le"} {
		t.Run(enc, func(t *testing.T) {
			s := newCTServer(t)
			_, c, first := ctStart(t, s, "ink-2", ctOpts(newCTAudio(true), ctPCM(48000), &TranscriptionModelOptions{Streaming: &StreamingOptions{Encoding: enc}}))
			if _, q := ctQuery(t, c.uri); q.Get("encoding") != enc || len(first.Warnings) != 0 || first.Type != provider.TranscriptionStreamPartTypeStreamStart {
				t.Fatalf("ws uri = %q, first = %+v", c.uri, first)
			}
		})
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > still validates inputAudioFormat.type when streaming.encoding is set
func TestTSPortTranscriptionValidatesFormatWithEncoding(t *testing.T) {
	s := newCTServer(t)
	rate := 44100
	_, err := s.model("ink-2").DoStream(context.Background(), ctOpts(newCTAudio(false), provider.AudioFormat{Type: "audio/mpeg", Rate: &rate}, &TranscriptionModelOptions{Streaming: &StreamingOptions{Encoding: "pcm_s16le"}}))
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || !strings.Contains(err.Error(), "Unsupported Cartesia streaming audio format: audio/mpeg") {
		t.Fatalf("err = %#v", err)
	}
}

func ctOverride(t *testing.T, format provider.AudioFormat, enc, wantMsg string) {
	t.Helper()
	s := newCTServer(t)
	_, c, first := ctStart(t, s, "ink-2", ctOpts(newCTAudio(true), format, &TranscriptionModelOptions{Streaming: &StreamingOptions{Encoding: enc}}))
	if _, q := ctQuery(t, c.uri); q.Get("encoding") != enc {
		t.Fatalf("ws uri = %q", c.uri)
	}
	want := []types.Warning{{Type: "other", Message: wantMsg}}
	if !reflect.DeepEqual(first.Warnings, want) {
		t.Fatalf("warnings = %+v", first.Warnings)
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > warns when streaming.encoding contradicts the declared audio format
func TestTSPortTranscriptionWarnsEncodingContradiction(t *testing.T) {
	r := 8000
	ctOverride(t, provider.AudioFormat{Type: "audio/pcmu", Rate: &r}, "pcm_f32le",
		"providerOptions.cartesia.streaming.encoding 'pcm_f32le' contradicts inputAudioFormat.type 'audio/pcmu' (inferred 'pcm_mulaw'); sending 'pcm_f32le'.")
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > warns when generic audio/pcm is overridden to a G.711 encoding
func TestTSPortTranscriptionWarnsG711Override(t *testing.T) {
	ctOverride(t, ctPCM(8000), "pcm_mulaw",
		"providerOptions.cartesia.streaming.encoding 'pcm_mulaw' contradicts inputAudioFormat.type 'audio/pcm' (inferred 'pcm_s16le'); sending 'pcm_mulaw'.")
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > rejects unsupported model operations and Ink 2 languages
func TestTSPortTranscriptionRejectsUnsupportedOperations(t *testing.T) {
	s := newCTServer(t)
	_, err := s.model("ink-whisper").DoStream(context.Background(), ctOpts(newCTAudio(false), ctPCM(16000), nil))
	if !providererrors.IsUnsupportedFunctionalityError(err) {
		t.Fatalf("ink-whisper doStream err = %v", err)
	}
	_, err = s.model("ink-2").DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{}, MimeType: "audio/wav"})
	if !providererrors.IsUnsupportedFunctionalityError(err) {
		t.Fatalf("ink-2 doGenerate err = %v", err)
	}
	_, err = s.model("ink-2").DoStream(context.Background(), ctOpts(newCTAudio(false), ctPCM(16000), &TranscriptionModelOptions{Language: "es"}))
	if err == nil || !strings.Contains(err.Error(), "currently supports English only") {
		t.Fatalf("language err = %v", err)
	}
	if len(s.conns) != 0 || atomic.LoadInt32(&s.count) != 0 {
		t.Fatalf("connections = %d, token requests = %d", len(s.conns), s.count)
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > closes the WebSocket and stops reading audio when cancelled
func TestTSPortTranscriptionCancelClosesSocketAndAudio(t *testing.T) {
	s := newCTServer(t)
	audio := newCTAudio(true)
	res, c, _ := ctStart(t, s, "ink-2", ctOpts(audio, ctPCM(16000), nil))
	if err := res.Stream.Close(); err != nil {
		t.Fatal(err)
	}
	ctWait(t, audio.cancelled, "audio cancellation")
	// The server's reader ends when the client closes the socket, which ends the handler.
	select {
	case <-c.frames:
	case <-time.After(10 * time.Second):
		t.Fatal("the WebSocket was not closed")
	}
}

// TS: packages/cartesia/src/cartesia-transcription-model.test.ts :: doStream > cancels input when the WebSocket constructor fails
func TestTSPortTranscriptionCancelsInputWhenConnectionFails(t *testing.T) {
	// Go adaptation: the failing step is the WebSocket handshake (nothing is
	// mounted at the streaming path), not a constructor.
	mux := http.NewServeMux()
	mux.HandleFunc("/access-token", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"token":"test-access-token"}`))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	m, _ := New(Config{APIKey: "test-api-key", BaseURL: ts.URL}).TranscriptionModel("ink-2")
	audio := newCTAudio(true)
	res, err := m.(*TranscriptionModel).DoStream(context.Background(), ctOpts(audio, ctPCM(16000), nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.Stream.Next(); err == nil || err == io.EOF {
		t.Fatalf("stream error = %v, want the connection failure", err)
	}
	ctWait(t, audio.cancelled, "audio cancellation")
}
