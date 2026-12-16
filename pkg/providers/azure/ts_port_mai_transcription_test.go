package azure

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // the WebSocket handshake digest, not a security use
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	wstest "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// tsPortWSFrame is one frame the client sent to the fake MAI server.
type tsPortWSFrame struct {
	opcode  byte
	payload []byte
}

// tsPortMaiServer is the fake MAI realtime endpoint (the TS MockWebSocket): it
// records the handshake and every client frame, and the test scripts the
// server's messages. It listens on a local httptest port only.
type tsPortMaiServer struct {
	ts       *httptest.Server
	mu       sync.Mutex
	conn     net.Conn
	header   http.Header
	requests []string
	frames   chan tsPortWSFrame
	ready    chan struct{}
	ended    chan struct{}
}

func newTSPortMaiServer(t *testing.T) *tsPortMaiServer {
	t.Helper()
	s := &tsPortMaiServer{frames: make(chan tsPortWSFrame, 256), ready: make(chan struct{}), ended: make(chan struct{})}
	var once sync.Once
	s.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.URL.RequestURI())
		s.mu.Unlock()
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "websocket only", http.StatusBadRequest)
			return
		}
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conn = conn
		s.header = r.Header.Clone()
		s.mu.Unlock()
		_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+base64.StdEncoding.EncodeToString(sum[:])+"\r\n\r\n")
		once.Do(func() { close(s.ready) })
		defer func() { _ = conn.Close(); close(s.ended) }()
		readTSPortFrames(rw.Reader, s.frames)
	}))
	t.Cleanup(func() {
		s.mu.Lock()
		if s.conn != nil {
			_ = s.conn.Close()
		}
		s.mu.Unlock()
		s.ts.Close()
	})
	return s
}

func readTSPortFrames(r *bufio.Reader, out chan<- tsPortWSFrame) {
	for {
		head := make([]byte, 2)
		if _, err := io.ReadFull(r, head); err != nil {
			return
		}
		n := int(head[1] & 0x7f)
		switch n {
		case 126:
			ext := make([]byte, 2)
			if _, err := io.ReadFull(r, ext); err != nil {
				return
			}
			n = int(binary.BigEndian.Uint16(ext))
		case 127:
			ext := make([]byte, 8)
			if _, err := io.ReadFull(r, ext); err != nil {
				return
			}
			n = int(binary.BigEndian.Uint64(ext))
		}
		var mask [4]byte
		if head[1]&0x80 != 0 {
			if _, err := io.ReadFull(r, mask[:]); err != nil {
				return
			}
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(r, payload); err != nil {
			return
		}
		if head[1]&0x80 != 0 {
			for i := range payload {
				payload[i] ^= mask[i%4]
			}
		}
		out <- tsPortWSFrame{opcode: head[0] & 0x0f, payload: payload}
		if head[0]&0x0f == 0x8 {
			return
		}
	}
}

func (s *tsPortMaiServer) wait(t *testing.T) net.Conn {
	t.Helper()
	select {
	case <-s.ready:
	case <-time.After(10 * time.Second):
		t.Fatal("no WebSocket handshake")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn
}

// send writes one JSON message as an unmasked text frame.
func (s *tsPortMaiServer) send(t *testing.T, v interface{}) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	conn := s.wait(t)
	if _, err := conn.Write(wstest.TextFrame(string(b))); err != nil {
		t.Fatal(err)
	}
}

// closeFrame sends a close frame with a status code and reason.
func (s *tsPortMaiServer) closeFrame(t *testing.T, code int, reason string) {
	t.Helper()
	conn := s.wait(t)
	payload := append([]byte{byte(code >> 8), byte(code)}, reason...)
	if _, err := conn.Write(append([]byte{0x88, byte(len(payload))}, payload...)); err != nil {
		t.Fatal(err)
	}
}

// next returns the next client frame (text frames decoded as JSON objects).
func (s *tsPortMaiServer) next(t *testing.T) (map[string]interface{}, tsPortWSFrame) {
	t.Helper()
	select {
	case f := <-s.frames:
		var m map[string]interface{}
		if f.opcode == 0x1 {
			if err := json.Unmarshal(f.payload, &m); err != nil {
				t.Fatalf("frame %q: %v", f.payload, err)
			}
		}
		return m, f
	case <-time.After(10 * time.Second):
		t.Fatal("no client frame")
		return nil, tsPortWSFrame{}
	}
}

// noFrame fails when the client sends anything within d.
func (s *tsPortMaiServer) noFrame(t *testing.T, d time.Duration) {
	t.Helper()
	deadline := time.After(d)
	for {
		select {
		case f := <-s.frames:
			if f.opcode == 0x8 {
				continue // the client closing the socket is not a message (TS ws.sent holds messages only)
			}
			t.Fatalf("unexpected client frame (opcode %d): %q", f.opcode, f.payload)
		case <-deadline:
			return
		}
	}
}

// waitCommit reads client frames until input_audio_buffer.commit (the point
// where the TS flush() calls have let the client finish sending audio).
func (s *tsPortMaiServer) waitCommit(t *testing.T) {
	t.Helper()
	for {
		m, _ := s.next(t)
		if m["type"] == "input_audio_buffer.commit" {
			return
		}
	}
}

// closeCode waits for the client's close frame and returns its status.
func (s *tsPortMaiServer) closeCode(t *testing.T) int {
	t.Helper()
	for {
		select {
		case f := <-s.frames:
			if f.opcode == 0x8 {
				if len(f.payload) < 2 {
					return 1005
				}
				return int(binary.BigEndian.Uint16(f.payload))
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the client sent no close frame")
		}
	}
}

func (s *tsPortMaiServer) wsClosed(t *testing.T) {
	t.Helper()
	select {
	case <-s.ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the client did not close the socket")
	}
}

const tsPortTranscription = "conversation.item.input_audio_transcription"

// tsPortMaiRun is one streaming call with its stream drained in the
// background.
type tsPortMaiRun struct {
	result *provider.TranscriptionStreamResult
	done   chan struct{}
	parts  []provider.TranscriptionStreamPart
	err    error
}

func (r *tsPortMaiRun) wait(t *testing.T) ([]provider.TranscriptionStreamPart, error) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the stream did not end")
	}
	return r.parts, r.err
}

