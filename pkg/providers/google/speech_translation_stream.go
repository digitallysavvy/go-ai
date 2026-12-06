package google

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/wsguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"strconv"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"golang.org/x/net/websocket"
)

// googleLiveSpeechTranslationStreamConfig bundles the inputs to
// newGoogleLiveSpeechTranslationStream.
type googleLiveSpeechTranslationStreamConfig struct {
	url              string
	headers          map[string]string
	setup            map[string]interface{}
	inputAudioRate   int
	finishGrace      time.Duration
	warnings         []types.Warning
	audio            provider.AudioStream
	includeRawChunks bool
}

// googleLiveSpeechTranslationStream implements provider.SpeechTranslationStream
// over the Gemini Live API WebSocket, mirroring TS
// createGoogleLiveSpeechTranslationStream. The Next/Err/Close/emit/setErr
// plumbing is the shared wsutil.Session core; only the protocol-specific
// run()/pumpAudio()/dial()/send() below are local to Google.
type googleLiveSpeechTranslationStream struct {
	*wsutil.Session[provider.SpeechTranslationStreamPart]
	// abortCtx is the caller's context (TS abortSignal).
	abortCtx context.Context
}

func newGoogleLiveSpeechTranslationStream(parentCtx context.Context, cfg googleLiveSpeechTranslationStreamConfig) *googleLiveSpeechTranslationStream {
	s := &googleLiveSpeechTranslationStream{Session: wsutil.NewSession[provider.SpeechTranslationStreamPart](parentCtx)}
	s.abortCtx = parentCtx
	s.Go("run", func() { s.run(cfg) })
	return s
}

