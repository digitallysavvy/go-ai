package deepgram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/wsguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/net/websocket"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
)

// deepgramSpeechStreamKeepAlive is how long the socket may sit without a
// client message before an empty Configure keepalive goes out, ahead of the
// server's 60 s inactivity timeout (TS KEEPALIVE_INTERVAL_MS).
const deepgramSpeechStreamKeepAlive = 30 * time.Second

// deepgramSpeechStreamBudget is the number of queued bytes after which the
// stream stops submitting text and stops reading from the socket until the
// consumer drains (TS AUDIO_BACKPRESSURE_BUDGET_BYTES: 1 MiB, roughly 21 s of
// 24 kHz 16-bit PCM). Text already sent cannot be recalled, so the audio the
// server synthesizes for it is still retained: retained audio is bounded by
// this budget plus the audio of the text submitted before the queue filled
// and, here, the one frame being read when the budget is reached.
const deepgramSpeechStreamBudget = 1024 * 1024

// deepgramSpeechStreamAfterFunc schedules the keepalive timer. Tests replace
// it with a manual clock; a stream reads it once when it is created.
var deepgramSpeechStreamAfterFunc = func(d time.Duration, f func()) (stop func()) {
	t := time.AfterFunc(d, f)
	return func() { t.Stop() }
}

// deepgramSpeechStreamTestHook, when set, is told when the stream parks the
// reader ("reader-parked") or the text sender ("text-paused") on the byte
// budget, and after each keepalive (re)schedule ("keepalive:armed" or
// "keepalive:off"). A stream reads it once when it is created. Tests only.
var deepgramSpeechStreamTestHook func(event string)

// deepgramSpeechStreamPartOverhead is the weight, in budget bytes, that every
// queued part adds to its payload size (about what a part costs in memory).
const deepgramSpeechStreamPartOverhead = 256

// The /v2/speak WebSocket emits raw (non-containerized) audio only.
var deepgramSpeechStreamFormats = map[string]struct {
	encoding    string
	rates       []int
	defaultRate int
}{
	"audio/pcm":  {"linear16", []int{8000, 16000, 24000, 32000, 44100, 48000}, 24000},
	"audio/pcmu": {"mulaw", []int{8000, 16000}, 8000},
	"audio/pcma": {"alaw", []int{8000, 16000}, 8000},
}

// deepgramSpeechStreamFrameOrder is the key order of the client messages
// (JSON.stringify of the TS object literals).
var deepgramSpeechStreamFrameOrder = map[string][]string{"": {"type", "text"}}

// The TS speechStreamEventSchema.
var deepgramSpeechStreamEventNode = zodlite.Object(
	zodlite.F("type", zodlite.String),
	zodlite.F("code", zodlite.Nullish(zodlite.String)),
	zodlite.F("description", zodlite.Nullish(zodlite.String)),
	zodlite.F("request_id", zodlite.Nullish(zodlite.String)),
	zodlite.F("model_name", zodlite.Nullish(zodlite.String)),
	zodlite.F("total_audio_duration_ms", zodlite.Nullish(zodlite.Number)),
	zodlite.F("total_input_character_count", zodlite.Nullish(zodlite.Number)),
	zodlite.F("total_billable_character_count", zodlite.Nullish(zodlite.Number)),
)

// DoStreamSpeech streams Flux TTS over the turn-based /v2/speak WebSocket:
// text parts are forwarded as they arrive, the end of the text ends the turn,
// and raw audio frames are emitted until the server reports the session
// totals. Mirrors TS streamDeepgramSpeech (743e15b5f5) with the downstream
// backpressure of 72d45b7b36. Only Flux models stream; the credential travels
// as WebSocket subprotocols and headers, never in the URL.
//
// The provider owns opts.Text once this is called and cancels it on every
// path other than a normal finish.
func (m *SpeechModel) DoStreamSpeech(ctx context.Context, opts *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
	if opts == nil || opts.Text == nil {
		return nil, providererrors.NewArgumentError("text", "a text stream is required", nil)
	}
	result, err := m.startSpeechStream(ctx, opts)
	if err != nil {
		// The provider owns the text stream once DoStreamSpeech is called.
		opts.Text.Cancel(err)
		return nil, err
	}
	return result, nil
}

