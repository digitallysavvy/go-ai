package xai

import (
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/wsguard"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"golang.org/x/net/websocket"
)

// xaiInputAudioFormatEncodings maps a recognized inputAudioFormat.type to
// xAI's `encoding` query parameter, in the order TS lists them
// (inputAudioFormatEncodings).
var xaiInputAudioFormatEncodings = []struct{ typ, encoding string }{
	{"audio/pcm", "pcm"},
	{"audio/pcmu", "mulaw"},
	{"audio/pcma", "alaw"},
	{"audio/opus", "opus"},
}

// isKnownXAIInputAudioFormatType reports whether typ is one of xAI's
// recognized input audio encodings, mirroring TS
// inputAudioFormatEncodings.has.
func isKnownXAIInputAudioFormatType(typ string) bool {
	for _, e := range xaiInputAudioFormatEncodings {
		if e.typ == typ {
			return true
		}
	}
	return false
}

// xaiEncodingFromInputAudioFormat maps an inputAudioFormat.type to xAI's
// `encoding` query parameter, falling back to "pcm" for unrecognized types.
func xaiEncodingFromInputAudioFormat(typ string) string {
	for _, e := range xaiInputAudioFormatEncodings {
		if e.typ == typ {
			return e.encoding
		}
	}
	return "pcm"
}

// xaiInputAudioFormatTypesList is the comma-separated list of recognized
// inputAudioFormat types used in the unrecognized-format warning.
func xaiInputAudioFormatTypesList() string {
	types := make([]string, len(xaiInputAudioFormatEncodings))
	for i, e := range xaiInputAudioFormatEncodings {
		types[i] = e.typ
	}
	return strings.Join(types, ", ")
}

// buildXAIStreamingTranscriptionURL builds the wss:// streaming
// transcription URL with query parameters, mirroring TS
// buildXaiStreamingTranscriptionUrl.
func buildXAIStreamingTranscriptionURL(baseURL, modelID string, inputAudioFormat provider.AudioFormat, opts XAITranscriptionProviderOptions) (*url.URL, error) {
	// TS toWebSocketUrl(`${baseURL}/stt`): new URL (WHATWG: host
	// lower-cased, a default port left out), http: to ws:, https: to wss:.
	// New removed one trailing "/".
	normalized, err := wsutil.ToWebSocketURL(baseURL + "/stt")
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return nil, err
	}

	// TS appendXaiSttParams appends to url.searchParams in object order
	// (getXaiSttParams, then encoding and the streaming options), skips
	// null values, and URLSearchParams re-serializes the whole query with
	// form escaping ("~" -> %7E, "*" literal, space "+"), keeping the order
	// and any query of the base URL first.
	params := internalhttp.ParseSearchParams(u.RawQuery)
	add := params.Append
	addBool := func(k string, b *bool) {
		if b != nil {
			add(k, strconv.FormatBool(*b))
		}
	}
	addInt := func(k string, n *int) {
		if n != nil {
			add(k, strconv.Itoa(*n))
		}
	}
	addNum := func(k string, f *float64) {
		if f != nil {
			add(k, providerutils.JSNumberString(*f)) // TS String(number)
		}
	}

	if modelID != "" {
		add("model", modelID)
	}
	sampleRate := opts.SampleRate
	if sampleRate == nil {
		sampleRate = inputAudioFormat.Rate
	}
	addInt("sample_rate", sampleRate)
	if opts.Language != nil {
		add("language", *opts.Language)
	}
	addBool("multichannel", opts.Multichannel)
	addInt("channels", opts.Channels)
	addBool("diarize", opts.Diarize)
	addBool("filler_words", opts.FillerWords)
	addNum("vad_threshold", opts.VadThreshold)
	for _, kt := range xaiKeyterms(opts.Keyterm) {
		add("keyterm", kt)
	}
	encoding := xaiEncodingFromInputAudioFormat(inputAudioFormat.Type)
	if opts.AudioFormat != nil {
		encoding = *opts.AudioFormat
	}
	add("encoding", encoding)
	if opts.Streaming != nil {
		addBool("interim_results", opts.Streaming.InterimResults)
		addInt("endpointing", opts.Streaming.Endpointing)
		addNum("smart_turn", opts.Streaming.SmartTurn)
		addInt("smart_turn_timeout", opts.Streaming.SmartTurnTimeout)
	}

	u.RawQuery = params.Encode()
	return u, nil
}

