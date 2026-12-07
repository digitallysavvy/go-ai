package elevenlabs

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/wsguard"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"github.com/digitallysavvy/go-ai/pkg/version"
	"golang.org/x/net/websocket"
)

// finalCommitGracePeriod is the quiet window after a post-input-end commit
// event during which a paired ..._with_timestamps companion event is still
// awaited before finishing, mirroring TS finalCommitGracePeriodMs.
const finalCommitGracePeriod = 250 * time.Millisecond

// elevenLabsRealtimeErrorTypes are message_type values ElevenLabs' realtime
// endpoint uses for error conditions (TS elevenLabsRealtimeErrorTypes).
var elevenLabsRealtimeErrorTypes = map[string]bool{
	"auth_error":                  true,
	"chunk_size_exceeded":         true,
	"commit_throttled":            true,
	"error":                       true,
	"input_error":                 true,
	"insufficient_audio_activity": true,
	"queue_overflow":              true,
	"quota_exceeded":              true,
	"rate_limited":                true,
	"resource_exhausted":          true,
	"session_time_limit_exceeded": true,
	"transcriber_error":           true,
	"unaccepted_terms":            true,
}

// elevenLabsLateFinalizationErrorTypes are error message_types that, once at
// least one commit has been observed after the input audio ended, mean the
// server considers the session already finalized rather than failed (TS
// elevenLabsLateFinalizationErrorTypes).
var elevenLabsLateFinalizationErrorTypes = map[string]bool{
	"commit_throttled":            true,
	"input_error":                 true,
	"insufficient_audio_activity": true,
}

// isRealtimeTranscriptionModelID reports whether modelID is the realtime
// (WebSocket-only) Scribe v2 variant.
func isRealtimeTranscriptionModelID(modelID string) bool {
	return modelID == ModelScribeV2Realtime
}

// elevenLabsRealtimeAudioFormat maps an inputAudioFormat to ElevenLabs'
// `audio_format` query value and the sample rate to send with each chunk,
// mirroring TS getElevenLabsRealtimeAudioFormat.
func elevenLabsRealtimeAudioFormat(format provider.AudioFormat) (audioFormat string, sampleRate int, err error) {
	t := providerutils.JSToLower(format.Type)

	if t == "audio/pcmu" {
		if format.Rate != nil && *format.Rate != 8000 {
			return "", 0, providererrors.NewArgumentError("inputAudioFormat", "ElevenLabs only supports audio/pcmu at 8000 Hz", nil)
		}
		return "ulaw_8000", 8000, nil
	}

	supportedPCMRates := map[int]bool{8000: true, 16000: true, 22050: true, 24000: true, 44100: true, 48000: true}
	pcmRate := 16000
	if format.Rate != nil {
		pcmRate = *format.Rate
	}
	if t != "audio/pcm" || !supportedPCMRates[pcmRate] {
		return "", 0, providererrors.NewArgumentError("inputAudioFormat", "ElevenLabs realtime transcription supports audio/pcm at 8000, 16000, 22050, 24000, 44100, "+
			"or 48000 Hz, and audio/pcmu at 8000 Hz", nil)
	}
	return fmt.Sprintf("pcm_%d", pcmRate), pcmRate, nil
}

