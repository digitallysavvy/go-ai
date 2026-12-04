package providers_test

// W5 WebSocket kinds: TestConformanceWS runs every streaming model entry point
// (streaming transcription, streaming speech, speech translation; realtime
// connections) through the axes of the provider conformance matrix that apply
// to a WebSocket call: C provider options, D headers, E lifecycle. Cell names
// follow the matrix: TestConformanceWS/<provider>/<kind>/<method>/<axis>/<variant>.
//
// Per cell: no panic, no hang (a watchdog fails the cell by name), no goroutine of
// the SDK left after Close, a cyclic or unencodable option gives an error and
// no connection reaches the server, CR/LF never reaches a handshake header, the
// fake key appears in no error, warning, result or dial error text.
// Entries that are not listed here fail TestConformanceWSRegistry with the
// line to add.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/assemblyai"
	"github.com/digitallysavvy/go-ai/pkg/providers/azure"
	"github.com/digitallysavvy/go-ai/pkg/providers/cartesia"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepgram"
	"github.com/digitallysavvy/go-ai/pkg/providers/elevenlabs"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	"github.com/digitallysavvy/go-ai/pkg/providers/xai"
)

// confWSEntry is one streaming model entry point.
type confWSEntry struct {
	Dir     string // provider directory (confProviderCtors key)
	Name    string // cell provider name (dir, or dir-variant when a provider has two backends)
	Kind    string // transcription, speech, speechTranslation
	Method  string // doStream, doStreamSpeech
	ModelID string
	Rate    int    // input sample rate (0 = 16000)
	Family  string // key of confWSFamilies
	// Impl is the receiver type(s) (comma separated) of the DoStream /
	// DoStreamSpeech methods this entry exercises (registry check).
	Impl string
	// ProviderKey is the providerOptions key the model reads.
	ProviderKey string
	// Typed is a typed option struct for axis C ("typed struct"), nil when the model has none.
	Typed interface{}
}

func (e confWSEntry) rate() int {
	if e.Rate > 0 {
		return e.Rate
	}
	return 16000
}

// confWSStream is the common view of the three stream part types.
type confWSStream struct {
	next  func() (interface{}, error)
	err   func() error
	close func() error
}

// confWSCall is the result of one entry call.
type confWSCall struct {
	stream  *confWSStream
	extra   interface{} // RequestBody / Response metadata, scanned for the key
	err     error
	audio   *confWSAudio
	text    *confWSText
	started time.Time
}

// confWSAudio is an AudioStream (and the text counterpart below) with three
// shapes: finite (a few chunks then EOF), endless (large chunks without pause,
// to fill a server that stopped reading) and quiet (blocks until cancelled).
type confWSAudio struct {
	shape     string
	n         atomic.Int64
	sent      atomic.Int64 // bytes handed to the client (audio bytes, or text bytes for confWSText)
	cancelled atomic.Int32
	done      chan struct{}
	once      sync.Once
}

func newConfWSAudio(shape string) *confWSAudio {
	return &confWSAudio{shape: shape, done: make(chan struct{})}
}

func (a *confWSAudio) Next(ctx context.Context) ([]byte, error) {
	size, err := a.pull(ctx)
	if err != nil {
		return nil, err
	}
	a.sent.Add(int64(size))
	return make([]byte, size), nil
}

// pull counts one pull and returns the size of the chunk it stands for (the
// text form derives its text from the size without allocating the audio).
func (a *confWSAudio) pull(ctx context.Context) (int, error) {
	switch a.shape {
	case "quiet":
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-a.done:
			return 0, io.EOF
		}
	case "endless":
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		select {
		case <-a.done:
			return 0, io.EOF
		default:
		}
		a.n.Add(1)
		return 512 * 1024, nil
	}
	if a.n.Add(1) > 3 {
		return 0, io.EOF
	}
	return 3200, nil
}

func (a *confWSAudio) Cancel(error) {
	a.cancelled.Add(1)
	a.once.Do(func() { close(a.done) })
}

type confWSText struct{ a *confWSAudio }

func (t *confWSText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	size, err := t.a.pull(ctx)
	if err != nil {
		return nil, err
	}
	text := strings.Repeat("x", size/1024+1)
	t.a.sent.Add(int64(len(text)))
	return &provider.SpeechStreamTextPart{Text: text}, nil
}

func (t *confWSText) Cancel(r error) { t.a.Cancel(r) }

// confWSInput is what one cell passes to the entry.
type confWSInput struct {
	ProviderOptions map[string]interface{}
	Headers         map[string]string
	Audio           string // finite, endless, quiet
	// Abort, when not nil, is the AbortSignal (else the call ctx).
	Abort context.Context
}

// confWSInvoke calls the entry method of model m.
func confWSInvoke(ctx context.Context, e confWSEntry, m interface{}, in confWSInput) (c *confWSCall) {
	c = &confWSCall{started: time.Now()}
	defer func() {
		if r := recover(); r != nil {
			panic(fmt.Sprintf("PANIC in %s %s: %v", e.Name, e.Method, r))
		}
	}()
	a := newConfWSAudio(in.Audio)
	c.audio = a
	switch e.Kind {
	case "transcription":
		s, ok := m.(provider.TranscriptionStreamer)
		if !ok {
			c.err = errors.New("model is not a provider.TranscriptionStreamer")
			return c
		}
		rate := e.rate()
		res, err := s.DoStream(ctx, &provider.TranscriptionStreamOptions{
			Audio: a, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate},
			ProviderOptions: in.ProviderOptions, Headers: in.Headers, AbortSignal: in.Abort,
		})
		if err != nil {
			c.err = err
			return c
		}
		if res == nil || res.Stream == nil {
			c.err = errors.New("nil result without error")
			return c
		}
		st := res.Stream
		c.extra = []interface{}{res.RequestBody, res.Response}
		c.stream = &confWSStream{
			next:  func() (interface{}, error) { p, err := st.Next(); return p, err },
			err:   st.Err,
			close: st.Close,
		}
	case "speech":
		s, ok := m.(provider.SpeechStreamer)
		if !ok {
			c.err = errors.New("model is not a provider.SpeechStreamer")
			return c
		}
		c.text = &confWSText{a: a}
		res, err := s.DoStreamSpeech(ctx, &provider.SpeechStreamOptions{
			Text: c.text, Voice: "v", ProviderOptions: in.ProviderOptions, Headers: in.Headers, AbortSignal: in.Abort,
		})
		if err != nil {
			c.err = err
			return c
		}
		if res == nil || res.Stream == nil {
			c.err = errors.New("nil result without error")
			return c
		}
		st := res.Stream
		c.extra = []interface{}{res.RequestBody, res.Response}
		c.stream = &confWSStream{
			next:  func() (interface{}, error) { p, err := st.Next(); return p, err },
			err:   st.Err,
			close: st.Close,
		}
	case "speechTranslation":
		s, ok := m.(provider.SpeechTranslationModel)
		if !ok {
			c.err = errors.New("model is not a provider.SpeechTranslationModel")
			return c
		}
		rate := e.rate()
		res, err := s.DoStream(ctx, &provider.SpeechTranslationStreamOptions{
			Audio: a, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}, TargetLanguage: "es",
			ProviderOptions: in.ProviderOptions, Headers: in.Headers, AbortSignal: in.Abort,
		})
		if err != nil {
			c.err = err
			return c
		}
		if res == nil || res.Stream == nil {
			c.err = errors.New("nil result without error")
			return c
		}
		st := res.Stream
		c.extra = []interface{}{res.RequestBody, res.Response}
		c.stream = &confWSStream{
			next:  func() (interface{}, error) { p, err := st.Next(); return p, err },
			err:   st.Err,
			close: st.Close,
		}
	}
	return c
}