func (m *SpeechModel) startSpeechStream(ctx context.Context, opts *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
	if !isFluxSpeechModelID(m.modelID) {
		return nil, &providererrors.UnsupportedFunctionalityError{
			Functionality: "streaming speech with " + m.modelID,
			Message:       fmt.Sprintf("Deepgram streaming speech requires a Flux TTS model (e.g. 'flux'); %s is not one. Use generateSpeech instead.", m.modelID),
		}
	}
	if err := validateSpeechOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	dgOpts := extractSpeechModelOptions(opts.ProviderOptions)
	if dgOpts == nil {
		dgOpts = &SpeechModelOptions{}
	}
	if dgOpts.Callback != "" {
		return nil, providererrors.NewArgumentError("providerOptions.deepgram.callback",
			"Deepgram streaming speech delivers audio over the WebSocket, so `providerOptions.deepgram.callback` is not supported.", nil)
	}

	warnings := []types.Warning{}
	upstreamModelID, err := composeSpeechModelID(m.modelID, opts.Voice, opts.Language, &warnings)
	if err != nil {
		return nil, err
	}
	if w := ignoredVoiceWarning(m.modelID, upstreamModelID, opts.Voice); w != nil {
		warnings = append(warnings, *w)
	}
	if w := ignoredLanguageWarning(m.modelID, upstreamModelID, opts.Language); w != nil {
		warnings = append(warnings, *w)
	}

	outputType := "audio/pcm"
	var requestedRate *int
	if opts.OutputFormat != nil {
		outputType = opts.OutputFormat.Type
		requestedRate = opts.OutputFormat.Rate
	}
	output, known := deepgramSpeechStreamFormats[outputType]
	rate := output.defaultRate
	if requestedRate != nil {
		rate = *requestedRate
	}
	rateOK := false
	for _, r := range output.rates {
		rateOK = rateOK || r == rate
	}
	if !known || !rateOK {
		return nil, providererrors.NewArgumentError("outputFormat",
			"Deepgram streaming speech emits raw audio only: audio/pcm (16-bit little-endian at 8000, 16000, 24000, 32000, 44100, or 48000 Hz), audio/pcmu, or audio/pcma (8000 or 16000 Hz).", nil)
	}
	rateCopy := rate

	// The socket rejects the batch-only media and callback parameters.
	for _, option := range []struct {
		key string
		set bool
	}{
		{"encoding", dgOpts.Encoding != "" || speechOptionPresent(opts.ProviderOptions, "encoding")},
		{"container", dgOpts.Container != "" || speechOptionPresent(opts.ProviderOptions, "container")},
		{"sampleRate", dgOpts.SampleRate != nil || dgOpts.sampleRate != nil},
		{"bitRate", dgOpts.BitRate != nil},
		{"callbackMethod", dgOpts.CallbackMethod != ""},
	} {
		if option.set {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "providerOptions.deepgram." + sanitizeWarningText(option.key),
				Details: "This option is not supported for Deepgram streaming speech. The audio format is selected with `outputFormat`.",
			})
		}
	}
	if opts.Instructions != "" {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "instructions",
			Details: "Deepgram TTS does not support instructions. Instructions parameter was ignored.",
		})
	}

	// TS toWebSocketUrl(config.url({path: '/v2/speak'})), then searchParams.
	normalized, err := wsutil.ToWebSocketURL(m.provider.baseURL() + "/v2/speak")
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return nil, err
	}
	q := internalhttp.ParseSearchParams(u.RawQuery)
	q.Set("model", upstreamModelID)
	q.Set("encoding", output.encoding)
	q.Set("sample_rate", strconv.Itoa(rate))
	if opts.Speed != nil {
		q.Set("speed", providerutils.JSNumberString(*opts.Speed))
	}
	if dgOpts.Expressivity != nil {
		q.Set("expressivity", strconv.Itoa(*dgOpts.Expressivity))
	}
	if dgOpts.MipOptOut != nil {
		q.Set("mip_opt_out", strconv.FormatBool(*dgOpts.MipOptOut))
	}
	switch tag := dgOpts.Tag.(type) {
	case string:
		q.Append("tag", tag)
	case []interface{}:
		for _, entry := range tag {
			if s, ok := entry.(string); ok {
				q.Append("tag", s)
			}
		}
	}
	u.RawQuery = q.Encode()
	wsURL := u.String()

	headers, protocols, err := m.provider.websocketHandshake(opts.Headers)
	if err != nil {
		return nil, err
	}

	// The voice segment of flux-<voice>-<language>.
	streamVoice := ""
	if end := strings.LastIndex(upstreamModelID, "-"); end > len("flux-") {
		streamVoice = upstreamModelID[len("flux-"):end]
	}

	abortCtx := opts.AbortSignal
	if abortCtx == nil {
		abortCtx = ctx
	}
	timestamp := time.Now()
	s := newDeepgramSpeechStream(abortCtx, deepgramSpeechStreamConfig{
		url:              wsURL,
		headers:          headers,
		protocols:        protocols,
		warnings:         warnings,
		text:             wsguard.Text(opts.Text),
		streamVoice:      streamVoice,
		audioFormat:      provider.AudioFormat{Type: outputType, Rate: &rateCopy},
		includeRawChunks: opts.IncludeRawChunks,
		modelID:          m.modelID,
		timestamp:        timestamp,
	})
	return &provider.SpeechStreamResult{
		Stream:      s,
		RequestBody: wsURL,
		Response:    &provider.SpeechStreamResponseMetadata{Timestamp: timestamp, ModelID: m.modelID},
	}, nil
}

