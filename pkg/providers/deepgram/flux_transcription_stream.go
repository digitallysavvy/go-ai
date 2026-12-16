package deepgram

import (
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/wsguard"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/websocket"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
)

// fluxKeepaliveInterval is TS KEEPALIVE_INTERVAL_MS (30_000): the time without
// audio after which a sample of silence goes out, ahead of the server's 60 s
// inactivity timeout.
const fluxKeepaliveInterval = 30 * time.Second

// fluxKeepaliveTimer is the one timer behind the keepalive. Tests replace
// fluxNewKeepaliveTimer with a fake clock; DoStream reads the variable once,
// on the caller's goroutine.
type fluxKeepaliveTimer interface {
	// C delivers the expiry.
	C() <-chan time.Time
	// Reset restarts the countdown (the pending expiry, if any, is dropped).
	Reset(d time.Duration)
	// Stop cancels the countdown.
	Stop()
}

// fluxNewKeepaliveTimer starts a keepalive timer.
var fluxNewKeepaliveTimer = func(d time.Duration) fluxKeepaliveTimer {
	return fluxRealTimer{time.NewTimer(d)}
}

type fluxRealTimer struct{ t *time.Timer }

func (r fluxRealTimer) C() <-chan time.Time { return r.t.C }
func (r fluxRealTimer) Reset(d time.Duration) {
	r.t.Reset(d)
}
func (r fluxRealTimer) Stop() { r.t.Stop() }

// fluxEncoding is one raw single-channel input format: the audio duration
// follows from the bytes, and silence is one sample of silence (TS
// `encodings`).
type fluxEncoding struct {
	encoding       string
	bytesPerSample int
	silence        []byte
}

var fluxEncodings = map[string]fluxEncoding{
	"audio/pcm":  {"linear16", 2, []byte{0x00, 0x00}},
	"audio/pcmu": {"mulaw", 1, []byte{0xff}},
	"audio/pcma": {"alaw", 1, []byte{0xd5}},
}

// fluxOptionParams is the TS `mappings` table (the only provider options that
// reach /v2/listen), keyed by option name.
var fluxOptionParams = map[string]string{
	"redact":    "redact",
	"keyterm":   "keyterm",
	"mipOptOut": "mip_opt_out",
}

// fluxAlwaysOnOptions is TS ALWAYS_ON_OPTIONS: Flux always punctuates and
// transcribes filler words, so turning these off has no effect.
var fluxAlwaysOnOptions = map[string]bool{"punctuate": true, "fillerWords": true}

// fluxStreamingParams is the TS `streamingMappings` table.
var fluxStreamingParams = map[string]string{
	"eotThreshold":      "eot_threshold",
	"eagerEotThreshold": "eager_eot_threshold",
	"eotTimeoutMs":      "eot_timeout_ms",
}

// fluxTranscriptionOptionOrder is the key order of the TS parsed provider
// options (zod schema order), which the TS loops iterate in.
var fluxTranscriptionOptionOrder = []string{
	"language", "detectLanguage", "smartFormat", "punctuate", "paragraphs", "summarize", "topics",
	"intents", "sentiment", "detectEntities", "redact", "replace", "search", "keyterm", "diarize",
	"utterances", "uttSplit", "fillerWords", "mipOptOut",
}

// fluxStreamingOptionOrder is the schema order of the `streaming` members.
var fluxStreamingOptionOrder = []string{
	"interimResults", "endpointing", "channels", "multichannel", "vadEvents", "utteranceEndMs",
	"eotThreshold", "eagerEotThreshold", "eotTimeoutMs", "languageHints",
}

