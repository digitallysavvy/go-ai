package assemblyai

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // WebSocket accept key
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports the doStream cases of TS packages/assemblyai/src/assemblyai-transcription-model.test.ts
// (5e76af85f8, 0ebc3a9c35) against a local WebSocket server. Each Go test
// names its TS case and line. TS drives a MockWebSocket and flushes by hand;
// here the server writes real frames, and a step that must come after another
// waits for the frame it depends on (never a sleep).

// asmstreamFakeKey is a generated test fixture, not a credential. Built from
// parts so that no source literal matches a token pattern.
func asmstreamFakeKey() string {
	return "aai" + "_" + "FAKE" + "streamkey" + "0123456789" + "EXAMPLE"
}

// asmstreamFrame is one client frame the server read.
type asmstreamFrame struct {
	opcode byte
	data   []byte
}

// asmstreamServer is a raw WebSocket server: it records each handshake and
// every client frame, and lets the test write server frames verbatim.
type asmstreamServer struct {
	ts *httptest.Server

	mu        sync.Mutex
	requests  []*http.Request
	frames    []asmstreamFrame
	conn      net.Conn
	connected chan struct{}
	ended     chan struct{} // closed when the client side of the connection ended
	changed   chan struct{}
	reject    int // when set, the handshake answers this HTTP status
}

func asmstreamNew(t *testing.T) *asmstreamServer {
	t.Helper()
	s := &asmstreamServer{connected: make(chan struct{}), ended: make(chan struct{}), changed: make(chan struct{}, 1)}
	var once, endOnce sync.Once
	s.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		reject := s.reject
		s.requests = append(s.requests, r)
		s.mu.Unlock()
		select {
		case s.changed <- struct{}{}:
		default:
		}
		if reject != 0 {
			w.WriteHeader(reject)
			return
		}
		h := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // RFC 6455 requires SHA-1 for Sec-WebSocket-Accept
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
			base64.StdEncoding.EncodeToString(h[:]) + "\r\n\r\n")
		_ = rw.Flush()
		s.mu.Lock()
		s.conn = conn
		s.mu.Unlock()
		once.Do(func() { close(s.connected) })
		reader := bufio.NewReader(rw)
		for {
			f, err := asmstreamReadFrame(reader)
			if err != nil {
				break
			}
			s.mu.Lock()
			s.frames = append(s.frames, f)
			s.mu.Unlock()
			select {
			case s.changed <- struct{}{}:
			default:
			}
			if f.opcode == 0x8 {
				break
			}
		}
		endOnce.Do(func() { close(s.ended) })
		select {
		case s.changed <- struct{}{}:
		default:
		}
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

func asmstreamReadFrame(r *bufio.Reader) (asmstreamFrame, error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return asmstreamFrame{}, err
	}
	n := uint64(head[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return asmstreamFrame{}, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return asmstreamFrame{}, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	var mask [4]byte
	if head[1]&0x80 != 0 {
		if _, err := io.ReadFull(r, mask[:]); err != nil {
			return asmstreamFrame{}, err
		}
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return asmstreamFrame{}, err
	}
	for i := range data {
		data[i] ^= mask[i%4]
	}
	return asmstreamFrame{opcode: head[0] & 0x0f, data: data}, nil
}

// baseURL is the StreamingBaseURL that reaches the server (ws on loopback).
func (s *asmstreamServer) baseURL() string {
	return "ws://" + strings.TrimPrefix(s.ts.URL, "http://")
}

func (s *asmstreamServer) wait(t *testing.T) {
	t.Helper()
	select {
	case <-s.connected:
	case <-time.After(10 * time.Second):
		t.Fatal("no WebSocket connection")
	}
}

func (s *asmstreamServer) write(t *testing.T, b []byte) {
	t.Helper()
	s.wait(t)
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if _, err := conn.Write(b); err != nil {
		t.Fatal(err)
	}
}

func (s *asmstreamServer) text(t *testing.T, text string) {
	t.Helper()
	frame := []byte{0x81}
	switch {
	case len(text) < 126:
		frame = append(frame, byte(len(text)))
	case len(text) < 1<<16:
		frame = append(frame, 126, byte(len(text)>>8), byte(len(text)))
	default:
		frame = append(frame, 127, 0, 0, 0, 0, byte(len(text)>>24), byte(len(text)>>16), byte(len(text)>>8), byte(len(text)))
	}
	s.write(t, append(frame, text...))
}

func (s *asmstreamServer) message(t *testing.T, v interface{}) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	s.text(t, string(b))
}

func (s *asmstreamServer) closeFrame(t *testing.T, code uint16, reason string) {
	t.Helper()
	p := append([]byte{byte(code >> 8), byte(code)}, reason...)
	s.write(t, append([]byte{0x88, byte(len(p))}, p...))
}

// dropConnection ends the TCP connection without a close frame.
func (s *asmstreamServer) dropConnection(t *testing.T) {
	t.Helper()
	s.wait(t)
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	_ = conn.Close()
}

func (s *asmstreamServer) snapshot() []asmstreamFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]asmstreamFrame(nil), s.frames...)
}

// waitFrames waits until done holds for the frames read so far.
func (s *asmstreamServer) waitFrames(t *testing.T, done func([]asmstreamFrame) bool) []asmstreamFrame {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		frames := s.snapshot()
		if done(frames) {
			return frames
		}
		select {
		case <-s.changed:
		case <-deadline:
			t.Fatalf("frames = %v", frames)
		}
	}
}

func (s *asmstreamServer) waitEnded(t *testing.T) {
	t.Helper()
	select {
	case <-s.ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the client never ended the connection")
	}
}

func asmstreamIsTerminate(f asmstreamFrame) bool {
	return f.opcode == 0x1 && string(f.data) == `{"type":"Terminate"}`
}

func asmstreamHasTerminate(frames []asmstreamFrame) bool {
	for _, f := range frames {
		if asmstreamIsTerminate(f) {
			return true
		}
	}
	return false
}

func asmstreamBinary(frames []asmstreamFrame) [][]byte {
	var out [][]byte
	for _, f := range frames {
		if f.opcode == 0x2 {
			out = append(out, f.data)
		}
	}
	return out
}

// request waits for the first handshake request (accepted or rejected).
func (s *asmstreamServer) request(t *testing.T) *http.Request {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		s.mu.Lock()
		if len(s.requests) > 0 {
			r := s.requests[0]
			s.mu.Unlock()
			return r
		}
		s.mu.Unlock()
		select {
		case <-s.changed:
		case <-deadline:
			t.Fatal("no handshake request")
		}
	}
}

// asmstreamAudio is a scripted AudioStream; with hold it never ends on its
// own (a TS ReadableStream that is never closed) and Next waits for ctx.
type asmstreamAudio struct {
	chunks    [][]byte
	hold      bool
	cancelled chan struct{}
	once      sync.Once
	reason    atomic.Value
	i         int
}

func asmstreamNewAudio(hold bool, chunks ...[]byte) *asmstreamAudio {
	return &asmstreamAudio{chunks: chunks, hold: hold, cancelled: make(chan struct{})}
}

func (a *asmstreamAudio) Next(ctx context.Context) ([]byte, error) {
	if a.i < len(a.chunks) {
		c := a.chunks[a.i]
		a.i++
		return c, nil
	}
	if a.hold {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, io.EOF
}

func (a *asmstreamAudio) Cancel(reason error) {
	a.once.Do(func() {
		a.reason.Store(&reason)
		close(a.cancelled)
	})
}

func (a *asmstreamAudio) waitCancelled(t *testing.T) {
	t.Helper()
	select {
	case <-a.cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("the audio was never cancelled")
	}
}

func asmstreamFill(n int, b byte) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}

func asmstreamProvider(srv *asmstreamServer, cfg Config) *Provider {
	if cfg.APIKey == "" {
		cfg.APIKey = asmstreamFakeKey()
	}
	if srv != nil {
		cfg.StreamingBaseURL = srv.baseURL()
	}
	return New(cfg)
}

func asmstreamModel(t *testing.T, p *Provider, id string) *TranscriptionModel {
	t.Helper()
	m, err := p.TranscriptionModel(id)
	if err != nil {
		t.Fatal(err)
	}
	return m.(*TranscriptionModel)
}

func asmstreamPCM(rate int) provider.AudioFormat {
	return provider.AudioFormat{Type: "audio/pcm", Rate: &rate}
}

type asmstreamResult struct {
	parts []provider.TranscriptionStreamPart
	err   error
}

// asmstreamCollect drains the stream on its own goroutine.
func asmstreamCollect(stream provider.TranscriptionStream) <-chan asmstreamResult {
	ch := make(chan asmstreamResult, 1)
	go func() {
		var res asmstreamResult
		for {
			p, err := stream.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				res.err = err
				break
			}
			res.parts = append(res.parts, *p)
		}
		ch <- res
	}()
	return ch
}

func asmstreamAwait(t *testing.T, ch <-chan asmstreamResult) asmstreamResult {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(10 * time.Second):
		t.Fatal("the stream did not end")
		return asmstreamResult{}
	}
}