type tsPortMaiStart struct {
	cfg      Config
	modelID  string
	audio    [][]byte
	rate     int
	format   string
	options  map[string]interface{}
	raw      bool
	abortCtx context.Context
}

func tsPortStartMai(t *testing.T, srv *tsPortMaiServer, o tsPortMaiStart) *tsPortMaiRun {
	t.Helper()
	cfg := o.cfg
	cfg.MaiBaseURL = srv.ts.URL
	if cfg.ResourceName == "" {
		cfg.ResourceName = "test-resource"
	}
	if cfg.APIKey == "" && cfg.ADTokenProvider == nil {
		cfg.APIKey = "test-key"
	}
	p := mustNewProvider(t, cfg)
	id := o.modelID
	if id == "" {
		id = "mai-transcribe-2-streaming"
	}
	m, err := p.TranscriptionModel(id)
	if err != nil {
		t.Fatal(err)
	}
	rate := o.rate
	if rate == 0 {
		rate = 24000
	}
	format := o.format
	if format == "" {
		format = "audio/pcm"
	}
	af := provider.AudioFormat{Type: format, Rate: &rate}
	audio := o.audio
	if audio == nil {
		audio = [][]byte{make([]byte, 48_000)} // 1 second at 24 kHz
	}
	res, err := m.(provider.TranscriptionStreamer).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio: newChanAudioStream(audio...), InputAudioFormat: af, ProviderOptions: o.options, IncludeRawChunks: o.raw, AbortSignal: o.abortCtx,
	})
	if err != nil {
		t.Fatal(err)
	}
	run := &tsPortMaiRun{result: res, done: make(chan struct{})}
	t.Cleanup(func() { _ = res.Stream.Close() })
	go func() {
		defer close(run.done)
		for {
			part, err := res.Stream.Next()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					run.err = err
				}
				return
			}
			run.parts = append(run.parts, *part)
		}
	}()
	return run
}

// tsPortConfigureSession runs the TS configureSession(): session.created, the
// client's session.update, then session.updated; it returns the frames the
// client sent in answer (session.update, append..., commit when audio exists).
func tsPortConfigureSession(t *testing.T, srv *tsPortMaiServer) map[string]interface{} {
	t.Helper()
	srv.send(t, map[string]interface{}{"type": "session.created", "session": map[string]interface{}{"id": "sess_1"}})
	update, _ := srv.next(t)
	if update["type"] != "session.update" {
		t.Fatalf("first frame = %v", update)
	}
	srv.send(t, map[string]interface{}{"type": "session.updated", "session": map[string]interface{}{"id": "sess_1"}})
	return update
}

