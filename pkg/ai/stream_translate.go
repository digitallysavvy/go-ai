package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// SpeechTranslationModelResponseMetadata contains metadata for a speech
// translation model call.
type SpeechTranslationModelResponseMetadata struct {
	Timestamp time.Time         `json:"timestamp"`
	ModelID   string            `json:"modelId"`
	Headers   map[string]string `json:"headers,omitempty"`
}

// NoTranslationGeneratedError is returned when a speech translation model
// produces neither audio output nor a non-empty output text.
type NoTranslationGeneratedError struct {
	Response SpeechTranslationModelResponseMetadata

	// Cause is the latest provider error part reported in the stream before
	// it ended without a translation, if any (TS cause).
	Cause error
}

func (e *NoTranslationGeneratedError) Error() string {
	return "No translation generated."
}

// Unwrap returns the provider error reported before the stream ended, so
// errors.Is / errors.As reach it.
func (e *NoTranslationGeneratedError) Unwrap() error { return e.Cause }

// IsNoTranslationGeneratedError reports whether err is a
// NoTranslationGeneratedError.
func IsNoTranslationGeneratedError(err error) bool {
	var target *NoTranslationGeneratedError
	return errwalk.AsTarget(err, &target)
}

// StreamSpeechTranslationOptions configures StreamSpeechTranslation.
type StreamSpeechTranslationOptions struct {
	// Model to use for speech-to-speech translation.
	Model provider.SpeechTranslationModel

	// Audio is the source of raw audio chunks to translate.
	Audio provider.AudioStream

	// InputAudioFormat is the input audio format for the raw audio chunks.
	InputAudioFormat provider.AudioFormat

	// TargetLanguage is the language to translate the audio into, as a
	// BCP-47-style language tag (e.g. "en", "es", "fr-CA").
	TargetLanguage string

	// SourceLanguage is the language of the source audio. Auto-detected when
	// empty.
	SourceLanguage string

	// OutputAudioFormat is the desired audio format for translated audio
	// chunks. When nil, the provider default output format is used.
	OutputAudioFormat *provider.AudioFormat

	// ProviderOptions contains provider-specific request options.
	ProviderOptions map[string]interface{}

	// Additional HTTP/WebSocket headers to send when supported by the provider.
	Headers map[string]string

	// IncludeRawChunks requests provider raw chunks in the stream.
	IncludeRawChunks bool
}

// SpeechTranslationStreamPart is one part of StreamSpeechTranslation's
// FullStream, mirroring TS SpeechTranslationStreamPart. stream-start,
// response-metadata and finish parts from the provider are consumed
// internally and surfaced via the result accessors instead of appearing here.
type SpeechTranslationStreamPart struct {
	// Type is one of "audio", "output-text-delta", "output-text-final",
	// "source-transcript-delta", "source-transcript-partial",
	// "source-transcript-final", "raw", or "error".
	Type string

	ID               string
	AudioData        []byte
	Delta            string
	Text             string
	StartSecond      *float64
	EndSecond        *float64
	ChannelIndex     *int
	ProviderMetadata map[string]interface{}

	// RawValue carries the provider's raw chunk when Type is "raw".
	RawValue interface{}

	// Err carries the streamed error payload when Type is "error".
	Err interface{}
}

// TranslationStream is a Next()-based stream of SpeechTranslationStreamPart,
// following the same convention as provider.TextStream.
type TranslationStream interface {
	Next() (*SpeechTranslationStreamPart, error)
	Err() error
	Close() error
}

// StreamSpeechTranslationResult is the result of StreamSpeechTranslation.
//
// FullStream is a single-consumer stream and can only be accessed once.
// Access it before any result accessor when both stream parts and final
// results are needed; calling a result accessor first consumes the stream
// internally and makes FullStream unavailable.
type StreamSpeechTranslationResult struct {
	sourceTextP       *streamPromise[string]
	translationTextP  *streamPromise[string]
	durationP         *streamPromise[*float64]
	usageP            *streamPromise[*provider.SpeechTranslationUsage]
	warningsP         *streamPromise[[]types.Warning]
	responseP         *streamPromise[SpeechTranslationModelResponseMetadata]
	providerMetadataP *streamPromise[map[string]interface{}]

	// closeModelStream closes the model's stream: set by the pipe body, run by
	// the pipe's done.
	closeModelStream func()

	mu          sync.Mutex
	streamOwner string
	ch          chan SpeechTranslationStreamPart
	demand      *streamDemand
	cancel      context.CancelCauseFunc
	finalErr    *error
	finalErrMu  sync.Mutex
}