// buildElevenLabsRealtimeURL builds the wss:// realtime transcription URL
// with query parameters, mirroring TS buildElevenLabsRealtimeTranscriptionUrl.
func buildElevenLabsRealtimeURL(baseURL, modelID, audioFormat string, languageCode *string, streaming *StreamingOptions) (*url.URL, error) {
	// TS toWebSocketUrl(config.url({path})): new URL (WHATWG serialization,
	// "Invalid URL" for a base URL it rejects), http: to ws:, https: to wss:.
	normalized, err := wsutil.ToWebSocketURL(strings.TrimRight(baseURL, "/") + "/v1/speech-to-text/realtime")
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return nil, err
	}

	// URLSearchParams keeps insertion order, and the request URL is surfaced
	// (RequestBody), so build the query in the TS order rather than sorted.
	var q queryBuilder
	q.set("model_id", modelID)
	q.set("audio_format", audioFormat)

	includeDetailedCommit := streaming != nil &&
		(boolValue(streaming.IncludeTimestamps) || boolValue(streaming.IncludeLanguageDetection))

	if streaming != nil {
		if streaming.CommitStrategy != "" {
			q.set("commit_strategy", streaming.CommitStrategy)
		}
		if streaming.EnableLogging != nil {
			q.set("enable_logging", strconv.FormatBool(*streaming.EnableLogging))
		}
		if streaming.FilterBackgroundAudio != nil {
			q.set("filter_background_audio", strconv.FormatBool(*streaming.FilterBackgroundAudio))
		}
		if streaming.IncludeLanguageDetection != nil {
			q.set("include_language_detection", strconv.FormatBool(*streaming.IncludeLanguageDetection))
		}
	}
	if includeDetailedCommit {
		q.set("include_timestamps", "true")
	} else if streaming != nil && streaming.IncludeTimestamps != nil {
		q.set("include_timestamps", strconv.FormatBool(*streaming.IncludeTimestamps))
	}
	if languageCode != nil {
		q.set("language_code", *languageCode)
	}
	if streaming != nil {
		if streaming.MinSilenceDurationMs != nil {
			q.set("min_silence_duration_ms", strconv.Itoa(*streaming.MinSilenceDurationMs))
		}
		if streaming.MinSpeechDurationMs != nil {
			q.set("min_speech_duration_ms", strconv.Itoa(*streaming.MinSpeechDurationMs))
		}
		if streaming.NoVerbatim != nil {
			q.set("no_verbatim", strconv.FormatBool(*streaming.NoVerbatim))
		}
		if streaming.VadSilenceThresholdSecs != nil {
			q.set("vad_silence_threshold_secs", formatFloatParam(*streaming.VadSilenceThresholdSecs))
		}
		if streaming.VadThreshold != nil {
			q.set("vad_threshold", formatFloatParam(*streaming.VadThreshold))
		}
		for _, keyterm := range streaming.Keyterms {
			q.add("keyterms", keyterm)
		}
		for _, lang := range streaming.SecondaryLanguages {
			q.add("secondary_languages", lang)
		}
	}

	u.RawQuery = q.encode()
	return u, nil
}

// queryBuilder is an insertion-ordered application/x-www-form-urlencoded
// query, like the WHATWG URLSearchParams the TS SDK uses (url.Values.Encode
// sorts by key).
type queryBuilder struct {
	keys, values []string
}

func (q *queryBuilder) set(key, value string) {
	for i, k := range q.keys {
		if k == key {
			q.values[i] = value
			return
		}
	}
	q.add(key, value)
}

func (q *queryBuilder) add(key, value string) {
	q.keys = append(q.keys, key)
	q.values = append(q.values, value)
}

func (q *queryBuilder) encode() string {
	var b strings.Builder
	for i, k := range q.keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(formURLEncode(k))
		b.WriteByte('=')
		b.WriteString(formURLEncode(q.values[i]))
	}
	return b.String()
}