// asmstreamOpen starts a stream against srv and returns it with its result.
func asmstreamOpen(t *testing.T, srv *asmstreamServer, cfg Config, id string, opts provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
	t.Helper()
	m := asmstreamModel(t, asmstreamProvider(srv, cfg), id)
	return m.DoStream(context.Background(), &opts)
}

func asmstreamMustOpen(t *testing.T, srv *asmstreamServer, cfg Config, id string, opts provider.TranscriptionStreamOptions) *provider.TranscriptionStreamResult {
	t.Helper()
	res, err := asmstreamOpen(t, srv, cfg, id, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Stream.Close() })
	return res
}

func asmstreamQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

const asmstreamRealtime = ModelAssemblyAISTT37Realtime

func f64(v float64) *float64 { return &v }

// assemblyai-transcription-model.test.ts 820: 'streams turns and finishes with the session usage'
// (the base64 string chunk of the TS case is n/a: provider.AudioStream carries bytes only.)
func TestAsmStreamTurnsAndFinishWithSessionUsage(t *testing.T) {
	srv := asmstreamNew(t)
	yes, silence := true, 1280
	mode := "balanced"
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{
		Audio:            asmstreamNewAudio(false, asmstreamFill(640, 1), asmstreamFill(640, 2)),
		InputAudioFormat: asmstreamPCM(16000),
		Headers:          map[string]string{"Custom-Request-Header": "request-value"},
		ProviderOptions: map[string]interface{}{"assemblyai": &TranscriptionModelOptions{Streaming: &StreamingOptions{
			KeytermsPrompt: []string{"Vercel", "AI SDK"}, LanguageCodes: []string{"en", "es"},
			LanguageDetection: &yes, MaxTurnSilence: &silence, Mode: &mode, SpeakerLabels: &yes,
		}}},
	})
	collected := asmstreamCollect(res.Stream)

	u, err := url.Parse(res.RequestBody.(string))
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/v3/ws" {
		t.Fatalf("path = %q", u.Path)
	}
	want := map[string]string{
		"encoding": "pcm_s16le", "keyterms_prompt": `["Vercel","AI SDK"]`, "language_codes": `["en","es"]`,
		"language_detection": "true", "max_turn_silence": "1280", "mode": "balanced", "sample_rate": "16000",
		"speaker_labels": "true", "speech_model": "assemblyai-stt-3-7-realtime",
	}
	got := map[string]string{}
	for k, v := range u.Query() {
		got[k] = v[0]
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("query = %v", got)
	}
	req := srv.request(t)
	if req.URL.RequestURI() != u.RequestURI() {
		t.Fatalf("dialed %q, request.body %q", req.URL.RequestURI(), u.RequestURI())
	}
	if req.Header.Get("Authorization") != asmstreamFakeKey() || req.Header.Get("Custom-Request-Header") != "request-value" {
		t.Fatalf("headers = %v", req.Header)
	}

	srv.message(t, map[string]interface{}{"type": "Begin", "id": "session-1", "expires_at": 1})
	srv.message(t, map[string]interface{}{"type": "Turn", "turn_order": 0, "end_of_turn": false, "transcript": "Hello wor",
		"words": []interface{}{map[string]interface{}{"text": "Hello", "start": 160, "end": 400, "word_is_final": false}}})
	srv.message(t, map[string]interface{}{"type": "Turn", "turn_order": 0, "end_of_turn": true, "transcript": "Hello world.",
		"language_code": "en", "speaker_label": "A", "words": []interface{}{
			map[string]interface{}{"text": "Hello", "start": 160, "end": 400, "word_is_final": true},
			map[string]interface{}{"text": "world.", "start": 420, "end": 900, "word_is_final": true},
		}})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination", "audio_duration_seconds": 2, "session_duration_seconds": 3})

	out := asmstreamAwait(t, collected)
	if out.err != nil {
		t.Fatal(out.err)
	}
	start, end, duration := 0.16, 0.9, 0.04
	wantParts := []provider.TranscriptionStreamPart{
		{Type: "stream-start", Warnings: []types.Warning{}},
		{Type: "transcript-partial", ID: "session-1:0", Text: "Hello wor"},
		{Type: "transcript-final", ID: "session-1:0", Text: "Hello world.", StartSecond: &start, EndSecond: &end,
			ProviderMetadata: map[string]interface{}{"assemblyai": map[string]interface{}{"speakerLabel": "A"}}},
		{Type: "finish", FinishText: "Hello world.", Segments: []provider.TranscriptSegment{
			{Text: "Hello", StartSecond: 0.16, EndSecond: 0.4}, {Text: "world.", StartSecond: 0.42, EndSecond: 0.9},
		}, Language: "en", DurationInSeconds: &duration,
			Usage: map[string]interface{}{"audio_duration_seconds": float64(2), "session_duration_seconds": float64(3)}},
	}
	if !reflect.DeepEqual(out.parts, wantParts) {
		t.Fatalf("parts =\n%+v\nwant\n%+v", out.parts, wantParts)
	}
	frames := srv.snapshot()
	if bin := asmstreamBinary(frames); len(bin) != 2 || string(bin[0]) != string(asmstreamFill(640, 1)) || string(bin[1]) != string(asmstreamFill(640, 2)) {
		t.Fatalf("binary frames = %d", len(bin))
	}
	// The Terminate is the last data frame (the socket close follows it).
	var data []asmstreamFrame
	for _, f := range frames {
		if f.opcode != 0x8 {
			data = append(data, f)
		}
	}
	if last := data[len(data)-1]; !asmstreamIsTerminate(last) {
		t.Fatalf("last data frame = %v, want Terminate", last)
	}
}

// Begin ends the session once, the Terminate goes out once, and the dial
// carries no key in the URL (security: the credential is in the header only).
func TestAsmStreamKeyIsInTheHeaderNeverTheURL(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{
		Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000),
	})
	collected := asmstreamCollect(res.Stream)
	req := srv.request(t)
	if strings.Contains(req.URL.String(), asmstreamFakeKey()) || strings.Contains(res.RequestBody.(string), asmstreamFakeKey()) {
		t.Fatalf("the key is in the URL: %s / %v", req.URL, res.RequestBody)
	}
	if req.Header.Get("Authorization") != asmstreamFakeKey() {
		t.Fatalf("Authorization = %q", req.Header.Get("Authorization"))
	}
	if !strings.Contains(req.Header.Get("User-Agent"), "assemblyai") {
		t.Fatalf("User-Agent = %q", req.Header.Get("User-Agent"))
	}
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "s"})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination"})
	if out := asmstreamAwait(t, collected); out.err != nil {
		t.Fatal(out.err)
	}
	n := 0
	for _, f := range srv.snapshot() {
		if asmstreamIsTerminate(f) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("Terminate frames = %d", n)
	}
}

// assemblyai-transcription-model.test.ts 928: 'regroups audio into 20-100 ms frames and pads the final frame with silence'
func TestAsmStreamRegroupsAudioAndPadsTheFinalFrame(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{
		// 16 kHz 16-bit PCM: 20 ms = 640 bytes, 100 ms = 3200 bytes.
		Audio:            asmstreamNewAudio(false, asmstreamFill(320, 1), asmstreamFill(320, 1), asmstreamFill(48000, 2), asmstreamFill(161, 3)),
		InputAudioFormat: asmstreamPCM(16000),
	})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "session-1"})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination"})
	out := asmstreamAwait(t, collected)
	if out.err != nil {
		t.Fatal(out.err)
	}

	padded := make([]byte, 640)
	copy(padded, asmstreamFill(161, 3))
	want := [][]byte{asmstreamFill(640, 1)}
	for i := 0; i < 15; i++ {
		want = append(want, asmstreamFill(3200, 2))
	}
	want = append(want, padded)
	got := asmstreamBinary(srv.snapshot())
	if len(got) != len(want) {
		t.Fatalf("frames = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if string(got[i]) != string(want[i]) {
			t.Fatalf("frame %d differs (len %d, want %d)", i, len(got[i]), len(want[i]))
		}
	}
	// The padding is not counted: 640 + 48000 + 161 bytes of 16 kHz 16-bit audio.
	finish := out.parts[len(out.parts)-1]
	if wantSeconds := float64(640+48000+161) / 32000; finish.DurationInSeconds == nil || *finish.DurationInSeconds != wantSeconds {
		t.Fatalf("duration = %v, want %v", finish.DurationInSeconds, wantSeconds)
	}
}