func (r *StreamSpeechTranslationResult) setFinalErr(err error) {
	r.finalErrMu.Lock()
	defer r.finalErrMu.Unlock()
	if r.finalErr == nil {
		r.finalErr = &err
	}
}

func (r *StreamSpeechTranslationResult) getFinalErr() error {
	r.finalErrMu.Lock()
	defer r.finalErrMu.Unlock()
	if r.finalErr == nil {
		return nil
	}
	return *r.finalErr
}

func (r *StreamSpeechTranslationResult) rejectAll(err error) {
	r.sourceTextP.reject(err)
	r.translationTextP.reject(err)
	r.durationP.reject(err)
	r.usageP.reject(err)
	r.warningsP.reject(err)
	r.responseP.reject(err)
	r.providerMetadataP.reject(err)
}

func (r *StreamSpeechTranslationResult) consumeStream() {
	r.mu.Lock()
	if r.streamOwner != "unclaimed" {
		r.mu.Unlock()
		return
	}
	r.streamOwner = "result-promises"
	r.mu.Unlock()
	r.demand.drainAll()
	go func() {
		for range r.ch { //nolint:revive // drain; results surface via the accessors
		}
	}()
}

// SourceText returns the final source-language transcript of the input audio.
func (r *StreamSpeechTranslationResult) SourceText() (string, error) {
	r.consumeStream()
	return r.sourceTextP.wait()
}

// TranslationText returns the final translated text in the target language.
// May resolve to an empty string for providers that produce only audio
// output.
func (r *StreamSpeechTranslationResult) TranslationText() (string, error) {
	r.consumeStream()
	return r.translationTextP.wait()
}

// DurationInSeconds returns the duration of the source audio, if available.
func (r *StreamSpeechTranslationResult) DurationInSeconds() (*float64, error) {
	r.consumeStream()
	return r.durationP.wait()
}

// Usage returns usage information for the call, if reported by the provider.
func (r *StreamSpeechTranslationResult) Usage() (*provider.SpeechTranslationUsage, error) {
	r.consumeStream()
	return r.usageP.wait()
}

// Warnings returns warnings for the call, e.g. unsupported settings.
func (r *StreamSpeechTranslationResult) Warnings() ([]types.Warning, error) {
	r.consumeStream()
	return r.warningsP.wait()
}

// Response returns response metadata.
func (r *StreamSpeechTranslationResult) Response() (SpeechTranslationModelResponseMetadata, error) {
	r.consumeStream()
	return r.responseP.wait()
}

// ProviderMetadata returns additional provider-specific metadata.
func (r *StreamSpeechTranslationResult) ProviderMetadata() (map[string]interface{}, error) {
	r.consumeStream()
	return r.providerMetadataP.wait()
}

