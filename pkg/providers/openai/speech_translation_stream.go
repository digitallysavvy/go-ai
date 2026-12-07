package openai

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/internal/wsguard"
	"net"
	"strconv"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"golang.org/x/net/websocket"
)

// openAIRealtimeSpeechTranslationStreamConfig bundles the inputs to
// newOpenAIRealtimeSpeechTranslationStream.
type openAIRealtimeSpeechTranslationStreamConfig struct {
	url              string
	headers          map[string]string
	sessionUpdate    map[string]interface{}
	warnings         []types.Warning
	audio            provider.AudioStream
	includeRawChunks bool
}

// openAIRealtimeSpeechTranslationStream implements
// provider.SpeechTranslationStream over the OpenAI realtime translations
// WebSocket, mirroring TS createOpenAIRealtimeSpeechTranslationStream. The
// Next/Err/Close/emit/setErr plumbing is the shared wsutil.Session core;
// only the protocol-specific run()/pumpAudio()/dial()/send() below are
// local to OpenAI.
type openAIRealtimeSpeechTranslationStream struct {
	*wsutil.Session[provider.SpeechTranslationStreamPart]
}

func newOpenAIRealtimeSpeechTranslationStream(parentCtx context.Context, cfg openAIRealtimeSpeechTranslationStreamConfig) *openAIRealtimeSpeechTranslationStream {
	s := &openAIRealtimeSpeechTranslationStream{Session: wsutil.NewSession[provider.SpeechTranslationStreamPart](parentCtx)}
	s.Go("run", func() { s.run(cfg) })
	return s
}

func (s *openAIRealtimeSpeechTranslationStream) run(cfg openAIRealtimeSpeechTranslationStreamConfig) {
	// TS cleanup() cancels the caller's audio on every way out, a finished
	// stream and a consumer that went away included (Cancel is idempotent:
	// an earlier reason wins).
	// Run by the guard's done (AtEnd), after the fault is recorded, not in a
	// defer: Cancel is the caller's code.
	s.AtEnd(func(error) { wsguard.CancelAudio(cfg.audio) })
	// The session context is cancelled by the guard's done as soon as run()
	// returns for any reason (and after the fault is recorded), not by a defer.

	closeInfo := &wsutil.CloseInfo{}
	conn, err := s.dial(cfg.url, cfg.headers, closeInfo)
	if err != nil {
		// TS connectToWebSocket: an abort fails with abortSignal.reason; a
		// socket that fails to open fires onerror (onSocketError's text).
		if cause := context.Cause(s.Context()); cause != nil {
			err = cause
		} else {
			err = errors.New("OpenAI realtime translation error")
		}
		s.SetErr(err)
		cfg.audio.Cancel(err)
		return
	}
	s.SetConn(conn)
	defer func() { _ = wsutil.CloseConn(conn) }()

	// Send the session update and start pumping audio before emitting
	// stream-start: setup must not wait for a consumer to be reading yet
	// (mirrors TS onOpen, where controller.enqueue does not block on a
	// reader before the socket send and sendAudio() call that follow it).
	streamStart := provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeStreamStart, Warnings: cfg.warnings}
	// TS JSON.stringify(sessionUpdate): the object literal's key order.
	frame, err := providerutils.StringifyOrderedErr(cfg.sessionUpdate, openAIRealtimeSpeechTranslationSessionOrder)
	if err == nil {
		err = s.send(conn, []byte(frame))
	}
	if err != nil {
		// TS onOpen enqueues stream-start before it serializes and sends
		// the session update, so a failure errors the stream after that
		// part (connectToWebSocket onProcessingError).
		if !s.Emit(streamStart) {
			err = context.Cause(s.Context())
		}
		s.SetErr(err)
		cfg.audio.Cancel(err)
		return
	}

	audioErrCh := make(chan error, 1)
	s.Go("pumpAudio", func() { s.pumpAudio(conn, cfg.audio, audioErrCh) })

	if !s.Emit(streamStart) {
		return
	}

	msgCh := make(chan wsutil.Message)
	s.Go("ReceiveLoop", func() { wsutil.ReceiveLoop(s.Context(), conn, msgCh) })

	var sourceText, translationText string

	// finish emits the accumulated final transcripts (if any) followed by
	// the finish part, mirroring TS finish().
	finish := func() {
		if sourceText != "" {
			if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeSourceTranscriptFinal, Text: sourceText}) {
				return
			}
		}
		if translationText != "" {
			if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeOutputTextFinal, Text: translationText}) {
				return
			}
		}
		s.Emit(provider.SpeechTranslationStreamPart{
			Type:       provider.SpeechTranslationStreamPartTypeFinish,
			SourceText: sourceText,
			OutputText: translationText,
		})
	}

	for {
		select {
		case <-s.Context().Done():
			cause := context.Cause(s.Context())
			s.SetErr(cause)
			cfg.audio.Cancel(cause)
			return

		case audioErr := <-audioErrCh:
			// Mirrors TS `void sendAudio(socket).catch(finishWithError)`.
			s.SetErr(audioErr)
			cfg.audio.Cancel(audioErr)
			return

		case res := <-msgCh:
			if res.Err != nil {
				// Any close reaching this select happens before a
				// session.closed event was ever processed (that branch
				// returns immediately below), so it is always an
				// unexpected termination — mirroring TS onClose. A clean
				// close and an abnormal disconnection (TS onSocketError)
				// both fail the stream. CloseInfo reads the close frame's code
				// and reason (1006 when the connection ended without one, as
				// the ws library reports it).
				var failErr error
				if wsutil.IsCleanClose(res.Err) {
					suffix := " (code " + strconv.Itoa(closeInfo.Code())
					if reason := closeInfo.Reason(); reason != "" {
						suffix += ", reason: " + reason
					}
					failErr = errors.New("OpenAI realtime translation WebSocket closed unexpectedly before finishing" + suffix + ").") //nolint:staticcheck // TS SDK text
				} else {
					failErr = errors.New("OpenAI realtime translation error")
				}
				s.SetErr(failErr)
				cfg.audio.Cancel(failErr)
				return
			}

			// TS safeParseJSON: any JSON value (not only an object) is a
			// message; the raw part carries it as parsed.
			var rawValue interface{}
			if jsonErr := jsonexact.Unmarshal([]byte(res.Text), &rawValue); jsonErr != nil {
				continue
			}
			if cfg.includeRawChunks {
				if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeRaw, RawValue: rawValue}) {
					return
				}
			}
			if rawValue == nil {
				// TS reads raw.type of a JSON null: the TypeError fails the
				// stream through onProcessingError.
				typeErr := errors.New("Cannot read properties of null (reading 'type')") //nolint:staticcheck // ST1005: TypeError text from TS
				s.SetErr(typeErr)
				cfg.audio.Cancel(typeErr)
				return
			}
			raw, _ := rawValue.(map[string]interface{})

			eventType, _ := raw["type"].(string)
			switch eventType {
			case "session.output_audio.delta":
				delta, _ := raw["delta"].(string)
				// skip empty deltas: an empty `audio` part carries no data
				if delta != "" {
					if audioBytes, decodeErr := fileutil.ConvertBase64ToBytes(delta); decodeErr == nil {
						if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeAudio, AudioData: audioBytes}) {
							return
						}
					}
				}

			case "session.output_transcript.delta":
				delta, _ := raw["delta"].(string)
				translationText += delta
				if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeOutputTextDelta, Delta: delta}) {
					return
				}

			case "session.input_transcript.delta":
				delta, _ := raw["delta"].(string)
				sourceText += delta
				if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeSourceTranscriptDelta, Delta: delta}) {
					return
				}

			case "session.closed":
				finish()
				return

			case "error":
				// TS `raw.error?.message ?? 'OpenAI realtime error'`: only a
				// missing (or null) message falls back; an empty one stays.
				message := "OpenAI realtime error"
				if errObj, ok := raw["error"].(map[string]interface{}); ok {
					// new Error(x) takes String() of any non-null message.
					if m := errObj["message"]; m != nil {
						message = providerutils.JSString(m)
					}
				}
				// Recoverable server errors are streamed as `error` parts
				// and do not terminate the stream, mirroring TS: only
				// `onSocketError`/`onClose`/a rejected `sendAudio` end it.
				if !s.Emit(provider.SpeechTranslationStreamPart{Type: provider.SpeechTranslationStreamPartTypeError, Err: errors.New(message)}) {
					return
				}
			}
		}
	}
}

