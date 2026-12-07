package cartesia

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/wsguard"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"golang.org/x/net/websocket"
)

// cartesiaLinearPCMStreamingEncodings are the linear PCM encodings that
// legitimately widen generic `audio/pcm` input, mirroring TS
// LINEAR_PCM_STREAMING_ENCODINGS (the streaming encoding enum minus the
// G.711 companding laws, pcm_mulaw and pcm_alaw).
var cartesiaLinearPCMStreamingEncodings = map[string]bool{
	"pcm_f16le": true,
	"pcm_f32le": true,
	"pcm_s16le": true,
	"pcm_s32le": true,
}

// cartesiaEncodingFromInputAudioFormat mirrors TS
// cartesiaEncodingFromInputAudioFormat.
func cartesiaEncodingFromInputAudioFormat(inputType string) (string, error) {
	switch inputType {
	case "audio/pcm":
		return "pcm_s16le", nil
	case "audio/pcmu":
		return "pcm_mulaw", nil
	case "audio/pcma":
		return "pcm_alaw", nil
	default:
		return "", providererrors.NewArgumentError("inputAudioFormat", fmt.Sprintf("Unsupported Cartesia streaming audio format: %s", inputType), nil)
	}
}

// buildCartesiaStreamingTranscriptionURL mirrors TS
// buildCartesiaStreamingTranscriptionUrl: the path is resolved against the
// origin of baseURL (`new URL('/stt/websocket', baseURL)`), and the query
// keeps TS's insertion order (model, encoding, sample_rate, cartesia_version,
// access_token, language) because the request body echoes the URL.
// withToken=false drops access_token (`searchParams.delete`).
//
// TS 467b299146: then one keyterm per streaming.keyterms entry (both
// endpoints), and, on the turn detection endpoint, turn_start_threshold,
// turn_eager_end_threshold, turn_end_threshold and turn_end_timeout_ms
// (String(value)) for each option set.
func buildCartesiaStreamingTranscriptionURL(baseURL, version, modelID, encoding string, sampleRate int, language *string, token string, useTurnDetection, withToken bool, streaming *StreamingOptions) (*url.URL, error) {
	path := "/stt/websocket"
	if useTurnDetection {
		path = "/stt/turns/websocket"
	}
	// TS toWebSocketUrl(new URL(path, baseURL)): the base URL's origin and
	// credentials with the absolute path, WHATWG serialization, "Invalid URL"
	// for a base URL it rejects; http: to ws:, https: to wss:.
	base, err := urlnorm.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	resolved, err := base.ResolvePath(path)
	if err != nil {
		return nil, err
	}
	normalized, err := wsutil.ToWebSocketURL(resolved.String())
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return nil, err
	}

	pairs := [][2]string{
		{"model", modelID},
		{"encoding", encoding},
		{"sample_rate", strconv.Itoa(sampleRate)},
		{"cartesia_version", version},
	}
	if withToken {
		pairs = append(pairs, [2]string{"access_token", token})
	}
	if !useTurnDetection && language != nil {
		pairs = append(pairs, [2]string{"language", *language})
	}
	// TS url.searchParams.set on a fresh URL: insertion order, URLSearchParams
	// escaping ("~" as %7E, "*" literal).
	q := &internalhttp.SearchParams{}
	for _, kv := range pairs {
		q.Set(kv[0], kv[1])
	}
	if streaming != nil {
		for _, keyterm := range streaming.Keyterms {
			q.Append("keyterm", keyterm)
		}
		if useTurnDetection {
			for _, t := range cartesiaTurnThresholds(streaming) {
				if t.value != nil {
					q.Set(t.param, providerutils.JSNumberString(*t.value))
				}
			}
		}
	}
	u.RawQuery = q.Encode()
	return u, nil
}

type cartesiaTurnThreshold struct {
	option, param string
	value         *float64
}

