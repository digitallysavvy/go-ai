package googlevertex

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
	"sync"
	"sync/atomic"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gemini"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"github.com/digitallysavvy/go-ai/pkg/version"
	"golang.org/x/net/websocket"
)

// liveGeminiTranscriptionWebSocketPath is the Vertex Live API bidi service
// path for streaming transcription, mirroring TS's liveWebSocketPath in
// gemini-transcription/google-vertex-gemini-transcription-model.ts (distinct
// from the Developer API's google.ai.generativelanguage...BidiGenerateContent
// path used by pkg/providers/google/transcription_stream.go).
const liveGeminiTranscriptionWebSocketPath = "google.cloud.aiplatform.v1.LlmBidiService/BidiGenerateContent"

// defaultGeminiFinishGraceDuration is the quiet window after the input audio
// ends during which trailing transcripts are still accepted before the
// stream finishes with no terminal signal from the server (TS
// defaultFinishGraceMs).
const defaultGeminiFinishGraceDuration = 3 * time.Second

// audioEndToleranceMs: speech that server VAD ended within this distance of
// the end of the sent audio counts as ending at the end of the audio (TS
// audioEndToleranceMs).
const audioEndToleranceMs = 250

// geminiLiveWebSocketURL builds the wss:// Vertex Live API URL for streaming
// transcription, mirroring TS's `wss://${vertexHost(location)}/ws/${liveWebSocketPath}`.
// Like TS, the host comes from the location only: an explicit baseURL does
// not move the Live WebSocket, so the OAuth bearer token is never sent to a
// baseURL proxy host over the socket.
//
// p.liveWebSocketOrigin (unexported, tests only) or the internal
// testseam.VertexLiveOrigin hook (the pkg/providers conformance matrix, which
// cannot reach the unexported field) replaces the
// "wss://{vertexHost}" origin; TS instead injects a mock WebSocket
// constructor via config.webSocket, a DI point Go's wsutil.Dial has no
// equivalent for.
//
// TS new URL(`wss://${vertexHost(location)}/ws/${liveWebSocketPath}`): the
// WHATWG serialization (host lower-cased), and the TypeError "Invalid URL"
// for a location that does not make a valid host.
func geminiLiveWebSocketURL(p *Provider, location string) (string, error) {
	origin := p.liveWebSocketOrigin
	if origin == "" {
		origin = testseam.VertexLiveOrigin(p.config.BaseURL)
	}
	if origin == "" {
		origin = "wss://" + vertexHost(location)
	}
	href, err := urlnorm.Href(fmt.Sprintf("%s/ws/%s", origin, liveGeminiTranscriptionWebSocketPath))
	if err != nil {
		return "", err
	}
	if err := providerutils.RequireRealtimeBaseURL(href); err != nil {
		return "", err
	}
	return href, nil
}

// vertexModelResourcePath builds the fully-qualified Vertex model resource
// name used by the Live API setup message, mirroring TS:
// `projects/${project}/locations/${location}/publishers/google/models/${modelId}`
// (distinct from the relative "models/{id}" path
// pkg/providers/gemini.GetModelPath returns for the unary generateContent
// request).
func vertexModelResourcePath(project, location, modelID string) string {
	return fmt.Sprintf("projects/%s/locations/%s/publishers/google/models/%s", project, location, modelID)
}

// validateLiveInputAudioFormat mirrors TS validateLiveInputAudioFormat: the
// Vertex Live transcription API only accepts 16kHz 16-bit PCM input audio.
func validateLiveInputAudioFormat(format provider.AudioFormat) error {
	if format.Type != "audio/pcm" || (format.Rate != nil && *format.Rate != 16000) {
		return providererrors.NewArgumentError("inputAudioFormat", "The Gemini Live transcription API only supports 16kHz 16-bit PCM input audio.", nil)
	}
	return nil
}