// fluxStreamingURL builds the TS /v2/listen URL: model, encoding and
// sample_rate, the mapped provider options in schema order (arrays repeated;
// other non-null options warn, except a `false` for a feature Flux lacks),
// the mapped streaming options, then one language_hint per hint on
// flux-general-multi.
func fluxStreamingURL(baseURL, modelID string, enc fluxEncoding, rate int, rawOpts map[string]interface{}, warnings *[]types.Warning) (string, error) {
	normalized, err := wsutil.ToWebSocketURL(baseURL + "/v2/listen")
	if err != nil {
		return "", err
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return "", err
	}
	q := internalhttp.ParseSearchParams(u.RawQuery)
	q.Set("model", modelID)
	q.Set("encoding", enc.encoding)
	q.Set("sample_rate", strconv.Itoa(rate))

	for _, key := range fluxTranscriptionOptionOrder {
		value, present := rawOpts[key]
		if !present || value == nil || key == "language" {
			continue
		}
		param, mapped := fluxOptionParams[key]
		if !mapped {
			// Disabling a feature that Flux does not have needs no warning.
			if value == false && !fluxAlwaysOnOptions[key] {
				continue
			}
			details := "This option is not supported for Deepgram Flux streaming transcription."
			if value == false {
				details = "Deepgram Flux always applies this and it cannot be turned off."
			}
			*warnings = append(*warnings, types.Warning{
				Type:    "unsupported",
				Feature: "providerOptions.deepgram." + sanitizeWarningText(key),
				Details: details,
			})
			continue
		}
		if list, ok := value.([]interface{}); ok {
			for _, entry := range list {
				q.Append(param, deepgramJSString(entry))
			}
			continue
		}
		q.Append(param, deepgramJSString(value))
	}

	streaming, _ := rawOpts["streaming"].(map[string]interface{})
	for _, key := range fluxStreamingOptionOrder {
		value, present := streaming[key]
		if !present || value == nil || key == "languageHints" {
			continue
		}
		param, mapped := fluxStreamingParams[key]
		if !mapped {
			*warnings = append(*warnings, types.Warning{
				Type:    "unsupported",
				Feature: "providerOptions.deepgram.streaming." + sanitizeWarningText(key),
				Details: "This option is not supported for Deepgram Flux streaming transcription.",
			})
			continue
		}
		q.Set(param, deepgramJSString(value))
	}

	// A single `language` acts as one hint; Flux has no `language` parameter.
	var hints []interface{}
	hintsGiven := false
	if raw, ok := streaming["languageHints"]; ok && raw != nil {
		hints, _ = raw.([]interface{})
		hintsGiven = true
	} else if language, ok := rawOpts["language"]; ok && language != nil {
		hints = []interface{}{language}
	}
	if len(hints) > 0 {
		if strings.HasPrefix(modelID, "flux-general-multi") {
			for _, hint := range hints {
				q.Append("language_hint", deepgramJSString(hint))
			}
		} else {
			// Deepgram rejects the connection when a hint reaches another model.
			feature := "providerOptions.deepgram.language"
			if hintsGiven {
				feature = "providerOptions.deepgram.streaming.languageHints"
			}
			*warnings = append(*warnings, types.Warning{
				Type:    "unsupported",
				Feature: feature,
				Details: "Language hints are only supported by flux-general-multi and were ignored for " + sanitizeWarningText(modelID) + ".",
			})
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// doStreamFlux is TS streamDeepgramFluxTranscription: the turn-based
// /v2/listen WebSocket. The credential travels as the subprotocols
// [scheme, token] (and the handshake headers), never in the URL.
func (m *TranscriptionModel) doStreamFlux(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
	enc, ok := fluxEncodings[opts.InputAudioFormat.Type]
	if !ok || opts.InputAudioFormat.Rate == nil || *opts.InputAudioFormat.Rate <= 0 {
		return nil, providererrors.NewArgumentError("inputAudioFormat",
			"Deepgram streaming requires audio/pcm (16-bit little-endian), audio/pcmu, or audio/pcma and a positive integer sample rate.", nil)
	}
	rate := *opts.InputAudioFormat.Rate

	if err := validateTranscriptionOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	rawOpts := rawTranscriptionOptions(opts.ProviderOptions)

	warnings := []types.Warning{}
	wsURL, err := fluxStreamingURL(m.provider.baseURL(), m.modelID, enc, rate, rawOpts, &warnings)
	if err != nil {
		return nil, err
	}
	headers, protocols, err := m.streamingHandshake(opts.Headers)
	if err != nil {
		return nil, err
	}

	abortCtx := opts.AbortSignal
	if abortCtx == nil {
		abortCtx = ctx
	}
	timestamp := time.Now()
	language := ""
	if strings.HasPrefix(m.modelID, "flux-general-en") {
		language = "en"
	}

	stream := &fluxTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](abortCtx)}
	stream.Go("run", func() {
		stream.run(fluxStreamConfig{
			url:              wsURL,
			headers:          headers,
			protocols:        protocols,
			warnings:         warnings,
			audio:            wsguard.Audio(opts.Audio),
			includeRawChunks: opts.IncludeRawChunks,
			modelID:          m.modelID,
			timestamp:        timestamp,
			language:         language,
			rate:             rate,
			encoding:         enc,
			newTimer:         fluxNewKeepaliveTimer,
		})
	})

	return &provider.TranscriptionStreamResult{
		Stream:      stream,
		RequestBody: wsURL,
		Response:    &provider.TranscriptionStreamResponseMetadata{Timestamp: timestamp, ModelID: m.modelID},
	}, nil
}

type fluxStreamConfig struct {
	url              string
	headers          map[string]string
	protocols        []string
	warnings         []types.Warning
	audio            provider.AudioStream
	includeRawChunks bool
	modelID          string
	timestamp        time.Time
	language         string
	rate             int
	encoding         fluxEncoding
	newTimer         func(time.Duration) fluxKeepaliveTimer
}

// fluxTranscriptionStream implements provider.TranscriptionStream over
// Deepgram's turn-based /v2/listen WebSocket.
type fluxTranscriptionStream struct {
	*wsutil.Session[provider.TranscriptionStreamPart]

	// finished, inputEnded and sentBytes mirror the TS variables; the audio
	// pump and the keepalive read and write them from their own goroutines.
	finished   atomic.Bool
	inputEnded atomic.Bool
	sentBytes  atomic.Int64

	// closeMu orders the keepalive's silence frame against the end of the
	// input: TS is single-threaded, so no audio frame follows CloseStream.
	closeMu sync.Mutex
}

// fluxTurn is TS FluxTurn.
type fluxTurn struct {
	text        string
	startSecond float64
	endSecond   float64
	words       []provider.TranscriptSegment
	isFinal     bool
	event       string
	turnIndex   float64
	confidence  *float64
	trigger     *string
	languages   []string
}

// metadata is the part's providerMetadata (a fresh map per part).
func (t *fluxTurn) metadata() map[string]interface{} {
	d := map[string]interface{}{"event": t.event, "turnIndex": t.turnIndex}
	if t.confidence != nil {
		d["endOfTurnConfidence"] = *t.confidence
	}
	if t.trigger != nil {
		d["trigger"] = *t.trigger
	}
	if t.languages != nil {
		d["languages"] = append([]string{}, t.languages...)
	}
	return map[string]interface{}{"deepgram": d}
}

type fluxTurnInfo struct {
	Event            string   `json:"event"`
	TurnIndex        float64  `json:"turn_index"`
	AudioWindowStart float64  `json:"audio_window_start"`
	AudioWindowEnd   float64  `json:"audio_window_end"`
	Transcript       string   `json:"transcript"`
	EndOfTurnConfid  *float64 `json:"end_of_turn_confidence"`
	Trigger          *string  `json:"trigger"`
	Languages        []string `json:"languages"`
	Words            []struct {
		Word  string   `json:"word"`
		Start *float64 `json:"start"`
		End   *float64 `json:"end"`
	} `json:"words"`
}

// The TS Flux event schemas.
var (
	fluxErrorNode = zodlite.Object(
		zodlite.F("code", zodlite.Nullish(zodlite.String)),
		zodlite.F("description", zodlite.Nullish(zodlite.String)),
	)
	fluxTurnInfoNode = zodlite.Object(
		zodlite.F("event", zodlite.String),
		zodlite.F("turn_index", zodlite.Number),
		zodlite.F("audio_window_start", zodlite.Number),
		zodlite.F("audio_window_end", zodlite.Number),
		zodlite.F("transcript", zodlite.String),
		zodlite.F("words", zodlite.Nullish(zodlite.Array(zodlite.Object(
			zodlite.F("word", zodlite.String),
			zodlite.F("start", zodlite.Nullish(zodlite.Number)),
			zodlite.F("end", zodlite.Nullish(zodlite.Number)),
		)))),
		zodlite.F("end_of_turn_confidence", zodlite.Nullish(zodlite.Number)),
		zodlite.F("trigger", zodlite.Nullish(zodlite.String)),
		zodlite.F("languages", zodlite.Nullish(zodlite.Array(zodlite.String))),
	)
)

func (s *fluxTranscriptionStream) run(cfg fluxStreamConfig) {
	// TS cleanup() cancels the caller's source on every way out (the wrapper
	// forwards Cancel once).
	// Run by the guard's done (AtEnd), after the fault is recorded, not in a
	// defer: Cancel is the caller's code.
	s.AtEnd(func(error) { wsguard.CancelAudio(cfg.audio) })

	var cancelOnce sync.Once
	cancelAudio := func(reason error) {
		if cfg.audio != nil {
			cancelOnce.Do(func() { cfg.audio.Cancel(reason) })
		}
	}
	fail := func(err error) {
		if s.finished.Swap(true) {
			return
		}
		s.SetErr(err)
		cancelAudio(err)
	}

	closeInfo := &wsutil.CloseInfo{}
	conn, err := wsutil.Dial(s.Context(), cfg.url, wsutil.DialOptions{Headers: cfg.headers, Protocols: cfg.protocols, WrapConn: closeInfo.Wrap})
	if err != nil {
		if ctxErr := context.Cause(s.Context()); ctxErr != nil {
			fail(ctxErr)
		} else {
			fail(errors.New("Deepgram streaming WebSocket error.")) //nolint:staticcheck // TS error text
		}
		return
	}
	s.SetConn(conn)
	defer func() {
		wsutil.CloseNormal(conn)
	}()

	// TS onOpen: stream-start, the first keepalive countdown, then the audio
	// sender. The senders start first here so a consumer that has not read
	// stream-start yet does not hold up the audio.
	errCh := make(chan error, 2)
	inputEndedCh := make(chan struct{})
	timer := cfg.newTimer(fluxKeepaliveInterval)
	defer timer.Stop()
	s.Go("keepAlive", func() { s.keepAlive(conn, timer, cfg.encoding.silence, errCh, inputEndedCh) })
	s.Go("pumpAudio", func() { s.pumpAudio(conn, timer, cfg, errCh, inputEndedCh) })

	if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeStreamStart, Warnings: cfg.warnings}) {
		fail(context.Cause(s.Context()))
		return
	}

	msgCh := make(chan wsutil.Message)
	s.Go("ReceiveLoop", func() { wsutil.ReceiveLoop(s.Context(), conn, msgCh) })

	turns := map[float64]*fluxTurn{}
	language := cfg.language
	emitFinal := func(t *fluxTurn) bool {
		t.isFinal = true
		start, end := t.startSecond, t.endSecond
		return s.Emit(provider.TranscriptionStreamPart{
			Type: provider.TranscriptionStreamPartTypeFinal, Text: t.text,
			StartSecond: &start, EndSecond: &end, ProviderMetadata: t.metadata(),
		})
	}
	finish := func() {
		if s.finished.Swap(true) {
			return
		}
		indexes := make([]float64, 0, len(turns))
		for index := range turns {
			indexes = append(indexes, index)
		}
		sort.Float64s(indexes)
		ordered := make([]*fluxTurn, len(indexes))
		for i, index := range indexes {
			ordered[i] = turns[index]
		}
		// CloseStream does not finalize the active turn: no EndOfTurn
		// follows, so its latest transcript is the final one.
		for _, t := range ordered {
			if !t.isFinal && len(t.text) > 0 {
				if !emitFinal(t) {
					return
				}
			}
		}
		texts := []string{}
		segments := []provider.TranscriptSegment{}
		for _, t := range ordered {
			if len(t.text) > 0 {
				texts = append(texts, t.text)
			}
			segments = append(segments, t.words...)
		}
		// Flux reports no audio duration or usage summary.
		duration := float64(s.sentBytes.Load()) / (float64(cfg.rate) * float64(cfg.encoding.bytesPerSample))
		s.Emit(provider.TranscriptionStreamPart{
			Type: provider.TranscriptionStreamPartTypeFinish, FinishText: strings.Join(texts, " "),
			Segments: segments, Language: language, DurationInSeconds: &duration,
		})
		cancelAudio(nil)
	}

	for {
		select {
		case <-s.Context().Done():
			fail(context.Cause(s.Context()))
			return

		case err := <-errCh:
			fail(err)
			return

		case res := <-msgCh:
			if res.Err != nil {
				if s.finished.Load() {
					return
				}
				if !wsutil.IsCleanClose(res.Err) {
					fail(errors.New("Deepgram streaming WebSocket error.")) //nolint:staticcheck // TS error text
					return
				}
				// After CloseStream, Flux closes the socket without a status
				// code (1005) and sends no closing summary message.
				code := closeInfo.Code()
				if !s.inputEnded.Load() || (code != 1000 && code != 1005) {
					suffix := "."
					if reason := closeInfo.Reason(); reason != "" {
						suffix = ": " + reason
					}
					fail(fmt.Errorf("Deepgram streaming connection closed unexpectedly (%d)%s", code, suffix)) //nolint:staticcheck // TS error text
				} else {
					finish()
				}
				return
			}
			if s.finished.Load() {
				continue
			}
			if err := s.handleEvent(res.Text, cfg, turns, &language, emitFinal); err != nil {
				fail(err)
				return
			}
		}
	}
}