// cartesiaTurnThresholds is TS TURN_THRESHOLD_PARAMS with the values set on
// streaming, in TS order.
func cartesiaTurnThresholds(streaming *StreamingOptions) []cartesiaTurnThreshold {
	var timeout *float64
	if streaming.TurnEndTimeoutMs != nil {
		v := float64(*streaming.TurnEndTimeoutMs)
		timeout = &v
	}
	return []cartesiaTurnThreshold{
		{"turnStartThreshold", "turn_start_threshold", streaming.TurnStartThreshold},
		{"turnEagerEndThreshold", "turn_eager_end_threshold", streaming.TurnEagerEndThreshold},
		{"turnEndThreshold", "turn_end_threshold", streaming.TurnEndThreshold},
		{"turnEndTimeoutMs", "turn_end_timeout_ms", timeout},
	}
}

// createStreamingAccessToken mirrors TS
// CartesiaTranscriptionModel#createStreamingAccessToken (POST /access-token
// with {grants: {stt: true}}).
func (m *TranscriptionModel) createStreamingAccessToken(ctx context.Context, headers map[string]string) (string, error) {
	var resp struct {
		Token string `json:"token"`
	}
	if err := m.provider.client.DoJSON(ctx, internalhttp.Request{
		ValidateResponse: providerutils.MediaResponseValidator(m.Provider(), providerutils.SchemaCartesiaAccessToken),
		Method:           http.MethodPost,
		Path:             "/access-token",
		Body:             map[string]interface{}{"grants": map[string]interface{}{"stt": true}},
		Headers:          headers,
	}, &resp); err != nil {
		return "", handleError(err)
	}
	return resp.Token, nil
}

// DoStream streams a transcript for live audio over Cartesia's Ink 2
// realtime WebSocket endpoint (/stt/websocket or /stt/turns/websocket).
// Mirrors TS CartesiaTranscriptionModel#doStream.
func (m *TranscriptionModel) DoStream(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionStreamOptions{}
	}
	if !isStreamingTranscriptionModelID(m.modelID) {
		return nil, &providererrors.UnsupportedFunctionalityError{Functionality: "streaming transcription with " + m.modelID}
	}

	currentDate := time.Now()
	warnings := []types.Warning{}
	if err := validateTranscriptionOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := providerutils.CheckProviderOptionsEncodable(opts.ProviderOptions, "cartesia"); err != nil {
		return nil, err
	}
	cartesiaOpts := extractTranscriptionModelOptions(opts.ProviderOptions)

	// TS `language != null && language !== 'en'`: an empty string is
	// rejected too.
	var language *string
	if l, ok := transcriptionLanguageOption(opts.ProviderOptions, cartesiaOpts); ok {
		language = &l
	}
	if language != nil && *language != "en" {
		return nil, providererrors.NewArgumentError("providerOptions", "Cartesia Ink 2 currently supports English only.", nil)
	}

	if cartesiaOpts != nil && cartesiaOpts.TimestampGranularities != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "providerOptions.cartesia.timestampGranularities",
			Details: "Cartesia streaming transcription does not support timestamp granularities.",
		})
	}

	var streaming *StreamingOptions
	if cartesiaOpts != nil {
		streaming = cartesiaOpts.Streaming
	}

	// TS 467b299146: turn thresholds need the turn detection endpoint.
	if streaming != nil && streaming.TurnDetection != nil && !*streaming.TurnDetection {
		for _, t := range cartesiaTurnThresholds(streaming) {
			if t.value != nil {
				warnings = append(warnings, types.Warning{
					Type:    "unsupported",
					Feature: "providerOptions.cartesia.streaming." + t.option,
					Details: "Turn thresholds require turnDetection to be enabled.",
				})
			}
		}
	}

	// Always validate the declared media type — an explicit
	// streaming.encoding override must not bypass the allowlist.
	inferredEncoding, err := cartesiaEncodingFromInputAudioFormat(opts.InputAudioFormat.Type)
	if err != nil {
		return nil, err
	}

	encoding := inferredEncoding
	if streaming != nil && streaming.Encoding != "" {
		encoding = streaming.Encoding
	}
	// `audio/pcm` is generic linear PCM, so widening its default 16-bit
	// interpretation is the intended use of the option. Overriding a G.711
	// media type (or turning generic PCM into G.711) contradicts the
	// declared format; surface that instead of sending it silently.
	if encoding != inferredEncoding {
		widening := inferredEncoding == "pcm_s16le" && cartesiaLinearPCMStreamingEncodings[encoding]
		if !widening {
			warnings = append(warnings, types.Warning{
				Type: "other",
				Message: fmt.Sprintf(
					"providerOptions.cartesia.streaming.encoding '%s' contradicts inputAudioFormat.type '%s' (inferred '%s'); sending '%s'.",
					encoding, opts.InputAudioFormat.Type, inferredEncoding, encoding,
				),
			})
		}
	}

	token, err := m.createStreamingAccessToken(ctx, opts.Headers)
	if err != nil {
		return nil, err
	}

	useTurnDetection := streaming == nil || streaming.TurnDetection == nil || *streaming.TurnDetection

	version := m.provider.config.APIVersion
	if version == "" {
		version = DefaultAPIVersion
	}

	sampleRate := 24000
	if opts.InputAudioFormat.Rate != nil {
		sampleRate = *opts.InputAudioFormat.Rate
	}

	var urlLanguage *string
	if !useTurnDetection && language != nil {
		urlLanguage = language
	}

	wsURL, err := buildCartesiaStreamingTranscriptionURL(m.provider.config.BaseURL, version, m.modelID, encoding, sampleRate, urlLanguage, token, useTurnDetection, true, streaming)
	if err != nil {
		return nil, err
	}

	// The request body echoes the connection URL with the access token
	// stripped, matching TS's `requestUrl.searchParams.delete('access_token')`.
	requestURL, err := buildCartesiaStreamingTranscriptionURL(m.provider.config.BaseURL, version, m.modelID, encoding, sampleRate, urlLanguage, token, useTurnDetection, false, streaming)
	if err != nil {
		return nil, err
	}

	resolvedLanguage := "en"
	if language != nil {
		resolvedLanguage = *language
	}

	abortCtx := opts.AbortSignal
	if abortCtx == nil {
		abortCtx = ctx
	}

	stream := newCartesiaTranscriptionStream(abortCtx, cartesiaTranscriptionStreamConfig{
		url:              wsURL,
		warnings:         warnings,
		language:         resolvedLanguage,
		useTurnDetection: useTurnDetection,
		audio:            wsguard.Audio(opts.Audio),
		includeRawChunks: opts.IncludeRawChunks,
	})

	return &provider.TranscriptionStreamResult{
		Stream:      stream,
		RequestBody: requestURL.String(),
		Response:    &provider.TranscriptionStreamResponseMetadata{Timestamp: currentDate, ModelID: m.modelID},
	}, nil
}

