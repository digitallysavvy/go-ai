package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/wsguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gemini"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"golang.org/x/net/websocket"
)

// liveTranscriptionWebSocketPath is the Live API bidi service path for
// streaming transcription, mirroring TS's liveWebSocketPath in
// google-transcription-model.ts (distinct from the v1alpha realtime service
// path in realtime_model.go).
const liveTranscriptionWebSocketPath = "google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"

// defaultFinishGraceDuration is the quiet window after the input audio ends
// during which trailing transcripts are still accepted before the stream
// finishes with no terminal signal from the server (TS defaultFinishGraceMs).
const defaultFinishGraceDuration = 3 * time.Second

// audioEndToleranceMs: speech that server VAD ended within this distance of
// the end of the sent audio counts as ending at the end of the audio (TS
// audioEndToleranceMs).
const audioEndToleranceMs = 250

// getLiveTranscriptionWebSocketURL builds the wss:// Live API URL for
// streaming transcription, mirroring TS getLiveWebSocketURL: the base URL's
// trailing /v1beta or /v1alpha segment is stripped (googleRealtimeBaseURL),
// the scheme is upgraded to ws(s), and the API key rides the `key` query
// parameter.
func getLiveTranscriptionWebSocketURL(baseURL, apiKey string) (string, error) {
	u, err := googleRealtimeWebSocketURL(baseURL, liveTranscriptionWebSocketPath)
	if err != nil {
		return "", err
	}
	// TS url.searchParams.set('key', apiKey): the base URL's own parameters
	// keep their order and the whole query uses URLSearchParams escaping.
	query := ""
	if u.Query != nil {
		query = *u.Query
	}
	query = internalhttp.SetSearchParam(query, "key", apiKey)
	u.Query = &query
	return u.String(), nil
}

// baseTranscriptionHeaders returns the provider's default headers
// (x-goog-api-key, configured custom headers, and the `ai-sdk-google/VERSION`
// User-Agent tag), mirroring the Resolvable config.headers TS combines with
// per-call options.headers -- the same tagged getHeaders() closure used for
// REST calls, not a freshly rebuilt untagged header set.
func (m *TranscriptionModel) baseTranscriptionHeaders() map[string]string {
	return m.prov.headersSnapshot()
}

// extractGoogleAPIKeyHeader pulls the x-goog-api-key header value out of a
// header map case-insensitively and returns the remaining headers with any
// case-variant of that key removed, matching TS's webSocketHeaders filter.
// Within a single map holding more than one case-variant of the key, which
// one wins is unspecified (Go map iteration order); callers that need TS's
// deterministic "last case-variant wins, per-call overrides provider-level"
// behavior across the provider-level and per-call header sources should call
// this once per source, in precedence order, rather than on an
// already-merged map (see DoStream).
func extractGoogleAPIKeyHeader(headers map[string]string) (apiKey string, filtered map[string]string) {
	filtered = make(map[string]string, len(headers))
	for k, v := range headers {
		if strings.EqualFold(k, "x-goog-api-key") {
			if v != "" {
				apiKey = v
			}
			continue
		}
		filtered[k] = v
	}
	return apiKey, filtered
}

// validateLiveInputAudioFormat mirrors TS validateLiveInputAudioFormat: the
// Gemini Live transcription API only accepts 16kHz 16-bit PCM input audio.
func validateLiveInputAudioFormat(format provider.AudioFormat) error {
	if format.Type != "audio/pcm" || (format.Rate != nil && *format.Rate != 16000) {
		return providererrors.NewArgumentError("inputAudioFormat", "The Gemini Live transcription API only supports 16kHz 16-bit PCM input audio.", nil)
	}
	return nil
}

// buildAudioTranscriptionConfig builds Google's Live API
// `inputAudioTranscription` config (camelCase wire, distinct from the
// snake_case Interactions API transcription_config built by
// buildTranscriptionConfig) from provider options; returns nil when no
// options are set. Mirrors TS buildAudioTranscriptionConfig exactly.
func buildAudioTranscriptionConfig(opts transcriptionModelOptions) map[string]interface{} {
	config := map[string]interface{}{}
	if opts.LanguageCodes != nil {
		config["languageCodes"] = opts.LanguageCodes
	}
	if opts.CustomVocabulary != nil {
		config["customVocabulary"] = opts.CustomVocabulary
	}
	if opts.WordTimestamp != nil {
		config["wordTimestamp"] = *opts.WordTimestamp
	}
	if opts.Diarization != nil {
		config["diarization"] = *opts.Diarization
	}
	if opts.Mode != "" {
		config["mode"] = opts.Mode
	}
	if len(config) == 0 {
		return nil
	}
	return config
}