// DoStream streams a transcript for live audio over xAI's `/stt` WebSocket
// endpoint. Mirrors TS XaiTranscriptionModel#doStream.
func (m *TranscriptionModel) DoStream(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionStreamOptions{}
	}

	xaiOpts, err := extractXAITranscriptionProviderOptions(opts.ProviderOptions)
	if err != nil {
		return nil, err
	}

	if xaiOpts.Multichannel != nil && *xaiOpts.Multichannel && xaiOpts.Channels == nil {
		return nil, providererrors.NewArgumentError("providerOptions", "providerOptions.xai.channels is required when providerOptions.xai.multichannel is true", nil)
	}

	warnings := []types.Warning{}
	if xaiOpts.Format != nil {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "providerOptions.xai.format",
			Details: "xAI streaming transcription does not support format.",
		})
	}
	if xaiOpts.AudioFormat == nil && !isKnownXAIInputAudioFormatType(opts.InputAudioFormat.Type) {
		warnings = append(warnings, types.Warning{
			Type: "other",
			Message: fmt.Sprintf(
				"Unrecognized inputAudioFormat.type \"%s\"; falling back to raw PCM encoding. "+
					"Use %s, or set providerOptions.xai.audioFormat explicitly.",
				opts.InputAudioFormat.Type, xaiInputAudioFormatTypesList(),
			),
		})
	}

	wsURL, err := buildXAIStreamingTranscriptionURL(m.provider.config.BaseURL, m.modelID, opts.InputAudioFormat, xaiOpts)
	if err != nil {
		return nil, err
	}

	// Reuse the provider's own tagged headers (Authorization, custom config
	// headers, and the `ai-sdk-xai/VERSION` User-Agent tag) instead of
	// rebuilding an untagged set, mirroring TS xai-transcription-model.ts's
	// doStream, which reuses `this.config.headers()`.
	baseHeaders, err := m.provider.client.RequestHeadersCtx(ctx)
	if err != nil {
		return nil, err
	}
	headers := internalhttp.MergeHeaders(baseHeaders, opts.Headers)

	expectedDoneCount := 1
	if xaiOpts.Multichannel != nil && *xaiOpts.Multichannel && xaiOpts.Channels != nil {
		expectedDoneCount = *xaiOpts.Channels
	}

	language := ""
	if xaiOpts.Language != nil {
		language = *xaiOpts.Language
	}

	currentDate := time.Now()

	abortCtx := opts.AbortSignal
	if abortCtx == nil {
		abortCtx = ctx
	}

	stream := newXAITranscriptionStream(abortCtx, xaiTranscriptionStreamConfig{
		url:               wsURL,
		headers:           headers,
		audio:             wsguard.Audio(opts.Audio),
		warnings:          warnings,
		language:          language,
		expectedDoneCount: expectedDoneCount,
		includeRawChunks:  opts.IncludeRawChunks,
	})

	return &provider.TranscriptionStreamResult{
		Stream:      stream,
		RequestBody: wsURL.String(),
		Response:    &provider.TranscriptionStreamResponseMetadata{Timestamp: currentDate, ModelID: m.modelID},
	}, nil
}

type xaiTranscriptionStreamConfig struct {
	url               *url.URL
	headers           map[string]string
	audio             provider.AudioStream
	warnings          []types.Warning
	language          string
	expectedDoneCount int
	includeRawChunks  bool
}