// handleEvent is the TS onMessageText handler.
func (s *fluxTranscriptionStream) handleEvent(text string, cfg fluxStreamConfig, turns map[float64]*fluxTurn, language *string, emitFinal func(*fluxTurn) bool) error {
	text = textdecode.UTF8([]byte(text))
	var raw interface{}
	if err := jsonexact.Unmarshal([]byte(text), &raw); err != nil {
		var pe *providererrors.JSONParseError
		if errwalk.AsTarget(err, &pe) {
			err = pe.Cause
		}
		return &providererrors.JSONParseError{Text: text, Cause: err}
	}
	if err := deepgramValidate(deepgramEventTypeNode, text, raw); err != nil {
		return err
	}
	if cfg.includeRawChunks {
		if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeRaw, RawValue: raw}) {
			return context.Cause(s.Context())
		}
	}
	event, _ := raw.(map[string]interface{})
	switch event["type"] {
	case "Error":
		if err := deepgramValidate(fluxErrorNode, text, raw); err != nil {
			return err
		}
		message := "Deepgram Flux streaming transcription failed."
		if v, ok := event["description"].(string); ok {
			message = v
		} else if v, ok := event["code"].(string); ok {
			message = v
		}
		return errors.New(message)

	case "Connected":
		if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeResponseMetadata, Timestamp: cfg.timestamp, ModelID: cfg.modelID, Body: raw}) {
			return context.Cause(s.Context())
		}

	case "TurnInfo":
		if err := deepgramValidate(fluxTurnInfoNode, text, raw); err != nil {
			return err
		}
		var info fluxTurnInfo
		_ = jsonexact.Unmarshal([]byte(text), &info)
		if len(info.Languages) > 0 {
			*language = info.Languages[0]
		}
		turn := &fluxTurn{
			text: info.Transcript, startSecond: info.AudioWindowStart, endSecond: info.AudioWindowEnd,
			words: []provider.TranscriptSegment{}, event: info.Event, turnIndex: info.TurnIndex,
			confidence: info.EndOfTurnConfid, trigger: info.Trigger, languages: info.Languages,
		}
		for _, w := range info.Words {
			if w.Start != nil && w.End != nil {
				turn.words = append(turn.words, provider.TranscriptSegment{Text: w.Word, StartSecond: *w.Start, EndSecond: *w.End})
			}
		}
		turns[info.TurnIndex] = turn
		if info.Event == "EndOfTurn" {
			if !emitFinal(turn) {
				return context.Cause(s.Context())
			}
		} else {
			start, duration := turn.startSecond, turn.endSecond-turn.startSecond
			if !s.Emit(provider.TranscriptionStreamPart{
				Type: provider.TranscriptionStreamPartTypePartial, Text: turn.text,
				StartSecond: &start, DurationInSeconds: &duration, ProviderMetadata: turn.metadata(),
			}) {
				return context.Cause(s.Context())
			}
		}
	}
	return nil
}