// DoStream streams a transcript for live audio over the Gemini Live API
// WebSocket (gemini-3.5-transcribe-live and other "-live" model variants).
// Mirrors TS GoogleTranscriptionModel#doStream.
func (m *TranscriptionModel) DoStream(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionStreamOptions{}
	}

	if !isLiveTranscriptionModelID(m.modelID) {
		return nil, providererrors.NewArgumentError("modelId", fmt.Sprintf(
			"Model '%s' does not support streaming transcription. Use a live model such as '%s'.",
			m.modelID, ModelGemini35TranscribeLive,
		), nil)
	}

	// A cyclic option member fails the call before the socket is dialed.
	if err := providerutils.CheckOptionCycle("google", opts.ProviderOptions["google"]); err != nil {
		return nil, err
	}
	transcriptionOpts, err := parseTranscriptionModelOptionsChecked(opts.ProviderOptions)
	if err != nil {
		return nil, err
	}
	if err := validateLiveInputAudioFormat(opts.InputAudioFormat); err != nil {
		return nil, err
	}

	// Resolve the API key from the provider-level and per-call header maps
	// separately, with the per-call value taking precedence, before merging
	// them: extracting it from the already-merged map would make "last
	// case-variant wins" depend on Go's unspecified map iteration order
	// whenever a per-call header overrides a differently-cased provider
	// header (TS's combineHeaders is deterministic here because JS object
	// spread preserves insertion order).
	// TS getHeaders() loads the key first: a missing key is a LoadAPIKeyError.
	baseHeaders, err := m.prov.requestHeaders(ctx)
	if err != nil {
		return nil, err
	}
	baseAPIKey, filteredBaseHeaders := extractGoogleAPIKeyHeader(baseHeaders)
	callAPIKey, filteredCallHeaders := extractGoogleAPIKeyHeader(opts.Headers)
	apiKey := baseAPIKey
	if callAPIKey != "" {
		apiKey = callAPIKey
	}
	if apiKey == "" {
		return nil, errors.New("Google Generative AI API key is required for streaming transcription.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	wsHeaders := internalhttp.MergeHeaders(filteredBaseHeaders, filteredCallHeaders)

	audioConfig := buildAudioTranscriptionConfig(transcriptionOpts)
	if audioConfig == nil {
		audioConfig = map[string]interface{}{}
	}

	// NOTE: Google's GA announcement shows the setup with
	// `generationConfig: { responseModalities: ['TEXT'] }`, but sending it
	// suppresses the final `inputTranscription` segments on the current
	// endpoint (only interim partials arrive). Omit generationConfig — the
	// empirically working shape — until the endpoint honors the documented
	// form (mirrors the TS comment in google-transcription-model.ts).
	setup := map[string]interface{}{
		"model":                   gemini.GetModelPath(m.modelID),
		"inputAudioTranscription": audioConfig,
	}
	// With manual activity detection the server VAD is off and the audio
	// stream is one user turn (TS 378af05f85).
	if transcriptionOpts.ManualActivityDetection {
		setup["realtimeInputConfig"] = map[string]interface{}{
			"automaticActivityDetection": map[string]interface{}{"disabled": true},
		}
	}

	inputAudioRate := 16000
	if opts.InputAudioFormat.Rate != nil {
		inputAudioRate = *opts.InputAudioFormat.Rate
	}

	finishGrace := m.finishGrace
	if finishGrace <= 0 {
		finishGrace = defaultFinishGraceDuration
	}

	wsURL, err := getLiveTranscriptionWebSocketURL(m.prov.config.BaseURL, apiKey)
	if err != nil {
		return nil, err
	}

	abortCtx := opts.AbortSignal
	if abortCtx == nil {
		abortCtx = ctx
	}

	stream := newGoogleLiveTranscriptionStream(abortCtx, googleLiveTranscriptionStreamConfig{
		url:              wsURL,
		headers:          wsHeaders,
		setup:            setup,
		inputAudioRate:   inputAudioRate,
		finishGrace:      finishGrace,
		warnings:         []types.Warning{},
		audio:            wsguard.Audio(opts.Audio),
		includeRawChunks: opts.IncludeRawChunks,

		manualActivityDetection: transcriptionOpts.ManualActivityDetection,
	})

	return &provider.TranscriptionStreamResult{
		Stream:      stream,
		RequestBody: setup,
		Response:    &provider.TranscriptionStreamResponseMetadata{Timestamp: time.Now(), ModelID: m.modelID},
	}, nil
}

type googleLiveTranscriptionStreamConfig struct {
	url              string
	headers          map[string]string
	setup            map[string]interface{}
	inputAudioRate   int
	finishGrace      time.Duration
	warnings         []types.Warning
	audio            provider.AudioStream
	includeRawChunks bool
	// manualActivityDetection sends the audio as one activityStart /
	// activityEnd turn instead of relying on server VAD.
	manualActivityDetection bool
}

// googleLiveTranscriptionStream implements provider.TranscriptionStream over
// the Gemini Live API WebSocket, mirroring TS
// createGoogleLiveTranscriptionStream. The Next/Err/Close/emit/setErr
// plumbing is the shared wsutil.Session core; only the protocol-specific
// run()/pumpAudio()/dial()/send() below are local to Google.
type googleLiveTranscriptionStream struct {
	*wsutil.Session[provider.TranscriptionStreamPart]
	// abortCtx is the caller's context (TS abortSignal).
	abortCtx context.Context
	// sentAudioBytes counts the audio bytes sent to the server (written by
	// the audio pump, read by the message loop).
	sentAudioBytes atomic.Int64
}

func newGoogleLiveTranscriptionStream(parentCtx context.Context, cfg googleLiveTranscriptionStreamConfig) *googleLiveTranscriptionStream {
	s := &googleLiveTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](parentCtx)}
	s.abortCtx = parentCtx
	s.Go("run", func() { s.run(cfg) })
	return s
}