// xaiTranscriptionStream implements provider.TranscriptionStream over xAI's
// `/stt` streaming WebSocket, mirroring TS
// createXaiStreamingTranscriptionStream. The Next/Err/Close/emit/setErr
// plumbing is the shared wsutil.Session core; pumpAudio's binary-frame
// framing and multi-channel `transcript.done` accounting don't fit the
// shared wsutil.PumpAudio loop cleanly (no per-chunk encoding step, and an
// unconditional post-EOF control-message send whose own error is ignored
// rather than reported), so it stays local.
type xaiTranscriptionStream struct {
	*wsutil.Session[provider.TranscriptionStreamPart]
}

func newXAITranscriptionStream(parentCtx context.Context, cfg xaiTranscriptionStreamConfig) *xaiTranscriptionStream {
	s := &xaiTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](parentCtx)}
	s.Go("run", func() { s.run(cfg) })
	return s
}

// xaiStreamingTranscriptionEvent is a server->client streaming transcription
// event, mirroring TS XaiStreamingTranscriptionEvent.
type xaiStreamingTranscriptionEvent struct {
	Type         string   `json:"type,omitempty"`
	Text         string   `json:"text,omitempty"`
	IsFinal      bool     `json:"is_final,omitempty"`
	SpeechFinal  bool     `json:"speech_final,omitempty"`
	Start        *float64 `json:"start,omitempty"`
	Duration     *float64 `json:"duration,omitempty"`
	ChannelIndex *int     `json:"channel_index,omitempty"`
	// Message is untyped: TS new Error(raw.message ?? ...) takes String()
	// of any non-null value.
	Message interface{} `json:"message,omitempty"`
}

// pumpAudio forwards raw audio chunks as binary WebSocket frames (xAI reads
// the socket payload directly, unlike Google's base64-in-JSON envelope), then
// sends an `audio.done` control message and signals audioEnded at EOF. A
// failed read or send is reported on sendErrCh so run()'s select loop can
// fail the stream, mirroring TS's `void sendAudio(socket).catch(finishWithError)`
// (TS's `await audioReader.read()` propagates a rejection out of `sendAudio`
// exactly like a failed `socket.send`, so both must fail the stream here too
// instead of ending it silently).
func (s *xaiTranscriptionStream) pumpAudio(conn *websocket.Conn, audio provider.AudioStream, audioEnded chan<- struct{}, sendErrCh chan<- error) {
	for {
		chunk, err := audio.Next(s.Context())
		if err != nil {
			if err == io.EOF {
				_ = s.sendText(conn, `{"type":"audio.done"}`)
				select {
				case audioEnded <- struct{}{}:
				case <-s.Context().Done():
				}
				return
			}
			// A read or send that failed because the stream was cancelled
			// is not reported: run() fails with the cancellation cause (TS
			// onAbort(abortSignal.reason)); reporting it here would race
			// that and could replace the cause with context.Canceled.
			if s.Context().Err() == nil {
				wsutil.ReportError(s.Context(), sendErrCh, err)
			}
			return
		}
		if err := s.sendBinary(conn, chunk); err != nil {
			if s.Context().Err() == nil {
				wsutil.ReportError(s.Context(), sendErrCh, err)
			}
			return
		}
	}
}

func xaiChannelID(channelIndex *int) string {
	if channelIndex == nil {
		return ""
	}
	return fmt.Sprintf("channel-%d", *channelIndex)
}