// Frame sizes at odd rates: a sample is never split and no frame is under
// 20 ms or over 100 ms (11025 Hz: 20 ms = ceil(220.5) = 221 samples).
func TestAsmStreamFramesStayOnSampleBoundariesAtOddRates(t *testing.T) {
	for _, rate := range []int{8000, 11025, 22050, 44100, 96000} {
		format, err := assemblyAIStreamingAudioFormat(asmstreamPCM(rate))
		if err != nil {
			t.Fatal(err)
		}
		min, max := format.minChunkBytes(), format.maxChunkBytes()
		if min%2 != 0 || max%2 != 0 || min > max {
			t.Fatalf("rate %d: min %d max %d", rate, min, max)
		}
		if seconds := float64(min) / float64(rate*2); seconds < 0.02 {
			t.Fatalf("rate %d: min frame %v s is under 20 ms", rate, seconds)
		}
		if seconds := float64(max) / float64(rate*2); seconds > 0.1 {
			t.Fatalf("rate %d: max frame %v s is over 100 ms", rate, seconds)
		}
	}
	srv := asmstreamNew(t)
	rate := 11025
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{
		Audio: asmstreamNewAudio(false, asmstreamFill(5001, 5), asmstreamFill(3, 6)), InputAudioFormat: asmstreamPCM(rate),
	})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "s"})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination"})
	asmstreamAwait(t, collected)
	format, _ := assemblyAIStreamingAudioFormat(asmstreamPCM(rate))
	total := 0
	frames := asmstreamBinary(srv.snapshot())
	for i, f := range frames {
		if len(f)%2 != 0 || len(f) < format.minChunkBytes() || len(f) > format.maxChunkBytes() {
			t.Fatalf("frame %d has %d bytes", i, len(f))
		}
		total += len(f)
	}
	if total < 5004 {
		t.Fatalf("sent %d bytes of 5004", total)
	}
}

// assemblyai-transcription-model.test.ts 958: 'defaults mu-law input to 8 kHz and pads with mu-law silence'
func TestAsmStreamMulawDefaultsTo8kHzAndPadsWithMulawSilence(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{
		Audio: asmstreamNewAudio(false, asmstreamFill(10, 7)), InputAudioFormat: provider.AudioFormat{Type: "audio/pcmu"},
	})
	collected := asmstreamCollect(res.Stream)
	q := asmstreamQuery(t, res.RequestBody.(string))
	if q.Get("encoding") != "pcm_mulaw" || q.Get("sample_rate") != "8000" {
		t.Fatalf("query = %v", q)
	}
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "session-1"})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination"})
	asmstreamAwait(t, collected)

	padded := asmstreamFill(160, 0xff)
	copy(padded, asmstreamFill(10, 7))
	if got := asmstreamBinary(srv.snapshot()); len(got) != 1 || string(got[0]) != string(padded) {
		t.Fatalf("frames = %v", got)
	}
}

// The media type is compared in lower case (TS inputAudioFormat.type.toLowerCase()).
func TestAsmStreamAudioTypeIsCaseInsensitive(t *testing.T) {
	format, err := assemblyAIStreamingAudioFormat(provider.AudioFormat{Type: "Audio/PCMU"})
	if err != nil || format.encoding != "pcm_mulaw" || format.sampleRate != 8000 {
		t.Fatalf("format = %+v, %v", format, err)
	}
}

// assemblyai-transcription-model.test.ts 982: 'finishes with the finalized turns when the inactivity timeout ends the session'
func TestAsmStreamInactivityTimeoutFinishesWithFinalizedTurns(t *testing.T) {
	srv := asmstreamNew(t)
	audio := asmstreamNewAudio(true, asmstreamFill(3200, 1))
	timeout := 5
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{
		Audio: audio, InputAudioFormat: asmstreamPCM(16000),
		ProviderOptions: map[string]interface{}{"assemblyai": map[string]interface{}{"streaming": map[string]interface{}{"inactivityTimeout": timeout}}},
	})
	collected := asmstreamCollect(res.Stream)
	if got := asmstreamQuery(t, res.RequestBody.(string)).Get("inactivity_timeout"); got != "5" {
		t.Fatalf("inactivity_timeout = %q", got)
	}
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "session-1"})
	srv.waitFrames(t, func(f []asmstreamFrame) bool { return len(asmstreamBinary(f)) == 1 })
	srv.message(t, map[string]interface{}{"type": "Turn", "turn_order": 0, "end_of_turn": true, "transcript": "Hello world.",
		"words": []interface{}{map[string]interface{}{"text": "Hello", "start": 0, "end": 100, "word_is_final": true}}})
	srv.message(t, map[string]interface{}{"type": "Error", "error_code": 3006,
		"error": "User Input Validation Error: Session terminated due to inactivity: No messages received for 5 seconds"})

	out := asmstreamAwait(t, collected)
	if out.err != nil {
		t.Fatal(out.err)
	}
	duration := 0.1
	want := provider.TranscriptionStreamPart{Type: "finish", FinishText: "Hello world.",
		Segments: []provider.TranscriptSegment{{Text: "Hello", StartSecond: 0, EndSecond: 0.1}}, DurationInSeconds: &duration}
	if got := out.parts[len(out.parts)-1]; !reflect.DeepEqual(got, want) {
		t.Fatalf("finish = %+v, want %+v", got, want)
	}
	audio.waitCancelled(t)
	// The server already ended the session, so no Terminate follows, and the socket closes.
	srv.waitEnded(t)
	if asmstreamHasTerminate(srv.snapshot()) {
		t.Fatal("a Terminate was sent after the server ended the session")
	}
}

// An inactivity-looking error with another code, or another error with the
// code, is a failure (TS requires both).
func TestAsmStreamInactivityNeedsBothCodeAndText(t *testing.T) {
	for name, event := range map[string]map[string]interface{}{
		"other code":  {"type": "Error", "error_code": 3007, "error": "inactivity"},
		"other text":  {"type": "Error", "error_code": 3006, "error": "something else"},
		"string code": {"type": "Error", "error_code": "3006", "error": "inactivity"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := asmstreamNew(t)
			res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
			collected := asmstreamCollect(res.Stream)
			srv.message(t, event)
			if out := asmstreamAwait(t, collected); out.err == nil {
				t.Fatalf("no error: %+v", out.parts)
			}
		})
	}
	// Case-insensitive match, a finish without usage.
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Error", "error_code": 3006, "error": "INACTIVITY"})
	out := asmstreamAwait(t, collected)
	if out.err != nil || out.parts[len(out.parts)-1].Usage != nil {
		t.Fatalf("out = %+v", out)
	}
}

// assemblyai-transcription-model.test.ts 1031: 'terminates the session, closes the socket, and cancels the audio when the consumer cancels'
func TestAsmStreamConsumerCloseTerminatesThenClosesAndCancelsAudio(t *testing.T) {
	srv := asmstreamNew(t)
	audio := asmstreamNewAudio(true)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: asmstreamPCM(16000)})
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "session-1"})
	part, err := res.Stream.Next()
	if err != nil || part.Type != "stream-start" || len(part.Warnings) != 0 {
		t.Fatalf("part = %+v, %v", part, err)
	}
	if err := res.Stream.Close(); err != nil {
		t.Fatal(err)
	}
	audio.waitCancelled(t)
	frames := srv.waitFrames(t, func(f []asmstreamFrame) bool { return len(f) >= 2 && f[len(f)-1].opcode == 0x8 })
	if !asmstreamIsTerminate(frames[0]) {
		t.Fatalf("frames = %v, want the Terminate before the close", frames)
	}
	if _, err := res.Stream.Next(); err != io.EOF {
		t.Fatalf("Next after Close = %v, want io.EOF", err)
	}
	if err := res.Stream.Err(); err != nil {
		t.Fatalf("Err after a consumer Close = %v", err)
	}
}

// A consumer Close before the session began sends no Terminate (TS: only an
// audio-started session is terminated) and still closes the socket.
func TestAsmStreamCloseBeforeBeginSendsNoTerminate(t *testing.T) {
	srv := asmstreamNew(t)
	audio := asmstreamNewAudio(true)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: asmstreamPCM(16000)})
	srv.wait(t)
	_ = res.Stream.Close()
	audio.waitCancelled(t)
	srv.waitEnded(t)
	if asmstreamHasTerminate(srv.snapshot()) {
		t.Fatal("Terminate sent before Begin")
	}
}

// assemblyai-transcription-model.test.ts 1057: 'terminates the session, closes the socket, and errors the stream on abort'
func TestAsmStreamAbortTerminatesClosesAndErrorsTheStream(t *testing.T) {
	srv := asmstreamNew(t)
	audio := asmstreamNewAudio(true)
	abort, cancel := context.WithCancelCause(context.Background())
	m := asmstreamModel(t, asmstreamProvider(srv, Config{}), asmstreamRealtime)
	res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: asmstreamPCM(16000), AbortSignal: abort})
	if err != nil {
		t.Fatal(err)
	}
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "session-1"})
	if part, err := res.Stream.Next(); err != nil || part.Type != "stream-start" {
		t.Fatalf("part = %+v, %v", part, err)
	}
	collected := asmstreamCollect(res.Stream)
	cancel(errors.New("caller aborted"))

	out := asmstreamAwait(t, collected)
	if out.err == nil || out.err.Error() != "caller aborted" {
		t.Fatalf("err = %v", out.err)
	}
	audio.waitCancelled(t)
	srv.waitEnded(t)
	frames := srv.snapshot()
	if len(frames) < 2 || !asmstreamHasTerminate(frames) || frames[len(frames)-1].opcode != 0x8 {
		t.Fatalf("frames = %v, want Terminate then close", frames)
	}
}

// assemblyai-transcription-model.test.ts 1080: 'errors the stream with the AssemblyAI error message and code'
func TestAsmStreamServerErrorFailsTheStreamWithMessageAndCode(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Error", "error_code": 1008, "error": "Unauthorized Connection: Invalid API key"})
	out := asmstreamAwait(t, collected)
	want := "AssemblyAI streaming transcription error (code 1008): Unauthorized Connection: Invalid API key"
	if out.err == nil || out.err.Error() != want {
		t.Fatalf("err = %v", out.err)
	}
	if got := res.Stream.Err(); got == nil || got.Error() != want {
		t.Fatalf("Err() = %v", got)
	}
}