// pumpAudio waits for the server's setupComplete acknowledgement (the Live
// API contract requires this before sending realtime input), then forwards
// audio chunks as realtimeInput.audio messages, committing
// realtimeInput.audioStreamEnd at EOF and signalling audioEnded. Any other
// failure — reading from the AudioStream, or writing to the WebSocket — is
// reported on errCh via the shared wsutil.PumpAudioAfterReady loop, mirroring
// TS's `void sendAudio(socket).catch(finishWithError)` (a rejected
// `audioReader.read()` fails the stream exactly like a failed `socket.send`).
func (s *googleLiveTranscriptionStream) pumpAudio(conn *websocket.Conn, audio provider.AudioStream, setupComplete <-chan struct{}, rate int, manual bool, audioEnded chan<- struct{}, errCh chan<- error) {
	select {
	case <-setupComplete:
	case <-s.Context().Done():
		return
	}
	// With manual activity detection, the audio stream is one user turn.
	if manual {
		if err := s.send(conn, []byte(`{"realtimeInput":{"activityStart":{}}}`)); err != nil {
			// A send that failed because the stream was cancelled is not
			// reported: run() fails with the cancellation cause.
			if s.Context().Err() == nil {
				wsutil.ReportError(s.Context(), errCh, err)
			}
			return
		}
	}
	wsutil.PumpAudio(s.Context(), audio,
		func(chunk []byte) error {
			s.sentAudioBytes.Add(int64(len(chunk)))
			msg, marshalErr := jsonstr.StdMarshal(map[string]interface{}{
				"realtimeInput": map[string]interface{}{
					"audio": map[string]interface{}{
						"data":     base64.StdEncoding.EncodeToString(chunk),
						"mimeType": fmt.Sprintf("audio/pcm;rate=%d", rate),
					},
				},
			})
			if marshalErr != nil {
				return nil
			}
			return s.send(conn, msg)
		},
		func() error {
			end := []byte(`{"realtimeInput":{"audioStreamEnd":true}}`)
			if manual {
				end = []byte(`{"realtimeInput":{"activityEnd":{}}}`)
			}
			if sendErr := s.send(conn, end); sendErr != nil {
				return sendErr
			}
			select {
			case audioEnded <- struct{}{}:
			case <-s.Context().Done():
			}
			return nil
		},
		errCh,
	)
}

