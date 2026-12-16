package assemblyai

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/wsguard"
	"io"
	"math"
	"net"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/websocket"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Streaming transcription (TS assemblyai-transcription-stream.ts and doStream
// in assemblyai-transcription-model.ts, 5e76af85f8 / 0ebc3a9c35). The
// handshake and the session helper follow the Deepgram stream
// (deepgram/transcription_stream.go) so the two providers behave alike.

// assemblyAIStreamingPath is the TS provider `url` path of the streaming API.
const assemblyAIStreamingPath = "/v3/ws"

// assemblyAIStreamingDocs is the page the replacement warning links to.
const assemblyAIStreamingDocs = " See https://www.assemblyai.com/docs/streaming/select-the-speech-model"

// assemblyAITerminateTimeout bounds the best-effort Terminate frame and the
// close that follows it when the session ends before the server answered, so
// a stalled peer cannot hold the stream open. A variable so tests can shorten
// it.
var assemblyAITerminateTimeout = 2 * time.Second

// The TS sample-rate range and chunk sizes (assemblyai-transcription-stream.ts).
const (
	assemblyAIMinSampleRate  = 8000
	assemblyAIMaxSampleRate  = 96000
	assemblyAIMinChunkSecond = 0.02
	assemblyAIMaxChunkSecond = 0.1
)

// assemblyAISocketErrorText is the text of a socket error. TS appends a hint
// to pass a header-capable WebSocket implementation (createAssemblyAI({
// webSocket })) when the native WebSocket was used. Go always dials with
// handshake headers, so the hint names the settings a failed handshake most
// often points at instead; it never contains the API key.
const assemblyAISocketErrorText = "AssemblyAI streaming transcription WebSocket error." +
	" The API key is sent in the Authorization header of the handshake:" +
	" check assemblyai.Config.APIKey (or ASSEMBLYAI_API_KEY) and, when set," +
	" assemblyai.Config.StreamingBaseURL."

var assemblyAIInactivityPattern = regexp.MustCompile(`(?i)inactivity`)

// assemblyAIAudioFormat is TS AssemblyAIStreamingAudioFormat.
type assemblyAIAudioFormat struct {
	encoding       string
	sampleRate     int
	bytesPerSample int
	silenceByte    byte
}

// assemblyAIStreamingAudioFormat is TS getAssemblyAIStreamingAudioFormat.
func assemblyAIStreamingAudioFormat(format provider.AudioFormat) (assemblyAIAudioFormat, error) {
	kind := providerutils.JSToLower(format.Type)
	isMulaw := kind == "audio/pcmu"
	sampleRate := 16000
	if isMulaw {
		sampleRate = 8000
	}
	if format.Rate != nil {
		sampleRate = *format.Rate
	}
	if (kind != "audio/pcm" && !isMulaw) || sampleRate < assemblyAIMinSampleRate || sampleRate > assemblyAIMaxSampleRate {
		return assemblyAIAudioFormat{}, providererrors.NewArgumentError("inputAudioFormat",
			"AssemblyAI streaming transcription supports audio/pcm (16-bit little-endian) and audio/pcmu at integer sample rates from 8000 to 96000 Hz", nil)
	}
	if isMulaw {
		return assemblyAIAudioFormat{encoding: "pcm_mulaw", sampleRate: sampleRate, bytesPerSample: 1, silenceByte: 0xff}, nil
	}
	return assemblyAIAudioFormat{encoding: "pcm_s16le", sampleRate: sampleRate, bytesPerSample: 2, silenceByte: 0}, nil
}

// minChunkBytes and maxChunkBytes are TS Math.ceil(rate * 0.02) * bytes and
// Math.floor(rate * 0.1) * bytes (same IEEE double arithmetic).
func (f assemblyAIAudioFormat) minChunkBytes() int {
	return int(math.Ceil(float64(f.sampleRate)*assemblyAIMinChunkSecond)) * f.bytesPerSample
}

func (f assemblyAIAudioFormat) maxChunkBytes() int {
	return int(math.Floor(float64(f.sampleRate)*assemblyAIMaxChunkSecond)) * f.bytesPerSample
}