// speechOptionPresent reports whether providerOptions.deepgram holds key with a
// non-null value in its JSON form, so an empty string counts like TS
// `deepgramOptions?.[key] != null` (the typed struct's omitempty makes "" absent
// there, which is the nil-is-absent rule of the typed form).
func speechOptionPresent(providerOptions map[string]interface{}, key string) bool {
	raw, ok := providerOptions["deepgram"]
	if !ok || raw == nil {
		return false
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(raw)
	if err != nil {
		return false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return false
	}
	v, present := m[key]
	return present && string(v) != "null"
}

type deepgramSpeechStreamConfig struct {
	url              string
	headers          map[string]string
	protocols        []string
	warnings         []types.Warning
	text             provider.SpeechTextStream
	streamVoice      string
	audioFormat      provider.AudioFormat
	includeRawChunks bool
	modelID          string
	timestamp        time.Time
}

// deepgramSpeechStreamItem is one queued part with the bytes it holds against
// the budget.
type deepgramSpeechStreamItem struct {
	part   provider.SpeechStreamPart
	weight int
	audio  bool
}

// deepgramSpeechStream is the provider.SpeechStream of a Flux TTS session.
//
// A run goroutine owns the socket: it reads whole frames (ReceiveFrames) and
// appends parts to an explicit queue; Next pops from it. The queue holds
// parts, not a channel, so its size is exactly what the budget says. While
// queued bytes (audio frames plus the text frames behind queued metadata and
// raw parts) are at or over the budget the run goroutine does not read the
// socket, and while queued audio is at or over it the text sender does not
// submit text. Next, Close, an error, a context cancel and a socket close all
// wake the parked goroutines.
type deepgramSpeechStream struct {
	cfg    deepgramSpeechStreamConfig
	ctx    context.Context
	cancel context.CancelFunc
	after  func(time.Duration, func()) func()
	hook   func(string)

	mu          sync.Mutex
	queue       []deepgramSpeechStreamItem
	head        int
	queuedBytes int
	audioBytes  int
	peakQueued  int           // largest queuedBytes seen: a diagnostic the memory-bound tests read
	changed     chan struct{} // closed and replaced on every state change
	finished    bool          // terminal: finish queued, or failed, or closed
	closed      bool
	err         error

	// session state (guarded by mu)
	awaitingTurnEnd bool
	closeSent       bool
	sentCharacters  int
	requestID       *string
	modelName       *string
	stopKeepAlive   func()

	connMu    sync.Mutex
	conn      *websocket.Conn
	raw       net.Conn // the dialled connection, below any wrapper
	connClose sync.Once

	writeMu sync.Mutex

	textExhausted atomic.Bool
	cancelText    sync.Once
	done          chan struct{}
}

var _ provider.SpeechStreamer = (*SpeechModel)(nil)
var _ provider.SpeechStream = (*deepgramSpeechStream)(nil)

func newDeepgramSpeechStream(parent context.Context, cfg deepgramSpeechStreamConfig) *deepgramSpeechStream {
	ctx, cancel := context.WithCancel(parent)
	s := &deepgramSpeechStream{
		cfg:     cfg,
		ctx:     ctx,
		cancel:  cancel,
		after:   deepgramSpeechStreamAfterFunc,
		hook:    deepgramSpeechStreamTestHook,
		changed: make(chan struct{}),
		done:    make(chan struct{}),
	}
	// A cancelled context must unblock a read or a write that is waiting on
	// the peer: close the socket from here, independent of the run goroutine
	// (which may itself be inside a write). The close writes the close frame
	// through the connection DialOptions.WrapConn may have wrapped (caller
	// code), so it runs rooted in the guard: a panic or Goexit of that Write is
	// the stream's error, not the end of the process. Nothing waits for it:
	// Close never waits for caller code (a Write that never returns leaves this
	// one goroutine, not a stream that cannot be closed).
	context.AfterFunc(ctx, func() {
		guard.Go("socket close", func() { s.closeConn(false) }, s.closeDoneFn)
	})
	// the run goroutine: its done records a fault, then cancels the stream
	// context and releases Close; a cancelled stream context is therefore never
	// the run's own cancel seen before its fault is recorded (round 119)
	guard.Go("run", s.run, s.runDone)
	return s
}

// closeDoneFn is the done of the socket close: a fault of the close (the
// frame's Write faulted before the socket itself was closed) fails the stream
// (a no-op once the stream already ended, as with every late fault) and the
// underlying connection is closed so that no descriptor is left.
func (s *deepgramSpeechStream) closeDoneFn(f *guard.Fault) {
	s.failFault(f)
	if f != nil {
		s.connMu.Lock()
		raw := s.raw
		s.connMu.Unlock()
		if raw != nil {
			_ = raw.Close()
		}
	}
}

// failFault is the done of a goroutine of the stream: a panic or a
// runtime.Goexit in it (the caller's text source is read there) fails the
// stream (round 118).
func (s *deepgramSpeechStream) failFault(f *guard.Fault) {
	if f != nil {
		s.fail(f)
	}
}

// runDone is the done of the run goroutine.
func (s *deepgramSpeechStream) runDone(f *guard.Fault) {
	s.failFault(f)
	s.cancel()
	// the caller's text source Cancel, once per stream: isolated so a
	// runtime.Goexit in it cannot skip the release of Close below
	_ = guard.CallIsolated(context.Background(), "text source Cancel", func() { s.releaseText(nil) }, nil)
	close(s.done)
}

func (s *deepgramSpeechStream) signalLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// Next returns the next part, io.EOF after the finish part, the stream's
// error, or io.EOF once the stream is closed.
func (s *deepgramSpeechStream) Next() (*provider.SpeechStreamPart, error) {
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return nil, io.EOF
		}
		ctxErr := s.ctx.Err() // once: the context ends without the lock
		if !s.finished && ctxErr != nil {
			// An abort drops the queued parts (TS controller.error): do not
			// hand one out in the window before the run goroutine sees it.
			s.mu.Unlock()
			s.fail(context.Cause(s.ctx))
			continue
		}
		if s.head < len(s.queue) {
			item := s.queue[s.head]
			s.queue[s.head] = deepgramSpeechStreamItem{}
			s.head++
			if s.head == len(s.queue) {
				s.queue, s.head = s.queue[:0], 0
			} else if s.head > 64 && s.head*2 > len(s.queue) {
				n := copy(s.queue, s.queue[s.head:])
				clear(s.queue[n:])
				s.queue, s.head = s.queue[:n], 0
			}
			s.queuedBytes -= item.weight
			if item.audio {
				s.audioBytes -= item.weight
			}
			s.signalLocked()
			s.mu.Unlock()
			part := item.part
			return &part, nil
		}
		if s.finished {
			err := s.err
			s.mu.Unlock()
			if err != nil {
				return nil, err
			}
			return nil, io.EOF
		}
		ch := s.changed
		s.mu.Unlock()
		<-ch
	}
}