// pumpAudio waits for the server's setupComplete acknowledgement (the Live
// API contract requires this before sending realtime input), then forwards
// audio chunks as realtimeInput.audio messages, committing
// realtimeInput.audioStreamEnd at EOF and signalling audioEnded. Mirrors TS
// sendAudio, via the shared wsutil.PumpAudioAfterReady loop.
func (s *googleLiveSpeechTranslationStream) pumpAudio(conn *websocket.Conn, audio provider.AudioStream, setupComplete <-chan struct{}, rate int, audioEnded chan<- struct{}, errCh chan<- error) {
	wsutil.PumpAudioAfterReady(s.Context(), setupComplete, audio,
		func(chunk []byte) error {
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
			if sendErr := s.send(conn, []byte(`{"realtimeInput":{"audioStreamEnd":true}}`)); sendErr != nil {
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

// googleLiveSpeechTranslationServerMessage is the subset of Google Live API
// server messages relevant to streaming speech translation, mirroring TS
// GoogleLiveServerMessage in google-speech-translation-model.ts.
type googleLiveSpeechTranslationServerMessage struct {
	SetupComplete json.RawMessage `json:"setupComplete,omitempty"`
	ServerContent *struct {
		ModelTurn *struct {
			Parts []struct {
				InlineData *struct {
					Data string `json:"data,omitempty"`
				} `json:"inlineData,omitempty"`
			} `json:"parts,omitempty"`
		} `json:"modelTurn,omitempty"`
		OutputTranscription *googleLiveTranscription     `json:"outputTranscription,omitempty"`
		InputTranscription  *googleLiveTranslationSource `json:"inputTranscription,omitempty"`
		TurnComplete        bool                         `json:"turnComplete,omitempty"`
	} `json:"serverContent,omitempty"`
	InputTranscription *googleLiveTranslationSource        `json:"inputTranscription,omitempty"`
	UsageMetadata      *googleLiveTranslationUsageMetadata `json:"usageMetadata,omitempty"`
	Error              *struct {
		// Message is a pointer: TS `message.error.message ?? default`
		// keeps an empty message.
		Message *string `json:"message,omitempty"`
	} `json:"error,omitempty"`
}

// googleLiveTranslationSource is an inputTranscription; Text is a pointer
// because TS reads `serverContent?.inputTranscription?.text ??
// message.inputTranscription?.text`, so only an absent text falls back.
type googleLiveTranslationSource struct {
	Text *string `json:"text,omitempty"`
}

type googleLiveTranslationTokenDetail struct {
	Modality   string `json:"modality,omitempty"`
	TokenCount *int   `json:"tokenCount,omitempty"`
}

type googleLiveTranslationUsageMetadata struct {
	PromptTokensDetails   []googleLiveTranslationTokenDetail `json:"promptTokensDetails,omitempty"`
	ResponseTokensDetails []googleLiveTranslationTokenDetail `json:"responseTokensDetails,omitempty"`
}

// accumulateGoogleLiveTranslationUsage folds a usageMetadata delta into
// usage, mirroring TS accumulateGoogleLiveUsage: Live Translation emits
// periodic usage deltas, and only the billable AUDIO modality (input and
// output) is aggregated — the TEXT prompt detail is internal translation
// context, not part of the public audio-only input.
func accumulateGoogleLiveTranslationUsage(usage *provider.SpeechTranslationUsage, meta *googleLiveTranslationUsageMetadata) *provider.SpeechTranslationUsage {
	if meta == nil {
		return usage
	}
	var inputAudioTokens, outputAudioTokens *int
	if usage != nil {
		inputAudioTokens = usage.InputAudioTokens
		outputAudioTokens = usage.OutputAudioTokens
	}
	for _, d := range meta.PromptTokensDetails {
		if d.Modality == "AUDIO" && d.TokenCount != nil {
			v := intOrZero(inputAudioTokens) + *d.TokenCount
			inputAudioTokens = &v
		}
	}
	for _, d := range meta.ResponseTokensDetails {
		if d.Modality == "AUDIO" && d.TokenCount != nil {
			v := intOrZero(outputAudioTokens) + *d.TokenCount
			outputAudioTokens = &v
		}
	}
	if inputAudioTokens == nil && outputAudioTokens == nil {
		return usage
	}
	out := &provider.SpeechTranslationUsage{}
	if usage != nil {
		*out = *usage
	}
	out.InputAudioTokens = inputAudioTokens
	out.OutputAudioTokens = outputAudioTokens
	return out
}

func intOrZero(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

// pcm16SilenceDurationMs decodes base64Audio as little-endian PCM16 samples
// and, when every sample's absolute amplitude is at or below
// pcm16SilenceAmplitudeThreshold, returns the chunk's duration in
// milliseconds at googleLiveOutputAudioRate. Mirrors TS
// getPcm16SilenceDurationMs.
func pcm16SilenceDurationMs(base64Audio string) (float64, bool) {
	raw, err := fileutil.ConvertBase64ToBytes(base64Audio)
	if err != nil {
		return 0, false
	}
	if len(raw) < 2 {
		return 0, false
	}
	sampleCount := len(raw) / 2
	for i := 0; i < sampleCount; i++ {
		sample := int16(binary.LittleEndian.Uint16(raw[i*2 : i*2+2]))
		if absPCM16(sample) > pcm16SilenceAmplitudeThreshold {
			return 0, false
		}
	}
	return float64(sampleCount) / float64(googleLiveOutputAudioRate) * 1000, true
}

// absPCM16 is Math.abs of a sample, widened so -32768 is 32768 (negating it
// as an int16 overflows back to -32768, which read as silence).
func absPCM16(v int16) int {
	if v < 0 {
		return -int(v)
	}
	return int(v)
}

// run drives the Live API WebSocket session: dial, send the setup message,
// pump audio, and translate server messages into
// provider.SpeechTranslationStreamPart values, mirroring TS
// createGoogleLiveSpeechTranslationStream's ReadableStream `start`.
func (s *googleLiveSpeechTranslationStream) run(cfg googleLiveSpeechTranslationStreamConfig) {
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
	// TS JSON.stringify({ setup }) in buildGoogleLiveSpeechTranslationSetup
	// key order.
	payloadStr, payloadErr := providerutils.StringifyOrderedErr(map[string]interface{}{"setup": cfg.setup}, map[string][]string{
		"setup":                  {"model", "generationConfig", "inputAudioTranscription", "outputAudioTranscription"},
		"setup.generationConfig": {"responseModalities", "translationConfig"},
		"setup.generationConfig.translationConfig": {"targetLanguageCode", "echoTargetLanguage"},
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
		fail(googleLiveDialError(s.Context(), "Google Live translation error", err))
		return
	}
	s.SetConn(conn)
	defer func() { _ = wsutil.CloseConn(conn) }()

	// Setup is sent (and stream-start emitted) before waiting on a consumer
	// to start reading, mirroring TS onOpen where controller.enqueue does not
	// block on a reader before the socket send that follows it.
	streamStart := provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeStreamStart, Warnings: cfg.warnings}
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
	s.Go("pumpAudio", func() { s.pumpAudio(conn, cfg.audio, setupCompleteCh, cfg.inputAudioRate, audioEndedCh, audioErrCh) })

	if !s.Emit(streamStart) {
		return
	}

	msgCh := make(chan wsutil.Message)
	s.Go("ReceiveLoop", func() { wsutil.ReceiveLoop(s.Context(), conn, msgCh) })

	// Google Live messages carry no response/item IDs; a turn counter
	// generates consistent synthetic IDs (like the realtime event mapper).
	// Transcription fragments arrive incrementally and are accumulated per
	// turn; `turnComplete` finalizes the current turn.
	var (
		finished              bool
		turnCounter           int
		sourceText            string
		sourceTurnBuffer      string
		translationText       string
		translationTurnBuffer string
		audioEnded            bool
		usage                 *provider.SpeechTranslationUsage

		// Live Translation is a continuous pipeline rather than a turn-based
		// model. After audioStreamEnd it keeps sending PCM silence
		// indefinitely and does not emit turnComplete. Drain translated
		// speech, then finish after enough trailing silence. Keep
		// turnComplete handling as a fallback for compatible server
		// implementations and test doubles.
		openTurn          bool
		sawTurnComplete   bool
		trailingSilenceMs float64
	)

	itemID := func() string { return fmt.Sprintf("google-item-%d", turnCounter) }

	onTurnActivity := func() {
		openTurn = true
		trailingSilenceMs = 0
		cancelPendingFinish()
	}

	completeTurn := func() bool {
		ok := true
		if sourceTurnBuffer != "" {
			if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeSourceTranscriptFinal, ID: itemID(), Text: sourceTurnBuffer}) {
				ok = false
			}
			sourceText += sourceTurnBuffer
			sourceTurnBuffer = ""
		}
		if translationTurnBuffer != "" {
			if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeOutputTextFinal, ID: itemID(), Text: translationTurnBuffer}) {
				ok = false
			}
			translationText += translationTurnBuffer
			translationTurnBuffer = ""
		}
		turnCounter++
		return ok
	}

	schedulePendingFinish := func() {
		if finished || finishTimer != nil {
			return
		}
		finishTimer = time.NewTimer(cfg.finishGrace)
		finishTimerC = finishTimer.C
	}

	finish := func() {
		if finished {
			return
		}
		if sourceTurnBuffer != "" || translationTurnBuffer != "" {
			completeTurn()
		}
		finished = true
		cancelPendingFinish()
		s.Emit(provider.SpeechTranslationStreamPart{
			Type:       provider.SpeechTranslationStreamPartTypeFinish,
			SourceText: sourceText,
			OutputText: translationText,
			Usage:      usage,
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
			if sawTurnComplete && !openTurn {
				schedulePendingFinish()
			}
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
			fail(context.Cause(s.Context()))
			return

		case <-finishTimerC:
			finishTimerC = nil
			finish()
			return

		case <-audioEndedSel:
			audioEnded = true
			audioEndedCh = nil // consumed once; a nil channel blocks forever in future selects
			if sawTurnComplete && !openTurn {
				schedulePendingFinish()
			}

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
					// An abnormal disconnection (TS onSocketError) always
					// fails the stream.
					fail(errors.New("Google Live translation error")) //nolint:staticcheck // leading proper noun (provider/brand name), not a capitalization issue
				} else if drainAudioEnded() || finishTimer != nil {
					// A close while a finish is pending confirms that no
					// further turn activity follows (TS onClose's
					// `finishTimer != null` branch).
					finish()
				} else {
					// TS: (code ${code}${reason ? `, reason: ${reason}` : ''}); ws
					// reports 1006 when the connection ended without a close frame.
					detail := " (code " + strconv.Itoa(closeInfo.Code())
					if reason := closeInfo.Reason(); reason != "" {
						detail += ", reason: " + reason
					}
					fail(errors.New("Google Live translation WebSocket closed unexpectedly before finishing" + detail + ").")) //nolint:staticcheck // TS text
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
				if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeRaw, RawValue: rawValue}) {
					return
				}
			}
			// TS reads message.setupComplete of the parsed value: a JSON null
			// message throws a TypeError, which onProcessingError reports.
			if rawValue == nil {
				fail(errors.New("Cannot read properties of null (reading 'setupComplete')")) //nolint:staticcheck // TS V8 TypeError text
				return
			}

			var message googleLiveSpeechTranslationServerMessage
			if jsonErr := jsonexact.Unmarshal([]byte(res.Text), &message); jsonErr != nil {
				continue
			}

			if len(message.SetupComplete) > 0 && string(message.SetupComplete) != "null" {
				resolveSetupComplete()
			}

			if message.UsageMetadata != nil {
				usage = accumulateGoogleLiveTranslationUsage(usage, message.UsageMetadata)
			}

			if message.Error != nil {
				msg := "Google Live API error"
				if message.Error.Message != nil {
					msg = *message.Error.Message
				}
				fail(errors.New(msg))
				return
			}

			inputText := ""
			if message.ServerContent != nil && message.ServerContent.InputTranscription != nil && message.ServerContent.InputTranscription.Text != nil {
				inputText = *message.ServerContent.InputTranscription.Text
			} else if message.InputTranscription != nil && message.InputTranscription.Text != nil {
				inputText = *message.InputTranscription.Text
			}
			if inputText != "" {
				onTurnActivity()
				sourceTurnBuffer += inputText
				if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeSourceTranscriptDelta, ID: itemID(), Delta: inputText}) {
					return
				}
			}

			serverContent := message.ServerContent
			if serverContent == nil {
				continue
			}

			if serverContent.ModelTurn != nil {
				stop := false
				for _, part := range serverContent.ModelTurn.Parts {
					if part.InlineData == nil || part.InlineData.Data == "" {
						continue
					}
					audioBytes, decodeErr := fileutil.ConvertBase64ToBytes(part.InlineData.Data)
					if decodeErr != nil {
						// TS enqueues the string as is and, as
						// getPcm16SilenceDurationMs returns undefined for
						// it, counts it as turn activity. Go audio parts
						// carry bytes, so the part is dropped, but the
						// activity is kept.
						onTurnActivity()
						continue
					}
					if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeAudio, ID: itemID(), AudioData: audioBytes}) {
						stop = true
						break
					}

					silenceMs, isSilence := pcm16SilenceDurationMs(part.InlineData.Data)
					if audioEnded && isSilence {
						trailingSilenceMs += silenceMs
						if trailingSilenceMs >= float64(cfg.finishGrace.Milliseconds()) {
							finish()
							return
						}
					} else {
						onTurnActivity()
					}
				}
				if stop {
					return
				}
			}

			if serverContent.OutputTranscription != nil && serverContent.OutputTranscription.Text != "" {
				onTurnActivity()
				translationTurnBuffer += serverContent.OutputTranscription.Text
				if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeOutputTextDelta, ID: itemID(), Delta: serverContent.OutputTranscription.Text}) {
					return
				}
			}

			if serverContent.TurnComplete {
				if !completeTurn() {
					return
				}
				openTurn = false
				sawTurnComplete = true
				if audioEnded {
					schedulePendingFinish()
				}
			}
		}
	}
}

func (s *googleLiveSpeechTranslationStream) dial(wsURL string, headers map[string]string, closeInfo *wsutil.CloseInfo) (*websocket.Conn, error) {
	return wsutil.Dial(s.Context(), wsURL, wsutil.DialOptions{Headers: headers, WrapConn: liveWrapConn(closeInfo.Wrap)})
}

func (s *googleLiveSpeechTranslationStream) send(conn *websocket.Conn, message []byte) error {
	return wsutil.Send(s.Context(), conn, string(message))
}

var (
	_ provider.SpeechTranslationModel  = (*SpeechTranslationModel)(nil)
	_ provider.SpeechTranslationStream = (*googleLiveSpeechTranslationStream)(nil)
)