type cartesiaTranscriptionStreamConfig struct {
	url              *url.URL
	warnings         []types.Warning
	language         string
	useTurnDetection bool
	audio            provider.AudioStream
	includeRawChunks bool
}

// cartesiaTranscriptionStream implements provider.TranscriptionStream over
// Cartesia's Ink 2 realtime WebSocket, mirroring TS
// createCartesiaStreamingTranscriptionStream. The Next/Err/Close/emit/setErr
// plumbing is the shared wsutil.Session core; pumpAudio's turn-detection
// branching (a "close" control message vs. a bare "finalize" string,
// depending on cfg.useTurnDetection) doesn't fit the shared wsutil.PumpAudio
// loop's single onEnd callback cleanly, so it stays local.
type cartesiaTranscriptionStream struct {
	*wsutil.Session[provider.TranscriptionStreamPart]

	// finished mirrors the `finished` flag in TS: set once the stream has
	// reached a terminal state, checked by pumpAudio (a separate goroutine)
	// before sending the post-audio close/finalize control message.
	finished atomic.Bool
}

func newCartesiaTranscriptionStream(parentCtx context.Context, cfg cartesiaTranscriptionStreamConfig) *cartesiaTranscriptionStream {
	s := &cartesiaTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](parentCtx)}
	s.Go("run", func() { s.run(cfg) })
	return s
}

// send writes v (a string for a text frame, or []byte for a binary frame) to
// conn, unblocking early if the session's ctx is cancelled mid-write.
func (s *cartesiaTranscriptionStream) send(conn *websocket.Conn, v interface{}) error {
	return wsutil.Send(s.Context(), conn, v)
}