// formURLEncode is the WHATWG application/x-www-form-urlencoded byte
// serializer: ASCII alphanumerics and *-._ stay, space becomes +, everything
// else is percent-encoded.
func formURLEncode(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '*', c == '-', c == '.', c == '_':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

// formatFloatParam is TS String(value) for a number (1e-7, 1e+21).
func formatFloatParam(f float64) string {
	return providerutils.JSNumberString(f)
}

func boolValue(v *bool) bool { return v != nil && *v }

// stringValue dereferences an optional string, returning "" for nil. Used
// only for internal state (e.g. the detected-language seed) where "unset"
// and "" are already equivalent; wire-affecting call sites keep the pointer
// so an explicit "" is still distinguishable from "not set" (see
// TranscriptionModelOptions.LanguageCode / StreamingOptions.PreviousText).
func stringValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// DoStream streams a transcript for live audio over ElevenLabs' Scribe v2
// Realtime WebSocket endpoint. Mirrors TS
// ElevenLabsTranscriptionModel#doStream.
func (m *TranscriptionModel) DoStream(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionStreamOptions{}
	}
	if !isRealtimeTranscriptionModelID(m.modelID) {
		return nil, &providererrors.UnsupportedFunctionalityError{Functionality: fmt.Sprintf("streaming transcription with %s", m.modelID)}
	}
	// A cyclic option member fails the call before the socket is dialed.
	if err := providerutils.CheckOptionCycle("elevenlabs", opts.ProviderOptions["elevenlabs"]); err != nil {
		return nil, err
	}
	if opts.ProviderOptions != nil {
		// Go-typed option literals are read through their JSON form.
		normalized := *opts
		var normErr error
		normalized.ProviderOptions, normErr = normalizeProviderOptionsErr(opts.ProviderOptions)
		if normErr != nil {
			return nil, normErr
		}
		opts = &normalized
	}

	if err := validateTranscriptionOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	elOpts, _, _ := extractTranscriptionOptions(opts.ProviderOptions)
	var streaming *StreamingOptions
	if elOpts != nil {
		streaming = elOpts.Streaming
	}

	warnings := []types.Warning{}
	if rawElevenlabs, ok := transcriptionOptionsObject(opts.ProviderOptions); ok {
		for _, optName := range []string{"diarize", "fileFormat", "numSpeakers", "tagAudioEvents", "timestampsGranularity"} {
			if v, present := rawElevenlabs[optName]; present && v != nil {
				warnings = append(warnings, types.Warning{
					Type:    "unsupported",
					Feature: "providerOptions.elevenlabs." + optName,
					Details: fmt.Sprintf("ElevenLabs realtime transcription does not support %s.", optName),
				})
			}
		}
	}

	includeTimestamps := streaming != nil && boolValue(streaming.IncludeTimestamps)
	includeLanguageDetection := streaming != nil && boolValue(streaming.IncludeLanguageDetection)

	// ElevenLabs documents filter_background_audio as incompatible with
	// include_timestamps. Language detection is delivered on the same
	// timestamp-bearing event, so it also requires include_timestamps here.
	if streaming != nil && boolValue(streaming.FilterBackgroundAudio) && (includeTimestamps || includeLanguageDetection) {
		return nil, providererrors.NewArgumentError("providerOptions", "providerOptions.elevenlabs.streaming.filterBackgroundAudio cannot be combined with includeTimestamps or includeLanguageDetection", nil)
	}

	audioFormat, sampleRate, err := elevenLabsRealtimeAudioFormat(opts.InputAudioFormat)
	if err != nil {
		return nil, err
	}

	var languageCode *string
	if elOpts != nil {
		languageCode = elOpts.LanguageCode
	}

	wsURL, err := buildElevenLabsRealtimeURL(m.provider.config.BaseURL, m.modelID, audioFormat, languageCode, streaming)
	if err != nil {
		return nil, err
	}

	// TS elevenlabs-transcription-model.ts's WebSocket connect reuses
	// `this.config.headers()` (combineHeaders(this.config.headers?.(),
	// options.headers) at elevenlabs-transcription-model.ts:313) -- the same
	// tagged getHeaders() used for regular HTTP requests, which carries the
	// `ai-sdk-elevenlabs/VERSION` tag. Match that here instead of building a
	// fresh, untagged header set.
	// The key comes from the same request-time resolution as HTTP calls
	// (APIKeyFunc included, TS 7716e189ee).
	authHeaders, err := m.provider.config.authHeaders(ctx)
	if err != nil {
		return nil, err
	}
	headers := version.WithUserAgentSuffix(internalhttp.MergeHeaders(map[string]string{
		"xi-api-key": m.provider.config.APIKey,
	}, authHeaders, m.provider.config.Headers), version.ProviderUserAgent("elevenlabs"))
	// Per-call headers win over the provider headers (header names compare
	// case-insensitively; the provider set is already lower-cased).
	for k, v := range opts.Headers {
		delete(headers, strings.ToLower(k))
		headers[k] = v
	}

	var previousText *string
	if streaming != nil {
		previousText = streaming.PreviousText
	}

	currentDate := time.Now()

	abortCtx := opts.AbortSignal
	if abortCtx == nil {
		abortCtx = ctx
	}

	stream := newElevenLabsRealtimeTranscriptionStream(abortCtx, elevenLabsRealtimeStreamConfig{
		url:                      wsURL,
		headers:                  headers,
		audio:                    wsguard.Audio(opts.Audio),
		sampleRate:               sampleRate,
		previousText:             previousText,
		includeTimestamps:        includeTimestamps,
		includeLanguageDetection: includeLanguageDetection,
		includeRawChunks:         opts.IncludeRawChunks,
		language:                 stringValue(languageCode),
		warnings:                 warnings,
	})

	return &provider.TranscriptionStreamResult{
		Stream:      stream,
		RequestBody: wsURL.String(),
		Response:    &provider.TranscriptionStreamResponseMetadata{Timestamp: currentDate, ModelID: m.modelID},
	}, nil
}