// googleLiveServerMessage is the subset of Google Live API server messages
// relevant to streaming transcription, mirroring TS GoogleLiveServerMessage.
type googleLiveServerMessage struct {
	SetupComplete json.RawMessage `json:"setupComplete,omitempty"`
	ServerContent *struct {
		InputTranscription        *googleLiveTranscription `json:"inputTranscription,omitempty"`
		InterimInputTranscription *googleLiveTranscription `json:"interimInputTranscription,omitempty"`
		TurnComplete              bool                     `json:"turnComplete,omitempty"`
		GenerationComplete        bool                     `json:"generationComplete,omitempty"`
		// InteractionStatus is a pointer: TS `interactionStatus == null` is
		// false for a present "".
		InteractionStatus *string `json:"interactionStatus,omitempty"`
	} `json:"serverContent,omitempty"`
	InputTranscription *googleLiveTranscription `json:"inputTranscription,omitempty"`
	// VoiceActivity is the latest server VAD signal (ACTIVITY_START /
	// ACTIVITY_END with the audio offset it refers to).
	VoiceActivity *struct {
		Type        *string     `json:"type,omitempty"`
		AudioOffset interface{} `json:"audioOffset,omitempty"`
	} `json:"voiceActivity,omitempty"`
	UsageMetadata map[string]interface{} `json:"usageMetadata,omitempty"`
	Error         *struct {
		// Message is a pointer: TS `message.error.message ?? default`
		// keeps an empty message.
		Message *string `json:"message,omitempty"`
	} `json:"error,omitempty"`
}

type googleLiveTranscription struct {
	Text     string `json:"text,omitempty"`
	Finished bool   `json:"finished,omitempty"`
	// LanguageCode is a pointer: TS `languageCode != null` also takes an
	// empty code.
	LanguageCode *string `json:"languageCode,omitempty"`
	SpeakerLabel string  `json:"speakerLabel,omitempty"`
}