func (s *xaiTranscriptionStream) run(cfg xaiTranscriptionStreamConfig) {
	// TS cleanup() cancels the caller's source on every way out, a finished
	// stream and a consumer that went away included (Cancel is idempotent:
	// an earlier reason wins).
	// Run by the guard's done (AtEnd), after the fault is recorded, not in a
	// defer: Cancel is the caller's code.
	s.AtEnd(func(error) { wsguard.CancelAudio(cfg.audio) })
	// The session context is cancelled by the guard's done as soon as run()
	// returns for any reason (and after the fault is recorded), not by a defer.

	// cancelAudio guarantees cfg.audio.Cancel is invoked exactly once no
	// matter which path run() exits through, including a blocked emit()
	// unblocking on ctx cancellation (Close()) without going through fail()
	// or finish() below — otherwise an upstream audio producer piping into
	// cfg.audio could block forever, mirroring TS cleanup()'s unconditional
	// audio.cancel()/audioReader.cancel().
	var cancelAudioOnce sync.Once
	cancelAudio := func(err error) { cancelAudioOnce.Do(func() { cfg.audio.Cancel(err) }) }
	s.AtEnd(func(cause error) { cancelAudio(cause) })

	fail := func(err error) {
		s.SetErr(err)
		cancelAudio(err)
	}

	conn, err := s.dial(cfg.url, cfg.headers)
	if err != nil {
		// TS connectToWebSocket: an abort fails with abortSignal.reason; a
		// socket that fails to open fires onerror (onSocketError's text).
		if cause := context.Cause(s.Context()); cause != nil {
			fail(cause)
		} else {
			fail(errors.New("xAI streaming transcription error.")) //nolint:staticcheck // TS error text
		}
		return
	}
	s.SetConn(conn)
	defer func() { _ = wsutil.CloseConn(conn) }()

	msgCh := make(chan wsutil.Message)
	s.Go("ReceiveLoop", func() { wsutil.ReceiveLoop(s.Context(), conn, msgCh) })

	audioEndedCh := make(chan struct{})
	sendErrCh := make(chan error, 1)

	// Transcript fragments are accumulated per channel: `transcript.done`'s
	// own `text` field is often empty, so the finished text is reconstructed
	// from finalized (speech_final) utterances plus any trailing unfinalized
	// text, mirroring TS's finalizedTexts/pendingTexts maps.
	var (
		finished       bool
		doneTexts      = map[int]string{}
		doneDuration   *float64
		finalizedTexts = map[int][]string{}
		pendingTexts   = map[int]string{}
	)

	finish := func() {
		if finished {
			return
		}
		finished = true
		keys := make([]int, 0, len(doneTexts))
		for k := range doneTexts {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		texts := make([]string, 0, len(keys))
		for _, k := range keys {
			texts = append(texts, doneTexts[k])
		}
		s.Emit(provider.TranscriptionStreamPart{
			Type:              provider.TranscriptionStreamPartTypeFinish,
			FinishText:        strings.Join(texts, "\n"),
			Segments:          []provider.TranscriptSegment{},
			Language:          cfg.language,
			DurationInSeconds: doneDuration,
		})
		cancelAudio(nil)
	}

	for {
		select {
		case <-s.Context().Done():
			fail(context.Cause(s.Context())) // TS onAbort(abortSignal.reason)
			return

		case <-audioEndedCh:
			audioEndedCh = nil // consumed once; a nil channel blocks forever in future selects

		case err := <-sendErrCh:
			if !finished {
				fail(err)
			}
			return

		case res, ok := <-msgCh:
			if !ok {
				return
			}
			if res.Err != nil {
				if finished {
					return
				}
				if wsutil.IsCleanClose(res.Err) {
					// A clean WebSocket close before every expected channel's
					// transcript.done arrived: mirror TS onClose, which ends
					// the stream without an error and without a synthetic
					// finish part.
					finished = true
					return
				}
				fail(errors.New("xAI streaming transcription error.")) //nolint:staticcheck // matches TS SDK's exact error text
				return
			}
			if finished {
				continue
			}

			// TS safeParseJSON: any JSON value is a message and is reported
			// as a raw part; only an object with known fields is an event.
			var rawValue interface{}
			if jsonErr := jsonexact.Unmarshal([]byte(res.Text), &rawValue); jsonErr != nil {
				continue
			}
			if cfg.includeRawChunks {
				if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeRaw, RawValue: rawValue}) {
					return
				}
			}
			if rawValue == nil {
				// TS reads raw.type of a JSON null: the TypeError fails the
				// stream through onProcessingError.
				fail(errors.New("Cannot read properties of null (reading 'type')")) //nolint:staticcheck // ST1005: TypeError text from TS
				return
			}
			var raw xaiStreamingTranscriptionEvent
			if jsonErr := jsonexact.Unmarshal([]byte(res.Text), &raw); jsonErr != nil {
				continue
			}

			switch raw.Type {
			case "transcript.created":
				if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeStreamStart, Warnings: cfg.warnings}) {
					return
				}
				s.Go("pumpAudio", func() { s.pumpAudio(conn, cfg.audio, audioEndedCh, sendErrCh) })

			case "transcript.partial":
				channelIndex := 0
				if raw.ChannelIndex != nil {
					channelIndex = *raw.ChannelIndex
				}
				id := xaiChannelID(raw.ChannelIndex)
				// Only speech_final completes an utterance; is_final
				// fragments are re-sent/revised later, so they stay
				// partials.
				if raw.IsFinal && raw.SpeechFinal {
					if raw.Text != "" {
						finalizedTexts[channelIndex] = append(finalizedTexts[channelIndex], raw.Text)
					}
					delete(pendingTexts, channelIndex)
					part := provider.TranscriptionStreamPart{
						Type:         provider.TranscriptionStreamPartTypeFinal,
						ID:           id,
						Text:         raw.Text,
						ChannelIndex: raw.ChannelIndex,
					}
					if raw.Start != nil {
						start := *raw.Start
						part.StartSecond = &start
						if raw.Duration != nil {
							end := start + *raw.Duration
							part.EndSecond = &end
						}
					}
					if !s.Emit(part) {
						return
					}
				} else {
					pendingTexts[channelIndex] = raw.Text
					part := provider.TranscriptionStreamPart{
						Type:              provider.TranscriptionStreamPartTypePartial,
						ID:                id,
						Text:              raw.Text,
						StartSecond:       raw.Start,
						DurationInSeconds: raw.Duration,
						ChannelIndex:      raw.ChannelIndex,
					}
					if !s.Emit(part) {
						return
					}
				}

			case "transcript.done":
				channelIndex := 0
				if raw.ChannelIndex != nil {
					channelIndex = *raw.ChannelIndex
				}
				accumulated := append([]string(nil), finalizedTexts[channelIndex]...)
				if pending, ok := pendingTexts[channelIndex]; ok && pending != "" {
					accumulated = append(accumulated, pending)
				}
				text := raw.Text
				if text == "" {
					text = strings.Join(accumulated, " ")
				}
				doneTexts[channelIndex] = text
				if raw.Duration != nil {
					doneDuration = raw.Duration
				}
				if len(doneTexts) >= cfg.expectedDoneCount {
					finish()
					return
				}

			case "error":
				// xAI STT errors are terminal: surface the server message
				// instead of letting the socket close mask it.
				// TS `raw.message ?? 'xAI STT error'`: a present empty message
				// is kept.
				msg := "xAI STT error"
				if raw.Message != nil {
					msg = providerutils.JSString(raw.Message)
				}
				fail(errors.New(msg))
				return
			}
		}
	}
}

func (s *xaiTranscriptionStream) dial(wsURL *url.URL, headers map[string]string) (*websocket.Conn, error) {
	return wsutil.Dial(s.Context(), wsURL.String(), wsutil.DialOptions{Headers: headers})
}

func (s *xaiTranscriptionStream) sendText(conn *websocket.Conn, message string) error {
	return s.send(conn, message)
}

func (s *xaiTranscriptionStream) sendBinary(conn *websocket.Conn, data []byte) error {
	return s.send(conn, data)
}

// send writes v as a text frame (string) or binary frame ([]byte) to conn,
// mirroring golang.org/x/net/websocket.Message's type-based framing so raw
// audio chunks are sent unwrapped, exactly like TS's `socket.send(value)`.
func (s *xaiTranscriptionStream) send(conn *websocket.Conn, v interface{}) error {
	return wsutil.Send(s.Context(), conn, v)
}

var (
	_ provider.TranscriptionStreamer = (*TranscriptionModel)(nil)
	_ provider.TranscriptionStream   = (*xaiTranscriptionStream)(nil)
)