// Err returns the error that ended the stream, if any.
func (s *deepgramSpeechStream) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close releases the stream: it drops queued parts, cancels the text stream,
// closes the socket and returns once every goroutine has stopped. It is safe
// to call more than once and unblocks a pending Next.
func (s *deepgramSpeechStream) Close() error {
	s.mu.Lock()
	s.closed = true
	s.finished = true
	s.clearQueueLocked()
	s.signalLocked()
	s.mu.Unlock()
	s.cancel()
	<-s.done
	return nil
}

func (s *deepgramSpeechStream) clearQueueLocked() {
	clear(s.queue)
	s.queue, s.head = nil, 0
	s.queuedBytes, s.audioBytes = 0, 0
}

// push queues a part; false when the stream is already terminal.
func (s *deepgramSpeechStream) push(part provider.SpeechStreamPart, weight int, audio bool) bool {
	// Every queued part costs memory beyond its payload (the part, its audio
	// format copy, the queue slot): count it, or a server sending one-byte
	// frames fills the budget with a million parts (hundreds of MiB).
	weight += deepgramSpeechStreamPartOverhead
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		return false
	}
	s.queue = append(s.queue, deepgramSpeechStreamItem{part: part, weight: weight, audio: audio})
	s.queuedBytes += weight
	s.peakQueued = max(s.peakQueued, s.queuedBytes)
	if audio {
		s.audioBytes += weight
	}
	s.signalLocked()
	return true
}