// assemblyAIStreamingParams is the TS `parameters` table in URL order; json
// marks the list options TS sends as JSON-encoded strings.
var assemblyAIStreamingParams = []struct {
	option, param string
	json          bool
}{
	{"agentContext", "agent_context", false},
	{"domain", "domain", false},
	{"filterProfanity", "filter_profanity", false},
	{"inactivityTimeout", "inactivity_timeout", false},
	{"includePartialTurns", "include_partial_turns", false},
	{"interruptionDelay", "interruption_delay", false},
	{"keytermsPrompt", "keyterms_prompt", true},
	{"languageCodes", "language_codes", true},
	{"languageDetection", "language_detection", false},
	{"maxSpeakers", "max_speakers", false},
	{"maxTurnSilence", "max_turn_silence", false},
	{"minTurnSilence", "min_turn_silence", false},
	{"mode", "mode", false},
	{"previousContextNTurns", "previous_context_n_turns", false},
	{"prompt", "prompt", false},
	{"redactPii", "redact_pii", false},
	{"redactPiiPolicies", "redact_pii_policies", true},
	{"redactPiiSub", "redact_pii_sub", false},
	{"speakerLabels", "speaker_labels", false},
	{"vadThreshold", "vad_threshold", false},
	{"voiceFocus", "voice_focus", false},
	{"voiceFocusThreshold", "voice_focus_threshold", false},
}

