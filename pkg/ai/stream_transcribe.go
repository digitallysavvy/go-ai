package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// StreamTranscriptionOptions configures StreamTranscription.
type StreamTranscriptionOptions struct {
	// Model must implement provider.TranscriptionStreamer.
	Model provider.TranscriptionModel

	// Audio is the source of raw audio chunks to transcribe.
	Audio provider.AudioStream

	// InputAudioFormat is the input audio format for the raw audio chunks.
	InputAudioFormat provider.AudioFormat

	// ProviderOptions contains provider-specific request options.
	ProviderOptions map[string]interface{}

	// Additional HTTP/WebSocket headers to send when supported by the provider.
	Headers map[string]string

	// IncludeRawChunks requests provider raw chunks in the stream.
	IncludeRawChunks bool

	// Telemetry configures observability for this operation.
	// When both Telemetry and ExperimentalTelemetry are set, Telemetry wins.
	Telemetry *TelemetrySettings

	// ExperimentalTelemetry configures observability for this operation.
	//
	// Deprecated: use Telemetry.
	ExperimentalTelemetry *TelemetrySettings
}

// TranscriptionStreamPart is one part of StreamTranscription's
// FullStream, mirroring TS TranscriptionStreamPart. stream-start,
// response-metadata and finish parts from the provider are consumed
// internally and surfaced via the result accessors instead of appearing here.
type TranscriptionStreamPart struct {
	// Type is one of "transcript-delta", "transcript-partial",
	// "transcript-final", "raw", or "error".
	Type string

	ID                string
	Delta             string
	Text              string
	StartSecond       *float64
	EndSecond         *float64
	DurationInSeconds *float64
	ChannelIndex      *int
	ProviderMetadata  map[string]interface{}

	// RawValue carries the provider's raw chunk when Type is "raw".
	RawValue interface{}

	// Err carries the streamed error payload when Type is "error".
	Err interface{}
}

// StreamTranscriptionResult is the result of StreamTranscription.
//
// FullStream is a single-consumer stream and can only be accessed once.
// Access it before any result accessor when both stream parts and final
// results are needed; calling a result accessor first consumes the stream
// internally and makes FullStream unavailable.
type StreamTranscriptionResult struct {
	textP             *streamPromise[string]
	segmentsP         *streamPromise[[]TranscriptionSegment]
	languageP         *streamPromise[string]
	durationP         *streamPromise[*float64]
	warningsP         *streamPromise[[]types.Warning]
	responsesP        *streamPromise[[]TranscriptionModelResponseMetadata]
	providerMetadataP *streamPromise[map[string]interface{}]

	// closeModelStream closes the model's stream: set by the pipe body, run by
	// the pipe's done.
	closeModelStream func()

	mu          sync.Mutex
	streamOwner string // "unclaimed" | "full-stream" | "result-promises"
	ch          chan TranscriptionStreamPart
	demand      *streamDemand
	cancel      context.CancelCauseFunc
	finalErr    *error
	finalErrMu  sync.Mutex
}

func (r *StreamTranscriptionResult) setFinalErr(err error) {
	r.finalErrMu.Lock()
	defer r.finalErrMu.Unlock()
	if r.finalErr == nil {
		r.finalErr = &err
	}
}

func (r *StreamTranscriptionResult) getFinalErr() error {
	r.finalErrMu.Lock()
	defer r.finalErrMu.Unlock()
	if r.finalErr == nil {
		return nil
	}
	return *r.finalErr
}

func (r *StreamTranscriptionResult) rejectAll(err error) {
	r.textP.reject(err)
	r.segmentsP.reject(err)
	r.languageP.reject(err)
	r.durationP.reject(err)
	r.warningsP.reject(err)
	r.responsesP.reject(err)
	r.providerMetadataP.reject(err)
}