// confWSModel builds provider and model of one entry against base.
func confWSModel(e confWSEntry, base string, hdr map[string]string) (interface{}, error) {
	p, err := confBuild(e.Dir, base, hdr)
	if e.Dir == "googlevertex" {
		// Vertex Live transcription refuses Express Mode API keys (the key
		// confBuild sets); it authenticates with an OAuth access token.
		p, err = googlevertex.New(googlevertex.Config{Project: "conf-project", Location: "us-central1", AccessToken: confSecret(), BaseURL: base, Headers: hdr})
	}
	if err != nil {
		return nil, err
	}
	var got interface{}
	switch e.Kind {
	case "transcription":
		got, err = p.TranscriptionModel(e.ModelID)
	case "speech":
		got, err = p.SpeechModel(e.ModelID)
	case "speechTranslation":
		mt := reflect.ValueOf(p).MethodByName("SpeechTranslationModel")
		if !mt.IsValid() {
			return nil, errors.New("provider has no SpeechTranslationModel method")
		}
		out := mt.Call([]reflect.Value{reflect.ValueOf(e.ModelID)})
		if !out[1].IsNil() {
			return nil, out[1].Interface().(error)
		}
		got = out[0].Interface()
	}
	if err != nil {
		return nil, err
	}
	if confIsNil(got) {
		return nil, errors.New("nil model")
	}
	return got, nil
}

// ---- goroutine accounting --------------------------------------------------

// confWSSDKGoroutines returns the ids of goroutines running SDK code (pkg/ of
// this module, not the tests and not the canned servers).
func confWSSDKGoroutines() map[string]string {
	var sb strings.Builder
	_ = pprof.Lookup("goroutine").WriteTo(&sb, 2)
	out := map[string]string{}
	for _, blk := range strings.Split(sb.String(), "\n\n") {
		if !strings.Contains(blk, "go-ai/pkg/") || strings.Contains(blk, "providers_test.") || strings.Contains(blk, "testing.tRunner") {
			continue
		}
		head := strings.SplitN(blk, " [", 2)[0]
		out[head] = blk
	}
	return out
}