// streamingWebSocketURL is the streaming endpoint for the configured base:
// TS config.url({ path: '/v3/ws' }). The API key travels in the Authorization
// header, so only a wss URL is accepted (https is read as wss); ws (and http)
// is accepted for localhost and loopback addresses only, and a URL with user
// info is rejected. Nothing of the URL is repeated in the error: it may hold
// credentials.
func (p *Provider) streamingWebSocketURL() (*url.URL, error) {
	invalid := func(why string) error {
		return providererrors.NewArgumentError("StreamingBaseURL", "AssemblyAI streaming transcription: Config.StreamingBaseURL "+why, nil)
	}
	normalized, err := wsutil.ToWebSocketURL(p.streamingBaseURL() + assemblyAIStreamingPath)
	if err != nil {
		return nil, invalid("is not a valid URL")
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return nil, invalid("is not a valid URL")
	}
	if u.User != nil {
		return nil, invalid("must not contain user info; the API key is sent in the Authorization header")
	}
	switch u.Scheme {
	case "wss":
	case "ws":
		if !isLoopbackHost(u.Hostname()) {
			return nil, invalid("must use wss (ws is allowed only for localhost and loopback addresses)")
		}
	default:
		return nil, invalid("must use wss (ws is allowed only for localhost and loopback addresses)")
	}
	return u, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// buildAssemblyAIStreamingURL is TS buildAssemblyAIStreamingUrl: speech_model,
// encoding and sample_rate, then the streaming options in the fixed table
// order (lists JSON-encoded, everything else as String(value)).
func buildAssemblyAIStreamingURL(base *url.URL, modelID string, format assemblyAIAudioFormat, streaming map[string]interface{}) string {
	u := *base
	q := internalhttp.ParseSearchParams(u.RawQuery)
	q.Set("speech_model", modelID)
	q.Set("encoding", format.encoding)
	q.Set("sample_rate", providerutils.JSNumberString(float64(format.sampleRate)))
	for _, p := range assemblyAIStreamingParams {
		value, present := streaming[p.option]
		if !present || value == nil {
			continue
		}
		if p.json {
			b, err := jsonstr.Marshal(value)
			if err != nil {
				continue
			}
			q.Set(p.param, string(b))
			continue
		}
		q.Set(p.param, providerutils.JSString(value))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// streamingRawOptions is the providerOptions.assemblyai object in its JSON
// form (a typed TranscriptionModelOptions through its tags, numbers as
// float64), so a typed struct and the equivalent map read alike. A typed nil
// or absent value is nil.
func streamingRawOptions(providerOptions map[string]interface{}) map[string]interface{} {
	raw, ok := providerOptions["assemblyai"]
	if !ok || raw == nil {
		return nil
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(raw)
	if err != nil {
		return rawProviderOptions(providerOptions)
	}
	var m map[string]interface{}
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

// DoStream transcribes live audio over AssemblyAI's v3 streaming WebSocket,
// mirroring TS doStream. The API key goes in the Authorization header of the
// handshake, never in the URL.
func (m *TranscriptionModel) DoStream(ctx context.Context, opts *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
	if opts == nil {
		opts = &provider.TranscriptionStreamOptions{}
	}
	if !isStreamingModelID(m.modelID) {
		return nil, &providererrors.UnsupportedFunctionalityError{Functionality: "streaming transcription with " + m.modelID}
	}
	timestamp := time.Now()

	if err := providerutils.CheckOptionCycle("assemblyai", opts.ProviderOptions["assemblyai"]); err != nil {
		return nil, err
	}
	if err := validateOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	rawOpts := streamingRawOptions(opts.ProviderOptions)

	// TS iterates the parsed options, in schema order: unknown keys are
	// dropped, so a caller-invented name never reaches a warning. The names
	// come from the fixed assemblyaiOptionOrder list, never from the
	// caller's map.
	warnings := []types.Warning{}
	for _, option := range assemblyaiOptionOrder {
		if option == "streaming" {
			continue
		}
		if value, present := rawOpts[option]; present && value != nil {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "providerOptions.assemblyai." + toWarningText(option),
				Details: "AssemblyAI streaming transcription does not support " + toWarningText(option) + "; use providerOptions.assemblyai.streaming.",
			})
		}
	}
	if text := streamingReplacementWarning(m.modelID); text != "" {
		warnings = append(warnings, types.Warning{Type: "other", Message: toWarningText(text) + assemblyAIStreamingDocs})
	}

	format, err := assemblyAIStreamingAudioFormat(opts.InputAudioFormat)
	if err != nil {
		return nil, err
	}
	base, err := m.provider.streamingWebSocketURL()
	if err != nil {
		return nil, err
	}
	streaming, _ := rawOpts["streaming"].(map[string]interface{})
	wsURL := buildAssemblyAIStreamingURL(base, m.modelID, format, streaming)

	headers, err := m.streamingHeaders(opts.Headers)
	if err != nil {
		return nil, err
	}

	abortCtx := opts.AbortSignal
	if abortCtx == nil {
		abortCtx = ctx
	}
	stream := &assemblyAITranscriptionStream{Session: wsutil.NewSession[provider.TranscriptionStreamPart](abortCtx)}
	stream.Go("run", func() {
		stream.run(assemblyAIStreamConfig{
			abort:            abortCtx,
			url:              wsURL,
			headers:          headers,
			warnings:         warnings,
			audio:            wsguard.Audio(opts.Audio),
			format:           format,
			includeRawChunks: opts.IncludeRawChunks,
		})
	})

	return &provider.TranscriptionStreamResult{
		Stream:      stream,
		RequestBody: wsURL,
		Response:    &provider.TranscriptionStreamResponseMetadata{Timestamp: timestamp, ModelID: m.modelID},
	}, nil
}

// streamingHeaders resolves the handshake headers for this dial: the API key
// from Config.APIKey or ASSEMBLYAI_API_KEY (read per dial; a missing key is a
// LoadAPIKeyError), the provider headers, then the call headers (names
// lower-cased, a later source wins), like the TS combineHeaders of the
// provider and call headers.
func (m *TranscriptionModel) streamingHeaders(callHeaders map[string]string) (map[string]string, error) {
	cfg := m.provider.config
	auth, err := providerutils.RequestAuthHeader(cfg.Headers, cfg.APIKey, "ASSEMBLYAI_API_KEY", "AssemblyAI", "Authorization", "")
	if err != nil {
		return nil, err
	}
	providerHeaders := version.WithUserAgentSuffix(internalhttp.MergeHeaders(auth, cfg.Headers), version.ProviderUserAgent("assemblyai"))
	headers := map[string]string{}
	for _, source := range []map[string]string{providerHeaders, callHeaders} {
		for name, value := range source {
			headers[providerutils.JSToLower(name)] = value
		}
	}
	return headers, nil
}

type assemblyAIStreamConfig struct {
	abort            context.Context
	url              string
	headers          map[string]string
	warnings         []types.Warning
	audio            provider.AudioStream
	format           assemblyAIAudioFormat
	includeRawChunks bool
}

// assemblyAITranscriptionStream implements provider.TranscriptionStream over
// AssemblyAI's streaming WebSocket. The session does not own the connection:
// run closes it after the best-effort Terminate, so Close (which only cancels
// the session) lets the Terminate frame go out first, as TS cancel does.
type assemblyAITranscriptionStream struct {
	*wsutil.Session[provider.TranscriptionStreamPart]

	// The TS flags; the audio sender reads and writes them from its own
	// goroutine.
	finished       atomic.Bool
	sessionEnded   atomic.Bool
	audioStarted   atomic.Bool
	audioBytesSent atomic.Int64
}

// assemblyAISession is the state the event handler accumulates.
type assemblyAISession struct {
	sessionID  interface{}
	language   string
	finalized  map[string]bool
	finalTexts []string
	segments   []provider.TranscriptSegment
}

func (s *assemblyAITranscriptionStream) run(cfg assemblyAIStreamConfig) {
	// TS cleanup() cancels the caller's source on every way out, a finished
	// stream and a consumer that went away included (Cancel is idempotent:
	// an earlier reason wins).
	// Run by the guard's done (AtEnd), after the fault is recorded, not in a
	// defer: Cancel is the caller's code.
	s.AtEnd(func(error) { wsguard.CancelAudio(cfg.audio) })

	var cancelOnce sync.Once
	cancelAudio := func(reason error) {
		if cfg.audio != nil {
			cancelOnce.Do(func() { cfg.audio.Cancel(reason) })
		}
	}
	// fail is TS finishWithError: the stream errors with err and the audio
	// is cancelled; the first terminal call wins.
	fail := func(err error) {
		if s.finished.Swap(true) {
			return
		}
		s.SetErr(err)
		cancelAudio(err)
	}
	// abandon ends a stream its consumer closed: no error (the caller asked
	// for it), the audio is cancelled.
	abandon := func() {
		if s.finished.Swap(true) {
			return
		}
		cancelAudio(nil)
	}

	closeInfo := &wsutil.CloseInfo{}
	conn, err := wsutil.Dial(s.Context(), cfg.url, wsutil.DialOptions{Headers: cfg.headers, WrapConn: closeInfo.Wrap})
	if err != nil {
		switch {
		case cfg.abort.Err() != nil:
			fail(context.Cause(cfg.abort))
		case s.Context().Err() != nil:
			abandon()
		default:
			fail(errors.New(assemblyAISocketErrorText)) //nolint:staticcheck // TS error text
		}
		return
	}

	// terminate marks the exits TS ends with a best-effort Terminate: a
	// cancel, an abort or a local error (not a server Termination / Error or
	// a closed socket, where the session already ended).
	terminate := false
	defer func() {
		_ = conn.SetWriteDeadline(time.Now().Add(assemblyAITerminateTimeout))
		if terminate && s.audioStarted.Load() && s.sessionEnded.CompareAndSwap(false, true) {
			_ = websocket.Message.Send(conn, `{"type":"Terminate"}`)
		}
		_ = conn.Close()
	}()

	errCh := make(chan error, 1)
	msgCh := make(chan wsutil.Message)
	s.Go("ReceiveLoop", func() { wsutil.ReceiveLoop(s.Context(), conn, msgCh) })

	st := &assemblyAISession{finalized: map[string]bool{}, segments: []provider.TranscriptSegment{}}
	for {
		select {
		case <-s.Context().Done():
			terminate = true
			if cfg.abort.Err() != nil {
				fail(context.Cause(cfg.abort))
			} else {
				abandon()
			}
			return

		case err := <-errCh:
			terminate = true
			fail(err)
			return

		case res := <-msgCh:
			if res.Err != nil {
				if !wsutil.IsCleanClose(res.Err) {
					fail(errors.New(assemblyAISocketErrorText)) //nolint:staticcheck // TS error text
					return
				}
				fail(errors.New("AssemblyAI streaming transcription closed before the session terminated" + closeInfo.Suffix()))
				return
			}
			done, procErr := s.handleMessage(res.Text, cfg, st, conn, errCh)
			if procErr != nil {
				terminate = true
				switch {
				case !errwalk.Is(procErr, errSessionDone):
					fail(procErr)
				case cfg.abort.Err() != nil:
					fail(context.Cause(cfg.abort))
				default:
					abandon()
				}
				return
			}
			if done {
				cancelAudio(nil)
				return
			}
		}
	}
}

// handleMessage is the TS onMessageText handler. done reports that the
// stream finished (Termination, or the inactivity Error); a non-nil error is
// a stream failure. A message that is not JSON is ignored, like TS.
func (s *assemblyAITranscriptionStream) handleMessage(text string, cfg assemblyAIStreamConfig, st *assemblyAISession, conn *websocket.Conn, errCh chan<- error) (bool, error) {
	var raw interface{}
	if err := jsonexact.Unmarshal([]byte(text), &raw); err != nil {
		return false, nil
	}
	if cfg.includeRawChunks {
		if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeRaw, RawValue: raw}) {
			return false, errSessionDone
		}
	}
	if raw == nil {
		// TS reads event.type of null: a TypeError that fails the stream.
		return false, errors.New("Cannot read properties of null (reading 'type')") //nolint:staticcheck // JS TypeError text
	}
	event, ok := raw.(map[string]interface{})
	if !ok {
		return false, nil
	}
	eventType, _ := event["type"].(string)
	switch eventType {
	case "Begin":
		if s.audioStarted.Swap(true) {
			return false, nil
		}
		if id, present := event["id"]; present {
			st.sessionID = id
		}
		// The sender starts first so a consumer that has not read
		// stream-start yet does not hold up the audio.
		s.Go("pumpAudio", func() { s.pumpAudio(conn, cfg, errCh) })
		if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeStreamStart, Warnings: cfg.warnings}) {
			return false, errSessionDone
		}
		return false, nil

	case "Turn":
		return false, s.handleTurn(event, cfg, st)

	case "Termination":
		s.sessionEnded.Store(true)
		usage := map[string]interface{}{}
		for _, key := range []string{"audio_duration_seconds", "session_duration_seconds"} {
			if v, present := event[key]; present && v != nil {
				usage[key] = v
			}
		}
		s.finish(cfg, st, usage)
		return true, nil

	case "Error":
		s.sessionEnded.Store(true)
		message := "unknown error"
		var errorText interface{} = ""
		if v, present := event["error"]; present && v != nil {
			message = providerutils.JSString(v)
			errorText = v
		}
		// inactivityTimeout elapsing ends the session with this error
		// instead of Termination; the finalized turns are kept. A turn still
		// in progress has no final transcript and is dropped.
		if code, isNumber := event["error_code"].(float64); isNumber && code == 3006 && assemblyAIInactivityPattern.MatchString(providerutils.JSString(errorText)) {
			s.finish(cfg, st, map[string]interface{}{})
			return true, nil
		}
		suffix := ""
		if code, present := event["error_code"]; present && code != nil {
			suffix = " (code " + providerutils.JSString(code) + ")"
		}
		return false, errors.New("AssemblyAI streaming transcription error" + suffix + ": " + message)
	}
	return false, nil
}