type elevenLabsRealtimeStreamConfig struct {
	url                      *url.URL
	headers                  map[string]string
	audio                    provider.AudioStream
	sampleRate               int
	previousText             *string
	includeTimestamps        bool
	includeLanguageDetection bool
	includeRawChunks         bool
	language                 string
	warnings                 []types.Warning
}

// elevenLabsRealtimeTranscriptionStream implements provider.TranscriptionStream
// over ElevenLabs' Scribe v2 Realtime WebSocket, mirroring TS
// createElevenLabsRealtimeTranscriptionStream. The Next/Err/Close/emit/setErr
// plumbing is the shared wsutil.Session core; pumpAudio's previous_text-on-
// first-chunk special case doesn't fit the shared wsutil.PumpAudio loop's
// uniform per-chunk callback cleanly, so it stays local.
type elevenLabsRealtimeTranscriptionStream struct {
	*wsutil.Session[provider.TranscriptionStreamPart]
}

func newElevenLabsRealtimeTranscriptionStream(parentCtx context.Context, cfg elevenLabsRealtimeStreamConfig) *elevenLabsRealtimeTranscriptionStream {
	s := &elevenLabsRealtimeTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](parentCtx)}
	s.Go("run", func() { s.run(cfg) })
	return s
}

// elevenLabsRealtimeWord is one entry of a transcript event's `words` array.
type elevenLabsRealtimeWord struct {
	Text  string   `json:"text,omitempty"`
	Start *float64 `json:"start,omitempty"`
	End   *float64 `json:"end,omitempty"`
	Type  string   `json:"type,omitempty"`
}

// elevenLabsRealtimeEvent is a server->client realtime transcription event,
// mirroring TS ElevenLabsRealtimeTranscriptionEvent.
type elevenLabsRealtimeEvent struct {
	MessageType string `json:"message_type,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	// HasSessionID reports a present, non-null session_id (TS `sessionId
	// ?? 'session'` keeps an empty one); SessionID is then String(value).
	HasSessionID bool                     `json:"-"`
	Text         string                   `json:"text,omitempty"`
	LanguageCode *string                  `json:"language_code,omitempty"`
	Words        []elevenLabsRealtimeWord `json:"words,omitempty"`
	// TextNotString reports a present, non-null text that is not a string:
	// TS `(raw.text ?? '').trim()` throws a TypeError on it.
	TextNotString bool `json:"-"`
	// WordsTypeError is the TypeError TS `words.filter(word => typeof
	// word.start ...)` throws for a non-array words value or a null element
	// ("" when it throws none).
	WordsTypeError string `json:"-"`
	Error          string `json:"error,omitempty"`
	// HasError reports a present, non-null error (TS raw.error ?? fallback).
	HasError bool `json:"-"`
	// Null reports a JSON null message (TS reads raw.message_type of it).
	Null bool `json:"-"`
	// Value is the parsed message as safeParseJSON returned it (the raw
	// chunk's rawValue).
	Value interface{} `json:"-"`
}