func (s *googleLiveTranscriptionStream) run(cfg googleLiveTranscriptionStreamConfig) {
	defer failOnAbort(s.SetErr, s.abortCtx)
	// TS cleanup() cancels the caller's audio on every terminal path, also a
	// consumer cancel or an abort that unblocks a pending emit.
	if cfg.audio != nil {
		cfg.audio = &googleLiveAudioCancelOnce{AudioStream: cfg.audio}
		// Run by the guard\'s done (AtEnd), after the fault is recorded, not in a
		// defer: Cancel is the caller\'s code.
		audio := cfg.audio
		s.AtEnd(func(error) { wsguard.CancelAudio(audio) })
	}
	// The session context is cancelled by the guard's done as soon as run()
	// returns for any reason (and after the fault is recorded), not by a defer.

	var finishTimer *time.Timer
	var finishTimerC <-chan time.Time
	cancelPendingFinish := func() {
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
		cancelPendingFinish()
		s.SetErr(err)
		cfg.audio.Cancel(err)
	}

	// A setup value that cannot be encoded fails the stream before the
	// connection is opened: no frame is sent.
	// TS JSON.stringify({ setup }): model, then inputAudioTranscription
	// (buildAudioTranscriptionConfig order).
	payloadStr, payloadErr := providerutils.StringifyOrderedErr(map[string]interface{}{"setup": cfg.setup}, map[string][]string{
		"setup":                         {"model", "inputAudioTranscription", "realtimeInputConfig"},
		"setup.inputAudioTranscription": {"languageCodes", "customVocabulary", "wordTimestamp", "diarization", "mode"},
	})
	if payloadErr != nil {
		fail(payloadErr)
		return
	}
	payload := []byte(payloadStr)

	// CloseInfo reads the close frame's code and reason off the raw
	// connection (TS ws close event).
	closeInfo := &wsutil.CloseInfo{}
	conn, err := s.dial(cfg.url, cfg.headers, closeInfo)
	if err != nil {
		fail(googleLiveDialError(s.Context(), "Google Live transcription error", err))
		return
	}
	s.SetConn(conn)
	defer func() { _ = wsutil.CloseConn(conn) }()

	// Setup is sent (and stream-start emitted) before waiting on a consumer
	// to start reading, mirroring TS onOpen where controller.enqueue does not
	// block on a reader before the socket send that follows it.
	streamStart := provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeStreamStart, Warnings: cfg.warnings}
	if err := s.send(conn, payload); err != nil {
		// TS onOpen enqueues stream-start before it sends the setup, so a
		// failed send errors the stream after that part.
		if !s.Emit(streamStart) {
			err = context.Cause(s.Context())
		}
		fail(err)
		return
	}

	setupCompleteCh := make(chan struct{})
	var setupCompleteOnce sync.Once
	resolveSetupComplete := func() { setupCompleteOnce.Do(func() { close(setupCompleteCh) }) }

	audioEndedCh := make(chan struct{})
	audioErrCh := make(chan error, 1)
	s.Go("pumpAudio", func() {
		s.pumpAudio(conn, cfg.audio, setupCompleteCh, cfg.inputAudioRate, cfg.manualActivityDetection, audioEndedCh, audioErrCh)
	})

	if !s.Emit(streamStart) {
		return
	}

	msgCh := make(chan wsutil.Message)
	s.Go("ReceiveLoop", func() { wsutil.ReceiveLoop(s.Context(), conn, msgCh) })

	// Transcription fragments arrive incrementally and are accumulated per
	// segment; a `finished: true` transcription or `turnComplete` finalizes
	// the current segment. Google Live messages carry no response/item IDs,
	// so a segment counter generates consistent synthetic IDs.
	var (
		finished       bool
		segmentCounter int
		segmentBuffer  string
		fullText       string
		latestInterim  string
		language       string
		audioEnded     bool
		usageMetadata  map[string]interface{}
		// lastVoiceActivity is the latest server VAD signal; audioOffsetMs is
		// -1 when the signal carried no usable offset.
		lastVoiceActivityType string
		lastVoiceActivityMs   float64
	)

	segmentID := func() string { return fmt.Sprintf("google-segment-%d", segmentCounter) }

	// completeSegment finalizes segmentBuffer (or, absent one, the latest
	// revisable interim text) as a transcript-final part.
	completeSegment := func() bool {
		if segmentBuffer == "" {
			if latestInterim == "" {
				return true
			}
			segmentBuffer = latestInterim
		}
		latestInterim = ""
		ok := s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeFinal, ID: segmentID(), Text: segmentBuffer})
		if fullText == "" {
			fullText = segmentBuffer
		} else {
			fullText = fullText + " " + segmentBuffer
		}
		segmentBuffer = ""
		segmentCounter++
		return ok
	}

	// Trailing transcripts can arrive after the input audio ends; without a
	// terminal signal, finish after a quiet grace window. Transcript
	// activity reschedules the timer.
	schedulePendingFinish := func() {
		if finished || !audioEnded {
			return
		}
		cancelPendingFinish()
		finishTimer = time.NewTimer(cfg.finishGrace)
		finishTimerC = finishTimer.C
	}

	// Once the audio has ended, the server has transcribed all of it when
	// server VAD ended the last speech at the end of the sent audio and no
	// transcript is pending (TS isTranscriptionComplete). VAD ends speech at
	// the end of the audio when the audio ends mid-speech and, with manual
	// activity detection, always (activityEnd closes the single turn).
	// Earlier ACTIVITY_END offsets can mean the server is still processing
	// buffered audio with further segments.
	isTranscriptionComplete := func() bool {
		sentMs := float64(s.sentAudioBytes.Load()) / float64(cfg.inputAudioRate*2) * 1000
		return lastVoiceActivityType == "ACTIVITY_END" &&
			segmentBuffer == "" && latestInterim == "" &&
			lastVoiceActivityMs >= sentMs-audioEndToleranceMs
	}

	finish := func() {
		if finished {
			return
		}
		completeSegment()
		finished = true
		cancelPendingFinish()
		var providerMetadata map[string]interface{}
		if usageMetadata != nil {
			providerMetadata = map[string]interface{}{"google": map[string]interface{}{"usageMetadata": usageMetadata}}
		}
		s.Emit(provider.TranscriptionStreamPart{
			Type:             provider.TranscriptionStreamPartTypeFinish,
			FinishText:       fullText,
			Segments:         []provider.TranscriptSegment{},
			Language:         language,
			Usage:            usageMetadata,
			ProviderMetadata: providerMetadata,
		})
		cfg.audio.Cancel(nil)
	}

	// drainAudioEnded consumes an already-delivered audio-ended signal that
	// lost the select race against a clean close arriving in the same tick;
	// TS processes events in order so audioEnded is already set there.
	drainAudioEnded := func() bool {
		select {
		case <-audioEndedCh:
			audioEnded = true
			audioEndedCh = nil
			schedulePendingFinish()
		default:
		}
		return false
	}

	for {
		audioEndedSel := audioEndedCh
		if testHideAudioEnded.Load() {
			audioEndedSel = nil
		}
		select {
		case <-s.Context().Done():
			// TS onAbort: finishWithError(abortSignal.reason) -- surface the
			// cancellation cause, not the generic context.Canceled.
			fail(context.Cause(s.Context()))
			return

		case <-finishTimerC:
			finishTimerC = nil
			finish()
			return

		case <-audioEndedSel:
			audioEnded = true
			audioEndedCh = nil // consumed once; a nil channel blocks forever in future selects
			if isTranscriptionComplete() {
				finish()
				return
			}
			schedulePendingFinish()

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
					// fails the stream, regardless of whether the input audio
					// had already ended — distinct from a clean close (TS
					// onClose), which finishes successfully once a finish is
					// pending.
					fail(errors.New("Google Live transcription error")) //nolint:staticcheck // leading proper noun (provider/brand name), not a capitalization issue
				} else if drainAudioEnded() || finishTimer != nil {
					// Gate on the pending finish-grace timer, not the
					// audioEnded boolean directly: schedulePendingFinish only
					// arms finishTimer once audioEnded is true (mirrors TS
					// onClose's audioEnded check exactly, since
					// schedulePendingFinish is invoked synchronously and
					// unconditionally as soon as audioEnded transitions to
					// true — see the matching gate in
					// speech_translation_stream.go, which this mirrors for
					// consistency across the two Live API streams).
					finish()
				} else {
					// TS: (code ${code}${reason ? `, reason: ${reason}` : ''}); ws
					// reports 1006 when the connection ended without a close frame.
					detail := " (code " + strconv.Itoa(closeInfo.Code())
					if reason := closeInfo.Reason(); reason != "" {
						detail += ", reason: " + reason
					}
					fail(errors.New("Google Live transcription WebSocket closed unexpectedly before finishing" + detail + ").")) //nolint:staticcheck // TS text
				}
				return
			}
			if finished {
				continue
			}

			// TS safeParseJSON: any message that parses (prototype keys
			// rejected) is reported raw, even when a field does not fit the
			// expected shape; the known fields are read after that.
			var rawValue interface{}
			if jsonErr := securejson.Unmarshal([]byte(res.Text), &rawValue); jsonErr != nil {
				continue
			}

			if cfg.includeRawChunks {
				if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeRaw, RawValue: rawValue}) {
					return
				}
			}
			// TS reads message.setupComplete of the parsed value: a JSON null
			// message throws a TypeError, which onProcessingError reports.
			if rawValue == nil {
				fail(errors.New("Cannot read properties of null (reading 'setupComplete')")) //nolint:staticcheck // TS V8 TypeError text
				return
			}

			var message googleLiveServerMessage
			if jsonErr := jsonexact.Unmarshal([]byte(res.Text), &message); jsonErr != nil {
				continue
			}

			if len(message.SetupComplete) > 0 && string(message.SetupComplete) != "null" {
				resolveSetupComplete()
			}

			if message.UsageMetadata != nil {
				usageMetadata = message.UsageMetadata
			}

			if message.VoiceActivity != nil && message.VoiceActivity.Type != nil {
				lastVoiceActivityType = *message.VoiceActivity.Type
				lastVoiceActivityMs = 0
				if seconds, ok := liveOffsetSeconds(message.VoiceActivity.AudioOffset); ok {
					lastVoiceActivityMs = seconds * 1000
				}
			}

			if message.Error != nil {
				msg := "Google Live API error"
				if message.Error.Message != nil {
					msg = *message.Error.Message
				}
				fail(errors.New(msg))
				return
			}

			serverContent := message.ServerContent

			if serverContent != nil && serverContent.InterimInputTranscription != nil && serverContent.InterimInputTranscription.Text != "" {
				schedulePendingFinish()
				latestInterim = serverContent.InterimInputTranscription.Text
				if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypePartial, ID: segmentID(), Text: latestInterim}) {
					return
				}
			}

			transcription := message.InputTranscription
			if serverContent != nil && serverContent.InputTranscription != nil {
				transcription = serverContent.InputTranscription
			}
			if transcription != nil {
				if transcription.LanguageCode != nil {
					language = *transcription.LanguageCode
				}
				if transcription.Text != "" {
					schedulePendingFinish()
					latestInterim = ""
					segmentBuffer += transcription.Text
					if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeDelta, ID: segmentID(), Delta: transcription.Text}) {
						return
					}
				}
				if transcription.Finished {
					if !completeSegment() {
						return
					}
				}
			}

			// gemini-3.5-transcribe-live ends each segment with
			// generationComplete and never sends turnComplete.
			if serverContent != nil && (serverContent.GenerationComplete || serverContent.TurnComplete) {
				if !completeSegment() {
					return
				}
			}

			// interactionStatus idle (REQUIRES_ACTION in the EAP builds) is
			// the definitive all-processing-complete signal: finish as soon
			// as the input audio has ended.
			if audioEnded {
				var status *string
				turnComplete := false
				if serverContent != nil {
					status = serverContent.InteractionStatus
					turnComplete = serverContent.TurnComplete
				}
				if (status != nil && (*status == "IDLE" || *status == "REQUIRES_ACTION")) || (turnComplete && status == nil) || isTranscriptionComplete() {
					finish()
					return
				}
			}
		}
	}
}