// fail ends the stream with err (TS fail: controller.error, which drops the
// queued parts) and stops everything. The first terminal state wins.
func (s *deepgramSpeechStream) fail(err error) {
	s.mu.Lock()
	if s.finished {
		s.mu.Unlock()
		return
	}
	s.finished = true
	s.err = err
	s.clearQueueLocked()
	s.signalLocked()
	s.mu.Unlock()
	s.cancel()
}

// finish queues the finish part and ends the stream normally: parts queued
// before it stay readable (TS controller.close()).
func (s *deepgramSpeechStream) finish(part provider.SpeechStreamPart) {
	s.mu.Lock()
	if s.finished {
		s.mu.Unlock()
		return
	}
	s.queue = append(s.queue, deepgramSpeechStreamItem{part: part})
	s.finished = true
	s.signalLocked()
	s.mu.Unlock()
}

func (s *deepgramSpeechStream) isFinished() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finished
}

// waitForRoom blocks while the counter picked by audioOnly is at or over the
// budget (TS waitForAudioDrain: desiredSize <= 0). It returns false once the
// stream is terminal or the context is done, true when there is room.
func (s *deepgramSpeechStream) waitForRoom(audioOnly bool, event string) bool {
	announced := false
	for {
		s.mu.Lock()
		bytes := s.queuedBytes
		if audioOnly {
			bytes = s.audioBytes
		}
		if s.finished || s.ctx.Err() != nil {
			s.mu.Unlock()
			return false
		}
		if bytes < deepgramSpeechStreamBudget {
			s.mu.Unlock()
			return true
		}
		ch := s.changed
		s.mu.Unlock()
		if !announced && s.hook != nil {
			announced = true
			s.hook(event)
		}
		select {
		case <-ch:
		case <-s.ctx.Done():
		}
	}
}

// closeConn closes the socket once. A clean close first sends the normal
// closure frame (TS connection.close(1000)); otherwise the deadline is moved
// into the past so that a read or write blocked on the peer returns before
// the close handshake would wait behind it.
func (s *deepgramSpeechStream) closeConn(clean bool) {
	s.connMu.Lock()
	conn := s.conn
	s.connMu.Unlock()
	if conn == nil {
		return
	}
	s.connClose.Do(func() {
		if clean {
			// Conn.Close sends the one 1000 frame itself: a WriteClose
			// first would send two.
			_ = conn.SetWriteDeadline(time.Now().Add(wsutil.CloseTimeout))
		} else {
			_ = conn.SetDeadline(time.Unix(1, 0))
		}
		_ = conn.Close()
	})
}