// confWSSettle waits (polling, no fixed sleep) until every SDK goroutine that was
// not there before has ended; returns the leftovers after the deadline.
func confWSSettle(before map[string]string, limit time.Duration) []string {
	deadline := time.Now().Add(limit)
	for {
		var left []string
		for id, blk := range confWSSDKGoroutines() {
			if _, ok := before[id]; !ok {
				left = append(left, blk)
			}
		}
		if len(left) == 0 || time.Now().After(deadline) {
			sort.Strings(left)
			return left
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
}

// ---- the cell executor -----------------------------------------------------

// confWSDeadline is the watchdog of one cell (a safety net, never asserted on).
const confWSDeadline = 10 * time.Second

// confWSState collects what a cell body reports. The body runs in its own
// goroutine and never touches *testing.T (a hung body may outlive the test).
type confWSState struct {
	mu        sync.Mutex
	errs      []string
	strs      []string // every error / warning / result text, scanned for the key
	abandoned bool
}

func (w *confWSState) errorf(format string, a ...interface{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.abandoned {
		w.errs = append(w.errs, fmt.Sprintf(format, a...))
	}
}

// fatalf records the failure and ends the cell body.
func (w *confWSState) fatalf(format string, a ...interface{}) {
	w.errorf(format, a...)
	runtime.Goexit()
}

func (w *confWSState) note(s string) {
	if s == "" {
		return
	}
	w.mu.Lock()
	w.strs = append(w.strs, s)
	w.mu.Unlock()
}

func (w *confWSState) noteErr(err error) {
	if err != nil {
		w.note(err.Error())
	}
}

func (w *confWSState) noteJSON(v interface{}) {
	if v == nil {
		return
	}
	func() {
		defer func() { _ = recover() }()
		if b, err := json.Marshal(v); err == nil {
			w.note(string(b))
		}
	}()
}

// confWSCell runs body in its own goroutine under the watchdog: a panic fails
// the cell as PANIC, a body that does not return fails it as HANG, SDK
// goroutines left after the body fail it as LEAK, and the fake key in any
// noted text fails it as KEY.
func confWSCell(t *testing.T, body func(w *confWSState)) {
	t.Helper()
	before := confWSSDKGoroutines()
	w := &confWSState{}
	type res struct{ panicked interface{} }
	done := make(chan res, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				buf := make([]byte, 4096)
				buf = buf[:runtime.Stack(buf, false)]
				done <- res{panicked: fmt.Sprintf("%v\n%s", r, buf)}
				return
			}
			done <- res{}
		}()
		body(w)
	}()
	select {
	case r := <-done:
		if r.panicked != nil {
			t.Fatalf("PANIC: %v", r.panicked)
		}
	case <-time.After(confWSDeadline):
		w.mu.Lock()
		w.abandoned = true
		w.mu.Unlock()
		t.Fatalf("HANG: cell did not finish within %v; SDK goroutines still running:\n%s", confWSDeadline, confWSDump(before))
	}
	w.mu.Lock()
	errs := append([]string(nil), w.errs...)
	strs := append([]string(nil), w.strs...)
	w.mu.Unlock()
	for _, s := range strs {
		if strings.Contains(s, confSecret()) {
			errs = append(errs, "KEY: the fake API key appears in an error, warning, result or URL text: "+confWSTrunc(s))
			break
		}
	}
	if left := confWSSettle(before, 5*time.Second); len(left) > 0 {
		errs = append(errs, fmt.Sprintf("LEAK: %d SDK goroutine(s) still running after the cell:\n%s", len(left), strings.Join(left, "\n--\n")))
	}
	for _, e := range errs {
		t.Error(e)
	}
}

func confWSTrunc(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

func confWSDump(before map[string]string) string {
	var out []string
	for id, blk := range confWSSDKGoroutines() {
		if _, ok := before[id]; !ok {
			out = append(out, blk)
		}
	}
	sort.Strings(out)
	if len(out) > 3 {
		out = out[:3]
	}
	return strings.Join(out, "\n--\n")
}

// confWSEntries lists every streaming model entry point of pkg/providers. A new
// DoStream / DoStreamSpeech (or realtime model) that is not covered by an entry
// or a skip line fails TestConformanceWSRegistry.
var confWSEntries = []confWSEntry{
	{Dir: "assemblyai", Name: "assemblyai", Kind: "transcription", Method: "doStream", ModelID: "assemblyai-stt-3-7-realtime", Family: "assemblyai", ProviderKey: "assemblyai", Impl: "TranscriptionModel", Typed: assemblyai.TranscriptionModelOptions{}},
	{Dir: "azure", Name: "azure-mai", Kind: "transcription", Method: "doStream", ModelID: "mai-transcribe-2-streaming", Family: "realtime-session", ProviderKey: "azure", Impl: "azureTranscriptionDispatchModel,AzureMaiTranscriptionModel", Typed: azure.AzureTranscriptionModelOptions{}},
	{Dir: "azure", Name: "azure-openai", Kind: "transcription", Method: "doStream", ModelID: "gpt-4o-transcribe", Family: "realtime-session", ProviderKey: "azure", Impl: "TranscriptionModel", Typed: azure.AzureTranscriptionModelOptions{}},
	{Dir: "cartesia", Name: "cartesia", Kind: "transcription", Method: "doStream", ModelID: "ink-2", Family: "cartesia", ProviderKey: "cartesia", Impl: "TranscriptionModel", Typed: cartesia.TranscriptionModelOptions{}},
	{Dir: "deepgram", Name: "deepgram", Kind: "transcription", Method: "doStream", ModelID: "nova-3", Family: "silent", ProviderKey: "deepgram", Impl: "TranscriptionModel", Typed: deepgram.TranscriptionModelOptions{}},
	{Dir: "deepgram", Name: "deepgram-flux", Kind: "transcription", Method: "doStream", ModelID: "flux-general-en", Family: "silent", ProviderKey: "deepgram", Impl: "TranscriptionModel", Typed: deepgram.TranscriptionModelOptions{}},
	{Dir: "deepgram", Name: "deepgram", Kind: "speech", Method: "doStreamSpeech", ModelID: "flux", Family: "silent", ProviderKey: "deepgram", Impl: "SpeechModel", Typed: deepgram.SpeechModelOptions{}},
	{Dir: "elevenlabs", Name: "elevenlabs", Kind: "transcription", Method: "doStream", ModelID: "scribe_v2_realtime", Family: "elevenlabs", ProviderKey: "elevenlabs", Impl: "TranscriptionModel", Typed: elevenlabs.TranscriptionModelOptions{}},
	{Dir: "elevenlabs", Name: "elevenlabs", Kind: "speech", Method: "doStreamSpeech", ModelID: "eleven_flash_v2_5", Family: "silent", ProviderKey: "elevenlabs", Impl: "SpeechModel", Typed: elevenlabs.SpeechModelOptions{}},
	{Dir: "gateway", Name: "gateway", Kind: "transcription", Method: "doStream", ModelID: "openai/gpt-4o-transcribe", Family: "silent", ProviderKey: "gateway", Impl: "TranscriptionModel"},
	{Dir: "gateway", Name: "gateway", Kind: "speech", Method: "doStreamSpeech", ModelID: "elevenlabs/eleven_flash_v2_5", Family: "silent", ProviderKey: "gateway", Impl: "SpeechModel"},
	{Dir: "google", Name: "google", Kind: "transcription", Method: "doStream", ModelID: "gemini-live-2.5-flash-preview", Family: "google", ProviderKey: "google", Impl: "TranscriptionModel"},
	{Dir: "google", Name: "google", Kind: "speechTranslation", Method: "doStream", ModelID: "gemini-live-2.5-flash-preview", Family: "google", ProviderKey: "google", Impl: "SpeechTranslationModel"},
	{Dir: "googlevertex", Name: "googlevertex", Kind: "transcription", Method: "doStream", ModelID: "gemini-live-2.5-flash-preview", Family: "google", ProviderKey: "vertex", Impl: "GeminiTranscriptionModel"},
	{Dir: "mistral", Name: "mistral", Kind: "transcription", Method: "doStream", ModelID: "voxtral-mini-transcribe-realtime-2602", Family: "realtime-session", ProviderKey: "mistral", Impl: "TranscriptionModel"},
	{Dir: "openai", Name: "openai", Kind: "transcription", Method: "doStream", ModelID: "gpt-4o-transcribe", Family: "silent", ProviderKey: "openai", Impl: "TranscriptionModel"},
	{Dir: "openai", Name: "openai", Kind: "speechTranslation", Method: "doStream", ModelID: "gpt-realtime-translate", Rate: 24000, Family: "silent", ProviderKey: "openai", Impl: "SpeechTranslationModel"},
	{Dir: "xai", Name: "xai", Kind: "transcription", Method: "doStream", ModelID: "grok-stt", Family: "xai", ProviderKey: "xai", Impl: "TranscriptionModel", Typed: xai.XAITranscriptionProviderOptions{}},
}

// ---- one cell run -----------------------------------------------------------

// confWSRun is one call of an entry against one canned server.
type confWSRun struct {
	w      *confWSState
	e      confWSEntry
	srv    *confWSServer
	ctx    context.Context
	cancel context.CancelFunc
	call   *confWSCall
	ended  chan struct{} // closed when the reader goroutine has returned
	endErr error         // valid after ended is closed
	parts  atomic.Int64
	closed atomic.Bool
	// noReader: invoke does not start the reader goroutine (the caller pulls Next).
	noReader bool
}

// confWSSafety bounds each wait inside a cell: a generous hang detector (the
// cell watchdog is above it), never an assertion about speed.
const confWSSafety = 4 * time.Second

func confWSNewRun(w *confWSState, e confWSEntry, mode confWSMode) *confWSRun {
	srv, err := confStartWS(mode, confWSFamilies[e.Family])
	if err != nil {
		w.fatalf("canned server: %v", err)
	}
	r := &confWSRun{w: w, e: e, srv: srv}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	return r
}

// invoke builds the model (provider headers hdr), calls the entry and, when it
// returned a stream, starts the reader goroutine.
func (r *confWSRun) invoke(in confWSInput, hdr map[string]string) {
	m, err := confWSModel(r.e, r.srv.URL(), hdr)
	if err != nil {
		r.w.fatalf("model construction failed (fix the entry in confWSEntries): %v", err)
	}
	r.call = confWSInvoke(r.ctx, r.e, m, in)
	r.w.noteErr(r.call.err)
	r.w.noteJSON(r.call.extra)
	if r.call.stream == nil {
		return
	}
	if r.noReader {
		return
	}
	r.ended = make(chan struct{})
	st := r.call.stream
	go func() {
		defer close(r.ended)
		for i := 0; ; i++ {
			p, err := st.next()
			if !confIsNil(p) {
				if i < 50 {
					r.w.noteJSON(p)
				}
				r.parts.Add(1)
				if err == nil && r.closed.Load() && i > 100000 {
					r.endErr = errors.New("Next kept returning elements without error after Close")
					return
				}
			}
			if err != nil {
				r.endErr = err
				r.w.noteErr(err)
				return
			}
			if i > 1000000 {
				r.endErr = errors.New("Next returned more than 1000000 elements")
				return
			}
		}
	}()
}

// settleOnConnect waits (polling, bounded by the safety net) until the server saw
// a handshake, the call failed, or the stream ended. Reports which.
func (r *confWSRun) settleOnConnect() string {
	if r.call.stream == nil {
		return "call-error"
	}
	deadline := time.Now().Add(confWSSafety)
	for time.Now().Before(deadline) {
		if r.srv.upgraded.Load() > 0 {
			return "connected"
		}
		select {
		case <-r.ended:
			return "ended"
		default:
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
	return "timeout"
}

// confWSFillBound is the number of bytes a client may take from the endless
// source before its write blocks behind a server that stopped reading: far
// more than a 4 KiB receive window plus any socket send buffer and a client
// queue hold (measured round 117: audio blocks after 1-2 pulls of 512 KiB,
// speech text after about 600 KB in 1,200 pulls of 513 bytes).
const confWSFillBound = 16 << 20

// confWSFirstPullNet is the hang net for a client that never pulls the
// source at all (it waits for a server message the canned family does not
// send). Only a source that was never pulled is judged by it.
const confWSFirstPullNet = 60 * time.Second

// waitWriterBlocked waits until the client's write is blocked behind the
// server that stopped reading. It is bounded by work and by observation, not
// by a window of time (round 117: on a loaded host the 1,200 small speech-text
// pulls took longer than the old 4 s deadline and the cell reported VACUOUS;
// round 118: a client that is merely not scheduled for a few tens of
// milliseconds looked quiet, which judged it blocked without a blocked write).
// The verdict "blocked" needs both: the source stopped being pulled AND a
// goroutine is parked in the network poller inside a socket write
// (confWSWriteBlocked; a descheduled goroutine is "runnable", never "IO wait").
// It fails only when the client took more than confWSFillBound bytes without
// blocking (it buffers without bound), when it never pulled at all within the
// hang net, or when it stopped pulling without any blocked write for the hang
// net (it waits for something the canned family does not send). The returned
// text says which.
func (r *confWSRun) waitWriterBlocked() (bool, string) {
	start := time.Now()
	progress := start
	last := int64(-1)
	stable := 0
	for {
		n, sent := r.call.audio.n.Load(), r.call.audio.sent.Load()
		if sent > confWSFillBound {
			return false, fmt.Sprintf("the client took %d bytes in %d pulls without its write blocking (keeps buffering)", sent, n)
		}
		if n == 0 && time.Since(start) > confWSFirstPullNet {
			return false, fmt.Sprintf("the client never pulled the source in %v (waits for a server message the canned family does not send)", confWSFirstPullNet)
		}
		if n != last {
			progress = time.Now()
			stable = 0
		} else if n >= 1 {
			stable++
			if stable >= 40 && stable%10 == 0 && confWSWriteBlocked() {
				return true, ""
			}
			if time.Since(progress) > confWSFirstPullNet {
				return false, fmt.Sprintf("the client stopped pulling after %d pulls (%d bytes) and no goroutine is blocked in a socket write for %v (it waits for something the canned family does not send)", n, sent, confWSFirstPullNet)
			}
		}
		last = n
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
}

func (r *confWSRun) within(what string, d time.Duration, f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		r.w.fatalf("HANG: %s did not return within %v", what, d)
	}
}

// closeStream calls Close on the stream under a safety net.
func (r *confWSRun) closeStream() error {
	var err error
	r.within("Close", confWSSafety, func() { err = r.call.stream.close() })
	r.closed.Store(true)
	return err
}

// waitEnded waits for the reader to return (Next released) under a safety net.
func (r *confWSRun) waitEnded(what string) {
	if r.ended == nil {
		return
	}
	select {
	case <-r.ended:
	case <-time.After(confWSSafety):
		r.w.fatalf("HANG: %s: a Next call did not return within %v", what, confWSSafety)
	}
}

// finish ends the cell: cancel, Close, wait for the reader, cancel the audio,
// stop the server (which waits for its goroutines).
func (r *confWSRun) finish() {
	r.cancel()
	if r.call != nil && r.call.stream != nil {
		_ = r.closeStream()
		r.waitEnded("finish")
	}
	if r.call != nil && r.call.audio != nil {
		r.call.audio.Cancel(nil)
	}
	r.srv.Close()
}

// afterCloseContract checks the stream contract of a closed stream: Next
// returns an error (never an element with nil error) and Err is not
// context.Canceled when the consumer closed it.
func (r *confWSRun) afterCloseContract(consumerClosed bool) {
	var p interface{}
	var err error
	r.within("Next after Close", confWSSafety, func() { p, err = r.call.stream.next() })
	if err == nil {
		r.w.errorf("stream contract: Next after Close returned an element (%T) with a nil error", p)
	}
	if consumerClosed {
		if e := r.call.stream.err(); errors.Is(e, context.Canceled) {
			r.w.errorf("stream contract: Err() reports context.Canceled after the consumer's own Close: %v", e)
		}
	}
}

// ---- axes -------------------------------------------------------------------

type confWSVariant struct {
	Axis, Name string
	Run        func(w *confWSState, e confWSEntry)
}

func confWSCyclic() (map[string]interface{}, map[string]interface{}) {
	a := map[string]interface{}{}
	a["self"] = a
	b := map[string]interface{}{"x": map[string]interface{}{}}
	b["x"].(map[string]interface{})["back"] = b
	return a, b
}

// confWSOptCell returns a runner of axis C: opts built from the entry, class
// "plain" (universal assertions only), "reject" (error, zero connections) or
// "typedNil" (same outcome as absent options).
func confWSOptCell(build func(e confWSEntry) map[string]interface{}, class string) func(w *confWSState, e confWSEntry) {
	return func(w *confWSState, e confWSEntry) {
		in := confWSInput{ProviderOptions: build(e), Audio: "quiet"}
		switch class {
		case "reject":
			r := confWSNewRun(w, e, wsOK)
			defer r.finish()
			r.invoke(in, nil)
			how := r.settleOnConnect()
			switch how {
			case "call-error", "ended":
			default:
				w.errorf("the option was not rejected before the dial (outcome %q): expected an error from the call or the stream", how)
			}
			if how == "ended" && r.endErr == nil {
				w.errorf("the stream ended without an error")
			}
			if n := r.srv.accepted.Load(); n != 0 {
				w.errorf("%d connection(s) reached the server (http %v, upgrades %d); a rejected option must open none", n, r.srv.httpURIs, r.srv.upgraded.Load())
			}
		case "typedNil":
			base := confWSOutcome(w, e, confWSInput{Audio: "quiet"})
			got := confWSOutcome(w, e, in)
			if base != got {
				w.errorf("a typed nil under the provider key must equal absent options:\n  absent: %s\n  typed nil: %s", base, got)
			}
		default:
			r := confWSNewRun(w, e, wsOK)
			defer r.finish()
			r.invoke(in, nil)
			r.settleOnConnect()
		}
	}
}

// confWSOutcome runs one call and reports error / handshake URI as a string.
func confWSOutcome(w *confWSState, e confWSEntry, in confWSInput) string {
	r := confWSNewRun(w, e, wsOK)
	defer r.finish()
	r.invoke(in, nil)
	how := r.settleOnConnect()
	switch how {
	case "connected":
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		return "connected " + strings.Join(r.srv.uris, " ")
	case "call-error":
		return "call error"
	case "ended":
		return "stream error"
	}
	return how
}

// confWSKeyOpts puts v under the provider key.
func confWSKeyOpts(v func(e confWSEntry) interface{}) func(e confWSEntry) map[string]interface{} {
	return func(e confWSEntry) map[string]interface{} {
		return map[string]interface{}{e.ProviderKey: v(e)}
	}
}

type confWSGenericOpts struct {
	Language string `json:"language,omitempty"`
}

func confWSTyped(e confWSEntry) interface{} {
	if e.Typed != nil {
		return e.Typed
	}
	return confWSGenericOpts{}
}

func confWSTypedPtr(e confWSEntry) interface{} {
	t := reflect.TypeOf(confWSTyped(e))
	return reflect.New(t).Interface()
}

func confWSTypedNilPtr(e confWSEntry) interface{} {
	return reflect.Zero(reflect.PointerTo(reflect.TypeOf(confWSTyped(e)))).Interface()
}

func confWSOptionVariants() []confWSVariant {
	v := func(name, class string, build func(e confWSEntry) map[string]interface{}) confWSVariant {
		return confWSVariant{"C-options", name, confWSOptCell(build, class)}
	}
	return []confWSVariant{
		v("absent", "plain", func(confWSEntry) map[string]interface{} { return nil }),
		v("emptyMap", "plain", func(confWSEntry) map[string]interface{} { return map[string]interface{}{} }),
		v("typedStruct", "plain", confWSKeyOpts(confWSTyped)),
		v("typedStructPtr", "plain", confWSKeyOpts(confWSTypedPtr)),
		v("mapForm", "plain", confWSKeyOpts(func(confWSEntry) interface{} { return map[string]interface{}{} })),
		v("unknownProviderKey", "plain", func(confWSEntry) map[string]interface{} {
			return map[string]interface{}{"zz-unknown-provider": map[string]interface{}{"a": 1}}
		}),
		v("unknownOptionKey", "plain", confWSKeyOpts(func(confWSEntry) interface{} { return map[string]interface{}{"zzUnknownOption": 1} })),
		v("cyclicMap", "reject", confWSKeyOpts(func(confWSEntry) interface{} { a, _ := confWSCyclic(); return a })),
		v("cyclicNested", "reject", confWSKeyOpts(func(confWSEntry) interface{} { _, b := confWSCyclic(); return b })),
		v("cyclicOtherKey", "plain", func(confWSEntry) map[string]interface{} {
			a, _ := confWSCyclic()
			return map[string]interface{}{"zz-other": a}
		}),
		v("omittedChan", "plain", confWSKeyOpts(func(confWSEntry) interface{} { return map[string]interface{}{"c": make(chan int)} })),
		v("omittedFunc", "plain", confWSKeyOpts(func(confWSEntry) interface{} { return map[string]interface{}{"f": func() {}} })),
		v("typedNilPtr", "typedNil", confWSKeyOpts(confWSTypedNilPtr)),
		v("typedNilMap", "typedNil", confWSKeyOpts(func(confWSEntry) interface{} { return map[string]interface{}(nil) })),
		v("wrongTypeString", "plain", confWSKeyOpts(func(confWSEntry) interface{} { return "not-an-options-object" })),
		v("wrongTypeInt", "plain", confWSKeyOpts(func(confWSEntry) interface{} { return 7 })),
		v("wrongFieldTypes", "plain", confWSKeyOpts(func(confWSEntry) interface{} {
			return map[string]interface{}{"language": 123, "model": []int{1}, "encoding": map[string]interface{}{"a": 1}, "sampleRate": "x"}
		})),
	}
}

// confWSHeaderCell: handshake (and token request) headers.
func confWSHeaderCell(call map[string]string, cfg map[string]string) func(w *confWSState, e confWSEntry) {
	return func(w *confWSState, e confWSEntry) {
		r := confWSNewRun(w, e, wsOK)
		defer r.finish()
		r.invoke(confWSInput{Headers: call, Audio: "quiet"}, cfg)
		r.settleOnConnect()
		r.finish()
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		for i, h := range r.srv.handshakes {
			confWSCheckHeaders(w, fmt.Sprintf("handshake %d", i), h)
		}
		for i, h := range r.srv.httpHdrs {
			confWSCheckHeaders(w, fmt.Sprintf("http request %d", i), h)
		}
	}
}

func confWSCheckHeaders(w *confWSState, where string, h http.Header) {
	for k, vs := range h {
		if strings.HasPrefix(strings.ToLower(k), "x-injected") {
			w.errorf("CR/LF injection reached %s: header %q was sent", where, k)
		}
		if strings.ContainsAny(k, "\r\n") {
			w.errorf("%s: header name %q holds CR or LF", where, k)
		}
		for _, v := range vs {
			if strings.ContainsAny(v, "\r\n") {
				w.errorf("%s: header %q value %q holds CR or LF", where, k, v)
			}
		}
	}
	if vs := h.Values("X-Trace"); len(vs) > 1 {
		w.errorf("%s: mixed-case duplicate headers were both sent: %q", where, vs)
	}
}

func confWSHeaderVariants() []confWSVariant {
	hv := func(name string, call, cfg map[string]string) confWSVariant {
		return confWSVariant{"D-headers", name, confWSHeaderCell(call, cfg)}
	}
	return []confWSVariant{
		hv("callNil", nil, nil),
		hv("callEmpty", map[string]string{}, nil),
		hv("callMixedCaseDup", map[string]string{"x-trace": "a", "X-Trace": "b"}, nil),
		hv("callCRLFValue", map[string]string{"X-Test": "ok\r\nX-Injected: 1"}, nil),
		hv("callLFValue", map[string]string{"X-Test": "ok\nX-Injected: 1"}, nil),
		hv("callCRLFName", map[string]string{"X-Bad\r\nX-Injected: 1": "v"}, nil),
		hv("configCRLFValue", nil, map[string]string{"X-Test": "ok\r\nX-Injected: 1"}),
		hv("configMixedCaseDup", nil, map[string]string{"x-trace": "a", "X-Trace": "b"}),
	}
}

// confWSLife builds an axis E runner for a server mode.
func confWSLife(mode confWSMode, audio string, body func(r *confWSRun)) func(w *confWSState, e confWSEntry) {
	return func(w *confWSState, e confWSEntry) {
		r := confWSNewRun(w, e, mode)
		defer r.finish()
		body(r)
	}
}

// confWSStart invokes with the given audio shape; a call error ends the cell
// (nothing to close) unless the caller wants it.
func (r *confWSRun) start(audio string) bool {
	r.invoke(confWSInput{Audio: audio}, nil)
	return r.call.stream != nil
}

// connected starts the call and waits for the handshake; false when the
// call failed or never connected (the cell then has nothing more to check).
func (r *confWSRun) connect(audio string) bool {
	if !r.start(audio) {
		return false
	}
	switch how := r.settleOnConnect(); how {
	case "connected":
		return true
	case "ended":
		r.w.errorf("the stream ended before the handshake with the canned server: %v", r.endErr)
	default:
		r.w.errorf("no handshake reached the canned server within %v (outcome %s)", confWSSafety, how)
	}
	return false
}

func confWSLifecycleVariants() []confWSVariant {
	ev := func(name string, f func(w *confWSState, e confWSEntry)) confWSVariant {
		return confWSVariant{"E-lifecycle", name, f}
	}
	mustEnd := func(r *confWSRun, what string) {
		r.waitEnded(what)
		r.afterCloseContract(false)
	}
	return []confWSVariant{
		ev("closeBeforeDialCompletes", confWSLife(wsNoHandshake, "quiet", func(r *confWSRun) {
			if !r.start("quiet") {
				return
			}
			deadline := time.Now().Add(confWSSafety)
			for r.srv.upgraded.Load() == 0 && time.Now().Before(deadline) {
				select {
				case <-r.ended:
					r.afterCloseContract(false)
					return
				default:
				}
				runtime.Gosched()
				time.Sleep(time.Millisecond)
			}
			_ = r.closeStream()
			r.waitEnded("Close while the handshake is unanswered")
			r.afterCloseContract(true)
		})),
		ev("closeMidStream", confWSLife(wsOK, "quiet", func(r *confWSRun) {
			if !r.connect("quiet") {
				return
			}
			_ = r.closeStream()
			r.waitEnded("Close released no blocked Next")
			r.afterCloseContract(true)
		})),
		ev("closeTwice", confWSLife(wsOK, "quiet", func(r *confWSRun) {
			if !r.connect("quiet") {
				return
			}
			_ = r.closeStream()
			_ = r.closeStream()
			r.waitEnded("after double Close")
		})),
		ev("closeConcurrentWithNext", confWSLife(wsOK, "quiet", func(r *confWSRun) {
			if !r.connect("quiet") {
				return
			}
			var wg sync.WaitGroup
			for i := 0; i < 3; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_ = r.call.stream.close()
				}()
			}
			r.within("concurrent Close", confWSSafety, wg.Wait)
			r.closed.Store(true)
			r.waitEnded("concurrent Close")
			r.afterCloseContract(true)
		})),
		ev("ctxCancelledBeforeCall", confWSLife(wsOK, "quiet", func(r *confWSRun) {
			r.cancel()
			if !r.start("quiet") {
				if r.call.err == nil {
					r.w.errorf("no stream and no error")
				}
				return
			}
			r.waitEnded("ctx cancelled before the call")
			if r.endErr == nil {
				r.w.errorf("a call made with a cancelled ctx produced a stream that ended without an error")
			}
			if n := r.srv.upgraded.Load(); n != 0 {
				r.w.errorf("a call made with a cancelled ctx reached the server with %d handshake(s)", n)
			}
		})),
		ev("ctxCancelMidStream", confWSLife(wsOK, "quiet", func(r *confWSRun) {
			if !r.connect("quiet") {
				return
			}
			r.cancel()
			r.waitEnded("ctx cancelled mid-stream")
			if r.endErr == nil {
				r.w.errorf("ctx cancelled mid-stream: the stream ended without an error")
			}
		})),
		ev("abortSignalCancelMidStream", func(w *confWSState, e confWSEntry) {
			r := confWSNewRun(w, e, wsOK)
			defer r.finish()
			abort, cancelAbort := context.WithCancel(context.Background())
			defer cancelAbort()
			r.invoke(confWSInput{Audio: "quiet", Abort: abort}, nil)
			if r.call.stream == nil {
				return
			}
			if r.settleOnConnect() != "connected" {
				return
			}
			cancelAbort()
			r.waitEnded("AbortSignal cancelled mid-stream")
			if r.endErr == nil {
				r.w.errorf("AbortSignal cancelled mid-stream: the stream ended without an error")
			}
		}),
		ev("serverClosesEarly", confWSLife(wsCloseEarly, "quiet", func(r *confWSRun) {
			if !r.start("quiet") {
				return
			}
			mustEnd(r, "server closed the connection right after the handshake")
		})),
		ev("serverClosesAbnormally", confWSLife(wsCloseAbnormal, "quiet", func(r *confWSRun) {
			if !r.start("quiet") {
				return
			}
			mustEnd(r, "server reset the connection")
			if r.endErr == nil {
				r.w.errorf("a connection reset ended the stream without an error")
			}
		})),
		ev("malformedFrame", confWSLife(wsMalformedFrame, "quiet", func(r *confWSRun) {
			if !r.start("quiet") {
				return
			}
			mustEnd(r, "malformed frame (reserved opcode)")
			if r.endErr == nil {
				r.w.errorf("a malformed frame ended the stream without an error")
			}
		})),
		ev("malformedJSON", confWSLife(wsMalformedJSON, "quiet", func(r *confWSRun) {
			if !r.start("quiet") {
				return
			}
			r.settleOnConnect()
			_ = r.closeStream()
			r.waitEnded("Close after non-JSON text frames")
		})),
		ev("oversizeFrame", confWSLife(wsOversize, "quiet", func(r *confWSRun) {
			if !r.start("quiet") {
				return
			}
			mustEnd(r, "oversize frame (1 TiB announced)")
			if r.endErr == nil {
				r.w.errorf("an oversize frame ended the stream without an error")
			}
		})),
		ev("serverErrorMessage", confWSLife(wsErrorMsg, "quiet", func(r *confWSRun) {
			if !r.start("quiet") {
				return
			}
			r.settleOnConnect()
			_ = r.closeStream()
			r.waitEnded("Close after server error messages")
		})),
		ev("serverNeverAnswersHandshakeCtxCancel", confWSLife(wsNoHandshake, "quiet", func(r *confWSRun) {
			if !r.start("quiet") {
				return
			}
			deadline := time.Now().Add(confWSSafety)
			for r.srv.upgraded.Load() == 0 && time.Now().Before(deadline) {
				select {
				case <-r.ended:
					return
				default:
				}
				runtime.Gosched()
				time.Sleep(time.Millisecond)
			}
			r.cancel()
			r.waitEnded("ctx cancelled while the handshake is unanswered")
			if r.endErr == nil {
				r.w.errorf("ctx cancelled during an unanswered handshake: the stream ended without an error")
			}
		})),
		ev("serverStopsReadingThenClose", confWSLife(wsNoRead, "endless", func(r *confWSRun) {
			if !r.connect("endless") {
				return
			}
			if ok, why := r.waitWriterBlocked(); !ok {
				r.w.errorf("VACUOUS: %s; the cell proves nothing", why)
				return
			}
			_ = r.closeStream()
			r.waitEnded("Close while a write is blocked behind a server that stopped reading")
			r.afterCloseContract(true)
		})),
		ev("serverStopsReadingThenCtxCancel", confWSLife(wsNoRead, "endless", func(r *confWSRun) {
			if !r.connect("endless") {
				return
			}
			if ok, why := r.waitWriterBlocked(); !ok {
				r.w.errorf("VACUOUS: %s; the cell proves nothing", why)
				return
			}
			r.cancel()
			r.waitEnded("ctx cancelled while a write is blocked behind a server that stopped reading")
		})),
		ev("dialRefused", func(w *confWSState, e confWSEntry) {
			r := confWSNewRun(w, e, wsOK)
			defer r.finish()
			r.srv.Close() // the port now refuses connections
			r.invoke(confWSInput{Audio: "quiet"}, nil)
			if r.call.stream == nil {
				if r.call.err == nil {
					w.errorf("no stream and no error")
				}
				return
			}
			r.waitEnded("dial to a refused port")
			if r.endErr == nil {
				w.errorf("a refused dial ended the stream without an error")
			}
		}),
		{"E-lifecycle", "closeContract", nil},
	}
}

// confWSContractTest runs the shared Close / Next contract
// (pkg/internal/streamcontract) against a live stream of the entry: five
// subtests, each with its own canned server and a quiet audio source.
func confWSContractTest(t *testing.T, e confWSEntry) {
	t.Helper()
	if os.Getenv("STREAMCONTRACT_N") == "" {
		t.Setenv("STREAMCONTRACT_N", "3") // the live-socket rounds are heavy; CI sets its own
	}
	before := confWSSDKGoroutines()
	streamcontract.Run(t, e.Name+"/"+e.Kind, func(t *testing.T) streamcontract.Subject {
		w := &confWSState{}
		srv, err := confStartWS(wsOK, confWSFamilies[e.Family])
		if err != nil {
			t.Fatalf("canned server: %v", err)
		}
		r := &confWSRun{w: w, e: e, srv: srv, noReader: true}
		r.ctx, r.cancel = context.WithCancel(context.Background())
		m, err := confWSModel(e, srv.URL(), nil)
		if err != nil {
			srv.Close()
			t.Fatalf("model construction failed (fix the entry in confWSEntries): %v", err)
		}
		r.call = confWSInvoke(r.ctx, e, m, confWSInput{Audio: "quiet"})
		if r.call.stream == nil {
			srv.Close()
			t.Skipf("no stream to check the contract on: %v", r.call.err)
		}
		deadline := time.Now().Add(confWSSafety)
		for srv.upgraded.Load() == 0 && time.Now().Before(deadline) {
			runtime.Gosched()
			time.Sleep(time.Millisecond)
		}
		st := r.call.stream
		return streamcontract.Subject{
			Next: func() error {
				p, err := st.next()
				if err == nil && confIsNil(p) {
					return errors.New("nil element without error")
				}
				return err
			},
			Close:   st.close,
			Err:     st.err,
			Release: r.finish,
		}
	})
	if left := confWSSettle(before, 5*time.Second); len(left) > 0 {
		t.Errorf("LEAK: %d SDK goroutine(s) still running after the contract cases:\n%s", len(left), strings.Join(left, "\n--\n"))
	}
}

// ---- skips ------------------------------------------------------------------

type confWSSkipLine struct {
	glob, reason string
	used         bool
}

// confWSLoadSkips reads conformance_ws_skip.tsv: glob<TAB>reason, the glob over
// provider/kind/method/axis/variant (a segment may list alternatives with |, * matches
// one segment's text, a trailing * matches every cell below it).
func confWSLoadSkips(tb testing.TB) []*confWSSkipLine {
	b, err := os.ReadFile("conformance_ws_skip.tsv")
	if err != nil {
		tb.Fatalf("conformance_ws_skip.tsv: %v", err)
	}
	var out []*confWSSkipLine
	for _, ln := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(ln, "#") || strings.TrimSpace(ln) == "" {
			continue
		}
		f := strings.SplitN(ln, "\t", 2)
		if len(f) != 2 || strings.TrimSpace(f[1]) == "" {
			tb.Fatalf("conformance_ws_skip.tsv: line %q needs glob<TAB>reason", ln)
		}
		out = append(out, &confWSSkipLine{glob: f[0], reason: f[1]})
	}
	return out
}

func confWSGlobMatch(glob, id string) bool {
	gs, is := strings.Split(glob, "/"), strings.Split(id, "/")
	if len(gs) > len(is) {
		return false
	}
	for i, g := range gs {
		if g == "*" && i == len(gs)-1 {
			return true
		}
		ok := false
		for _, alt := range strings.Split(g, "|") {
			if m, _ := path.Match(alt, is[i]); m {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return len(gs) == len(is)
}

func confWSSkipReason(skips []*confWSSkipLine, id string) string {
	for _, s := range skips {
		if confWSGlobMatch(s.glob, id) {
			return s.reason
		}
	}
	return ""
}

// ---- the matrix -------------------------------------------------------------

func confWSAllVariants() []confWSVariant {
	var all []confWSVariant
	all = append(all, confWSOptionVariants()...)
	all = append(all, confWSHeaderVariants()...)
	all = append(all, confWSLifecycleVariants()...)
	return all
}

// TestConformanceWS: TestConformanceWS/<provider>/<kind>/<method>/<axis>/<variant>.
// Reproduce one cell: go test ./pkg/providers -run 'TestConformanceWS/deepgram/speech/doStreamSpeech/E-lifecycle/closeMidStream'.
// CONFWS_RUN_SKIPPED=1 runs the cells of skip lines too (to see which still fail).
func TestConformanceWS(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	skips := confWSLoadSkips(t)
	runSkipped := os.Getenv("CONFWS_RUN_SKIPPED") != ""
	variants := confWSAllVariants()
	// The Vertex Live origin is built from the location, not Config.BaseURL;
	// point it at the cell's own server (pkg/internal/testseam, nil in
	// production).
	defer testseam.SetVertexLiveOrigin(func(base string) string {
		if rest, ok := strings.CutPrefix(base, "http://"); ok {
			return "ws://" + strings.SplitN(rest, "/", 2)[0]
		}
		return ""
	})()
	// mark skip lines that match a cell
	for _, e := range confWSEntries {
		for _, v := range variants {
			id := strings.Join([]string{e.Name, e.Kind, e.Method, v.Axis, v.Name}, "/")
			for _, s := range skips {
				if confWSGlobMatch(s.glob, id) {
					s.used = true
				}
			}
		}
	}
	for _, e := range confWSRealtimeEntries {
		for _, v := range confWSRealtimeVariants() {
			id := strings.Join([]string{e.Dir, "realtime", "connect", v.Axis, v.Name}, "/")
			for _, s := range skips {
				if confWSGlobMatch(s.glob, id) {
					s.used = true
				}
			}
		}
	}
	for _, s := range skips {
		if !s.used {
			t.Errorf("conformance_ws_skip.tsv: line %q matches no cell (stale: remove it)", s.glob)
		}
	}
	cells, skipped := 0, 0
	var axes []string
	for _, v := range variants {
		if len(axes) == 0 || axes[len(axes)-1] != v.Axis {
			axes = append(axes, v.Axis)
		}
	}
	var names []string
	byName := map[string][]confWSEntry{}
	for _, e := range confWSEntries {
		if _, ok := byName[e.Name]; !ok {
			names = append(names, e.Name)
		}
		byName[e.Name] = append(byName[e.Name], e)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			for _, e := range byName[name] {
				e := e
				t.Run(e.Kind, func(t *testing.T) {
					t.Run(e.Method, func(t *testing.T) {
						for _, axis := range axes {
							t.Run(axis, func(t *testing.T) {
								for _, v := range variants {
									if v.Axis != axis {
										continue
									}
									v := v
									id := strings.Join([]string{e.Name, e.Kind, e.Method, v.Axis, v.Name}, "/")
									cells++
									reason := confWSSkipReason(skips, id)
									if reason != "" {
										skipped++
									}
									t.Run(v.Name, func(t *testing.T) {
										if reason != "" && !runSkipped {
											t.Skip(reason)
										}
										if v.Run == nil {
											confWSContractTest(t, e)
											return
										}
										confWSCell(t, func(w *confWSState) { v.Run(w, e) })
									})
								}
							})
						}
					})
				})
			}
		})
	}
	t.Logf("WS conformance: %d entries, %d cells, %d skipped", len(confWSEntries), cells, skipped)
}

// TestConformanceWSRegistry fails when a streaming entry point of pkg/providers
// has no entry in confWSEntries.
func TestConformanceWSRegistry(t *testing.T) {
	covered := map[string]bool{}
	names := map[string]bool{}
	for _, e := range confWSEntries {
		k := e.Dir + "/" + e.Kind + "/" + e.Method
		if names[e.Name+"/"+e.Kind+"/"+e.Method] {
			t.Errorf("duplicate entry %s", k)
		}
		names[e.Name+"/"+e.Kind+"/"+e.Method] = true
		for _, impl := range strings.Split(e.Impl, ",") {
			covered[e.Dir+"/"+impl+"."+map[string]string{"doStream": "DoStream", "doStreamSpeech": "DoStreamSpeech"}[e.Method]] = true
		}
	}
	found := confWSScanStreamers(t, ".")
	for _, f := range found {
		if !covered[f] {
			dir, rest, _ := strings.Cut(f, "/")
			recv, meth, _ := strings.Cut(rest, ".")
			t.Errorf("streaming entry point %s has no cells: add {Dir: %q, Name: %q, Kind: <transcription|speech|speechTranslation>, Method: %q, ModelID: <id>, Family: <confWSFamilies key>, ProviderKey: %q, Impl: %q} to confWSEntries in conformance_ws_test.go (a model that cannot be pointed at a local server gets a `<name>/*<TAB>reason` line in conformance_ws_skip.tsv instead of cells)",
				f, dir, dir, strings.ToLower(meth[:1])+meth[1:], dir, recv)
		}
	}
	for k := range covered {
		ok := false
		for _, f := range found {
			if f == k {
				ok = true
			}
		}
		if !ok {
			t.Errorf("confWSEntries covers %s but no such method exists (stale Impl)", k)
		}
	}
	for _, e := range confWSEntries {
		if _, ok := confProviderCtors[e.Dir]; !ok {
			t.Errorf("entry %s: no constructor for %q in confProviderCtors", e.Name, e.Dir)
		}
		if _, ok := confWSFamilies[e.Family]; !ok {
			t.Errorf("entry %s: unknown family %q (see confWSFamilies)", e.Name, e.Family)
		}
	}
}

// confWSScanStreamers lists "<dir>/<Receiver>.<Method>" for every method named
// DoStream or DoStreamSpeech whose options parameter is a streaming options
// type (transcription, speech or speech translation) in a provider package.
func confWSScanStreamers(t *testing.T, root string) []string {
	t.Helper()
	dirs, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	fset := token.NewFileSet()
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(root, d.Name(), "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			af, err := parser.ParseFile(fset, f, nil, 0)
			if err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			for _, decl := range af.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Recv == nil || (fd.Name.Name != "DoStream" && fd.Name.Name != "DoStreamSpeech") {
					continue
				}
				var sig strings.Builder
				for _, p := range fd.Type.Params.List {
					sig.WriteString(types.ExprString(p.Type) + ";")
				}
				if !strings.Contains(sig.String(), "StreamOptions") {
					continue // a language model DoStream (GenerateOptions)
				}
				recv := types.ExprString(fd.Recv.List[0].Type)
				recv = strings.TrimPrefix(recv, "*")
				out = append(out, d.Name()+"/"+recv+"."+fd.Name.Name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// ---- realtime connections ---------------------------------------------------

// confWSRealtimeEntry is a provider realtime model: its server connection
// config (URL, headers) is dialled by ai.ConnectRealtime.
type confWSRealtimeEntry struct {
	Dir, ModelID string
}

// confWSRealtimeEntries lists every provider package with a RealtimeModel /
// ExperimentalRealtimeModel factory (TestConformanceWSRealtimeRegistry).
var confWSRealtimeEntries = []confWSRealtimeEntry{
	{"cartesia", "sonic-2"},
	{"gateway", "openai/gpt-realtime"},
	{"google", "gemini-live-2.5-flash-preview"},
	{"openai", "gpt-realtime"},
	{"xai", "grok-voice"},
}

func confWSRealtimeModel(e confWSRealtimeEntry, base string, hdr map[string]string) (provider.Experimental_RealtimeModelV4, error) {
	p, err := confBuild(e.Dir, base, hdr)
	if err != nil {
		return nil, err
	}
	mt := reflect.ValueOf(p).MethodByName("RealtimeModel")
	if !mt.IsValid() {
		mt = reflect.ValueOf(p).MethodByName("ExperimentalRealtimeModel")
	}
	if !mt.IsValid() {
		return nil, errors.New("provider has no RealtimeModel / ExperimentalRealtimeModel method")
	}
	args := []reflect.Value{reflect.ValueOf(e.ModelID)}
	out := mt.Call(args)
	if !out[1].IsNil() {
		return nil, out[1].Interface().(error)
	}
	m, ok := out[0].Interface().(provider.Experimental_RealtimeModelV4)
	if !ok || confIsNil(m) {
		return nil, errors.New("nil realtime model")
	}
	return m, nil
}

// confWSRealtimeFamily is the wire family of a provider's realtime endpoint.
func confWSRealtimeFamily(dir string) string {
	if dir == "cartesia" {
		return "cartesia"
	}
	return "silent"
}

type confWSRealtimeVariant struct {
	Axis, Name string
	Mode       confWSMode
	Run        func(w *confWSState, r *confWSRTRun)
}

// confWSRTRun is one ConnectRealtime against one canned server.
type confWSRTRun struct {
	w      *confWSState
	e      confWSRealtimeEntry
	srv    *confWSServer
	ctx    context.Context
	cancel context.CancelFunc
	sess   *ai.RealtimeSession
	err    error
}

func (r *confWSRTRun) connect(cfg *provider.RealtimeSessionConfig, hdr map[string]string) {
	m, err := confWSRealtimeModel(r.e, r.srv.URL(), hdr)
	if err != nil {
		r.w.fatalf("model construction failed (fix confWSRealtimeEntries): %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.sess, r.err = ai.ConnectRealtime(r.ctx, m, ai.RealtimeSessionOptions{
			Intent: provider.RealtimeSessionIntentConversation, SessionConfig: cfg, Dialer: ai.WebSocketRealtimeDialer{},
		})
	}()
	select {
	case <-done:
	case <-time.After(confWSSafety):
		r.cancel()
		select {
		case <-done:
			r.w.errorf("HANG: ConnectRealtime did not return within %v (it returned once ctx was cancelled)", confWSSafety)
		case <-time.After(confWSSafety):
			r.w.fatalf("HANG: ConnectRealtime did not return within %v and ignores ctx cancellation", confWSSafety)
		}
	}
	r.w.noteErr(r.err)
}

func (r *confWSRTRun) finish() {
	r.cancel()
	if r.sess != nil {
		done := make(chan struct{})
		go func() { _ = r.sess.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(confWSSafety):
			r.w.errorf("HANG: Session.Close did not return within %v", confWSSafety)
		}
	}
	r.srv.Close()
}

// read runs Read under a safety net.
func (r *confWSRTRun) read(ctx context.Context) (evs []provider.RealtimeServerEvent, err error) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		evs, err = r.sess.Read(ctx)
	}()
	select {
	case <-done:
	case <-time.After(confWSSafety):
		r.w.fatalf("HANG: Session.Read did not return within %v", confWSSafety)
	}
	return
}

func confWSRealtimeVariants() []confWSRealtimeVariant {
	cyc, _ := confWSCyclic()
	return []confWSRealtimeVariant{
		{"C-options", "cyclicSessionOptions", wsOK, func(w *confWSState, r *confWSRTRun) {
			r.connect(&provider.RealtimeSessionConfig{ProviderOptions: map[string]interface{}{r.e.Dir: cyc}}, nil)
			if r.sess != nil && r.err == nil {
				// a session config is sent after the dial: a cyclic member must have failed the connect
				w.errorf("a cyclic session provider option did not fail ConnectRealtime")
			}
			if n := r.srv.accepted.Load(); n != 0 {
				w.errorf("%d connection(s) reached the server; a rejected option must open none", n)
			}
		}},
		{"C-options", "omittedSessionOptions", wsOK, func(w *confWSState, r *confWSRTRun) {
			// Ruling (round 112): a func / chan member of provider options is
			// omitted, as JS JSON.stringify omits it. The call must neither
			// crash nor hang; whether it connects is not asserted here.
			r.connect(&provider.RealtimeSessionConfig{ProviderOptions: map[string]interface{}{r.e.Dir: map[string]interface{}{"c": make(chan int)}}}, nil)
			r.finish()
		}},
		{"D-headers", "configCRLFValue", wsOK, func(w *confWSState, r *confWSRTRun) {
			r.connect(nil, map[string]string{"X-Test": "ok\r\nX-Injected: 1"})
			r.finish()
			r.srv.mu.Lock()
			defer r.srv.mu.Unlock()
			for i, h := range r.srv.handshakes {
				confWSCheckHeaders(w, fmt.Sprintf("handshake %d", i), h)
			}
		}},
		{"E-lifecycle", "closeTwice", wsOK, func(w *confWSState, r *confWSRTRun) {
			r.connect(nil, nil)
			if r.sess == nil {
				return
			}
			_ = r.sess.Close()
			_ = r.sess.Close()
			if _, err := r.read(context.Background()); err == nil {
				w.errorf("Read after Close returned no error")
			}
		}},
		{"E-lifecycle", "closeReleasesBlockedRead", wsOK, func(w *confWSState, r *confWSRTRun) {
			r.connect(nil, nil)
			if r.sess == nil {
				return
			}
			got := make(chan error, 1)
			go func() { _, err := r.sess.Read(context.Background()); got <- err }()
			_ = r.sess.Close()
			select {
			case err := <-got:
				if err == nil {
					w.errorf("a Read blocked while Close ran returned no error")
				}
			case <-time.After(confWSSafety):
				w.errorf("HANG: Close did not release a blocked Read within %v", confWSSafety)
			}
		}},
		{"E-lifecycle", "ctxCancelledBeforeCall", wsOK, func(w *confWSState, r *confWSRTRun) {
			r.cancel()
			r.connect(nil, nil)
			if r.err == nil {
				w.errorf("ConnectRealtime with a cancelled ctx returned no error")
			}
			if n := r.srv.upgraded.Load(); n != 0 {
				w.errorf("a cancelled ctx still reached the server with %d handshake(s)", n)
			}
		}},
		{"E-lifecycle", "ctxCancelMidSession", wsOK, func(w *confWSState, r *confWSRTRun) {
			r.connect(nil, nil)
			if r.sess == nil {
				return
			}
			got := make(chan error, 1)
			go func() { _, err := r.sess.Read(context.Background()); got <- err }()
			r.cancel()
			select {
			case <-got:
			case <-time.After(confWSSafety):
				w.errorf("HANG: cancelling the connect ctx did not end a blocked Read within %v", confWSSafety)
			}
		}},
		{"E-lifecycle", "serverNeverAnswersHandshakeCtxCancel", wsNoHandshake, func(w *confWSState, r *confWSRTRun) {
			go func() {
				deadline := time.Now().Add(confWSSafety)
				for r.srv.upgraded.Load() == 0 && time.Now().Before(deadline) {
					runtime.Gosched()
					time.Sleep(time.Millisecond)
				}
				r.cancel()
			}()
			r.connect(nil, nil)
			if r.err == nil {
				w.errorf("ConnectRealtime returned no error although the handshake was never answered and ctx was cancelled")
			}
		}},
		{"E-lifecycle", "serverClosesEarly", wsCloseEarly, func(w *confWSState, r *confWSRTRun) {
			r.connect(nil, nil)
			if r.sess == nil {
				return
			}
			if _, err := r.read(context.Background()); err == nil {
				w.errorf("Read after the server closed the connection returned no error")
			}
		}},
		{"E-lifecycle", "serverClosesAbnormally", wsCloseAbnormal, func(w *confWSState, r *confWSRTRun) {
			r.connect(nil, nil)
			if r.sess == nil {
				return
			}
			if _, err := r.read(context.Background()); err == nil {
				w.errorf("Read after a connection reset returned no error")
			}
		}},
		{"E-lifecycle", "malformedFrame", wsMalformedFrame, func(w *confWSState, r *confWSRTRun) {
			r.connect(nil, nil)
			if r.sess == nil {
				return
			}
			if _, err := r.read(context.Background()); err == nil {
				w.errorf("Read after a malformed frame returned no error")
			}
		}},
		{"E-lifecycle", "oversizeFrame", wsOversize, func(w *confWSState, r *confWSRTRun) {
			r.connect(nil, nil)
			if r.sess == nil {
				return
			}
			if _, err := r.read(context.Background()); err == nil {
				w.errorf("Read after an oversize frame returned no error")
			}
		}},
		{"E-lifecycle", "serverErrorMessage", wsErrorMsg, func(w *confWSState, r *confWSRTRun) {
			r.connect(nil, nil)
			if r.sess == nil {
				return
			}
			evs, err := r.read(context.Background())
			w.noteJSON(evs)
			w.noteErr(err)
		}},
		{"E-lifecycle", "dialRefused", wsOK, func(w *confWSState, r *confWSRTRun) {
			r.srv.Close()
			r.connect(nil, nil)
			if r.err == nil {
				w.errorf("a refused dial returned no error")
			}
		}},
	}
}

// TestConformanceWSRealtime: TestConformanceWSRealtime/<provider>/realtime/connect/<axis>/<variant>.
// Skip lines of conformance_ws_skip.tsv use the same ids.
func TestConformanceWSRealtime(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	skips := confWSLoadSkips(t)
	runSkipped := os.Getenv("CONFWS_RUN_SKIPPED") != ""
	for _, e := range confWSRealtimeEntries {
		e := e
		t.Run(e.Dir, func(t *testing.T) {
			t.Run("realtime", func(t *testing.T) {
				t.Run("connect", func(t *testing.T) {
					vs := confWSRealtimeVariants()
					for ai, v0 := range vs {
						if ai > 0 && vs[ai-1].Axis == v0.Axis {
							continue
						}
						axis := v0.Axis
						t.Run(axis, func(t *testing.T) {
							for _, v := range vs {
								if v.Axis != axis {
									continue
								}
								v := v
								id := strings.Join([]string{e.Dir, "realtime", "connect", v.Axis, v.Name}, "/")
								t.Run(v.Name, func(t *testing.T) {
									if reason := confWSSkipReason(skips, id); reason != "" && !runSkipped {
										t.Skip(reason)
									}
									confWSCell(t, func(w *confWSState) {
										srv, err := confStartWS(v.Mode, confWSFamilies[confWSRealtimeFamily(e.Dir)])
										if err != nil {
											w.fatalf("canned server: %v", err)
										}
										r := &confWSRTRun{w: w, e: e, srv: srv}
										r.ctx, r.cancel = context.WithCancel(context.Background())
										defer r.finish()
										v.Run(w, r)
									})
								})
							}
						})
					}
				})
			})
		})
	}
}

// TestConformanceWSRealtimeRegistry: every provider package with a realtime
// model factory has an entry in confWSRealtimeEntries.
func TestConformanceWSRealtimeRegistry(t *testing.T) {
	have := map[string]bool{}
	for _, e := range confWSRealtimeEntries {
		have[e.Dir] = true
	}
	fset := token.NewFileSet()
	dirs, _ := os.ReadDir(".")
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(d.Name(), "*.go"))
		found := false
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			af, err := parser.ParseFile(fset, f, nil, 0)
			if err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			for _, decl := range af.Decls {
				if fd, ok := decl.(*ast.FuncDecl); ok && fd.Recv != nil && (fd.Name.Name == "RealtimeModel" || fd.Name.Name == "ExperimentalRealtimeModel") {
					found = true
				}
			}
		}
		if found && !have[d.Name()] {
			t.Errorf("provider %s has a RealtimeModel factory but no realtime cells: add {%q, <model id>} to confWSRealtimeEntries in conformance_ws_test.go", d.Name(), d.Name())
		}
		if !found && have[d.Name()] {
			t.Errorf("confWSRealtimeEntries lists %s but it has no RealtimeModel factory (stale)", d.Name())
		}
	}
}