// errSessionDone is what an Emit that lost to the done session context
// reports; run treats it like the context itself: an abort fails the stream
// with the abort reason, a consumer Close ends it without an error.
var errSessionDone = errors.New("session context done")

// handleTurn is the TS 'Turn' case.
func (s *assemblyAITranscriptionStream) handleTurn(event map[string]interface{}, cfg assemblyAIStreamConfig, st *assemblyAISession) error {
	var turnOrder interface{} = float64(0)
	if v, present := event["turn_order"]; present && v != nil {
		turnOrder = v
	}
	session := "session"
	if st.sessionID != nil {
		session = providerutils.JSString(st.sessionID)
	}
	id := session + ":" + providerutils.JSString(turnOrder)

	transcript := ""
	if v, present := event["transcript"]; present && v != nil {
		text, isString := v.(string)
		if !isString {
			return errors.New("AssemblyAI streaming transcription received a Turn event whose transcript is not a string") //nolint:staticcheck // TS throws a TypeError
		}
		transcript = providerutils.JSTrim(text)
	}

	if endOfTurn, _ := event["end_of_turn"].(bool); !endOfTurn {
		if !s.Emit(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypePartial, ID: id, Text: transcript}) {
			return errSessionDone
		}
		return nil
	}

	// TS finalizedTurns Set: one final per turn_order. Only a number or a
	// string is a Set member that repeats; the key carries the JS type.
	if key, ok := turnKey(turnOrder); ok {
		if st.finalized[key] {
			return nil
		}
		st.finalized[key] = true
	}
	if v, present := event["language_code"]; present && v != nil {
		st.language = providerutils.JSString(v)
	}
	if transcript == "" {
		return nil
	}

	// Word timings are in milliseconds.
	type timedWord struct {
		text       string
		start, end float64
	}
	var words []timedWord
	if v, present := event["words"]; present && v != nil {
		list, isList := v.([]interface{})
		if !isList {
			return errors.New("AssemblyAI streaming transcription received a Turn event whose words are not a list") //nolint:staticcheck // TS throws a TypeError
		}
		for _, entry := range list {
			if entry == nil {
				return errors.New("Cannot read properties of null (reading 'start')") //nolint:staticcheck // JS TypeError text
			}
			word, isObject := entry.(map[string]interface{})
			if !isObject {
				continue
			}
			start, startOK := word["start"].(float64)
			end, endOK := word["end"].(float64)
			if !startOK || !endOK {
				continue
			}
			wordText := ""
			if t, present := word["text"]; present && t != nil {
				wordText = providerutils.JSString(t)
			}
			words = append(words, timedWord{text: wordText, start: start, end: end})
		}
	}
	st.finalTexts = append(st.finalTexts, transcript)
	for _, w := range words {
		st.segments = append(st.segments, provider.TranscriptSegment{Text: w.text, StartSecond: w.start / 1000, EndSecond: w.end / 1000})
	}
	part := provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeFinal, ID: id, Text: transcript}
	if len(words) > 0 {
		startSecond := words[0].start / 1000
		endSecond := words[len(words)-1].end / 1000
		part.StartSecond, part.EndSecond = &startSecond, &endSecond
	}
	if label, present := event["speaker_label"]; present && label != nil {
		part.ProviderMetadata = map[string]interface{}{"assemblyai": map[string]interface{}{"speakerLabel": label}}
	}
	if !s.Emit(part) {
		return errSessionDone
	}
	return nil
}