func (s *deepgramSpeechStream) setRaw(c net.Conn) {
	s.connMu.Lock()
	s.raw = c
	s.connMu.Unlock()
}

func (s *deepgramSpeechStream) setConn(conn *websocket.Conn) {
	s.connMu.Lock()
	s.conn = conn
	s.connMu.Unlock()
	if s.ctx.Err() != nil {
		s.closeConn(false)
	}
}

// send writes one JSON message and restarts the idle clock (TS send).
func (s *deepgramSpeechStream) send(message map[string]interface{}) error {
	data := providerutils.StringifyOrdered(message, deepgramSpeechStreamFrameOrder)
	s.connMu.Lock()
	conn := s.conn
	s.connMu.Unlock()
	s.writeMu.Lock()
	err := s.ctx.Err()
	if err == nil && conn != nil {
		err = websocket.Message.Send(conn, data)
	}
	s.writeMu.Unlock()
	if err != nil {
		return err
	}
	s.scheduleKeepAlive()
	return nil
}

// scheduleKeepAlive (re)starts the idle timer: the server closes a session
// after 60 s without a client message and a native WebSocket cannot ping, so
// an empty Configure (which changes nothing) resets it while the text
// producer is idle. It keeps running while the server synthesizes the rest
// of the turn and stops once Close is sent.
func (s *deepgramSpeechStream) scheduleKeepAlive() {
	s.mu.Lock()
	if s.stopKeepAlive != nil {
		s.stopKeepAlive()
		s.stopKeepAlive = nil
	}
	armed := !s.finished && !s.closeSent && s.ctx.Err() == nil
	if armed {
		// the keep-alive write reaches the connection DialOptions.WrapConn may
		// have wrapped (caller code): it runs under the guard, on a goroutine
		// of its own, and a fault fails the stream like a failed write
		s.stopKeepAlive = s.after(deepgramSpeechStreamKeepAlive, func() { guard.Go("keep-alive", s.keepAliveFired, s.failFault) })
	}
	s.mu.Unlock()
	if s.hook != nil {
		if armed {
			s.hook("keepalive:armed")
		} else {
			s.hook("keepalive:off")
		}
	}
}

func (s *deepgramSpeechStream) keepAliveFired() {
	s.mu.Lock()
	off := s.finished || s.closeSent
	s.mu.Unlock()
	if off {
		return
	}
	if err := s.send(map[string]interface{}{"type": "Configure"}); err != nil && s.ctx.Err() == nil {
		s.fail(err)
	}
}

func (s *deepgramSpeechStream) stopTimer() {
	s.mu.Lock()
	if s.stopKeepAlive != nil {
		s.stopKeepAlive()
		s.stopKeepAlive = nil
	}
	s.mu.Unlock()
}

// sendClose asks the server to report the session totals and close.
func (s *deepgramSpeechStream) sendClose() error {
	s.mu.Lock()
	s.closeSent = true
	s.mu.Unlock()
	return s.send(map[string]interface{}{"type": "Close"})
}

func (s *deepgramSpeechStream) run() {
	var wg sync.WaitGroup
	// the reader ends on its own context: the stream's context is cancelled
	// by runDone, after a fault of this goroutine is recorded
	readerCtx, stopReader := context.WithCancel(s.ctx)
	defer func() {
		stopReader()
		s.stopTimer()
		wg.Wait()
	}()

	if s.ctx.Err() != nil {
		s.fail(context.Cause(s.ctx))
		return
	}
	var closeInfo wsutil.CloseInfo
	conn, err := wsutil.Dial(s.ctx, s.cfg.url, wsutil.DialOptions{Headers: s.cfg.headers, Protocols: s.cfg.protocols, WrapConn: func(c net.Conn) net.Conn { s.setRaw(c); return closeInfo.Wrap(c) }})
	if err != nil {
		if s.ctx.Err() != nil {
			s.fail(context.Cause(s.ctx))
		} else {
			s.fail(errors.New("Deepgram speech stream WebSocket error.")) //nolint:staticcheck // TS error text
		}
		return
	}
	s.setConn(conn)

	// TS onOpen: stream-start, the keepalive clock, then the text sender.
	s.push(provider.SpeechStreamPart{Type: provider.SpeechStreamPartTypeStreamStart, Warnings: s.cfg.warnings}, 0, false)
	s.scheduleKeepAlive()
	guard.Go("text sender", func() {
		if err := s.sendText(); err != nil && s.ctx.Err() == nil {
			s.fail(err)
		}
	}, s.failFault)

	frames := make(chan wsutil.Frame)
	wg.Add(1)
	guard.Go("WebSocket reader", func() {
		wsutil.ReceiveFrames(readerCtx, conn, frames)
	}, func(f *guard.Fault) {
		s.failFault(f)
		wg.Done()
	})

	for {
		// Backpressure: do not read the socket while the queue is full.
		if !s.waitForRoom(false, "reader-parked") {
			s.failOnContext()
			return
		}
		select {
		case <-s.ctx.Done():
			s.failOnContext()
			return
		case f := <-frames:
			if !s.handleFrame(f, &closeInfo) {
				return
			}
		}
	}
}