func tsPortPartTypes(parts []provider.TranscriptionStreamPart) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p.Type)
	}
	return out
}

// tsPortMaiWebSocketURL is the WebSocket URL the streaming model dials for a
// provider config (the model's own url function, then the http to ws
// conversion the dial applies); it opens nothing.
func tsPortMaiWebSocketURL(t *testing.T, cfg Config) string {
	t.Helper()
	p := mustNewProvider(t, cfg)
	m, err := p.TranscriptionModel("mai-transcribe-2-streaming")
	if err != nil {
		t.Fatal(err)
	}
	u, err := m.(*azureTranscriptionDispatchModel).mai.url()
	if err != nil {
		t.Fatal(err)
	}
	ws, err := toWebSocketURL(u)
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > configures the session, streams audio, and maps transcript events
func TestTSPortAzureMaiConfiguresSessionAndMapsEvents(t *testing.T) {
	if got, want := tsPortMaiWebSocketURL(t, Config{ResourceName: "test-resource", APIKey: "test-key"}), "wss://test-resource.services.ai.azure.com/mai/v1/realtime?intent=transcription"; got != want {
		t.Fatalf("default WebSocket URL = %q, want %q", got, want)
	}
	srv := newTSPortMaiServer(t)
	run := tsPortStartMai(t, srv, tsPortMaiStart{options: tsPortAzureOpts(map[string]interface{}{"language": "en"})})
	srv.wait(t)
	srv.mu.Lock()
	if got := srv.requests[0]; got != "/realtime?intent=transcription" {
		t.Errorf("handshake request = %q", got)
	}
	if got := srv.header.Get("Api-Key"); got != "test-key" {
		t.Errorf("api-key header = %q", got)
	}
	srv.mu.Unlock()

	srv.send(t, map[string]interface{}{"type": "session.created", "session": map[string]interface{}{"id": "sess_1"}})
	update, _ := srv.next(t)
	wantUpdate := map[string]interface{}{
		"type": "session.update",
		"session": map[string]interface{}{
			"type": "transcription",
			"audio": map[string]interface{}{"input": map[string]interface{}{
				"format":          map[string]interface{}{"type": "audio/pcm", "rate": 24000.0},
				"transcription":   map[string]interface{}{"model": "mai-transcribe-2-streaming", "language": "en"},
				"turn_detection":  nil,
				"noise_reduction": nil,
			}},
		},
	}
	if !reflect.DeepEqual(update, wantUpdate) {
		t.Fatalf("session.update = %#v, want %#v", update, wantUpdate)
	}
	rb, _ := json.Marshal(run.result.RequestBody)
	var rbm map[string]interface{}
	_ = json.Unmarshal(rb, &rbm)
	if !reflect.DeepEqual(rbm, wantUpdate) {
		t.Errorf("request body = %s, want the session.update", rb)
	}

	srv.send(t, map[string]interface{}{"type": "session.updated", "session": map[string]interface{}{"id": "sess_1"}})
	appendMsg, _ := srv.next(t)
	commit, _ := srv.next(t)
	if appendMsg["type"] != "input_audio_buffer.append" || commit["type"] != "input_audio_buffer.commit" {
		t.Fatalf("frames after session.updated: %v, %v", appendMsg, commit)
	}
	if appendMsg["audio"] != base64.StdEncoding.EncodeToString(make([]byte, 48_000)) {
		t.Errorf("append audio is not the base64 of the PCM chunk")
	}

	srv.send(t, map[string]interface{}{"type": "input_audio_buffer.committed", "item_id": "item_1"})
	srv.send(t, map[string]interface{}{"type": tsPortTranscription + ".delta", "item_id": "item_1", "delta": "Hello"})
	srv.send(t, map[string]interface{}{"type": tsPortTranscription + ".intermediate", "item_id": "item_1", "content_index": 0, "intermediate": " wor"})
	srv.send(t, map[string]interface{}{"type": tsPortTranscription + ".delta", "item_id": "item_1", "delta": " world."})
	srv.send(t, map[string]interface{}{"type": tsPortTranscription + ".completed", "item_id": "item_1", "transcript": "Hello world."})
	parts, err := run.wait(t)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := tsPortPartTypes(parts), []string{"stream-start", "transcript-delta", "transcript-partial", "transcript-delta", "transcript-final", "finish"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("part types = %v, want %v", got, want)
	}
	if len(parts[0].Warnings) != 0 {
		t.Errorf("stream-start warnings = %v", parts[0].Warnings)
	}
	if parts[1].ID != "item_1" || parts[1].Delta != "Hello" {
		t.Errorf("part 1 = %#v", parts[1])
	}
	if parts[2].ID != "item_1" || parts[2].Text != " wor" {
		t.Errorf("part 2 = %#v", parts[2])
	}
	if parts[3].ID != "item_1" || parts[3].Delta != " world." {
		t.Errorf("part 3 = %#v", parts[3])
	}
	if parts[4].ID != "item_1" || parts[4].Text != "Hello world." {
		t.Errorf("part 4 = %#v", parts[4])
	}
	fin := parts[5]
	if fin.FinishText != "Hello world." || len(fin.Segments) != 0 || fin.Segments == nil || fin.Language != "en" || fin.DurationInSeconds == nil || *fin.DurationInSeconds != 1 {
		t.Errorf("finish = %#v", fin)
	}
	if code := srv.closeCode(t); code != 1000 {
		t.Errorf("close code = %d, want 1000", code)
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > does not send audio before the session update is acknowledged
func TestTSPortAzureMaiNoAudioBeforeSessionUpdated(t *testing.T) {
	srv := newTSPortMaiServer(t)
	tsPortStartMai(t, srv, tsPortMaiStart{})
	srv.send(t, map[string]interface{}{"type": "session.created"})
	update, _ := srv.next(t)
	if update["type"] != "session.update" {
		t.Fatalf("frame = %v", update)
	}
	srv.noFrame(t, 300*time.Millisecond)
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > counts base64 audio chunks toward the duration at 16 kHz
//
// TS passes base64 strings as audio chunks; Go audio chunks are raw bytes, so
// the chunk here is the decoded 16000 bytes and the wire append must carry the
// same base64 text.
func TestTSPortAzureMaiCountsChunksTowardDurationAt16kHz(t *testing.T) {
	srv := newTSPortMaiServer(t)
	chunk := make([]byte, 16_000)
	run := tsPortStartMai(t, srv, tsPortMaiStart{audio: [][]byte{chunk, chunk}, rate: 16000})
	tsPortConfigureSession(t, srv)
	b64 := base64.StdEncoding.EncodeToString(chunk)
	for i := 0; i < 2; i++ {
		m, _ := srv.next(t)
		if m["type"] != "input_audio_buffer.append" || m["audio"] != b64 || len(m) != 2 {
			t.Fatalf("append %d = %v", i, m)
		}
	}
	srv.send(t, map[string]interface{}{"type": tsPortTranscription + ".completed", "item_id": "i", "transcript": "Hi"})
	parts, err := run.wait(t)
	if err != nil {
		t.Fatal(err)
	}
	fin := parts[len(parts)-1]
	if fin.Type != "finish" || fin.FinishText != "Hi" || fin.DurationInSeconds == nil || *fin.DurationInSeconds != 1 {
		t.Fatalf("finish = %#v", fin)
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > falls back to accumulated deltas when the completed event has no transcript
func TestTSPortAzureMaiFallsBackToAccumulatedDeltas(t *testing.T) {
	srv := newTSPortMaiServer(t)
	run := tsPortStartMai(t, srv, tsPortMaiStart{})
	tsPortConfigureSession(t, srv)
	srv.waitCommit(t)
	srv.send(t, map[string]interface{}{"type": tsPortTranscription + ".delta", "item_id": "i", "delta": "Hello"})
	srv.send(t, map[string]interface{}{"type": tsPortTranscription + ".completed", "item_id": "i"})
	parts, err := run.wait(t)
	if err != nil {
		t.Fatal(err)
	}
	if fin := parts[len(parts)-1]; fin.Type != "finish" || fin.FinishText != "Hello" {
		t.Fatalf("finish = %#v", fin)
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > finishes without committing when there is no audio
func TestTSPortAzureMaiFinishesWithoutCommitWhenNoAudio(t *testing.T) {
	srv := newTSPortMaiServer(t)
	run := tsPortStartMai(t, srv, tsPortMaiStart{audio: [][]byte{}})
	tsPortConfigureSession(t, srv)
	srv.noFrame(t, 300*time.Millisecond)
	parts, err := run.wait(t)
	if err != nil {
		t.Fatal(err)
	}
	fin := parts[len(parts)-1]
	if fin.Type != "finish" || fin.FinishText != "" || fin.Segments == nil || len(fin.Segments) != 0 || fin.Language != "" || fin.DurationInSeconds != nil {
		t.Fatalf("finish = %#v", fin)
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > emits raw events when requested
func TestTSPortAzureMaiEmitsRawEvents(t *testing.T) {
	srv := newTSPortMaiServer(t)
	run := tsPortStartMai(t, srv, tsPortMaiStart{raw: true})
	tsPortConfigureSession(t, srv)
	srv.waitCommit(t)
	srv.send(t, map[string]interface{}{"type": tsPortTranscription + ".completed", "item_id": "i", "transcript": "Hi"})
	parts, err := run.wait(t)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, p := range parts {
		if p.Type == "raw" {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("%d raw parts, want 3 (types %v)", n, tsPortPartTypes(parts))
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > fails the stream on transcription failures
func TestTSPortAzureMaiFailsOnTranscriptionFailure(t *testing.T) {
	srv := newTSPortMaiServer(t)
	run := tsPortStartMai(t, srv, tsPortMaiStart{})
	tsPortConfigureSession(t, srv)
	srv.send(t, map[string]interface{}{"type": tsPortTranscription + ".failed", "item_id": "i", "error": map[string]interface{}{"type": "server_error", "code": "DeploymentNotFound", "message": "Input transcription failed."}})
	_, err := run.wait(t)
	if err == nil || !strings.Contains(err.Error(), "Azure MAI transcription error (DeploymentNotFound): Input transcription failed.") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > fails the stream on error events
func TestTSPortAzureMaiFailsOnErrorEvents(t *testing.T) {
	srv := newTSPortMaiServer(t)
	run := tsPortStartMai(t, srv, tsPortMaiStart{})
	srv.send(t, map[string]interface{}{"type": "error", "error": map[string]interface{}{"type": "invalid_request_error", "code": "invalid_value", "message": "PCM input rate must be 24000, or 16000 for MAI transcription."}})
	_, err := run.wait(t)
	if err == nil || !strings.Contains(err.Error(), "Azure MAI transcription error (invalid_value): PCM input rate must be 24000, or 16000 for MAI transcription.") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > fails the stream when the connection closes before the transcript completes
func TestTSPortAzureMaiFailsWhenConnectionClosesEarly(t *testing.T) {
	srv := newTSPortMaiServer(t)
	run := tsPortStartMai(t, srv, tsPortMaiStart{})
	tsPortConfigureSession(t, srv)
	srv.closeFrame(t, 1011, "server error")
	_, err := run.wait(t)
	want := "Azure MAI transcription connection closed before the transcript completed (code 1011: server error)"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > closes the socket when aborted
func TestTSPortAzureMaiClosesSocketWhenAborted(t *testing.T) {
	srv := newTSPortMaiServer(t)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	run := tsPortStartMai(t, srv, tsPortMaiStart{abortCtx: ctx})
	tsPortConfigureSession(t, srv)
	cancel(errors.New("stop"))
	_, err := run.wait(t)
	if err == nil || !strings.Contains(err.Error(), "stop") {
		t.Fatalf("err = %v, want stop", err)
	}
	srv.wsClosed(t)
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > warns about file-transcription options
func TestTSPortAzureMaiWarnsAboutFileTranscriptionOptions(t *testing.T) {
	srv := newTSPortMaiServer(t)
	run := tsPortStartMai(t, srv, tsPortMaiStart{options: tsPortAzureOpts(map[string]interface{}{"timestamps": "word"})})
	tsPortConfigureSession(t, srv)
	srv.waitCommit(t)
	srv.send(t, map[string]interface{}{"type": tsPortTranscription + ".completed", "item_id": "i", "transcript": "Hi"})
	parts, err := run.wait(t)
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Warning{tsPortUnsupported("providerOptions.azure.timestamps", "This option requires the Azure Speech API.")}
	if parts[0].Type != "stream-start" || !reflect.DeepEqual(parts[0].Warnings, want) {
		t.Fatalf("part 0 = %#v, want warnings %#v", parts[0], want)
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI streaming transcription > rejects unsupported input audio %j
func TestTSPortAzureMaiRejectsUnsupportedInputAudio(t *testing.T) {
	r8000 := 8000
	for _, tc := range []struct {
		name   string
		format provider.AudioFormat
		detail string
	}{
		{`{"type":"audio/pcmu"}`, provider.AudioFormat{Type: "audio/pcmu"}, "got audio/pcmu"},
		{`{"type":"audio/pcm","rate":8000}`, provider.AudioFormat{Type: "audio/pcm", Rate: &r8000}, "got audio/pcm at 8000 Hz"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTSPortMaiServer(t)
			p := mustNewProvider(t, Config{ResourceName: "test-resource", APIKey: "test-key", MaiBaseURL: srv.ts.URL})
			m, err := p.TranscriptionModel("mai-transcribe-2-streaming")
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.(provider.TranscriptionStreamer).DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: newChanAudioStream(make([]byte, 48_000)), InputAudioFormat: tc.format})
			if !providererrors.IsInvalidArgumentError(err) || !strings.Contains(err.Error(), tc.detail) {
				t.Fatalf("err = %v, want InvalidArgumentError containing %q", err, tc.detail)
			}
			time.Sleep(100 * time.Millisecond)
			srv.mu.Lock()
			defer srv.mu.Unlock()
			if len(srv.requests) != 0 {
				t.Fatalf("a WebSocket connection was opened: %v", srv.requests)
			}
		})
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI connection settings > uses maiBaseURL for the realtime endpoint
func TestTSPortAzureMaiUsesMaiBaseURL(t *testing.T) {
	got := tsPortMaiWebSocketURL(t, Config{ResourceName: "test-resource", APIKey: "test-key", MaiBaseURL: "https://my-foundry.services.ai.azure.com/mai/v1/"})
	if want := "wss://my-foundry.services.ai.azure.com/mai/v1/realtime?intent=transcription"; got != want {
		t.Fatalf("WebSocket URL = %q, want %q", got, want)
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI connection settings > routes custom deployment names with api=mai
func TestTSPortAzureMaiRoutesCustomDeploymentWithAPIMai(t *testing.T) {
	srv := newTSPortMaiServer(t)
	tsPortStartMai(t, srv, tsPortMaiStart{modelID: "my-streaming-deployment", options: tsPortAzureOpts(map[string]interface{}{"api": "mai"})})
	srv.send(t, map[string]interface{}{"type": "session.created"})
	update, _ := srv.next(t)
	session, _ := update["session"].(map[string]interface{})
	audio, _ := session["audio"].(map[string]interface{})
	input, _ := audio["input"].(map[string]interface{})
	tr, _ := input["transcription"].(map[string]interface{})
	if tr["model"] != "my-streaming-deployment" {
		t.Fatalf("session.update = %v", update)
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI routing > rejects file transcription for the streaming model
func TestTSPortAzureMaiRejectsFileTranscriptionForStreamingModel(t *testing.T) {
	p, rec := tsPortSetup(t, Config{}, nil)
	m, err := p.TranscriptionModel("MAI-Transcribe-2-Streaming")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1}, MimeType: "audio/wav"})
	if !providererrors.IsUnsupportedFunctionalityError(err) {
		t.Fatalf("err = %v, want UnsupportedFunctionalityError", err)
	}
	if rec.count() != 0 {
		t.Fatalf("%d requests were sent", rec.count())
	}
}

// TS: packages/azure/src/azure-mai-transcription-model.test.ts :: MAI routing > warns about the MAI language option on file transcription
func TestTSPortAzureMaiWarnsLanguageOptionOnFileTranscription(t *testing.T) {
	p, _ := tsPortSetup(t, Config{}, func() *http.Response {
		return azureJSONResponse(200, `{"combinedPhrases":[{"text":"Hi"}],"durationMilliseconds":1000}`, nil)
	})
	m, err := p.TranscriptionModel("mai-transcribe-2")
	if err != nil {
		t.Fatal(err)
	}
	res, err := m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1}, MimeType: "audio/wav", ProviderOptions: tsPortAzureOpts(map[string]interface{}{"language": "en"})})
	if err != nil {
		t.Fatal(err)
	}
	tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("providerOptions.azure.language", "This option requires MAI streaming transcription.")})
}