// pumpAudio forwards audio chunks as binary frames until the AudioStream is
// exhausted (io.EOF, per the AudioStream contract), then sends the
// close/finalize control message (unless the stream has already reached a
// terminal state), mirroring TS sendAudio. Any other failure — reading from
// the AudioStream, or writing to the WebSocket — is reported on errCh,
// mirroring `void sendAudio(socket).catch(finishWithError)`. A failure that
// stems from the session's context already being cancelled is not reported
// here: run()'s own select on that context's Done() already handles that
// case.
func (s *cartesiaTranscriptionStream) pumpAudio(conn *websocket.Conn, cfg cartesiaTranscriptionStreamConfig, errCh chan<- error) {
	for {
		chunk, err := cfg.audio.Next(s.Context())
		if err != nil {
			if err != io.EOF && s.Context().Err() == nil {
				wsutil.ReportError(s.Context(), errCh, err)
			}
			break
		}
		if sendErr := s.send(conn, chunk); sendErr != nil {
			if s.Context().Err() == nil {
				wsutil.ReportError(s.Context(), errCh, sendErr)
			}
			return
		}
	}

	if s.finished.Load() || s.Context().Err() != nil {
		return
	}
	if cfg.useTurnDetection {
		payload, marshalErr := json.Marshal(map[string]string{"type": "close"})
		if marshalErr != nil {
			wsutil.ReportError(s.Context(), errCh, marshalErr)
			return
		}
		if sendErr := s.send(conn, string(payload)); sendErr != nil && s.Context().Err() == nil {
			wsutil.ReportError(s.Context(), errCh, sendErr)
		}
	} else {
		if sendErr := s.send(conn, "finalize"); sendErr != nil && s.Context().Err() == nil {
			wsutil.ReportError(s.Context(), errCh, sendErr)
		}
	}
}