// failOnContext fails the stream with the cancel cause unless the stream is
// already terminal (Close, an earlier error or the finish part).
func (s *deepgramSpeechStream) failOnContext() {
	if s.ctx.Err() != nil {
		s.fail(context.Cause(s.ctx))
	}
}

// releaseText cancels the text stream unless it was read to its end.
func (s *deepgramSpeechStream) releaseText(reason error) {
	if s.textExhausted.Load() {
		return
	}
	s.cancelText.Do(func() { s.cfg.text.Cancel(reason) })
}

// handleFrame handles one socket frame; false ends the run loop.
func (s *deepgramSpeechStream) handleFrame(f wsutil.Frame, closeInfo *wsutil.CloseInfo) bool {
	if f.Err != nil {
		if s.isFinished() {
			return false
		}
		if wsutil.IsCleanClose(f.Err) {
			suffix := "."
			if reason := closeInfo.Reason(); reason != "" {
				suffix = ": " + reason
			}
			s.fail(fmt.Errorf("Deepgram speech stream closed before completion (%d)%s", closeInfo.Code(), suffix)) //nolint:staticcheck // TS error text
		} else {
			s.fail(errors.New("Deepgram speech stream WebSocket error.")) //nolint:staticcheck // TS error text
		}
		return false
	}
	if s.isFinished() {
		return false
	}
	if f.Binary {
		if len(f.Data) == 0 {
			return true
		}
		format := s.cfg.audioFormat
		rate := *format.Rate
		format.Rate = &rate
		s.push(provider.SpeechStreamPart{Type: provider.SpeechStreamPartTypeAudio, Audio: f.Data, AudioFormat: format}, len(f.Data), true)
		return true
	}
	return s.handleText(string(f.Data))
}