// decodeElevenLabsRealtimeEvent reads a server message the way TS does: any
// JSON value is accepted (safeParseJSON without a schema) and each field is
// read loosely, so a field of an unexpected type does not drop the message.
// ok is false only for text that safeParseJSON rejects: not JSON, or a
// __proto__ / constructor.prototype key (secure-json-parse).
func decodeElevenLabsRealtimeEvent(text string) (elevenLabsRealtimeEvent, bool) {
	var value interface{}
	if securejson.Unmarshal([]byte(text), &value) != nil {
		return elevenLabsRealtimeEvent{}, false
	}
	if value == nil {
		return elevenLabsRealtimeEvent{Null: true}, true
	}
	m, _ := value.(map[string]interface{})
	ev := elevenLabsRealtimeEvent{Value: value}
	ev.MessageType, _ = m["message_type"].(string)
	if sid, present := m["session_id"]; present && sid != nil {
		ev.SessionID = jsErrorMessage(sid)
		ev.HasSessionID = true
	}
	var textIsString bool
	ev.Text, textIsString = m["text"].(string)
	if t, present := m["text"]; present && t != nil && !textIsString {
		ev.TextNotString = true
	}
	if lc, ok := m["language_code"].(string); ok {
		ev.LanguageCode = &lc
	}
	if w, present := m["words"]; present && w != nil {
		if _, isArray := w.([]interface{}); !isArray {
			ev.WordsTypeError = "words.filter is not a function"
		}
	}
	if words, ok := m["words"].([]interface{}); ok {
		for _, w := range words {
			if w == nil && ev.WordsTypeError == "" {
				ev.WordsTypeError = "Cannot read properties of null (reading 'start')"
			}
			wm, _ := w.(map[string]interface{})
			word := elevenLabsRealtimeWord{}
			word.Text, _ = wm["text"].(string)
			word.Type, _ = wm["type"].(string)
			if v, ok := wm["start"].(float64); ok {
				word.Start = &v
			}
			if v, ok := wm["end"].(float64); ok {
				word.End = &v
			}
			ev.Words = append(ev.Words, word)
		}
	}
	if e, present := m["error"]; present && e != nil {
		ev.HasError = true
		ev.Error = jsErrorMessage(e)
	}
	return ev, true
}

// jsErrorMessage is the message of TS new Error(value): String(value).
func jsErrorMessage(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return providerutils.JSNumberString(x)
	case bool:
		return strconv.FormatBool(x)
	case map[string]interface{}:
		return "[object Object]"
	case []interface{}:
		parts := make([]string, len(x))
		for i, item := range x {
			if item != nil {
				parts[i] = jsErrorMessage(item)
			}
		}
		return strings.Join(parts, ",")
	}
	return cycleguard.Sprint(v)
}