func (s *cartesiaTranscriptionStream) run(cfg cartesiaTranscriptionStreamConfig) {
	// TS cleanup() cancels the caller's source on every way out (the wrapper
	// forwards Cancel once).
	// Run by the guard's done (AtEnd), after the fault is recorded, not in a
	// defer: Cancel is the caller's code.
	s.AtEnd(func(error) { wsguard.CancelAudio(cfg.audio) })
	// The session context is cancelled by the guard's done as soon as run()
	// returns for any reason (and after the fault is recorded), not by a defer.

	var finished bool

	fail := func(err error) {
		finished = true
		s.finished.Store(true)
		s.SetErr(err)
		cfg.audio.Cancel(err)
	}

	conn, err := s.dial(cfg.url)
	if err != nil {
		// TS connectToWebSocket: an abort before or during the handshake is
		// onAbort(abortSignal.reason); a socket that fails to open (a refused
		// handshake, an unreachable host) fires onSocketError.
		if cause := context.Cause(s.Context()); cause != nil {
			fail(cause)
		} else {
			fail(errors.New("Cartesia streaming transcription error")) //nolint:staticcheck // TS onSocketError text
		}
		return
	}
	s.SetConn(conn)
	defer func() { _ = wsutil.CloseConn(conn) }()

	if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeStreamStart, Warnings: cfg.warnings}) {
		return
	}

	msgCh := make(chan wsutil.Message)
	audioErrCh := make(chan error, 1)
	s.Go("ReceiveLoop", func() { wsutil.ReceiveLoop(s.Context(), conn, msgCh) })
	s.Go("pumpAudio", func() { s.pumpAudio(conn, cfg, audioErrCh) })

	var (
		finalTexts      []string
		durationSeconds float64
	)

	finish := func() {
		if finished {
			return
		}
		finished = true
		s.finished.Store(true)
		sep := ""
		if cfg.useTurnDetection {
			sep = " "
		}
		part := provider.TranscriptionStreamPart{
			Type:       provider.TranscriptionStreamPartTypeFinish,
			FinishText: strings.Join(finalTexts, sep),
			Segments:   []provider.TranscriptSegment{},
			Language:   cfg.language,
		}
		if durationSeconds > 0 {
			d := durationSeconds
			part.DurationInSeconds = &d
		}
		s.Emit(part)
		cfg.audio.Cancel(nil)
	}

	for {
		select {
		case <-s.Context().Done():
			fail(context.Cause(s.Context())) // TS onAbort(abortSignal.reason)
			return

		case audioErr := <-audioErrCh:
			// Mirrors TS `void sendAudio(socket).catch(finishWithError)`: a
			// failure pumping audio (reading the caller's AudioStream, or
			// writing to the WebSocket) terminates the stream with an error.
			if finished {
				return
			}
			fail(audioErr)
			return

		case res := <-msgCh:
			if res.Err != nil {
				// A received WebSocket close frame (io.EOF from
				// golang.org/x/net/websocket's frame reader) mirrors TS
				// connectToWebSocket's onClose: an implicit, silent finish if
				// the stream hasn't already reached a terminal state. Any
				// other read error (connection reset, protocol violation,
				// etc.) mirrors onSocketError: an abnormal disconnection
				// that must surface as an error, not a quiet success.
				if finished {
					return
				}
				if wsutil.IsCleanClose(res.Err) {
					finish()
				} else {
					fail(errors.New("Cartesia streaming transcription error")) //nolint:staticcheck // leading proper noun (provider/brand name), not a capitalization issue
				}
				return
			}
			if finished {
				continue
			}

			// TS safeParseJSON then a cast: any parsed JSON value is used as
			// is, so a field of another type does not drop the event.
			var parsed interface{}
			if jsonErr := jsonexact.Unmarshal([]byte(res.Text), &parsed); jsonErr != nil {
				continue
			}

			if cfg.includeRawChunks {
				if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeRaw, RawValue: parsed}) {
					return
				}
			}

			if parsed == nil {
				// TS reads raw.type of null: the TypeError fails the stream
				// through onProcessingError.
				fail(errors.New("Cannot read properties of null (reading 'type')")) //nolint:staticcheck // matches the TS runtime error text
				return
			}
			raw, _ := parsed.(map[string]interface{})
			eventType, _ := raw["type"].(string)
			requestID := cartesiaJSString(raw["request_id"])

			switch eventType {
			case "turn.update", "turn.eager_end":
				if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypePartial, ID: requestID, Text: cartesiaJSString(raw["transcript"])}) {
					return
				}

			case "turn.end":
				text := cartesiaJSString(raw["transcript"])
				finalTexts = append(finalTexts, text)
				if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeFinal, ID: requestID, Text: text}) {
					return
				}

			case "transcript":
				transcript := cartesiaJSString(raw["text"])
				duration, hasDuration := raw["duration"].(float64)
				if isFinal, _ := raw["is_final"].(bool); isFinal {
					finalTexts = append(finalTexts, transcript)
					if hasDuration {
						durationSeconds += duration
					}
					if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeFinal, ID: requestID, Text: transcript}) {
						return
					}
				} else {
					part := provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypePartial, ID: requestID, Text: transcript}
					if hasDuration {
						d := duration
						part.DurationInSeconds = &d
					}
					if !s.Emit(part) {
						return
					}
				}

			case "flush_done":
				_ = s.send(conn, "close")

			case "done":
				finish()
				return

			case "error":
				// TS `message ?? error_code ?? default`: a present message
				// (even "") wins.
				msg := "Cartesia streaming transcription error"
				if v, ok := raw["message"]; ok && v != nil {
					msg = cartesiaJSString(v)
				} else if v, ok := raw["error_code"]; ok && v != nil {
					msg = cartesiaJSString(v)
				}
				fail(errors.New(msg))
				return
			}
		}
	}
}

// cartesiaJSString reads a decoded JSON scalar as the string TS uses (a
// string as is, a number as String(n), a boolean as "true"/"false"); null,
// absent and other values are "" (the TS empty-string default).
func cartesiaJSString(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return providerutils.JSNumberString(x)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

func (s *cartesiaTranscriptionStream) dial(wsURL *url.URL) (*websocket.Conn, error) {
	return wsutil.Dial(s.Context(), wsURL.String(), wsutil.DialOptions{})
}

var (
	_ provider.TranscriptionStreamer = (*TranscriptionModel)(nil)
	_ provider.TranscriptionStream   = (*cartesiaTranscriptionStream)(nil)
)