// turnKey identifies a turn_order the way a JS Set does for the values that
// repeat (number, string, boolean).
func turnKey(v interface{}) (string, bool) {
	switch x := v.(type) {
	case float64:
		return "n:" + providerutils.JSNumberString(x), true
	case string:
		return "s:" + x, true
	case bool:
		return "b:" + providerutils.JSString(x), true
	}
	return "", false
}

// finish is TS finish(): the finish part carries the finalized turns, the
// duration of the audio sent (padding excluded) and the usage the server
// reported (omitted when empty).
func (s *assemblyAITranscriptionStream) finish(cfg assemblyAIStreamConfig, st *assemblyAISession, usage map[string]interface{}) {
	if s.finished.Swap(true) {
		return
	}
	duration := float64(s.audioBytesSent.Load()) / float64(cfg.format.sampleRate*cfg.format.bytesPerSample)
	part := provider.TranscriptionStreamPart{
		Type:              provider.TranscriptionStreamPartTypeFinish,
		FinishText:        strings.Join(st.finalTexts, " "),
		Segments:          st.segments,
		Language:          st.language,
		DurationInSeconds: &duration,
	}
	if len(usage) > 0 {
		part.Usage = usage
	}
	s.Emit(part)
}

// pumpAudio is TS sendAudio: audio is regrouped into binary messages of 20 to
// 100 ms on sample boundaries; a final remainder shorter than 20 ms is padded
// with silence (not counted in the duration); the input end sends Terminate.
func (s *assemblyAITranscriptionStream) pumpAudio(conn *websocket.Conn, cfg assemblyAIStreamConfig, errCh chan<- error) {
	report := func(err error) {
		if s.Context().Err() == nil {
			wsutil.ReportError(s.Context(), errCh, err)
		}
	}
	send := func(bytes []byte, audioBytes int) bool {
		// Counted before the write, as TS counts right after the synchronous
		// socket.send: the server's answer to this frame can reach the read
		// loop before this goroutine runs again, and the finish part then
		// reports a duration that includes the frame.
		s.audioBytesSent.Add(int64(audioBytes))
		if err := websocket.Message.Send(conn, bytes); err != nil {
			report(err)
			return false
		}
		return true
	}

	minChunk, maxChunk, bps := cfg.format.minChunkBytes(), cfg.format.maxChunkBytes(), cfg.format.bytesPerSample
	var pending []byte
	for cfg.audio != nil {
		if s.finished.Load() {
			return
		}
		chunk, err := cfg.audio.Next(s.Context())
		if err == io.EOF {
			break
		}
		if err != nil {
			report(err)
			return
		}
		if s.finished.Load() {
			return
		}
		if len(chunk) == 0 {
			continue
		}
		pending = append(pending, chunk...)
		for len(pending) >= minChunk {
			if s.finished.Load() {
				return
			}
			size := min(len(pending), maxChunk)
			aligned := size - size%bps
			if !send(pending[:aligned], aligned) {
				return
			}
			pending = pending[aligned:]
		}
	}
	if s.finished.Load() {
		return
	}
	if len(pending) > 0 {
		padded := make([]byte, minChunk)
		for i := range padded {
			padded[i] = cfg.format.silenceByte
		}
		copy(padded, pending)
		if !send(padded, len(pending)) {
			return
		}
	}
	if s.finished.Load() {
		return
	}
	if s.sessionEnded.CompareAndSwap(false, true) {
		if err := websocket.Message.Send(conn, `{"type":"Terminate"}`); err != nil {
			report(err)
		}
	}
}

var (
	_ provider.TranscriptionStreamer = (*TranscriptionModel)(nil)
	_ provider.TranscriptionStream   = (*assemblyAITranscriptionStream)(nil)
)