// DoStream streams a transcript for live audio over the Vertex Live API
// WebSocket ("gemini-3.5-transcribe-live" and other "-live" model variants).
// Mirrors TS GoogleVertexGeminiTranscriptionModel#doStream.
func (m *GeminiTranscriptionModel) DoStream(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionStreamOptions{}
	}

	if !isLiveGeminiTranscriptionModelID(m.modelID) {
		return nil, providererrors.NewArgumentError("modelId", fmt.Sprintf(
			"Model '%s' does not support streaming transcription. Use a live model such as '%s'.",
			m.modelID, ModelGemini35TranscribeLive,
		), nil)
	}

	// A cyclic option member fails the call before the socket is dialed.
	for _, key := range []string{"googleVertex", "vertex", "google"} {
		if err := providerutils.CheckOptionCycle(key, opts.ProviderOptions[key]); err != nil {
			return nil, err
		}
	}
	transcriptionOpts, err := parseVertexGeminiTranscriptionOptionsChecked(opts.ProviderOptions)
	if err != nil {
		return nil, err
	}
	if err := validateLiveInputAudioFormat(opts.InputAudioFormat); err != nil {
		return nil, err
	}
	// The location becomes the WebSocket host and the bearer token rides the
	// handshake, so validate it here too (TS validates it when the model is
	// created; the exported constructor can bypass that).
	location, err := m.provider.loadLocation()
	if err != nil {
		return nil, err
	}
	project, err := m.provider.loadProject()
	if err != nil {
		return nil, err
	}
	audioConfig := buildVertexAudioTranscriptionConfig(transcriptionOpts)
	if audioConfig == nil {
		audioConfig = map[string]interface{}{}
	}

	// The Vertex Live API authenticates with the same OAuth Bearer header
	// the HTTP surface uses (unlike the Developer API, which rides
	// x-goog-api-key on the query string) -- resolved once up front since
	// the handshake needs it synchronously, mirroring TS's
	// config.headers()/webSocketHeaders resolution before connectToWebSocket.
	token, err := m.provider.vertexAuthToken(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve Vertex auth token for streaming transcription: %w", err)
	}
	// TS google-vertex-gemini-transcription-model.ts reuses
	// this.config.headers() -- the same tagged getHeaders() closure used for
	// REST calls ({Authorization, ...options.headers} through
	// withUserAgentSuffix) -- so the WS handshake carries the
	// `ai-sdk-google-vertex/VERSION` tag too, then combineHeaders adds the
	// call headers. A later header replaces an earlier one whatever its
	// case (the ws handshake sets them case-insensitively, last one wins).
	wsHeaders := version.WithUserAgentSuffix(
		internalhttp.MergeHeaders(map[string]string{"Authorization": "Bearer " + token}, m.provider.config.Headers),
		version.ProviderUserAgent("google-vertex"),
	)
	wsHeaders = internalhttp.MergeHeaders(wsHeaders, opts.Headers)

	// NOTE: Google's GA announcement shows the setup with
	// `generationConfig: { responseModalities: ['TEXT'] }`, but sending it
	// suppresses the final `inputTranscription` segments on the current
	// endpoint (only interim partials arrive). Omit generationConfig -- the
	// empirically working shape -- until the endpoint honors the documented
	// form (mirrors the TS comment in
	// gemini-transcription/google-vertex-gemini-transcription-model.ts).
	setup := map[string]interface{}{
		"model":                   vertexModelResourcePath(project, location, m.modelID),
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
		finishGrace = defaultGeminiFinishGraceDuration
	}

	wsURL, err := geminiLiveWebSocketURL(m.provider, location)
	if err != nil {
		return nil, err
	}

	abortCtx := opts.AbortSignal
	if abortCtx == nil {
		abortCtx = ctx
	}

	stream := newGeminiLiveTranscriptionStream(abortCtx, geminiLiveTranscriptionStreamConfig{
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

type geminiLiveTranscriptionStreamConfig struct {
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

// geminiLiveTranscriptionStream implements provider.TranscriptionStream over
// the Vertex Live API WebSocket, mirroring TS
// createVertexLiveTranscriptionStream. Structurally identical to
// pkg/providers/google's googleLiveTranscriptionStream (same Live API
// message contract) other than auth, host, and setup.model shape, so both
// embed the shared wsutil.Session core for the Next/Err/Close/emit/setErr
// plumbing and the shared wsutil.PumpAudioAfterReady loop for pumpAudio;
// only the differing auth/host/setup construction and the message handling
// in run() stay provider-local.
type geminiLiveTranscriptionStream struct {
	*wsutil.Session[provider.TranscriptionStreamPart]
	// abortCtx is the caller's context (TS abortSignal).
	abortCtx context.Context
	// sentAudioBytes counts the audio bytes sent to the server (written by
	// the audio pump, read by the message loop).
	sentAudioBytes atomic.Int64
}

func newGeminiLiveTranscriptionStream(parentCtx context.Context, cfg geminiLiveTranscriptionStreamConfig) *geminiLiveTranscriptionStream {
	s := &geminiLiveTranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](parentCtx)}
	s.abortCtx = parentCtx
	s.Go("run", func() { s.run(cfg) })
	return s
}

// pumpAudio waits for the server's setupComplete acknowledgement (the Live
// API contract requires this before sending realtime input), then forwards
// audio chunks as realtimeInput.audio messages, committing
// realtimeInput.audioStreamEnd at EOF and signalling audioEnded, via the
// shared wsutil.PumpAudioAfterReady loop.
func (s *geminiLiveTranscriptionStream) pumpAudio(conn *websocket.Conn, audio provider.AudioStream, setupComplete <-chan struct{}, rate int, manual bool, audioEnded chan<- struct{}, errCh chan<- error) {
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

// geminiLiveServerMessage is the subset of Vertex Live API server messages
// relevant to streaming transcription, mirroring TS GoogleLiveServerMessage.
type geminiLiveServerMessage struct {
	SetupComplete json.RawMessage `json:"setupComplete,omitempty"`
	ServerContent *struct {
		InputTranscription        *geminiLiveTranscription `json:"inputTranscription,omitempty"`
		InterimInputTranscription *geminiLiveTranscription `json:"interimInputTranscription,omitempty"`
		TurnComplete              bool                     `json:"turnComplete,omitempty"`
		GenerationComplete        bool                     `json:"generationComplete,omitempty"`
		// InteractionStatus is a pointer: TS `interactionStatus == null` is
		// false for a present "".
		InteractionStatus *string `json:"interactionStatus,omitempty"`
	} `json:"serverContent,omitempty"`
	InputTranscription *geminiLiveTranscription `json:"inputTranscription,omitempty"`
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

type geminiLiveTranscription struct {
	Text         string  `json:"text,omitempty"`
	Finished     bool    `json:"finished,omitempty"`
	LanguageCode *string `json:"languageCode,omitempty"`
	SpeakerLabel string  `json:"speakerLabel,omitempty"`
}

func (s *geminiLiveTranscriptionStream) run(cfg geminiLiveTranscriptionStreamConfig) {
	defer failOnAbort(s.SetErr, s.abortCtx)
	// TS cleanup() cancels the caller's audio on every terminal path, also a
	// consumer cancel or an abort that unblocks a pending emit.
	if cfg.audio != nil {
		cfg.audio = &vertexLiveAudioCancelOnce{AudioStream: cfg.audio}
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
		// TS appends a native-WebSocket hint, which Go leaves out (S3).
		fail(vertexLiveDialError(s.Context(), "Vertex Live transcription error.", err))
		return
	}
	s.SetConn(conn)
	defer func() { _ = wsutil.CloseConn(conn) }()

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

	var (
		finished       bool
		segmentCounter int
		segmentBuffer  string
		fullText       string
		latestInterim  string
		language       string
		audioEnded     bool
		usageMetadata  map[string]interface{}
		// lastVoiceActivityType is the latest server VAD signal; its audio
		// offset is lastVoiceActivityMs (0 when it carried no usable offset).
		lastVoiceActivityType string
		lastVoiceActivityMs   float64
	)

	segmentID := func() string { return fmt.Sprintf("google-segment-%d", segmentCounter) }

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

	// drainAudioEnded consumes an audio-ended signal that lost the select
	// race against a clean close in the same tick (TS orders them).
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
			// TS onAbort: finishWithError(abortSignal.reason).
			fail(context.Cause(s.Context()))
			return

		case <-finishTimerC:
			finishTimerC = nil
			finish()
			return

		case <-audioEndedSel:
			audioEnded = true
			audioEndedCh = nil
			if isTranscriptionComplete() {
				finish()
				return
			}
			schedulePendingFinish()

		case audioErr := <-audioErrCh:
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
					fail(errors.New("Vertex Live transcription error.")) //nolint:staticcheck // leading proper noun (provider/brand name), not a capitalization issue
				} else if drainAudioEnded() || audioEnded {
					finish()
				} else {
					// TS: (code ${code}${reason ? `, reason: ${reason}` : ''}); ws
					// reports 1006 when the connection ended without a close frame.
					detail := " (code " + strconv.Itoa(closeInfo.Code())
					if reason := closeInfo.Reason(); reason != "" {
						detail += ", reason: " + reason
					}
					fail(errors.New("Vertex Live transcription WebSocket closed unexpectedly before finishing" + detail + ").")) //nolint:staticcheck // TS text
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

			var message geminiLiveServerMessage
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
				msg := "Vertex Live API error"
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
				// TS `languageCode != null`: an empty string overwrites too.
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

func (s *geminiLiveTranscriptionStream) dial(wsURL string, headers map[string]string, closeInfo *wsutil.CloseInfo) (*websocket.Conn, error) {
	return wsutil.Dial(s.Context(), wsURL, wsutil.DialOptions{Headers: headers, WrapConn: liveWrapConn(closeInfo.Wrap)})
}

func (s *geminiLiveTranscriptionStream) send(conn *websocket.Conn, message []byte) error {
	return wsutil.Send(s.Context(), conn, string(message))
}

var (
	_ provider.TranscriptionStreamer = (*GeminiTranscriptionModel)(nil)
	_ provider.TranscriptionStream   = (*geminiLiveTranscriptionStream)(nil)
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

// vertexLiveSocketOpenError is TS onSocketError for a WebSocket that fails to open (a refused
// handshake, an unreachable host): the provider's socket error text, with the
// dial error kept reachable through Unwrap. An abort while the handshake is
// pending is the abort reason instead (TS onAbort).
type vertexLiveSocketOpenError struct {
	msg   string
	cause error
}

func (e *vertexLiveSocketOpenError) Error() string { return e.msg }
func (e *vertexLiveSocketOpenError) Unwrap() error { return e.cause }

// vertexLiveDialError is the error of a failed dial: the cancel cause when the stream's
// context is done (TS onAbort(abortSignal.reason)), else the socket error.
func vertexLiveDialError(ctx context.Context, msg string, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return &vertexLiveSocketOpenError{msg: msg, cause: err}
}

// vertexLiveAudioCancelOnce cancels the caller's audio input once: the first reason wins and a
// later Cancel is a no-op, so a deferred Cancel(nil) on every terminal path
// (TS cleanup / cancel()) cannot replace a failure's reason.
type vertexLiveAudioCancelOnce struct {
	provider.AudioStream
	once sync.Once
}

func (a *vertexLiveAudioCancelOnce) Cancel(reason error) {
	a.once.Do(func() { a.AudioStream.Cancel(reason) })
}

// liveOffsetSeconds is TS parseOffsetSeconds for a Live API voiceActivity
// audioOffset: a duration string such as "2s" or "0.280s" (Number.parseFloat),
// or a JSON number. Anything else, or a non-finite value, gives no offset.
func liveOffsetSeconds(offset interface{}) (float64, bool) {
	switch v := offset.(type) {
	case string:
		return parseGoogleDuration(v)
	case float64:
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return 0, false
		}
		return v, true
	}
	// TS Number.parseFloat(String(offset)): arrays read as their joined text.
	if text, ok := gemini.JSOffsetString(offset); ok {
		return parseGoogleDuration(text)
	}
	return 0, false
}