// pumpAudio forwards audio chunks as input_audio_chunk messages (the first
// chunk carries previous_text, when set), signalling audioEnded and stopping
// once the AudioStream is exhausted. The main run() loop owns sending the
// final commit message so only one goroutine ever writes to conn at a time
// after this returns. Any other failure — reading from the AudioStream, or
// writing to the WebSocket — is reported on errCh, mirroring TS's
// `void sendAudio(socket).catch(finishWithError)` (a rejected
// `audioReader.read()` fails the stream exactly like a failed `socket.send`).
// A failure that stems from the session's context already being cancelled is
// not reported here: run()'s own select on that context's Done() already
// handles that case.
func (s *elevenLabsRealtimeTranscriptionStream) pumpAudio(conn *websocket.Conn, cfg elevenLabsRealtimeStreamConfig, audioEnded chan<- struct{}, errCh chan<- error) {
	firstChunk := true
	for {
		chunk, err := cfg.audio.Next(s.Context())
		if err != nil {
			if err == io.EOF {
				select {
				case audioEnded <- struct{}{}:
				case <-s.Context().Done():
				}
			} else if s.Context().Err() == nil {
				wsutil.ReportError(s.Context(), errCh, err)
			}
			return
		}
		msg := map[string]interface{}{
			"message_type":  "input_audio_chunk",
			"audio_base_64": base64.StdEncoding.EncodeToString(chunk),
			"commit":        false,
			"sample_rate":   cfg.sampleRate,
		}
		if firstChunk && cfg.previousText != nil {
			msg["previous_text"] = *cfg.previousText
		}
		firstChunk = false
		// TS JSON.stringify keeps the object literal key order.
		payload := []byte(providerutils.StringifyOrdered(msg, elevenLabsAudioFrameOrder))
		if err := s.send(conn, payload); err != nil {
			if s.Context().Err() == nil {
				wsutil.ReportError(s.Context(), errCh, err)
			}
			return
		}
	}
}