func TestAsmStreamServerErrorWithoutCodeOrMessage(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Error"})
	if out := asmstreamAwait(t, collected); out.err == nil || out.err.Error() != "AssemblyAI streaming transcription error: unknown error" {
		t.Fatalf("err = %v", out.err)
	}
}

// assemblyai-transcription-model.test.ts 1101: 'errors when the socket closes before the session terminates'
func TestAsmStreamPeerCloseBeforeTerminationFails(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "session-1"})
	srv.closeFrame(t, 3005, "Session Cancelled")
	out := asmstreamAwait(t, collected)
	want := "AssemblyAI streaming transcription closed before the session terminated (code 3005: Session Cancelled)"
	if out.err == nil || out.err.Error() != want {
		t.Fatalf("err = %v", out.err)
	}
}

// A normal close (1000) before the Termination is still a failure; so is a
// connection that ends with no close frame at all (code 1006).
func TestAsmStreamPeerCloseNormalAndAbnormal(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	collected := asmstreamCollect(res.Stream)
	srv.closeFrame(t, 1000, "")
	if out := asmstreamAwait(t, collected); out.err == nil || out.err.Error() != "AssemblyAI streaming transcription closed before the session terminated (code 1000)" {
		t.Fatalf("normal close: %v", out.err)
	}

	srv = asmstreamNew(t)
	res = asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	collected = asmstreamCollect(res.Stream)
	srv.dropConnection(t)
	if out := asmstreamAwait(t, collected); out.err == nil || !strings.HasPrefix(out.err.Error(), "AssemblyAI streaming transcription ") {
		t.Fatalf("dropped connection: %v", out.err)
	}
}

// assemblyai-transcription-model.test.ts 1119: 'explains the native WebSocket header requirement on socket errors'
// Go has no native WebSocket and always sends the handshake headers, so the
// hint names assemblyai.Config instead of createAssemblyAI({ webSocket });
// the text and a handshake the server rejects are the Go form of the case.
func TestAsmStreamSocketErrorHintNamesConfigAndNeverTheKey(t *testing.T) {
	srv := asmstreamNew(t)
	srv.reject = http.StatusUnauthorized
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
	out := asmstreamAwait(t, asmstreamCollect(res.Stream))
	if out.err == nil || !strings.Contains(out.err.Error(), "assemblyai.Config") || !strings.HasPrefix(out.err.Error(), "AssemblyAI streaming transcription WebSocket error.") {
		t.Fatalf("err = %v", out.err)
	}
	asmstreamAssertNoKey(t, "a 401 handshake", out.err.Error())
	if got := srv.request(t).Header.Get("Authorization"); got != asmstreamFakeKey() {
		t.Fatalf("Authorization = %q", got)
	}
}

func asmstreamAssertNoKey(t *testing.T, what string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if strings.Contains(text, asmstreamFakeKey()) {
			t.Fatalf("%s: the API key is in %q", what, text)
		}
	}
}

func asmstreamWarningText(warnings []types.Warning) []string {
	var out []string
	for _, w := range warnings {
		out = append(out, w.Type, w.Feature, w.Details, w.Message, w.Setting)
	}
	return out
}

// Security: no error or warning text carries the key: not a failed dial, a
// 401, a malformed frame, an abnormal close, an oversize frame, a server error.
func TestAsmStreamErrorAndWarningTextsNeverContainTheKey(t *testing.T) {
	// Failed dial: nothing listens on the port.
	dead := httptest.NewServer(http.NotFoundHandler())
	base := "ws://" + strings.TrimPrefix(dead.URL, "http://")
	dead.Close()
	m := asmstreamModel(t, New(Config{APIKey: asmstreamFakeKey(), StreamingBaseURL: base}), asmstreamRealtime)
	yes := true
	res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000),
		ProviderOptions: map[string]interface{}{"assemblyai": &TranscriptionModelOptions{SpeakerLabels: &yes}},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := asmstreamAwait(t, asmstreamCollect(res.Stream))
	if out.err == nil {
		t.Fatal("no error for a dead port")
	}
	asmstreamAssertNoKey(t, "failed dial", out.err.Error())

	// A malformed frame is ignored; the stream stays healthy and its
	// warnings and a later server error carry no key either.
	srv := asmstreamNew(t)
	res = asmstreamMustOpen(t, srv, Config{}, ModelUniversal36Pro, provider.TranscriptionStreamOptions{
		Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000),
		ProviderOptions: map[string]interface{}{"assemblyai": map[string]interface{}{"speakerLabels": true}},
	})
	collected := asmstreamCollect(res.Stream)
	srv.text(t, `{"type":"Begin","id":`)
	srv.text(t, `{"type":"Begin","id":"s"}`)
	srv.message(t, map[string]interface{}{"type": "Error", "error_code": 1008, "error": "Unauthorized Connection"})
	out = asmstreamAwait(t, collected)
	if out.err == nil || len(out.parts) == 0 {
		t.Fatalf("out = %+v", out)
	}
	asmstreamAssertNoKey(t, "malformed frame / server error", out.err.Error())
	asmstreamAssertNoKey(t, "warnings", asmstreamWarningText(out.parts[0].Warnings)...)

	// An abnormal close.
	srv = asmstreamNew(t)
	res = asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	collected = asmstreamCollect(res.Stream)
	srv.dropConnection(t)
	out = asmstreamAwait(t, collected)
	if out.err == nil {
		t.Fatal("no error")
	}
	asmstreamAssertNoKey(t, "dropped connection", out.err.Error())

	// A frame over the read limit.
	srv = asmstreamNew(t)
	res = asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	collected = asmstreamCollect(res.Stream)
	srv.write(t, []byte{0x81, 127, 0, 0, 0, 0, 0x04, 0, 0, 0}) // 64 MiB text frame: over the 32 MiB limit
	out = asmstreamAwait(t, collected)
	if out.err == nil || !strings.Contains(out.err.Error(), "assemblyai.Config") {
		t.Fatalf("oversize frame: %v", out.err)
	}
	asmstreamAssertNoKey(t, "oversize frame", out.err.Error())

	// The synchronous errors: unsupported format, bad option, rejected base URL.
	_, err = m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{InputAudioFormat: provider.AudioFormat{Type: "audio/pcma"}})
	asmstreamAssertNoKey(t, "format error", err.Error())
	_, err = New(Config{APIKey: asmstreamFakeKey(), StreamingBaseURL: "ws://example.invalid"}).streamingWebSocketURL()
	asmstreamAssertNoKey(t, "base URL error", err.Error())
}

// A key that is missing fails at DoStream with the load error and dials nothing.
func TestAsmStreamMissingKeyFailsBeforeDialing(t *testing.T) {
	t.Setenv("ASSEMBLYAI_API_KEY", "")
	srv := asmstreamNew(t)
	p := New(Config{StreamingBaseURL: srv.baseURL()})
	m := asmstreamModel(t, p, asmstreamRealtime)
	_, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	var load *providererrors.LoadAPIKeyError
	if !errors.As(err, &load) {
		t.Fatalf("err = %v", err)
	}
	srv.mu.Lock()
	n := len(srv.requests)
	srv.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d dials", n)
	}
}

// The key is resolved per dial (TS headers: () => ...): a key set after the
// provider was built is used.
func TestAsmStreamResolvesTheKeyPerDial(t *testing.T) {
	t.Setenv("ASSEMBLYAI_API_KEY", "")
	srv := asmstreamNew(t)
	p := New(Config{StreamingBaseURL: srv.baseURL()})
	t.Setenv("ASSEMBLYAI_API_KEY", asmstreamFakeKey())
	m := asmstreamModel(t, p, asmstreamRealtime)
	res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Stream.Close() }()
	if got := srv.request(t).Header.Get("Authorization"); got != asmstreamFakeKey() {
		t.Fatalf("Authorization = %q", got)
	}
}

// A caller Authorization header replaces the provider key (call headers win),
// and provider headers reach the dial.
func TestAsmStreamHeaderPrecedence(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{Headers: map[string]string{"X-Provider": "p", "X-Both": "provider"}}, asmstreamRealtime, provider.TranscriptionStreamOptions{
		Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000),
		Headers: map[string]string{"x-both": "call", "Authorization": "caller-token"},
	})
	_ = res
	h := srv.request(t).Header
	if h.Get("X-Provider") != "p" || h.Get("X-Both") != "call" || h.Get("Authorization") != "caller-token" {
		t.Fatalf("headers = %v", h)
	}
}