// FullStream returns the full stream of translation parts. It can only be
// accessed once, and only before any result accessor has been called.
func (r *StreamSpeechTranslationResult) FullStream() (TranslationStream, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.streamOwner {
	case "full-stream":
		return nil, errors.New("fullStream can only be accessed once.") //nolint:staticcheck // matches TS SDK's exact error text
	case "result-promises":
		return nil, errors.New("fullStream cannot be accessed after a result promise.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	r.streamOwner = "full-stream"
	return &translationFullStream{result: r}, nil
}

// errTranslationStreamCancelled is the reason FullStream.Close aborts the
// pipe with (TS Transformer.cancel's default reason).
var errTranslationStreamCancelled = errors.New("Translation stream was cancelled.") //nolint:staticcheck // matches TS SDK's exact error text

type translationFullStream struct {
	result    *StreamSpeechTranslationResult
	err       error
	closeOnce sync.Once
}

func (s *translationFullStream) Next() (*SpeechTranslationStreamPart, error) {
	s.result.demand.request()
	part, ok := <-s.result.ch
	if !ok {
		if err := s.result.getFinalErr(); err != nil {
			s.err = err
			return nil, err
		}
		return nil, io.EOF
	}
	return &part, nil
}

func (s *translationFullStream) Err() error { return s.err }

func (s *translationFullStream) Close() error {
	s.closeOnce.Do(func() {
		s.result.cancel(errTranslationStreamCancelled)
	})
	return nil
}

// StreamSpeechTranslation streams speech-to-speech translations using a
// provider.SpeechTranslationModel.
//
// Result accessors resolve without the caller needing to consume FullStream:
// calling any accessor drains the stream internally. Cancelling FullStream
// (Close) aborts a still-pending DoStream setup or an in-flight provider
// stream; failures cancel the caller's Audio stream.
func StreamSpeechTranslation(ctx context.Context, opts StreamSpeechTranslationOptions) (*StreamSpeechTranslationResult, error) {
	if opts.Model == nil {
		return nil, fmt.Errorf("model is required")
	}

	pipeCtx, cancel := context.WithCancelCause(ctx)

	result := &StreamSpeechTranslationResult{
		sourceTextP:       newStreamPromise[string](),
		translationTextP:  newStreamPromise[string](),
		durationP:         newStreamPromise[*float64](),
		usageP:            newStreamPromise[*provider.SpeechTranslationUsage](),
		warningsP:         newStreamPromise[[]types.Warning](),
		responseP:         newStreamPromise[SpeechTranslationModelResponseMetadata](),
		providerMetadataP: newStreamPromise[map[string]interface{}](),
		streamOwner:       "unclaimed",
		ch:                make(chan SpeechTranslationStreamPart),
		demand:            newStreamDemand(),
		cancel:            cancel,
	}

	guard.Go("stream pipe", func() { runTranslationStreamPipeBody(pipeCtx, opts, result) }, func(f *guard.Fault) { runTranslationStreamPipeDone(f, result) })

	return result, nil
}

// runTranslationStreamPipeDone is the done of the translation pipe goroutine (guard.Go): the only
// place that publishes the end of the pipe. A fault of the caller's model or
// stream (a panic, or runtime.Goexit: every accessor would wait for ever)
// fails the result first; then the result channel closes, so a consumer woken
// by the close finds the fault already recorded (round 119 integration: the
// body used to close the channel in its own defer, before the fault was
// recorded, and a waiting consumer read a clean end for a failed stream).
func runTranslationStreamPipeDone(f *guard.Fault, result *StreamSpeechTranslationResult) {
	// The model's stream is closed here, not in a defer of the body: its Close is
	// the caller's code (a panic or runtime.Goexit in a defer would unwind before
	// the fault of the body is known). Isolated, once per stream; a fault of the
	// Close fails the result like any fault of the pipe. The order is the old
	// one: the close, then the failure is recorded, then the channel closes.
	if closeStream := result.closeModelStream; closeStream != nil {
		if g := guard.CallIsolated(context.Background(), "speech translation stream Close", closeStream, nil); g != nil && f == nil {
			f = g
		}
	}
	if f != nil {
		var err error = f
		result.setFinalErr(err)
		result.rejectAll(err)
	}
	close(result.ch)
}

func runTranslationStreamPipeBody(pipeCtx context.Context, opts StreamSpeechTranslationOptions, result *StreamSpeechTranslationResult) {
	startedAt := time.Now()
	response := SpeechTranslationModelResponseMetadata{Timestamp: startedAt, ModelID: opts.Model.ModelID()}
	warningsResolved := false
	hasAudioOutput := false
	// providerErr is the latest provider error part, attached as the cause
	// when the stream ends without a translation (TS providerError).
	var providerErr error

	// modelOwnsAudio: see runTranscriptionStreamPipeBody.
	modelOwnsAudio := false
	fail := func(err error) {
		// A nil Audio has no producer to cancel (and must not crash the
		// pipe goroutine), and a model that took the audio owns it. The
		// input is cancelled before the result promises reject, so a caller
		// woken by the rejection sees it cancelled (TS settles both in one
		// synchronous task).
		if opts.Audio != nil && !modelOwnsAudio {
			opts.Audio.Cancel(err)
		}
		result.setFinalErr(err)
		result.rejectAll(err)
	}
	// abortReason reports a failure after Close with the close reason
	// ("Translation stream was cancelled."); any other error as the model
	// gave it, also after the caller's ctx ended (as
	// runTranscriptionStreamPipeBody does).
	abortReason := func(err error) error {
		if cause := context.Cause(pipeCtx); pipeCtx.Err() != nil && cause == errTranslationStreamCancelled { //nolint:errorlint // Close passes the sentinel itself
			return cause
		}
		return err
	}

	streamResult, err := opts.Model.DoStream(pipeCtx, &provider.SpeechTranslationStreamOptions{
		Audio:             opts.Audio,
		InputAudioFormat:  opts.InputAudioFormat,
		TargetLanguage:    opts.TargetLanguage,
		SourceLanguage:    opts.SourceLanguage,
		OutputAudioFormat: opts.OutputAudioFormat,
		ProviderOptions:   opts.ProviderOptions,
		AbortSignal:       pipeCtx,
		Headers:           transcribeHeadersWithUserAgent(opts.Headers),
		IncludeRawChunks:  opts.IncludeRawChunks,
	})
	if err != nil {
		fail(abortReason(err))
		return
	}
	modelOwnsAudio = true
	if streamResult.Response != nil {
		response = SpeechTranslationModelResponseMetadata{
			Timestamp: nonZeroTime(streamResult.Response.Timestamp, startedAt),
			ModelID:   nonEmptyString(streamResult.Response.ModelID, opts.Model.ModelID()),
			Headers:   streamResult.Response.Headers,
		}
	}
	// Closed by runTranslationStreamPipeDone (the caller's model stream).
	result.closeModelStream = func() { _ = streamResult.Stream.Close() }

	resolveWarnings := func(warnings []types.Warning) {
		if warnings == nil {
			warnings = []types.Warning{}
		}
		result.warningsP.resolve(warnings)
		warningsResolved = true
		logModelWarnings(warnings, opts.Model.Provider(), opts.Model.ModelID())
	}

	// hasDemand: see runTranscriptionStreamPipe (TS transform runs only on
	// the reader's demand).
	hasDemand := false
	for {
		part, nextErr := streamResult.Stream.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			fail(abortReason(nextErr))
			return
		}
		if !hasDemand {
			if !result.demand.wait(pipeCtx) {
				fail(context.Cause(pipeCtx))
				return
			}
			hasDemand = true
		}

		switch part.Type {
		case provider.SpeechTranslationStreamPartTypeStreamStart:
			resolveWarnings(part.Warnings)

		case provider.SpeechTranslationStreamPartTypeResponseMetadata:
			ts := response.Timestamp
			if !part.Timestamp.IsZero() {
				ts = part.Timestamp
			}
			modelID := response.ModelID
			if part.ModelID != "" {
				modelID = part.ModelID
			}
			headers := response.Headers
			if part.Headers != nil {
				headers = part.Headers
			}
			response = SpeechTranslationModelResponseMetadata{Timestamp: ts, ModelID: modelID, Headers: headers}

		case provider.SpeechTranslationStreamPartTypeAudio:
			hasAudioOutput = true
			if !sendTranslationPart(pipeCtx, result.ch, translationPartFromProvider(part)) {
				// See the matching comment in runTranscriptionStreamPipe: a
				// pending send that loses to pipeCtx cancellation must still
				// reject the result promises and cancel the caller's audio,
				// mirroring TS stream-translate.ts's Transformer.cancel/catch.
				fail(context.Cause(pipeCtx))
				return
			}
			hasDemand = false

		case provider.SpeechTranslationStreamPartTypeOutputTextDelta,
			provider.SpeechTranslationStreamPartTypeOutputTextFinal,
			provider.SpeechTranslationStreamPartTypeSourceTranscriptDelta,
			provider.SpeechTranslationStreamPartTypeSourceTranscriptPartial,
			provider.SpeechTranslationStreamPartTypeSourceTranscriptFinal,
			provider.SpeechTranslationStreamPartTypeRaw,
			provider.SpeechTranslationStreamPartTypeError:
			if part.Type == provider.SpeechTranslationStreamPartTypeError {
				providerErr = streamPartCause(part.Err)
			}
			if !sendTranslationPart(pipeCtx, result.ch, translationPartFromProvider(part)) {
				fail(context.Cause(pipeCtx))
				return
			}
			hasDemand = false

		case provider.SpeechTranslationStreamPartTypeFinish:
			if !warningsResolved {
				resolveWarnings(nil)
			}
			if !hasAudioOutput && part.OutputText == "" {
				fail(&NoTranslationGeneratedError{Response: response, Cause: providerErr})
				return
			}
			providerMetadata := part.ProviderMetadata
			if providerMetadata == nil {
				providerMetadata = map[string]interface{}{}
			}
			result.sourceTextP.resolve(part.SourceText)
			result.translationTextP.resolve(part.OutputText)
			result.durationP.resolve(part.DurationInSeconds)
			result.usageP.resolve(part.Usage)
			result.responseP.resolve(response)
			result.providerMetadataP.resolve(providerMetadata)

		default:
			// Mirrors TS stream-translate.ts's exhaustive-check default
			// branch: an unrecognized part type from the provider is a hard
			// error rather than a silently dropped chunk. TS formats the
			// part object itself into the message (`${_exhaustiveCheck}`),
			// which JS renders as "[object Object]".
			fail(errors.New("Unsupported part type: [object Object]")) //nolint:staticcheck // matches TS SDK's exact error text
			return
		}
	}

	if result.translationTextP.isPending() {
		fail(&NoTranslationGeneratedError{Response: response, Cause: providerErr})
	}
}

func translationPartFromProvider(part *provider.SpeechTranslationStreamPart) SpeechTranslationStreamPart {
	return SpeechTranslationStreamPart{
		Type:             part.Type,
		ID:               part.ID,
		AudioData:        part.AudioData,
		Delta:            part.Delta,
		Text:             part.Text,
		StartSecond:      part.StartSecond,
		EndSecond:        part.EndSecond,
		ChannelIndex:     part.ChannelIndex,
		ProviderMetadata: part.ProviderMetadata,
		RawValue:         part.RawValue,
		Err:              part.Err,
	}
}

// sendTranslationPart sends part on ch, honoring cancellation of ctx; see
// sendTranscriptionPart for the two cancellations (after FullStream.Close
// nothing more is written; after the caller's ctx a waiting reader still gets
// the part).
func sendTranslationPart(ctx context.Context, ch chan<- SpeechTranslationStreamPart, part SpeechTranslationStreamPart) bool {
	if ctx.Err() != nil {
		if causeChainIs(context.Cause(ctx), errTranslationStreamCancelled) {
			return false
		}
		select {
		case ch <- part:
			return true
		default:
			return false
		}
	}
	select {
	case ch <- part:
		return true
	case <-ctx.Done():
		return false
	}
}

// StreamTranslateOptions is the former name of StreamSpeechTranslationOptions.
//
// Deprecated: use StreamSpeechTranslationOptions.
type StreamTranslateOptions = StreamSpeechTranslationOptions

// StreamTranslationResult is the former name of StreamSpeechTranslationResult.
//
// Deprecated: use StreamSpeechTranslationResult.
type StreamTranslationResult = StreamSpeechTranslationResult

// TranslationStreamPart is the former name of SpeechTranslationStreamPart.
//
// Deprecated: use SpeechTranslationStreamPart.
type TranslationStreamPart = SpeechTranslationStreamPart

// ExperimentalStreamTranslate mirrors the TypeScript SDK's deprecated
// experimental_streamTranslate export.
//
// Deprecated: use StreamSpeechTranslation.
func ExperimentalStreamTranslate(ctx context.Context, opts StreamSpeechTranslationOptions) (*StreamSpeechTranslationResult, error) {
	LogWarnings(LogWarningsOptions{Warnings: []types.Warning{{
		Type:    "deprecated",
		Setting: "experimental_streamTranslate",
		Message: "Use streamSpeechTranslation instead.",
	}}})
	return StreamSpeechTranslation(ctx, opts)
}

// streamPartCause converts a provider error part payload into the cause of a
// No*GeneratedError. A nil payload yields no cause (TS keeps `error: undefined`
// as no cause); a non-error payload is wrapped so it stays inspectable.
func streamPartCause(v interface{}) error {
	switch e := v.(type) {
	case nil:
		return nil
	case error:
		return e
	default:
		return cycleguard.Errorf("%v", e)
	}
}