// openAIRealtimeSpeechTranslationSessionOrder is the key order of TS
// buildOpenAIRealtimeSpeechTranslationSession's object literal.
var openAIRealtimeSpeechTranslationSessionOrder = map[string][]string{
	"":                    {"type", "session"},
	"session":             {"audio"},
	"session.audio":       {"input", "output"},
	"session.audio.input": {"transcription", "noise_reduction"},
}

// pumpAudio reads chunks from audio and forwards them as
// session.input_audio_buffer.append messages, sending session.close at EOF.
// Any other failure — reading from the AudioStream, or writing to the
// WebSocket — is reported on errCh via the shared wsutil.PumpAudio loop,
// mirroring TS's `void sendAudio(socket).catch(finishWithError)`.
func (s *openAIRealtimeSpeechTranslationStream) pumpAudio(conn *websocket.Conn, audio provider.AudioStream, errCh chan<- error) {
	wsutil.PumpAudio(s.Context(), audio,
		func(chunk []byte) error {
			// TS JSON.stringify({type, audio}): literal key order.
			return s.send(conn, []byte(providerutils.StringifyOrdered(map[string]interface{}{
				"type":  "session.input_audio_buffer.append",
				"audio": base64.StdEncoding.EncodeToString(chunk),
			}, openAIRealtimeAppendOrder)))
		},
		func() error {
			return s.send(conn, []byte(`{"type":"session.close"}`))
		},
		errCh,
	)
}

func (s *openAIRealtimeSpeechTranslationStream) dial(wsURL string, headers map[string]string, closeInfo *wsutil.CloseInfo) (*websocket.Conn, error) {
	protocols, filteredHeaders := openAIRealtimeWSAuth(headers)
	wrap := closeInfo.Wrap
	if hook := openAIRealtimeWrapConn; hook != nil {
		wrap = func(c net.Conn) net.Conn { return closeInfo.Wrap(hook(c)) }
	}
	return wsutil.Dial(s.Context(), wsURL, wsutil.DialOptions{Headers: filteredHeaders, Protocols: protocols, WrapConn: wrap})
}

func (s *openAIRealtimeSpeechTranslationStream) send(conn *websocket.Conn, message []byte) error {
	return wsutil.Send(s.Context(), conn, string(message))
}

var (
	_ provider.SpeechTranslationModel  = (*SpeechTranslationModel)(nil)
	_ provider.SpeechTranslationStream = (*openAIRealtimeSpeechTranslationStream)(nil)
)