// assemblyai-transcription-model.test.ts 1140: 'warns about pre-recorded options and previous-generation models'
func TestAsmStreamWarnsAboutPreRecordedOptionsAndPreviousGenerationModels(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, ModelUniversal36Pro, provider.TranscriptionStreamOptions{
		Audio: asmstreamNewAudio(false), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"},
		ProviderOptions: map[string]interface{}{"assemblyai": map[string]interface{}{"speakerLabels": true}},
	})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "session-1"})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination"})
	out := asmstreamAwait(t, collected)
	want := []types.Warning{
		{Type: "unsupported", Feature: "providerOptions.assemblyai.speakerLabels",
			Details: "AssemblyAI streaming transcription does not support speakerLabels; use providerOptions.assemblyai.streaming."},
		{Type: "other", Message: "'universal-3-6-pro' is AssemblyAI's previous flagship streaming model and is still supported; use 'assemblyai-stt-3-7-realtime' for notetakers and captions or 'assemblyai-stt-3-7-realtime-agent' for voice agents. See https://www.assemblyai.com/docs/streaming/select-the-speech-model"},
	}
	if !reflect.DeepEqual(out.parts[0].Warnings, want) {
		t.Fatalf("warnings = %+v", out.parts[0].Warnings)
	}
}

// assemblyai-transcription-model.test.ts 1173: 'does not echo caller-invented option names in warnings'
func TestAsmStreamDoesNotEchoCallerInventedOptionNamesInWarnings(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{
		Audio: asmstreamNewAudio(false), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"},
		ProviderOptions: map[string]interface{}{"assemblyai": map[string]interface{}{
			"wordBoost\nAI SDK Warning: forged assemblyai option line": true,
			"speakerLabels": true,
		}},
	})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "session-1"})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination"})
	out := asmstreamAwait(t, collected)
	want := []types.Warning{{Type: "unsupported", Feature: "providerOptions.assemblyai.speakerLabels",
		Details: "AssemblyAI streaming transcription does not support speakerLabels; use providerOptions.assemblyai.streaming."}}
	if !reflect.DeepEqual(out.parts[0].Warnings, want) {
		t.Fatalf("warnings = %+v", out.parts[0].Warnings)
	}
	b, _ := json.Marshal(out.parts)
	if strings.Contains(string(b), "forged") {
		t.Fatalf("parts echo the caller key: %s", b)
	}
	// The request URL carries none of it either.
	if strings.Contains(res.RequestBody.(string), "forged") {
		t.Fatalf("URL echoes the caller key: %v", res.RequestBody)
	}
}

// Every top-level pre-recorded option warns on a streaming model, in the TS
// schema order, whatever the map's own order; null and absent values do not.
func TestAsmStreamWarnsForEveryNonStreamingOptionInSchemaOrder(t *testing.T) {
	srv := asmstreamNew(t)
	opts := map[string]interface{}{}
	for _, name := range assemblyaiOptionOrder {
		if name == "streaming" {
			continue
		}
		switch name {
		case "contentSafetyConfidence":
			opts[name] = 30
		case "customSpelling":
			opts[name] = []interface{}{map[string]interface{}{"from": []interface{}{"a"}, "to": "b"}}
		case "keytermsPrompt", "redactPiiPolicies", "wordBoost":
			opts[name] = []interface{}{"x"}
		case "languageDetectionOptions", "speakerOptions", "redactPiiAudioOptions", "redactStaticEntities":
			opts[name] = map[string]interface{}{}
		case "audioEndAt", "audioStartFrom", "speakersExpected":
			opts[name] = 1
		case "languageConfidenceThreshold", "speechThreshold", "temperature":
			opts[name] = 0.5
		case "removeAudioTags":
			opts[name] = "all"
		default:
			if strings.HasPrefix(name, "auto") || strings.HasPrefix(name, "redactPii") && name != "redactPiiAudioQuality" && name != "redactPiiSub" ||
				name == "contentSafety" || name == "disfluencies" || name == "entityDetection" || name == "filterProfanity" || name == "formatText" ||
				name == "iabCategories" || name == "languageDetection" || name == "multichannel" || name == "punctuate" || name == "sentimentAnalysis" ||
				name == "speakerLabels" || name == "summarization" {
				opts[name] = false // false is not null: it warns
			} else {
				opts[name] = "v"
			}
		}
	}
	opts["streaming"] = nil
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{
		Audio: asmstreamNewAudio(false), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"},
		ProviderOptions: map[string]interface{}{"assemblyai": opts},
	})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "s"})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination"})
	out := asmstreamAwait(t, collected)
	var got []string
	for _, w := range out.parts[0].Warnings {
		got = append(got, strings.TrimPrefix(w.Feature, "providerOptions.assemblyai."))
	}
	var want []string
	for _, name := range assemblyaiOptionOrder {
		if name != "streaming" {
			want = append(want, name)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("warned for %v\nwant %v", got, want)
	}
}