func (s *googleLiveTranscriptionStream) dial(wsURL string, headers map[string]string, closeInfo *wsutil.CloseInfo) (*websocket.Conn, error) {
	return wsutil.Dial(s.Context(), wsURL, wsutil.DialOptions{Headers: headers, WrapConn: liveWrapConn(closeInfo.Wrap)})
}

func (s *googleLiveTranscriptionStream) send(conn *websocket.Conn, message []byte) error {
	return wsutil.Send(s.Context(), conn, string(message))
}

var (
	_ provider.TranscriptionStreamer = (*TranscriptionModel)(nil)
	_ provider.TranscriptionStream   = (*googleLiveTranscriptionStream)(nil)
)

// failOnAbort is TS connectToWebSocket onAbort(abortSignal.reason): when the
// caller's context is cancelled the stream fails with its cancel cause, also
// when run() returns from an emit the cancellation unblocked. An error set
// earlier wins (SetErr keeps the first).
func failOnAbort(setErr func(error), ctx context.Context) {
	if ctx != nil && ctx.Err() != nil {
		setErr(context.Cause(ctx))
	}
}

// googleLiveSocketOpenError is TS onSocketError for a WebSocket that fails to open (a refused
// handshake, an unreachable host): the provider's socket error text, with the
// dial error kept reachable through Unwrap. An abort while the handshake is
// pending is the abort reason instead (TS onAbort).
type googleLiveSocketOpenError struct {
	msg   string
	cause error
}