func (s *deepgramSpeechStream) handleText(text string) bool {
	var raw interface{}
	if err := jsonexact.Unmarshal([]byte(text), &raw); err != nil {
		// A forbidden prototype key already comes back as a JSONParseError:
		// TS safeParseJSON gives one, caused by the SyntaxError.
		var pe *providererrors.JSONParseError
		if errwalk.AsTarget(err, &pe) {
			err = pe.Cause
		}
		s.fail(&providererrors.JSONParseError{Text: text, Cause: err})
		return false
	}
	if message := zodlite.ValidationMessage(deepgramSpeechStreamEventNode, text); message != "" {
		s.fail(providererrors.NewValidationErrorWithContext(zodlite.CompactJSON(text), zodlite.IssueText(message), nil, &providererrors.ValidationContext{}))
		return false
	}
	weight := len(text)
	if s.cfg.includeRawChunks {
		s.push(provider.SpeechStreamPart{Type: provider.SpeechStreamPartTypeRaw, RawValue: raw}, weight, false)
	}
	event, _ := raw.(map[string]interface{})
	stringField := func(key string) *string {
		if v, ok := event[key].(string); ok {
			return &v
		}
		return nil
	}
	numberField := func(key string) *float64 {
		if v, ok := event[key].(float64); ok {
			return &v
		}
		return nil
	}
	switch event["type"] {
	case "Error":
		message := "unknown error"
		if d := stringField("description"); d != nil {
			message = *d
		} else if c := stringField("code"); c != nil {
			message = *c
		}
		s.fail(errors.New("Deepgram speech stream error: " + message))
		return false

	case "Connected":
		s.mu.Lock()
		s.requestID = stringField("request_id")
		s.modelName = stringField("model_name")
		s.mu.Unlock()
		s.push(provider.SpeechStreamPart{
			Type: provider.SpeechStreamPartTypeResponseMetadata, Timestamp: s.cfg.timestamp, ModelID: s.cfg.modelID, Body: raw,
		}, weight, false)

	case "SpeechMetadata":
		// All of the turn's audio has been delivered.
		s.mu.Lock()
		ending := s.awaitingTurnEnd
		s.awaitingTurnEnd = false
		s.mu.Unlock()
		if ending {
			if err := s.sendClose(); err != nil {
				s.fail(err)
				return false
			}
		}

	case "SessionMetadata":
		// Sent once, after all audio and just before the server closes.
		s.mu.Lock()
		sent := s.sentCharacters
		requestID, modelName := s.requestID, s.modelName
		s.mu.Unlock()
		charCount := numberField("total_billable_character_count")
		inputCharacters := float64(sent)
		if charCount != nil {
			inputCharacters = *charCount
		}
		usageRaw := map[string]interface{}{}
		for _, key := range []string{"total_audio_duration_ms", "total_input_character_count", "total_billable_character_count"} {
			if v := numberField(key); v != nil {
				usageRaw[key] = *v
			}
		}
		meta := map[string]interface{}{}
		if modelName != nil {
			meta["modelName"] = *modelName
		}
		if charCount != nil {
			meta["charCount"] = *charCount
		}
		if requestID != nil {
			meta["requestId"] = *requestID
		}
		s.finish(provider.SpeechStreamPart{
			Type:             provider.SpeechStreamPartTypeFinish,
			Usage:            &provider.SpeechStreamUsage{InputCharacters: &inputCharacters, Raw: usageRaw},
			ProviderMetadata: map[string]interface{}{"deepgram": meta},
		})
		s.closeConn(true)
		return false
	}
	return true
}

// sendText is TS sendText: text parts go out as Speak messages as they
// arrive (waiting while the consumer is behind), then the end of the text
// ends the turn with Flush, or with Close when no text was sent. It returns
// the error that must fail the stream.
func (s *deepgramSpeechStream) sendText() error {
	for {
		part, err := s.cfg.text.Next(s.ctx)
		if err == io.EOF {
			s.textExhausted.Store(true)
			break
		}
		if err != nil {
			return err
		}
		if s.isFinished() {
			break
		}
		if part == nil {
			continue
		}
		if part.Voice != "" {
			if v := providerutils.JSTrim(part.Voice); v != s.cfg.streamVoice {
				return providererrors.NewArgumentError("text", fmt.Sprintf(`Deepgram streaming speech uses a single voice per stream ("%s"); a text part requested "%s".`, s.cfg.streamVoice, v), nil)
			}
		}
		if part.Text == "" {
			continue
		}
		// Downstream backpressure: wait for the consumer to drain queued
		// audio before submitting more text, otherwise a slow consumer would
		// let the server synthesize the whole unbounded text stream into
		// memory.
		if !s.waitForRoom(true, "text-paused") {
			break
		}
		// The server concatenates Speak text verbatim, so parts can split
		// anywhere without client-side buffering.
		if err := s.send(map[string]interface{}{"type": "Speak", "text": part.Text}); err != nil {
			return err
		}
		s.mu.Lock()
		s.sentCharacters += utf8.RuneCountInString(part.Text)
		s.mu.Unlock()
	}
	s.mu.Lock()
	finished, sent := s.finished, s.sentCharacters
	if !finished && sent > 0 {
		s.awaitingTurnEnd = true
	}
	s.mu.Unlock()
	if finished || s.ctx.Err() != nil {
		return nil
	}
	if sent > 0 {
		// Flush ends the turn. Close waits until the server reports the turn
		// complete (SpeechMetadata): the inactivity timer keeps running while
		// the remaining audio is synthesized.
		return s.send(map[string]interface{}{"type": "Flush"})
	}
	return s.sendClose()
}