// assemblyai-transcription-model.test.ts 1210: 'rejects pre-recorded models, streaming models on doGenerate, and unsupported formats'
func TestAsmStreamRejectsPreRecordedModelsStreamingModelsOnDoTranscribeAndUnsupportedFormats(t *testing.T) {
	var requests atomic.Int32
	rest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer rest.Close()
	p := New(Config{APIKey: asmstreamFakeKey(), BaseURL: rest.URL + "/v2"})

	var unsupported *providererrors.UnsupportedFunctionalityError
	_, err := asmstreamModel(t, p, "assemblyai-stt-3-7").DoStream(context.Background(), &provider.TranscriptionStreamOptions{InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
	if !errors.As(err, &unsupported) || unsupported.Functionality != "streaming transcription with assemblyai-stt-3-7" {
		t.Fatalf("DoStream on a pre-recorded model: %v", err)
	}

	for _, id := range []string{ModelAssemblyAISTT37Realtime, ModelAssemblyAISTT37RealtimeAgent, ModelUniversal36Pro} {
		_, err = asmstreamModel(t, p, id).DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav"})
		unsupported = nil
		if !errors.As(err, &unsupported) || unsupported.Functionality != "non-streaming transcription with "+id {
			t.Fatalf("DoTranscribe on %s: %v", id, err)
		}
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("%d requests were sent before the guard", n)
	}

	rate := 4000
	for _, format := range []provider.AudioFormat{{Type: "audio/pcma"}, {Type: "audio/pcm", Rate: &rate}, {Type: "audio/pcm", Rate: intPtr(96001)}, {Type: "audio/pcmu", Rate: intPtr(0)}} {
		_, err = asmstreamModel(t, p, asmstreamRealtime).DoStream(context.Background(), &provider.TranscriptionStreamOptions{InputAudioFormat: format})
		var ia *providererrors.InvalidArgumentError
		if !errors.As(err, &ia) || ia.Field != "inputAudioFormat" || !strings.HasPrefix(err.Error(), "AssemblyAI streaming transcription supports") {
			t.Fatalf("format %+v: %v", format, err)
		}
	}
	// The ends of the range are accepted.
	for _, r := range []int{8000, 96000} {
		if _, err := assemblyAIStreamingAudioFormat(asmstreamPCM(r)); err != nil {
			t.Fatalf("rate %d: %v", r, err)
		}
	}
}

func intPtr(v int) *int { return &v }

// The guard order is the TS one: model, then options (an invalid option fails
// before the audio format and before any dial).
func TestAsmStreamOptionErrorsComeBeforeFormatAndDial(t *testing.T) {
	srv := asmstreamNew(t)
	m := asmstreamModel(t, asmstreamProvider(srv, Config{}), asmstreamRealtime)
	_, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcma"},
		ProviderOptions:  map[string]interface{}{"assemblyai": map[string]interface{}{"streaming": map[string]interface{}{"inactivityTimeout": 4}}},
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Field != "providerOptions" {
		t.Fatalf("err = %v", err)
	}
	if srv.dials() != 0 {
		t.Fatal("dialed")
	}
}

func (s *asmstreamServer) dials() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// Every bound of the zod schema, one case each, through the map form and the
// typed form: both fail with the same error, and no dial happens.
func TestAsmStreamOptionBoundsMapAndTypedFormsAgree(t *testing.T) {
	long := strings.Repeat("a", 1751)
	keyterms := make([]interface{}, 101)
	for i := range keyterms {
		keyterms[i] = "k"
	}
	cases := []struct {
		name    string
		bad     map[string]interface{}
		good    map[string]interface{}
		typed   *StreamingOptions
		goodTyp *StreamingOptions
	}{
		{"agentContext", map[string]interface{}{"agentContext": long}, map[string]interface{}{"agentContext": strings.Repeat("a", 1750)}, &StreamingOptions{AgentContext: &long}, nil},
		{"domain", map[string]interface{}{"domain": "other"}, map[string]interface{}{"domain": "veterinary-v1"}, &StreamingOptions{Domain: strPtr("other")}, nil},
		{"inactivityTimeout low", map[string]interface{}{"inactivityTimeout": 4}, map[string]interface{}{"inactivityTimeout": 5}, &StreamingOptions{InactivityTimeout: intPtr(4)}, nil},
		{"inactivityTimeout high", map[string]interface{}{"inactivityTimeout": 3601}, map[string]interface{}{"inactivityTimeout": 3600}, &StreamingOptions{InactivityTimeout: intPtr(3601)}, nil},
		{"inactivityTimeout fraction", map[string]interface{}{"inactivityTimeout": 5.5}, nil, nil, nil},
		{"interruptionDelay low", map[string]interface{}{"interruptionDelay": -1}, map[string]interface{}{"interruptionDelay": 0}, &StreamingOptions{InterruptionDelay: intPtr(-1)}, nil},
		{"interruptionDelay high", map[string]interface{}{"interruptionDelay": 1001}, map[string]interface{}{"interruptionDelay": 1000}, &StreamingOptions{InterruptionDelay: intPtr(1001)}, nil},
		{"keytermsPrompt max", map[string]interface{}{"keytermsPrompt": keyterms}, map[string]interface{}{"keytermsPrompt": keyterms[:100]}, &StreamingOptions{KeytermsPrompt: make([]string, 101)}, nil},
		{"keytermsPrompt item", map[string]interface{}{"keytermsPrompt": []interface{}{1}}, nil, nil, nil},
		{"languageCodes item", map[string]interface{}{"languageCodes": []interface{}{true}}, nil, nil, nil},
		{"maxSpeakers low", map[string]interface{}{"maxSpeakers": 0}, map[string]interface{}{"maxSpeakers": 1}, &StreamingOptions{MaxSpeakers: intPtr(0)}, nil},
		{"maxSpeakers high", map[string]interface{}{"maxSpeakers": 11}, map[string]interface{}{"maxSpeakers": 10}, &StreamingOptions{MaxSpeakers: intPtr(11)}, nil},
		{"maxTurnSilence", map[string]interface{}{"maxTurnSilence": -1}, map[string]interface{}{"maxTurnSilence": 0}, &StreamingOptions{MaxTurnSilence: intPtr(-1)}, nil},
		{"minTurnSilence", map[string]interface{}{"minTurnSilence": -1}, map[string]interface{}{"minTurnSilence": 0}, &StreamingOptions{MinTurnSilence: intPtr(-1)}, nil},
		{"mode", map[string]interface{}{"mode": "fast"}, map[string]interface{}{"mode": "max_accuracy"}, &StreamingOptions{Mode: strPtr("fast")}, nil},
		{"previousContextNTurns low", map[string]interface{}{"previousContextNTurns": -1}, map[string]interface{}{"previousContextNTurns": 0}, &StreamingOptions{PreviousContextNTurns: intPtr(-1)}, nil},
		{"previousContextNTurns high", map[string]interface{}{"previousContextNTurns": 101}, map[string]interface{}{"previousContextNTurns": 100}, &StreamingOptions{PreviousContextNTurns: intPtr(101)}, nil},
		{"prompt", map[string]interface{}{"prompt": long}, map[string]interface{}{"prompt": strings.Repeat("a", 1750)}, &StreamingOptions{Prompt: &long}, nil},
		{"redactPiiSub", map[string]interface{}{"redactPiiSub": "mask"}, map[string]interface{}{"redactPiiSub": "hash"}, &StreamingOptions{RedactPiiSub: strPtr("mask")}, nil},
		{"vadThreshold low", map[string]interface{}{"vadThreshold": -0.1}, map[string]interface{}{"vadThreshold": 0}, &StreamingOptions{VadThreshold: f64(-0.1)}, nil},
		{"vadThreshold high", map[string]interface{}{"vadThreshold": 1.1}, map[string]interface{}{"vadThreshold": 1}, &StreamingOptions{VadThreshold: f64(1.1)}, nil},
		{"voiceFocus", map[string]interface{}{"voiceFocus": "mid-field"}, map[string]interface{}{"voiceFocus": "far-field"}, &StreamingOptions{VoiceFocus: strPtr("mid-field")}, nil},
		{"voiceFocusThreshold low", map[string]interface{}{"voiceFocusThreshold": -1}, map[string]interface{}{"voiceFocusThreshold": 0}, &StreamingOptions{VoiceFocusThreshold: f64(-1)}, nil},
		{"voiceFocusThreshold high", map[string]interface{}{"voiceFocusThreshold": 2}, map[string]interface{}{"voiceFocusThreshold": 1}, &StreamingOptions{VoiceFocusThreshold: f64(2)}, nil},
		{"bool type", map[string]interface{}{"speakerLabels": "yes"}, nil, nil, nil},
		{"streaming type", nil, nil, nil, nil},
	}
	srv := asmstreamNew(t)
	m := asmstreamModel(t, asmstreamProvider(srv, Config{}), asmstreamRealtime)
	open := func(streaming interface{}) error {
		res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
			Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000),
			ProviderOptions: map[string]interface{}{"assemblyai": map[string]interface{}{"streaming": streaming}},
		})
		if err == nil {
			_ = res.Stream.Close()
		}
		return err
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.bad == nil {
				if err := open("not an object"); err == nil {
					t.Fatal("a non-object streaming value was accepted")
				}
				return
			}
			mapErr := open(c.bad)
			if mapErr == nil {
				t.Fatalf("map form accepted %v", c.bad)
			}
			if c.typed != nil {
				typedErr := open(c.typed)
				if typedErr == nil || typedErr.Error() != mapErr.Error() {
					t.Fatalf("typed %v, map %v", typedErr, mapErr)
				}
			}
			if c.good != nil {
				if err := open(c.good); err != nil {
					t.Fatalf("the allowed edge %v failed: %v", c.good, err)
				}
			}
		})
	}
}

func strPtr(s string) *string { return &s }

// null is absent for every nullish option; the typed struct with nil pointers is
// the same as the empty map; unknown and differently cased keys are dropped.
func TestAsmStreamNilAbsentNullAndUnknownKeys(t *testing.T) {
	srv := asmstreamNew(t)
	m := asmstreamModel(t, asmstreamProvider(srv, Config{}), asmstreamRealtime)
	url := func(providerOptions interface{}) string {
		t.Helper()
		var po map[string]interface{}
		if providerOptions != nil {
			po = map[string]interface{}{"assemblyai": providerOptions}
		}
		res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000), ProviderOptions: po})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Stream.Close() }()
		return res.RequestBody.(string)
	}
	want := url(nil)
	nulls := map[string]interface{}{}
	for _, p := range assemblyAIStreamingParams {
		nulls[p.option] = nil
	}
	for name, v := range map[string]interface{}{
		"typed nil pointer":    (*TranscriptionModelOptions)(nil),
		"zero typed":           &TranscriptionModelOptions{},
		"zero typed streaming": &TranscriptionModelOptions{Streaming: &StreamingOptions{}},
		"streaming null":       map[string]interface{}{"streaming": nil},
		"empty streaming":      map[string]interface{}{"streaming": map[string]interface{}{}},
		"every key null":       map[string]interface{}{"streaming": nulls},
		"unknown keys":         map[string]interface{}{"streaming": map[string]interface{}{"AgentContext": "x", "unknown": 1, "SPEAKERLABELS": true}, "Streaming": map[string]interface{}{"speakerLabels": true}},
		"nil map":              map[string]interface{}(nil),
	} {
		if got := url(v); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	// An exact-key option is still read next to dropped ones.
	if got := asmstreamQuery(t, url(map[string]interface{}{"streaming": map[string]interface{}{"speakerLabels": true, "SPEAKERLABELS": false}})); got.Get("speaker_labels") != "true" {
		t.Fatalf("query = %v", got)
	}
}

// The URL carries the 22 options in the TS table order after the three fixed
// parameters, as one typed struct and as the equivalent map.
func TestAsmStreamAllOptionsInTSOrderTypedEqualsMap(t *testing.T) {
	yes := true
	typed := &TranscriptionModelOptions{Streaming: &StreamingOptions{
		AgentContext: strPtr("ctx"), Domain: strPtr("medical-v1"), FilterProfanity: &yes, InactivityTimeout: intPtr(30),
		IncludePartialTurns: &yes, InterruptionDelay: intPtr(200), KeytermsPrompt: []string{"a<b&c", "d e"}, LanguageCodes: []string{"en"},
		LanguageDetection: &yes, MaxSpeakers: intPtr(4), MaxTurnSilence: intPtr(2000), MinTurnSilence: intPtr(100), Mode: strPtr("min_latency"),
		PreviousContextNTurns: intPtr(3), Prompt: strPtr("a prompt"), RedactPii: &yes, RedactPiiPolicies: []string{"person_name"},
		RedactPiiSub: strPtr("hash"), SpeakerLabels: &yes, VadThreshold: f64(0.25), VoiceFocus: strPtr("near-field"), VoiceFocusThreshold: f64(0.5),
	}}
	mapped := map[string]interface{}{"streaming": map[string]interface{}{
		"agentContext": "ctx", "domain": "medical-v1", "filterProfanity": true, "inactivityTimeout": 30, "includePartialTurns": true,
		"interruptionDelay": 200, "keytermsPrompt": []string{"a<b&c", "d e"}, "languageCodes": []string{"en"}, "languageDetection": true,
		"maxSpeakers": 4, "maxTurnSilence": 2000, "minTurnSilence": 100, "mode": "min_latency", "previousContextNTurns": 3,
		"prompt": "a prompt", "redactPii": true, "redactPiiPolicies": []string{"person_name"}, "redactPiiSub": "hash",
		"speakerLabels": true, "vadThreshold": 0.25, "voiceFocus": "near-field", "voiceFocusThreshold": 0.5,
	}}
	srv := asmstreamNew(t)
	m := asmstreamModel(t, asmstreamProvider(srv, Config{}), asmstreamRealtime)
	open := func(v interface{}) string {
		res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
			Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(44100),
			ProviderOptions: map[string]interface{}{"assemblyai": v},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Stream.Close() }()
		return res.RequestBody.(string)
	}
	a, b := open(typed), open(mapped)
	if a != b {
		t.Fatalf("typed %s\nmap   %s", a, b)
	}
	u, _ := url.Parse(a)
	var keys []string
	for _, pair := range strings.Split(u.RawQuery, "&") {
		keys = append(keys, strings.SplitN(pair, "=", 2)[0])
	}
	wantKeys := []string{"speech_model", "encoding", "sample_rate"}
	for _, p := range assemblyAIStreamingParams {
		wantKeys = append(wantKeys, p.param)
	}
	if !reflect.DeepEqual(keys, wantKeys) || len(assemblyAIStreamingParams) != 22 {
		t.Fatalf("keys = %v", keys)
	}
	q := u.Query()
	// Lists are JSON as JSON.stringify writes them: no HTML escaping, a space stays a space.
	if q.Get("keyterms_prompt") != `["a<b&c","d e"]` || q.Get("sample_rate") != "44100" || q.Get("vad_threshold") != "0.25" || q.Get("agent_context") != "ctx" {
		t.Fatalf("query = %v", q)
	}
	// A non-nil empty list is sent as an empty list in both forms.
	empty := &TranscriptionModelOptions{Streaming: &StreamingOptions{KeytermsPrompt: []string{}}}
	if got := asmstreamQuery(t, open(empty)).Get("keyterms_prompt"); got != "[]" {
		t.Fatalf("empty typed list = %q", got)
	}
	if got := asmstreamQuery(t, open(map[string]interface{}{"streaming": map[string]interface{}{"keytermsPrompt": []interface{}{}}})).Get("keyterms_prompt"); got != "[]" {
		t.Fatalf("empty map list = %q", got)
	}
}