func (e *googleLiveSocketOpenError) Error() string { return e.msg }
func (e *googleLiveSocketOpenError) Unwrap() error { return e.cause }

// googleLiveDialError is the error of a failed dial: the cancel cause when the stream's
// context is done (TS onAbort(abortSignal.reason)), else the socket error.
func googleLiveDialError(ctx context.Context, msg string, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return &googleLiveSocketOpenError{msg: msg, cause: err}
}

// googleLiveAudioCancelOnce cancels the caller's audio input once: the first reason wins and a
// later Cancel is a no-op, so a deferred Cancel(nil) on every terminal path
// (TS cleanup / cancel()) cannot replace a failure's reason.
type googleLiveAudioCancelOnce struct {
	provider.AudioStream
	once sync.Once
}

func (a *googleLiveAudioCancelOnce) Cancel(reason error) {
	a.once.Do(func() { a.AudioStream.Cancel(reason) })
}

// liveOffsetSeconds is TS parseOffsetSeconds for a Live API voiceActivity
// audioOffset: a duration string such as "2s" or "0.280s" (Number.parseFloat),
// or a JSON number. Anything else, or a non-finite value, gives no offset.
func liveOffsetSeconds(offset interface{}) (float64, bool) {
	switch v := offset.(type) {
	case string:
		return parseOffsetSeconds(v)
	case float64:
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return 0, false
		}
		return v, true
	}
	// TS Number.parseFloat(String(offset)): arrays read as their joined text.
	if text, ok := gemini.JSOffsetString(offset); ok {
		return parseOffsetSeconds(text)
	}
	return 0, false
}