func (r *StreamTranscriptionResult) consumeStream() {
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

// Text returns the final transcribed text, blocking until available.
func (r *StreamTranscriptionResult) Text() (string, error) {
	r.consumeStream()
	return r.textP.wait()
}

// Segments returns final transcript segments with timing information.
func (r *StreamTranscriptionResult) Segments() ([]TranscriptionSegment, error) {
	r.consumeStream()
	return r.segmentsP.wait()
}

// Language returns the language of the transcript, if available.
func (r *StreamTranscriptionResult) Language() (string, error) {
	r.consumeStream()
	return r.languageP.wait()
}

// DurationInSeconds returns the duration of the transcript, if available.
func (r *StreamTranscriptionResult) DurationInSeconds() (*float64, error) {
	r.consumeStream()
	return r.durationP.wait()
}

// Warnings returns warnings for the call, e.g. unsupported settings.
func (r *StreamTranscriptionResult) Warnings() ([]types.Warning, error) {
	r.consumeStream()
	return r.warningsP.wait()
}

// Responses returns response metadata.
func (r *StreamTranscriptionResult) Responses() ([]TranscriptionModelResponseMetadata, error) {
	r.consumeStream()
	return r.responsesP.wait()
}

// ProviderMetadata returns additional provider-specific metadata.
func (r *StreamTranscriptionResult) ProviderMetadata() (map[string]interface{}, error) {
	r.consumeStream()
	return r.providerMetadataP.wait()
}

// FullStream returns the full stream of transcription parts. It can only be
// accessed once, and only before any result accessor has been called.
func (r *StreamTranscriptionResult) FullStream() (TranscriptionStream, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.streamOwner {
	case "full-stream":
		return nil, errors.New("fullStream can only be accessed once.") //nolint:staticcheck // matches TS SDK's exact error text
	case "result-promises":
		return nil, errors.New("fullStream cannot be accessed after a result promise.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	r.streamOwner = "full-stream"
	return &transcriptionFullStream{result: r}, nil
}

// errTranscriptionStreamCancelled is the reason FullStream.Close aborts the
// pipe with (TS Transformer.cancel's default reason).
var errTranscriptionStreamCancelled = errors.New("Transcription stream was cancelled.") //nolint:staticcheck // matches TS SDK's exact error text

// TranscriptionStream is a Next()-based stream of TranscriptionStreamPart,
// following the same convention as provider.TextStream.
type TranscriptionStream interface {
	Next() (*TranscriptionStreamPart, error)
	Err() error
	Close() error
}

type transcriptionFullStream struct {
	result    *StreamTranscriptionResult
	err       error
	closeOnce sync.Once
}

func (s *transcriptionFullStream) Next() (*TranscriptionStreamPart, error) {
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

func (s *transcriptionFullStream) Err() error { return s.err }

func (s *transcriptionFullStream) Close() error {
	s.closeOnce.Do(func() {
		s.result.cancel(errTranscriptionStreamCancelled)
	})
	return nil
}

// StreamTranscription streams transcripts using a transcription
// model that implements provider.TranscriptionStreamer.
//
// Result accessors (Text, Segments, ...) resolve without the caller needing
// to consume FullStream: calling any accessor drains the stream internally.
// Cancelling FullStream (Close) aborts a still-pending DoStream setup or an
// in-flight provider stream; failures cancel the caller's Audio stream.
func StreamTranscription(ctx context.Context, opts StreamTranscriptionOptions) (*StreamTranscriptionResult, error) {
	if opts.Model == nil {
		return nil, fmt.Errorf("model is required")
	}
	streamer, ok := opts.Model.(provider.TranscriptionStreamer)
	if !ok {
		return nil, &providererrors.UnsupportedFunctionalityError{
			Functionality: "streaming transcription",
			Message: fmt.Sprintf(
				"The %s model \"%s\" does not support streaming transcription.",
				opts.Model.Provider(), opts.Model.ModelID(),
			),
		}
	}
	opts.ExperimentalTelemetry = effectiveTelemetrySettings(opts.Telemetry, opts.ExperimentalTelemetry)
	callID := newCallID()

	pipeCtx, cancel := context.WithCancelCause(ctx)

	result := &StreamTranscriptionResult{
		textP:             newStreamPromise[string](),
		segmentsP:         newStreamPromise[[]TranscriptionSegment](),
		languageP:         newStreamPromise[string](),
		durationP:         newStreamPromise[*float64](),
		warningsP:         newStreamPromise[[]types.Warning](),
		responsesP:        newStreamPromise[[]TranscriptionModelResponseMetadata](),
		providerMetadataP: newStreamPromise[map[string]interface{}](),
		streamOwner:       "unclaimed",
		ch:                make(chan TranscriptionStreamPart),
		demand:            newStreamDemand(),
		cancel:            cancel,
	}

	guard.Go("stream pipe", func() { runTranscriptionStreamPipeBody(pipeCtx, streamer, opts, callID, result) }, func(f *guard.Fault) { runTranscriptionStreamPipeDone(f, result) })

	return result, nil
}

// telemetryCountingAudioStream wraps a provider.AudioStream, accumulating the
// byte length of every chunk read into total (mirrors TS stream-transcribe.ts
// createByteCountingStream, used to populate the "ai.streamTranscribe"
// StreamTranscriptionEndEvent's audio.byteLength). total is only read after
// the wrapped Next() calls have all returned (from runTranscriptionStreamPipe
// and whatever goroutine(s) the provider's DoStream uses internally to drain
// it), so atomic access guards against a provider that reads audio
// concurrently with telemetry inspecting the running total.
type telemetryCountingAudioStream struct {
	inner provider.AudioStream
	total *int64
}

func (s telemetryCountingAudioStream) Next(ctx context.Context) ([]byte, error) {
	chunk, err := s.inner.Next(ctx)
	if len(chunk) > 0 {
		atomic.AddInt64(s.total, int64(len(chunk)))
	}
	return chunk, err
}

func (s telemetryCountingAudioStream) Cancel(reason error) { s.inner.Cancel(reason) }

// runTranscriptionStreamPipeDone is the done of the transcription pipe goroutine (guard.Go): the only
// place that publishes the end of the pipe. A fault of the caller's model or
// stream (a panic, or runtime.Goexit: every accessor would wait for ever)
// fails the result first; then the result channel closes, so a consumer woken
// by the close finds the fault already recorded (round 119 integration: the
// body used to close the channel in its own defer, before the fault was
// recorded, and a waiting consumer read a clean end for a failed stream).
func runTranscriptionStreamPipeDone(f *guard.Fault, result *StreamTranscriptionResult) {
	// The model's stream is closed here, not in a defer of the body: its Close is
	// the caller's code (a panic or runtime.Goexit in a defer would unwind before
	// the fault of the body is known). Isolated, once per stream; a fault of the
	// Close fails the result like any fault of the pipe. The order is the old
	// one: the close, then the failure is recorded, then the channel closes.
	if closeStream := result.closeModelStream; closeStream != nil {
		if g := guard.CallIsolated(context.Background(), "transcription stream Close", closeStream, nil); g != nil && f == nil {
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

func runTranscriptionStreamPipeBody(pipeCtx context.Context, streamer provider.TranscriptionStreamer, opts StreamTranscriptionOptions, callID string, result *StreamTranscriptionResult) {
	startedAt := time.Now()
	response := &TranscriptionModelResponseMetadata{Timestamp: startedAt, ModelID: opts.Model.ModelID()}
	// providerErr is the latest provider error part, attached as the cause when
	// the stream ends without a transcript (TS providerError).
	var providerErr error
	warningsResolved := false
	telemetrySettled := false

	// TS destructures `providerOptions = {}`: the start event and the model
	// call both get {} when the caller gave none.
	providerOptions := opts.ProviderOptions
	if providerOptions == nil {
		providerOptions = map[string]interface{}{}
	}

	var audioByteLength int64
	// TS counts the audio bytes only for an integration that receives the
	// end event; otherwise the model gets the caller's stream itself.
	audio := opts.Audio
	if opts.Audio != nil && telemetryHasIntegration(opts.ExperimentalTelemetry) {
		audio = telemetryCountingAudioStream{inner: opts.Audio, total: &audioByteLength}
	}
	// modelOwnsAudio is set once DoStream returned the model's stream: from
	// then on the model's cleanup owns the caller's audio, and core no longer
	// cancels it (TS: cancelling a stream the model holds a reader of is
	// rejected and ignored).
	modelOwnsAudio := false

	ctx := telemetry.FireOnStart(pipeCtx, telemetry.TelemetryStartEvent{
		CallID:         callID,
		OperationType:  "ai.streamTranscribe",
		ModelProvider:  opts.Model.Provider(),
		ModelID:        opts.Model.ModelID(),
		Settings:       opts.ExperimentalTelemetry,
		AudioMediaType: opts.InputAudioFormat.Type,
		Headers:        opts.Headers,
		// TS StreamTranscriptionStartEvent inputAudioFormat / providerOptions.
		InputAudioFormat: &telemetry.TelemetryAudioFormat{Type: opts.InputAudioFormat.Type, Rate: opts.InputAudioFormat.Rate},
		ProviderOptions:  providerOptions,
	})

	fail := func(err error) {
		// Settle telemetry before rejecting result promises, for the same
		// race-avoidance reason as the "finish" case below: a goroutine
		// blocked in Text()/etc must never observe the error before the span
		// has already been ended.
		if !telemetrySettled {
			telemetrySettled = true
			telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{CallID: callID, Settings: opts.ExperimentalTelemetry, Error: err})
		}
		// A nil Audio has no producer to cancel (and must not crash the
		// pipe goroutine). The input is cancelled before the result
		// promises reject, so a caller woken by the rejection sees it
		// cancelled (TS settles both in one synchronous task).
		if opts.Audio != nil && !modelOwnsAudio {
			opts.Audio.Cancel(err)
		}
		result.setFinalErr(err)
		result.rejectAll(err)
	}
	// abortReason reports a failure after Close with the close reason, as TS
	// pipeTo rejects with its own signal's reason ("Transcription stream was
	// cancelled."). Any other error, also one the model returns because the
	// caller's ctx ended, is reported as the model gave it (TS surfaces the
	// model's rejection).
	abortReason := func(err error) error {
		if cause := context.Cause(pipeCtx); pipeCtx.Err() != nil && cause == errTranscriptionStreamCancelled { //nolint:errorlint // Close passes the sentinel itself
			return cause
		}
		return err
	}

	streamResult, err := streamer.DoStream(ctx, &provider.TranscriptionStreamOptions{
		Audio:            audio,
		InputAudioFormat: opts.InputAudioFormat,
		ProviderOptions:  providerOptions,
		AbortSignal:      ctx,
		Headers:          transcribeHeadersWithUserAgent(opts.Headers),
		IncludeRawChunks: opts.IncludeRawChunks,
	})
	if err != nil {
		fail(abortReason(err))
		return
	}
	modelOwnsAudio = true
	if streamResult.Response != nil {
		response = &TranscriptionModelResponseMetadata{
			Timestamp: nonZeroTime(streamResult.Response.Timestamp, startedAt),
			ModelID:   nonEmptyString(streamResult.Response.ModelID, opts.Model.ModelID()),
			Headers:   streamResult.Response.Headers,
		}
	}
	// Closed by runTranscriptionStreamPipeDone (the caller's model stream).
	result.closeModelStream = func() { _ = streamResult.Stream.Close() }

	// resolvedWarnings is TS's `warnings` variable: the stream-start
	// warnings, reported on the end event.
	var resolvedWarnings []types.Warning
	resolveWarnings := func(warnings []types.Warning) {
		if warnings == nil {
			warnings = []types.Warning{}
		}
		resolvedWarnings = warnings
		result.warningsP.resolve(warnings)
		warningsResolved = true
		logModelWarnings(warnings, opts.Model.Provider(), opts.Model.ModelID())
	}

	// hasDemand: a read of the output is pending (TS transform runs only
	// on the reader's demand); given back after each forwarded part.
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
			if !result.demand.wait(ctx) {
				fail(context.Cause(ctx))
				return
			}
			hasDemand = true
		}

		switch part.Type {
		case provider.TranscriptionStreamPartTypeStreamStart:
			resolveWarnings(part.Warnings)

		case provider.TranscriptionStreamPartTypeResponseMetadata:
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
			// TS keeps timestamp, modelId and headers only: the part's body
			// is not part of the transcription response metadata.
			response = &TranscriptionModelResponseMetadata{Timestamp: ts, ModelID: modelID, Headers: headers}

		case provider.TranscriptionStreamPartTypeDelta,
			provider.TranscriptionStreamPartTypePartial,
			provider.TranscriptionStreamPartTypeFinal,
			provider.TranscriptionStreamPartTypeRaw,
			provider.TranscriptionStreamPartTypeError:
			if part.Type == provider.TranscriptionStreamPartTypeError {
				providerErr = streamPartCause(part.Err)
			}
			if !sendTranscriptionPart(ctx, result.ch, transcriptionPartFromProvider(part)) {
				// ctx (derived from pipeCtx by FireOnStart) was cancelled
				// while a send was pending (FullStream was closed, or the
				// caller's ctx was cancelled) while parts were still
				// flowing. Mirror the TS SDK's Transformer.cancel
				// path: reject the still-pending result promises and cancel
				// the caller's audio stream instead of leaving them to block
				// forever (TS stream-transcribe.ts cancel()/catch()).
				fail(context.Cause(ctx))
				return
			}
			hasDemand = false

		case provider.TranscriptionStreamPartTypeFinish:
			if !warningsResolved {
				resolveWarnings(nil)
			}
			if part.FinishText == "" {
				fail(&NoTranscriptGeneratedError{Responses: []TranscriptionModelResponseMetadata{*response}, Cause: providerErr})
				return
			}
			segments := make([]TranscriptionSegment, 0, len(part.Segments))
			telemetrySegments := make([]telemetry.TelemetryTranscriptTiming, 0, len(part.Segments))
			for _, seg := range part.Segments {
				segments = append(segments, TranscriptionSegment{Text: seg.Text, StartSecond: seg.StartSecond, EndSecond: seg.EndSecond})
				telemetrySegments = append(telemetrySegments, telemetry.TelemetryTranscriptTiming{Text: seg.Text, StartSecond: seg.StartSecond, EndSecond: seg.EndSecond})
			}
			providerMetadata := part.ProviderMetadata
			if providerMetadata == nil {
				providerMetadata = map[string]interface{}{}
			}
			// Settle telemetry (ending the OTel span synchronously inside
			// FireOnEnd) before resolving any result promise. Unlike TS —
			// where a single-threaded microtask queue makes resolve-then-
			// notify safe because nothing else can run until the producer
			// yields — resolving first here would let a goroutine blocked in
			// Text()/etc race the span-ending code below, which the harness
			// explicitly calls out as a bug class to avoid.
			telemetrySettled = true
			finalAudioByteLength := atomic.LoadInt64(&audioByteLength)
			telemetry.FireOnEnd(ctx, telemetry.TelemetryFinishEvent{
				CallID:          callID,
				OperationType:   "ai.streamTranscribe",
				ModelProvider:   opts.Model.Provider(),
				ModelID:         opts.Model.ModelID(),
				Settings:        opts.ExperimentalTelemetry,
				Text:            part.FinishText,
				AudioByteLength: &finalAudioByteLength,
				AudioMediaType:  opts.InputAudioFormat.Type,
				// TS end event: value.providerMetadata as reported (no
				// ai.response.providerMetadata when the model sent none);
				// only the result resolves `?? {}`.
				ProviderMetadata: part.ProviderMetadata,
				ProviderUsage:    part.Usage,
				// TS StreamTranscriptionEndEvent segments / language /
				// durationInSeconds / warnings / response.
				Segments:          telemetrySegments,
				Language:          part.Language,
				DurationInSeconds: part.DurationInSeconds,
				Warnings:          resolvedWarnings,
				Response: &telemetry.TelemetryAudioResponse{
					Timestamp: response.Timestamp,
					ModelID:   response.ModelID,
					Headers:   response.Headers,
				},
			})

			result.textP.resolve(part.FinishText)
			result.segmentsP.resolve(segments)
			result.languageP.resolve(part.Language)
			result.durationP.resolve(part.DurationInSeconds)
			result.responsesP.resolve([]TranscriptionModelResponseMetadata{*response})
			result.providerMetadataP.resolve(providerMetadata)
		}
	}

	if result.textP.isPending() {
		fail(&NoTranscriptGeneratedError{Responses: []TranscriptionModelResponseMetadata{*response}, Cause: providerErr})
	}
}

func transcriptionPartFromProvider(part *provider.TranscriptionStreamPart) TranscriptionStreamPart {
	return TranscriptionStreamPart{
		Type:              part.Type,
		ID:                part.ID,
		Delta:             part.Delta,
		Text:              part.Text,
		StartSecond:       part.StartSecond,
		EndSecond:         part.EndSecond,
		DurationInSeconds: part.DurationInSeconds,
		ChannelIndex:      part.ChannelIndex,
		ProviderMetadata:  part.ProviderMetadata,
		RawValue:          part.RawValue,
		Err:               part.Err,
	}
}

// sendTranscriptionPart sends part on ch, honoring cancellation of ctx so a
// blocked send unblocks (instead of leaking) when FullStream is closed.
// Returns false when ctx was cancelled before the send completed.
//
// The two cancellations differ as in TS. After FullStream.Close (TS
// pipeTo's signal) no further part is written, even to a waiting reader.
// The caller's ctx (TS abortSignal, passed only to the model) does not stop
// the pipe: a part the provider still returns goes to a reader that is
// waiting for it, and only a reader that stopped reading ends the pipe.
// Without these checks Go's select picked between a ready reader and the
// done ctx at random.
func sendTranscriptionPart(ctx context.Context, ch chan<- TranscriptionStreamPart, part TranscriptionStreamPart) bool {
	if ctx.Err() != nil {
		if causeChainIs(context.Cause(ctx), errTranscriptionStreamCancelled) {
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

func nonZeroTime(t, fallback time.Time) time.Time {
	if t.IsZero() {
		return fallback
	}
	return t
}

func nonEmptyString(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// StreamTranscribeOptions is the former name of StreamTranscriptionOptions.
//
// Deprecated: use StreamTranscriptionOptions.
type StreamTranscribeOptions = StreamTranscriptionOptions

// ExperimentalStreamTranscribe mirrors the TypeScript SDK's deprecated
// experimental_streamTranscribe export.
//
// Deprecated: use StreamTranscription.
func ExperimentalStreamTranscribe(ctx context.Context, opts StreamTranscriptionOptions) (*StreamTranscriptionResult, error) {
	LogWarnings(LogWarningsOptions{Warnings: []types.Warning{{
		Type:    "deprecated",
		Setting: "experimental_streamTranscribe",
		Message: "Use streamTranscription instead.",
	}}})
	return StreamTranscription(ctx, opts)
}

// telemetryHasIntegration reports whether a call with settings has a telemetry
// integration that receives its events: telemetry enabled, and a non-noop
// integration in the per-call list (when set) or else registered globally
// (TS `telemetryDispatcher.<callback> != null`).
func telemetryHasIntegration(settings *TelemetrySettings) bool {
	if !telemetry.Enabled(settings) {
		return false
	}
	if settings == nil || settings.Integrations == nil {
		return telemetry.HasIntegrations()
	}
	for _, integration := range settings.Integrations {
		if _, noop := integration.(telemetry.NoopTelemetryIntegration); integration != nil && !noop {
			return true
		}
	}
	return false
}