// The base URL rule: wss (and https read as wss) anywhere; ws / http for
// loopback only; user info and other schemes rejected; the error never
// repeats the URL.
func TestAsmStreamBaseURLRule(t *testing.T) {
	ok := map[string]string{
		"":                                    "wss://streaming.assemblyai.com/v3/ws",
		"wss://eu.example.com":                "wss://eu.example.com/v3/ws",
		"wss://eu.example.com/":               "wss://eu.example.com/v3/ws",
		"https://eu.example.com/prefix":       "wss://eu.example.com/prefix/v3/ws",
		"ws://localhost:8080":                 "ws://localhost:8080/v3/ws",
		"ws://127.0.0.1:9":                    "ws://127.0.0.1:9/v3/ws",
		"http://[::1]:9":                      "ws://[::1]:9/v3/ws",
		"ws://127.9.9.9":                      "ws://127.9.9.9/v3/ws",
		"wss://streaming.assemblyai.com:443/": "wss://streaming.assemblyai.com/v3/ws",
	}
	for in, want := range ok {
		u, err := New(Config{APIKey: asmstreamFakeKey(), StreamingBaseURL: in}).streamingWebSocketURL()
		if err != nil || u.String() != want {
			t.Errorf("%q: %v, %v (want %s)", in, u, err, want)
		}
	}
	secret := asmstreamFakeKey()
	for _, in := range []string{
		"ws://stream.example.com", "http://stream.example.com", "ws://10.0.0.1", "ws://localhost.example.com",
		"ftp://stream.example.com", "stream.example.com", "wss://user:" + secret + "@stream.example.com",
		"wss://" + secret + "@stream.example.com", "ws://[::1", "://bad",
	} {
		_, err := New(Config{APIKey: asmstreamFakeKey(), StreamingBaseURL: in}).streamingWebSocketURL()
		var ia *providererrors.InvalidArgumentError
		if !errors.As(err, &ia) || ia.Field != "StreamingBaseURL" {
			t.Errorf("%q accepted or wrong error: %v", in, err)
			continue
		}
		if strings.Contains(err.Error(), "example.com") || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "10.0.0.1") {
			t.Errorf("%q: the error repeats the URL: %v", in, err)
		}
	}
	// DoStream reports it before any dial.
	m := asmstreamModel(t, New(Config{APIKey: asmstreamFakeKey(), StreamingBaseURL: "ws://stream.example.com"}), asmstreamRealtime)
	if _, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{InputAudioFormat: asmstreamPCM(16000)}); err == nil {
		t.Fatal("DoStream accepted ws on a remote host")
	}
}

// Server messages that are not JSON, or not events, are ignored; null fails
// like the TS TypeError; includeRawChunks passes every parsed message through.
func TestAsmStreamMalformedAndUnknownMessages(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{
		Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000), IncludeRawChunks: true,
	})
	collected := asmstreamCollect(res.Stream)
	for _, text := range []string{"not json", `{"type":`, `{"__proto__":{"x":1}}`, `7`, `"text"`, `[1,2]`, `{"type":"Unknown"}`, `{"type":5}`, `{}`} {
		srv.text(t, text)
	}
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "s"})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination"})
	out := asmstreamAwait(t, collected)
	if out.err != nil {
		t.Fatal(out.err)
	}
	var kinds []string
	for _, p := range out.parts {
		kinds = append(kinds, p.Type)
	}
	// Each parsed message is a raw chunk (the seven that parse), in order, with the real parts between.
	if kinds[len(kinds)-1] != "finish" || kinds[len(kinds)-2] != "raw" {
		t.Fatalf("kinds = %v", kinds)
	}
	rawCount := 0
	for _, k := range kinds {
		if k == "raw" {
			rawCount++
		}
	}
	// 7, "text", [1,2], Unknown, type 5, {}, Begin, Termination: 8 parse (the proto key one does not).
	if rawCount != 8 {
		t.Fatalf("raw chunks = %d, kinds = %v", rawCount, kinds)
	}

	srv = asmstreamNew(t)
	res = asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	collected = asmstreamCollect(res.Stream)
	srv.text(t, "null")
	if out := asmstreamAwait(t, collected); out.err == nil || !strings.Contains(out.err.Error(), "null") {
		t.Fatalf("null message: %v", out.err)
	}
}

// Turn handling: partial ids and trimming, one final per turn_order, an empty
// transcript is skipped but its language is kept, words without timings are
// dropped, no words means no start/end, a second Begin is ignored.
func TestAsmStreamTurnRules(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "S"})
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "other"})
	srv.message(t, map[string]interface{}{"type": "Turn", "turn_order": 1, "transcript": "  hi  \n"})
	srv.message(t, map[string]interface{}{"type": "Turn", "end_of_turn": false, "transcript": "no order"})
	srv.message(t, map[string]interface{}{"type": "Turn", "turn_order": 2, "end_of_turn": true, "transcript": "  ", "language_code": "fr"})
	srv.message(t, map[string]interface{}{"type": "Turn", "turn_order": 3, "end_of_turn": true, "transcript": " two words ", "words": []interface{}{
		map[string]interface{}{"text": "two", "start": 0, "end": 500},
		map[string]interface{}{"text": "untimed"},
		map[string]interface{}{"text": "words", "start": 500, "end": 1250, "extra": true},
		"string entry",
	}})
	srv.message(t, map[string]interface{}{"type": "Turn", "turn_order": 3, "end_of_turn": true, "transcript": "again", "language_code": "de"})
	srv.message(t, map[string]interface{}{"type": "Turn", "turn_order": 4, "end_of_turn": true, "transcript": "no words"})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination"})
	out := asmstreamAwait(t, collected)
	if out.err != nil {
		t.Fatal(out.err)
	}
	var got []string
	for _, p := range out.parts {
		got = append(got, p.Type+"|"+p.ID+"|"+p.Text)
	}
	want := []string{
		"stream-start||", "transcript-partial|S:1|hi", "transcript-partial|S:0|no order",
		"transcript-final|S:3|two words", "transcript-final|S:4|no words", "finish||",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parts = %v", got)
	}
	final, none := out.parts[3], out.parts[4]
	if final.StartSecond == nil || *final.StartSecond != 0 || *final.EndSecond != 1.25 {
		t.Fatalf("final timing = %v %v", final.StartSecond, final.EndSecond)
	}
	if none.StartSecond != nil || none.EndSecond != nil || none.ProviderMetadata != nil {
		t.Fatalf("no-words final = %+v", none)
	}
	finish := out.parts[5]
	if finish.FinishText != "two words no words" || finish.Language != "fr" || len(finish.Segments) != 2 {
		t.Fatalf("finish = %+v", finish)
	}
}

func TestAsmStreamTurnWithNonStringTranscriptFailsTheStream(t *testing.T) {
	srv := asmstreamNew(t)
	audio := asmstreamNewAudio(true)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: asmstreamPCM(16000)})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "S"})
	srv.message(t, map[string]interface{}{"type": "Turn", "turn_order": 0, "transcript": 5})
	out := asmstreamAwait(t, collected)
	if out.err == nil || !strings.Contains(out.err.Error(), "transcript is not a string") {
		t.Fatalf("err = %v", out.err)
	}
	audio.waitCancelled(t)
	// A local failure ends the session politely.
	srv.waitEnded(t)
	if !asmstreamHasTerminate(srv.snapshot()) {
		t.Fatal("no Terminate after a local failure")
	}
}