// keepAlive is TS scheduleKeepalive. Flux closes a connection that receives
// no audio for 60 s. Only audio or a WebSocket ping resets that timer
// (Configure does not), so one sample of silence keeps the connection open
// while the audio producer is paused. It is not counted as sent audio. The
// countdown restarts after every audio frame (pumpAudio resets the timer) and
// stops when the input ends.
func (s *fluxTranscriptionStream) keepAlive(conn *websocket.Conn, timer fluxKeepaliveTimer, silence []byte, errCh chan<- error, inputEnded <-chan struct{}) {
	for {
		select {
		case <-s.Context().Done():
			return
		case <-inputEnded:
			return
		case <-timer.C():
			s.closeMu.Lock()
			if s.finished.Load() || s.inputEnded.Load() {
				s.closeMu.Unlock()
				return
			}
			err := wsutil.Send(s.Context(), conn, append([]byte(nil), silence...))
			s.closeMu.Unlock()
			if err != nil {
				if s.Context().Err() == nil {
					wsutil.ReportError(s.Context(), errCh, err)
				}
				return
			}
			timer.Reset(fluxKeepaliveInterval)
		}
	}
}

// pumpAudio is TS sendAudio: each non-empty chunk goes out as a binary frame
// and restarts the keepalive countdown; when the audio ends, the input is
// marked ended, the keepalive stops and {"type":"CloseStream"} is sent.
func (s *fluxTranscriptionStream) pumpAudio(conn *websocket.Conn, timer fluxKeepaliveTimer, cfg fluxStreamConfig, errCh chan<- error, inputEnded chan<- struct{}) {
	for cfg.audio != nil {
		if s.finished.Load() {
			return
		}
		chunk, err := cfg.audio.Next(s.Context())
		if err == io.EOF {
			break
		}
		if err != nil {
			if s.Context().Err() == nil {
				wsutil.ReportError(s.Context(), errCh, err)
			}
			return
		}
		if s.finished.Load() {
			return
		}
		if len(chunk) == 0 {
			continue
		}
		// Counted before the write (TS counts right after the synchronous
		// socket.send): the server's answer can be handled before this
		// goroutine runs again.
		s.sentBytes.Add(int64(len(chunk)))
		if err := wsutil.Send(s.Context(), conn, chunk); err != nil {
			if s.Context().Err() == nil {
				wsutil.ReportError(s.Context(), errCh, err)
			}
			return
		}
		timer.Reset(fluxKeepaliveInterval)
	}
	if s.finished.Load() {
		return
	}
	s.closeMu.Lock()
	s.inputEnded.Store(true)
	timer.Stop()
	close(inputEnded)
	err := wsutil.Send(s.Context(), conn, `{"type":"CloseStream"}`)
	s.closeMu.Unlock()
	if err != nil && s.Context().Err() == nil {
		wsutil.ReportError(s.Context(), errCh, err)
	}
}

var _ provider.TranscriptionStream = (*fluxTranscriptionStream)(nil)