func (s *elevenLabsRealtimeTranscriptionStream) run(cfg elevenLabsRealtimeStreamConfig) {
	// TS cleanup() cancels the caller's source on every way out, a finished
	// stream and a consumer that went away included (Cancel is idempotent:
	// an earlier reason wins).
	// Run by the guard's done (AtEnd), after the fault is recorded, not in a
	// defer: Cancel is the caller's code.
	s.AtEnd(func(error) { wsguard.CancelAudio(cfg.audio) })
	// The session context is cancelled by the guard's done as soon as run()
	// returns for any reason (and after the fault is recorded), not by a defer.

	var finishTimer *time.Timer
	var finishTimerC <-chan time.Time
	stopFinishTimer := func() {
		if finishTimer != nil {
			finishTimer.Stop()
			finishTimer = nil
			finishTimerC = nil
		}
	}

	// fail stops any pending finish-grace timer (mirroring TS cleanup(),
	// which finishWithError also calls) before recording the error and
	// cancelling the caller's AudioStream.
	fail := func(err error) {
		stopFinishTimer()
		s.SetErr(err)
		cfg.audio.Cancel(err)
	}

	conn, err := s.dial(cfg.url, cfg.headers)
	if err != nil {
		fail(socketOpenError(s.Context(), err, "ElevenLabs realtime transcription error."))
		return
	}
	s.SetConn(conn)
	defer func() { _ = wsutil.CloseConn(conn) }()

	msgCh := make(chan wsutil.Message)
	s.Go("ReceiveLoop", func() { wsutil.ReceiveLoop(s.Context(), conn, msgCh) })

	audioEndedCh := make(chan struct{})
	audioErrCh := make(chan error, 1)

	var (
		finished                    bool
		detectedLanguage            = cfg.language
		endOfInput                  bool
		receivedPostInputCommit     bool
		segmentIndex                int
		sessionID                   *string
		committedEventCount         int
		committedEventsAtEndOfInput int
		finalCommitEventCount       *int
		timestampedCommitCount      int
		finalSegments               []provider.TranscriptSegment
		finalTexts                  []string
	)
	expectDetailedCommit := cfg.includeTimestamps || cfg.includeLanguageDetection

	scheduleFinish := func() {
		stopFinishTimer()
		finishTimer = time.NewTimer(finalCommitGracePeriod)
		finishTimerC = finishTimer.C
	}

	segID := func() string {
		sid := "session" // TS sessionId ?? 'session'
		if sessionID != nil {
			sid = *sessionID
		}
		return fmt.Sprintf("%s:%d", sid, segmentIndex)
	}

	finish := func() {
		if finished {
			return
		}
		finished = true
		stopFinishTimer()
		text := providerutils.JSTrim(strings.Join(finalTexts, " "))
		segments := finalSegments
		if segments == nil {
			segments = []provider.TranscriptSegment{}
		}
		var duration *float64
		if len(finalSegments) > 0 {
			d := finalSegments[len(finalSegments)-1].EndSecond
			duration = &d
		}
		s.Emit(provider.TranscriptionStreamPart{
			Type:              provider.TranscriptionStreamPartTypeFinish,
			FinishText:        text,
			Segments:          segments,
			Language:          detectedLanguage,
			DurationInSeconds: duration,
		})
		cfg.audio.Cancel(nil)
	}

	for {
		select {
		case <-s.Context().Done():
			// TS onAbort(abortSignal.reason): the caller's cancel cause.
			fail(context.Cause(s.Context()))
			return

		case <-finishTimerC:
			finishTimerC = nil
			finish()
			return

		case <-audioEndedCh:
			audioEndedCh = nil // consumed once; a nil channel blocks forever in future selects
			committedEventsAtEndOfInput = committedEventCount
			endOfInput = true
			payload := providerutils.StringifyOrdered(map[string]interface{}{
				"message_type": "input_audio_chunk", "audio_base_64": "", "commit": true, "sample_rate": cfg.sampleRate,
			}, elevenLabsAudioFrameOrder)
			_ = s.send(conn, []byte(payload))

		case audioErr := <-audioErrCh:
			// Mirrors TS `void sendAudio(socket).catch(finishWithError)`: a
			// failure pumping audio (reading the caller's AudioStream, or
			// writing to the WebSocket) terminates the stream with an error
			// instead of being silently dropped.
			if finished {
				return
			}
			fail(audioErr)
			return

		case res := <-msgCh:
			if res.Err != nil {
				if finished {
					return
				}
				if !wsutil.IsCleanClose(res.Err) {
					// An abnormal disconnection (TS onSocketError) always
					// fails the stream, regardless of endOfInput/
					// receivedPostInputCommit — distinct from a clean close
					// (TS onClose), which finishes successfully once the
					// post-input commit has been observed.
					fail(errors.New("ElevenLabs realtime transcription error.")) //nolint:staticcheck // matches TS SDK's exact error text
				} else if endOfInput && receivedPostInputCommit {
					finish()
				} else {
					fail(errors.New("ElevenLabs realtime transcription stream closed before completion.")) //nolint:staticcheck // matches TS SDK's exact error text
				}
				return
			}
			if finished {
				continue
			}

			raw, ok := decodeElevenLabsRealtimeEvent(res.Text)
			if !ok {
				continue
			}

			if cfg.includeRawChunks {
				if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeRaw, RawValue: raw.Value}) {
					return
				}
			}
			if raw.Null {
				// TS reads raw.message_type of null: the TypeError fails the
				// stream through onProcessingError.
				fail(errors.New("Cannot read properties of null (reading 'message_type')")) //nolint:staticcheck // matches the TS runtime error text
				return
			}

			if raw.MessageType != "" && elevenLabsRealtimeErrorTypes[raw.MessageType] {
				if endOfInput && (committedEventCount > 0 || timestampedCommitCount > 0) && elevenLabsLateFinalizationErrorTypes[raw.MessageType] {
					// Not setting receivedPostInputCommit here: finish()
					// below ends the stream immediately, so nothing reads
					// the flag again before the function returns.
					finish()
					return
				}
				msg := "ElevenLabs realtime transcription error"
				if raw.HasError {
					msg = raw.Error
				}
				fail(errors.New(msg))
				return
			}

			switch raw.MessageType {
			case "session_started":
				// TS sessionId = raw.session_id (absent or null: undefined).
				sessionID = nil
				if raw.HasSessionID {
					sid := raw.SessionID
					sessionID = &sid
				}
				if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeStreamStart, Warnings: cfg.warnings}) {
					return
				}
				s.Go("pumpAudio", func() { s.pumpAudio(conn, cfg, audioEndedCh, audioErrCh) })

			case "partial_transcript":
				if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypePartial, ID: segID(), Text: raw.Text}) {
					return
				}

			case "final_transcript", "committed_transcript":
				committedEventCount++
				if raw.TextNotString {
					// TS (raw.text ?? '').trim() on a non-string: the
					// TypeError fails the stream through onProcessingError.
					fail(errors.New(`(raw.text ?? "").trim is not a function`))
					return
				}
				text := providerutils.JSTrim(raw.Text)
				id := segID()
				if len(text) > 0 {
					finalTexts = append(finalTexts, text)
					segmentIndex++
					if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeFinal, ID: id, Text: text}) {
						return
					}
				}
				// When timestamps are requested, ElevenLabs follows this event
				// with a ..._with_timestamps companion for the same commit.
				if endOfInput && committedEventCount > committedEventsAtEndOfInput {
					receivedPostInputCommit = true
					v := committedEventCount
					finalCommitEventCount = &v
					if !expectDetailedCommit || raw.MessageType == "final_transcript" {
						scheduleFinish()
					}
				}

			case "final_transcript_with_timestamps", "committed_transcript_with_timestamps":
				// TS trims the text, then filters the words: a TypeError of
				// either fails the stream through onProcessingError.
				if raw.TextNotString {
					fail(errors.New(`(raw.text ?? "").trim is not a function`))
					return
				}
				if raw.WordsTypeError != "" {
					fail(errors.New(raw.WordsTypeError))
					return
				}
				text := providerutils.JSTrim(raw.Text)
				var timestampedWords []elevenLabsRealtimeWord
				for _, w := range raw.Words {
					if w.Start != nil && w.End != nil {
						timestampedWords = append(timestampedWords, w)
					}
				}
				// Unconditional except for a nil/absent language_code (TS:
				// `raw.language_code ?? detectedLanguage`): updated even when
				// this event carries no new text below.
				if raw.LanguageCode != nil {
					detectedLanguage = *raw.LanguageCode
				}

				// Normally this is paired with the preceding committed_transcript.
				// Still handle a timestamp-only server response defensively.
				if timestampedCommitCount >= len(finalTexts) && text != "" {
					id := segID()
					segmentIndex++
					finalTexts = append(finalTexts, text)
					part := provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeFinal, ID: id, Text: text}
					if cfg.includeTimestamps && len(timestampedWords) > 0 {
						start := *timestampedWords[0].Start
						end := *timestampedWords[len(timestampedWords)-1].End
						part.StartSecond = &start
						part.EndSecond = &end
					}
					if !s.Emit(part) {
						return
					}
				}
				timestampedCommitCount++
				if cfg.includeTimestamps {
					for _, w := range timestampedWords {
						finalSegments = append(finalSegments, provider.TranscriptSegment{Text: w.Text, StartSecond: *w.Start, EndSecond: *w.End})
					}
				}

				if endOfInput && timestampedCommitCount > committedEventsAtEndOfInput &&
					(finalCommitEventCount == nil || timestampedCommitCount >= *finalCommitEventCount) {
					receivedPostInputCommit = true
					scheduleFinish()
				}
			}
		}
	}
}

func (s *elevenLabsRealtimeTranscriptionStream) dial(wsURL *url.URL, headers map[string]string) (*websocket.Conn, error) {
	return wsutil.Dial(s.Context(), wsURL.String(), wsutil.DialOptions{Headers: headers})
}

func (s *elevenLabsRealtimeTranscriptionStream) send(conn *websocket.Conn, message []byte) error {
	return wsutil.Send(s.Context(), conn, string(message))
}

var (
	_ provider.TranscriptionStreamer = (*TranscriptionModel)(nil)
	_ provider.TranscriptionStream   = (*elevenLabsRealtimeTranscriptionStream)(nil)
)

// elevenLabsAudioFrameOrder is the key order of TS's input_audio_chunk
// frames (elevenlabs-transcription-model.ts sendAudio).
var elevenLabsAudioFrameOrder = map[string][]string{
	"": {"message_type", "audio_base_64", "commit", "sample_rate", "previous_text"},
}