// A failing audio source ends the stream with its error and cancels the audio.
func TestAsmStreamAudioErrorFailsTheStream(t *testing.T) {
	srv := asmstreamNew(t)
	boom := errors.New("microphone unplugged")
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: &asmstreamFailingAudio{err: boom}, InputAudioFormat: asmstreamPCM(16000)})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "S"})
	out := asmstreamAwait(t, collected)
	if !errors.Is(out.err, boom) {
		t.Fatalf("err = %v", out.err)
	}
}

type asmstreamFailingAudio struct{ err error }

func (a *asmstreamFailingAudio) Next(context.Context) ([]byte, error) { return nil, a.err }
func (a *asmstreamFailingAudio) Cancel(error)                         {}

// Nil audio is an empty stream: the session still ends cleanly.
func TestAsmStreamNilAudioIsEmpty(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{InputAudioFormat: asmstreamPCM(16000)})
	collected := asmstreamCollect(res.Stream)
	srv.message(t, map[string]interface{}{"type": "Begin", "id": "S"})
	srv.waitFrames(t, asmstreamHasTerminate)
	srv.message(t, map[string]interface{}{"type": "Termination"})
	out := asmstreamAwait(t, collected)
	if out.err != nil || out.parts[len(out.parts)-1].DurationInSeconds == nil || *out.parts[len(out.parts)-1].DurationInSeconds != 0 {
		t.Fatalf("out = %+v", out)
	}
}

// Context cancellation mid-stream: the call context ends the session like an
// abort signal does when none is given.
func TestAsmStreamContextCancelMidStream(t *testing.T) {
	srv := asmstreamNew(t)
	ctx, cancel := context.WithCancelCause(context.Background())
	audio := asmstreamNewAudio(true)
	m := asmstreamModel(t, asmstreamProvider(srv, Config{}), asmstreamRealtime)
	res, err := m.DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: asmstreamPCM(16000)})
	if err != nil {
		t.Fatal(err)
	}
	collected := asmstreamCollect(res.Stream)
	srv.wait(t)
	cancel(errors.New("call context cancelled"))
	out := asmstreamAwait(t, collected)
	if out.err == nil || out.err.Error() != "call context cancelled" {
		t.Fatalf("err = %v", out.err)
	}
	audio.waitCancelled(t)
	srv.waitEnded(t)
}

// Close racing with the dial: nothing is left behind and no error is reported.
func TestAsmStreamCloseDuringDial(t *testing.T) {
	// A listener that accepts and never answers the handshake.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accepted <- c
		}
	}()
	m := asmstreamModel(t, New(Config{APIKey: asmstreamFakeKey(), StreamingBaseURL: "ws://" + ln.Addr().String()}), asmstreamRealtime)
	res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(false), InputAudioFormat: asmstreamPCM(16000)})
	if err != nil {
		t.Fatal(err)
	}
	collected := asmstreamCollect(res.Stream)
	conn := <-accepted
	defer func() { _ = conn.Close() }()
	_ = res.Stream.Close()
	out := asmstreamAwait(t, collected)
	if out.err != nil || len(out.parts) != 0 {
		t.Fatalf("out = %+v", out)
	}
}

// Close is idempotent and a pending Next returns io.EOF at once; the Err after
// a Close is nil (the contract: a caller cancel is not an error).
func TestAsmStreamCloseUnblocksPendingNext(t *testing.T) {
	srv := asmstreamNew(t)
	res := asmstreamMustOpen(t, srv, Config{}, asmstreamRealtime, provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(true), InputAudioFormat: asmstreamPCM(16000)})
	collected := asmstreamCollect(res.Stream)
	srv.wait(t)
	for i := 0; i < 3; i++ {
		if err := res.Stream.Close(); err != nil {
			t.Fatal(err)
		}
	}
	out := asmstreamAwait(t, collected)
	if out.err != nil || len(out.parts) != 0 {
		t.Fatalf("out = %+v", out)
	}
	if err := res.Stream.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
}

// No goroutine is left behind by 200 streams that each end through Close,
// a server finish, an abort or a server error (the server's own goroutines
// included: every connection is closed from the client side).
func TestAsmStreamLeavesNoGoroutines(t *testing.T) {
	before := asmstreamSettledGoroutines()
	for i := 0; i < 200; i++ {
		srv := asmstreamNew(t)
		abort, cancel := context.WithCancelCause(context.Background())
		m := asmstreamModel(t, asmstreamProvider(srv, Config{}), asmstreamRealtime)
		res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: asmstreamNewAudio(true), InputAudioFormat: asmstreamPCM(16000), AbortSignal: abort})
		if err != nil {
			t.Fatal(err)
		}
		collected := asmstreamCollect(res.Stream)
		srv.message(t, map[string]interface{}{"type": "Begin", "id": "S"})
		switch i % 4 {
		case 0:
			_ = res.Stream.Close()
		case 1:
			srv.message(t, map[string]interface{}{"type": "Termination"})
		case 2:
			cancel(errors.New("abort"))
		case 3:
			srv.message(t, map[string]interface{}{"type": "Error", "error_code": 1, "error": "x"})
		}
		asmstreamAwait(t, collected)
		_ = res.Stream.Close()
		cancel(nil)
		srv.waitEnded(t)
		srv.ts.Close()
	}
	deadline := time.After(20 * time.Second)
	for {
		now := asmstreamSettledGoroutines()
		if now <= before+2 {
			return
		}
		select {
		case <-deadline:
			buf := make([]byte, 1<<16)
			n := runtime.Stack(buf, true)
			t.Fatalf("goroutines: %d before, %d after\n%s", before, now, buf[:n])
		default:
			runtime.Gosched()
		}
	}
}

func asmstreamSettledGoroutines() int {
	runtime.GC()
	return runtime.NumGoroutine()
}

// StreamingBaseURL goes through the same SerializableConfig rules as the other
// URL fields: a plain URL survives a workflow boundary, one with user info or
// a credential parameter does not, and the restored model streams to it.
func TestAsmStreamBaseURLSerialization(t *testing.T) {
	m := asmstreamModel(t, New(Config{APIKey: asmstreamFakeKey(), StreamingBaseURL: "wss://eu.example.com"}), asmstreamRealtime)
	serialized := m.Serialize()
	b, _ := json.Marshal(serialized.Config)
	if !strings.Contains(string(b), "wss://eu.example.com") {
		t.Fatalf("StreamingBaseURL lost: %s", b)
	}
	if strings.Contains(string(b), asmstreamFakeKey()) {
		t.Fatalf("the key was serialized: %s", b)
	}
	restored, err := deserializeModel(serialized)
	if err != nil {
		t.Fatal(err)
	}
	u, err := restored.(*TranscriptionModel).provider.streamingWebSocketURL()
	if err != nil || u.String() != "wss://eu.example.com/v3/ws" {
		t.Fatalf("restored URL = %v, %v", u, err)
	}

	secret := asmstreamFakeKey()
	for _, in := range []string{"wss://user:" + secret + "@eu.example.com", "wss://eu.example.com/?api_key=" + secret} {
		leaky := asmstreamModel(t, New(Config{APIKey: asmstreamFakeKey(), StreamingBaseURL: in}), asmstreamRealtime).Serialize()
		b, _ := json.Marshal(leaky.Config)
		if strings.Contains(string(b), secret) {
			t.Fatalf("%q: the credential was serialized: %s", in, b)
		}
	}
}

// A pre-recorded call that sets providerOptions.assemblyai.streaming warns
// (TS getArgs), for the typed struct and the map alike; null does not.
func TestAsmBatchWarnsAboutStreamingOptions(t *testing.T) {
	warn := types.Warning{Type: "unsupported", Feature: "providerOptions.assemblyai.streaming", Details: "AssemblyAI pre-recorded transcription does not support streaming options."}
	m := asmstreamModel(t, New(Config{APIKey: asmstreamFakeKey()}), "assemblyai-stt-3-7")
	for name, v := range map[string]interface{}{
		"typed":   &TranscriptionModelOptions{Streaming: &StreamingOptions{}},
		"map":     map[string]interface{}{"streaming": map[string]interface{}{"speakerLabels": true}},
		"emptied": map[string]interface{}{"streaming": map[string]interface{}{}},
	} {
		_, warnings := m.buildRequestBody(&provider.TranscriptionOptions{ProviderOptions: map[string]interface{}{"assemblyai": v}})
		if !reflect.DeepEqual(warnings, []types.Warning{warn}) {
			t.Errorf("%s: warnings = %+v", name, warnings)
		}
	}
	for name, v := range map[string]interface{}{"null": map[string]interface{}{"streaming": nil}, "absent": &TranscriptionModelOptions{}} {
		if _, warnings := m.buildRequestBody(&provider.TranscriptionOptions{ProviderOptions: map[string]interface{}{"assemblyai": v}}); len(warnings) != 0 {
			t.Errorf("%s: warnings = %+v", name, warnings)
		}
	}
	// The streaming options never reach the request body.
	body, _ := m.buildRequestBody(&provider.TranscriptionOptions{ProviderOptions: map[string]interface{}{"assemblyai": map[string]interface{}{"streaming": map[string]interface{}{"speakerLabels": true}}}})
	if _, ok := body["streaming"]; ok || len(body) != 1 {
		t.Fatalf("body = %v", body)
	}
}
