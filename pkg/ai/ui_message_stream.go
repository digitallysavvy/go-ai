package ai

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/intsafe"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/jsonparser"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// UIMessageChunk is a lightweight JSON-compatible chunk shape.
type UIMessageChunk map[string]interface{}

// UIMessageStreamOnStepFinishCallback is invoked when a logical step finishes.
type UIMessageStreamOnStepFinishCallback func(ctx map[string]interface{})

// UIMessageStreamOnStepEndCallback is the canonical name for UIMessageStreamOnStepFinishCallback.
type UIMessageStreamOnStepEndCallback = UIMessageStreamOnStepFinishCallback

// UIMessageStreamOnEndCallback is invoked when the UI stream ends.
type UIMessageStreamOnEndCallback func(ctx map[string]interface{})

// UIMessageStreamOnFinishCallback is invoked when the UI stream ends.
//
// Deprecated: use UIMessageStreamOnEndCallback.
type UIMessageStreamOnFinishCallback = UIMessageStreamOnEndCallback

// UIMessageStreamOutcomeStatus is the operation-level status of a UI message
// stream. Mirrors TS UIMessageStreamOutcome['status'].
type UIMessageStreamOutcomeStatus string

const (
	UIMessageStreamOutcomeCompleted UIMessageStreamOutcomeStatus = "completed"
	UIMessageStreamOutcomeFailed    UIMessageStreamOutcomeStatus = "failed"
	UIMessageStreamOutcomeAborted   UIMessageStreamOutcomeStatus = "aborted"
	UIMessageStreamOutcomeUnknown   UIMessageStreamOutcomeStatus = "unknown"
)

// UIMessageStreamOutcome is the operation-level outcome of a UI message
// stream. This is separate from model finish reasons and individual stream
// chunks. Fatal stream-processing failures override outcomes declared by the
// stream owner. Consumer cancellation before an outcome is declared keeps
// the "unknown" status and is reported separately through the end
// callback's "isCancelled" field. Mirrors TS UIMessageStreamOutcome.
type UIMessageStreamOutcome struct {
	Status UIMessageStreamOutcomeStatus
	// Error is set when Status is UIMessageStreamOutcomeFailed.
	Error error
}

func uiMessageStreamOutcomeMap(outcome UIMessageStreamOutcome) map[string]interface{} {
	m := map[string]interface{}{"status": string(outcome.Status)}
	if outcome.Status == UIMessageStreamOutcomeFailed && outcome.Error != nil {
		m["error"] = outcome.Error
	}
	return m
}

// UIMessageStreamWriter is used by CreateUIMessageStreamWithOptions to write chunks.
type UIMessageStreamWriter struct {
	writeFn      func(UIMessageChunk)
	mergeFn      func(<-chan UIMessageChunk, <-chan error)
	onError      func(error) string
	setOutcomeFn func(UIMessageStreamOutcome)
}

// Write appends a data stream part.
func (w UIMessageStreamWriter) Write(part UIMessageChunk) {
	if w.writeFn != nil {
		w.writeFn(part)
	}
}

// Merge forwards all chunks from another stream into this stream. Merge
// stops reading stream once the outer stream's ctx is done, but -- unlike TS
// createUIMessageStream's writer.merge(), which holds a ReadableStream
// reader it can call .cancel() on to interrupt the source's own pending pull
// -- a Go channel has no generic way to signal a producer to stop (TS
// #21728). The caller is responsible for making stream's producer honor the
// same ctx (or one derived from it) for its own sends, the way every
// built-in producer in this package does (e.g. ToUIMessageStream's
// `select { case out <- part: case <-ctx.Done(): }`), or that producer's
// goroutine will block forever trying to send once Merge stops receiving.
func (w UIMessageStreamWriter) Merge(stream <-chan UIMessageChunk) {
	if w.mergeFn != nil {
		w.mergeFn(stream, nil)
	}
}

// MergeWithErrors is Merge for a source that can fail, such as the chunk and
// error channels of ToUIMessageStream or CreateUIMessageStream. Once stream is
// closed it reads errs once: an error ends the merge as a TS merged stream that
// errors does. The error is written as an error chunk through OnError, the
// operation outcome is failed (it overrides a declared one), and the other
// merges and writes go on. A closed errs without an error, or a nil errs, is a
// source that ended normally.
func (w UIMessageStreamWriter) MergeWithErrors(stream <-chan UIMessageChunk, errs <-chan error) {
	if w.mergeFn != nil {
		w.mergeFn(stream, errs)
	}
}

// SetOutcome declares the operation-level outcome of the stream. The first
// non-unknown outcome wins; a fatal processing failure (an Execute panic or
// a merged stream error) always overrides it. Mirrors TS
// createUIMessageStream's `writer.setOutcome`.
func (w UIMessageStreamWriter) SetOutcome(outcome UIMessageStreamOutcome) {
	if w.setOutcomeFn != nil {
		w.setOutcomeFn(outcome)
	}
}

// UIMessageStreamOptions configures custom UI-message stream creation.
type UIMessageStreamOptions struct {
	Execute          func(writer UIMessageStreamWriter)
	OnError          func(error) string
	OriginalMessages []UIMessageChunk
	OnStepEnd        UIMessageStreamOnStepEndCallback
	// Deprecated: use OnStepEnd.
	OnStepFinish UIMessageStreamOnStepFinishCallback
	OnEnd        UIMessageStreamOnEndCallback
	// Deprecated: use OnEnd.
	OnFinish          UIMessageStreamOnFinishCallback
	GenerateMessageID IDGenerator
}

// UIMessageStreamResultOptions controls result-to-UI projection settings.
type UIMessageStreamResultOptions struct {
	OriginalMessages  []UIMessageChunk
	GenerateMessageID IDGenerator
	ResponseMessageID string
	Tools             []types.Tool
	MessageMetadata   func(part map[string]interface{}) map[string]interface{}
	SendReasoning     *bool
	SendSources       *bool
	SendStart         *bool
	SendFinish        *bool
	OnStepEnd         UIMessageStreamOnStepEndCallback
	// Deprecated: use OnStepEnd.
	OnStepFinish UIMessageStreamOnStepFinishCallback
	OnEnd        UIMessageStreamOnEndCallback
	// Deprecated: use OnEnd.
	OnFinish UIMessageStreamOnFinishCallback
	// OnError formats stream errors. It also formats the error text of failed
	// tool calls (tool execution errors and invalid tool calls) when
	// RedactToolErrors is enabled, which is the default when OnError is set.
	// Provider-executed tool execution errors bypass it. Invalid tool calls of
	// provider-executed tools always use it. A nil OnError masks stream errors
	// with "An error occurred.".
	OnError func(error) string
	// RedactToolErrors replaces the error text of failed tool calls (tool
	// execution errors and invalid tool calls) with the result of OnError.
	// By default the client receives the error text the model received (the
	// UI messages are sent back to the model on the next request, so a
	// different text changes the history that its reasoning and answers are
	// based on; some models reject such a history, for example Anthropic
	// models with preserved thinking). To keep error details away from the
	// model and the client, return a safe error from the tool's Execute
	// function.
	//
	// Nil defaults to true when OnError is set, so an existing OnError keeps
	// handling tool errors, and to false otherwise. Mirrors TS
	// redactToolErrors (#24980).
	RedactToolErrors *bool
	// PartialStream marks a source that may end without a finish or error
	// chunk because the producer intentionally suspended it mid-step (a
	// time-sliced harness turn). The converter then forwards what arrived and
	// stops: it does not close open parts, invent a trailing `finish-step` or
	// `finish`, or report an incomplete-stream error. TS forwards stream parts
	// as they come and repairs nothing.
	PartialStream bool
}

// UIMessageStreamResponseInit mirrors the TypeScript response init shape used by
// createUIMessageStreamResponse.
type UIMessageStreamResponseInit struct {
	Status     int
	StatusText string
	// Headers sets a single value per header key. Use Header instead when a
	// header (e.g. Set-Cookie) needs multiple values.
	Headers map[string]string
	// Header carries repeated header values (e.g. multiple Set-Cookie
	// entries), which map[string]string cannot represent. Values here are
	// added in addition to Headers, so both can be set together.
	Header http.Header
	// ConsumeSSEStream, when set, gets a copy of the SSE stream in its own
	// goroutine. Nothing waits for it, as TS does not await
	// consumeSseStream: its copy is buffered, a response body ends after the
	// last event, and the Pipe* helpers return once the response is written.
	// Its error is not returned; handle it inside the callback. The callback
	// may outlive the HTTP handler, so it must not use the ResponseWriter or
	// rely on the request's context (use context.WithoutCancel). The copy is
	// dropped once the callback returns.
	ConsumeSSEStream func(io.Reader) error
	// KeepAliveMs, when set, makes the SSE pipeline flush an opening
	// ": stream-open\n\n" comment immediately (so headers reach the client
	// right away even if the first real chunk is slow) and send a
	// ": keep-alive\n\n" comment whenever this duration elapses without any
	// other write, resetting on every chunk. Must be a positive duration;
	// zero, a negative duration or one above 2147483647ms is an error, as in
	// TS createSseStreamWithKeepAlive's `keepAliveMs` option (TS #21672).
	KeepAliveMs *time.Duration //nolint:revive,staticcheck // name matches TS SDK field "keepAliveMs" for parity

	// newKeepAliveTimer replaces the keep-alive timer. Tests only.
	newKeepAliveTimer func(time.Duration) uiKeepAliveTimer
	// StreamErrors, when set, is the error channel returned with the chunks
	// passed to PipeUIMessageChunksToResponse or CreateUIMessageChunksResponse
	// (CreateUIMessageStreamWithOptions, CreateUIMessageStream,
	// CreateAgentUIStreamFromUIMessages). Once the chunk channel closes, the
	// helper reads one error from it without blocking; a failed stream then
	// ends without "data: [DONE]", as TS ends an errored stream: the Pipe
	// helper returns the error and the response body ends with it. The error
	// is consumed. Nil keeps the v0.5 behavior (always "data: [DONE]"). The
	// StreamTextResult helpers ignore it: they see their own failure.
	StreamErrors <-chan error
}

const (
	sseStreamOpenComment = ": stream-open\n\n"
	sseKeepAliveComment  = ": keep-alive\n\n"
)

func getDefaultMessageErrorHandler(onError func(error) string) func(error) string {
	if onError == nil {
		return func(err error) string {
			return "An error occurred."
		}
	}
	return onError
}

func boolOption(value *bool, defaultValue bool) bool {
	if value == nil {
		return defaultValue
	}
	return *value
}

func appendErrorChunk(onError func(error) string, write func(UIMessageChunk), err error) {
	if err == nil {
		return
	}
	write(UIMessageChunk{
		"type":      "error",
		"errorText": onError(err),
	})
}

func resolveUIMessageStreamOnStepEnd(onStepEnd, onStepFinish UIMessageStreamOnStepFinishCallback) UIMessageStreamOnStepFinishCallback {
	if onStepEnd != nil {
		return onStepEnd
	}
	return onStepFinish
}

func resolveUIMessageStreamOnEnd(onEnd, onFinish UIMessageStreamOnEndCallback) UIMessageStreamOnEndCallback {
	if onEnd != nil {
		return onEnd
	}
	return onFinish
}

// uiFaultError is the error a fault of caller code of a UI message stream is
// reported as: the panic value itself when it is an error (the stream's error
// is then that very error: errors.Is and identity hold, and none of its methods
// is called here: it is stored as the old recover stored it), else the text of
// the fault. A runtime.Goexit has no value.
func uiFaultError(f *guard.Fault) error {
	switch f.Kind {
	case guard.Goexit:
		return errors.New("ui message stream callback ended its goroutine without returning")
	case guard.Panic:
		if err, ok := f.Value.(error); ok {
			return err
		}
	case guard.Canceled:
		return f
	}
	return errors.New(f.Text)
}

// sendUIStreamErr fails the stream with err unless an earlier failure (for
// example a step callback whose onError panicked) already filled errCh, so
// the stream goroutine never blocks on the one-slot channel and out closes.
// errCh holds one error; the first failure wins.
func sendUIStreamErr(errCh chan<- error, err error) {
	select {
	case errCh <- err:
	default:
	}
}

// CreateUIMessageStreamWithOptions creates a UI message stream with writer callbacks.
func CreateUIMessageStreamWithOptions(ctx context.Context, options UIMessageStreamOptions) (<-chan UIMessageChunk, <-chan error) {
	out := make(chan UIMessageChunk)
	errCh := make(chan error, 1)

	// finish is set by the body once the pipeline (consumer, merges, writer)
	// exists: the orderly end of the stream, run by done. The channels close
	// in done, after the last fault is recorded and OnEnd has run.
	var finish func(*guard.Fault)
	guard.Go("ui message stream", func() {
		if options.Execute == nil {
			errCh <- fmt.Errorf("execute is required")
			return
		}

		onError := getDefaultMessageErrorHandler(options.OnError)

		var mu sync.Mutex
		var closed bool
		safeEnqueue := func(part UIMessageChunk) {
			mu.Lock()
			isClosed := closed
			mu.Unlock()
			if isClosed {
				return
			}
			defer func() {
				_ = recover()
			}()
			if ctx.Err() != nil {
				return // a cancelled consumer wins over a ready reader
			}
			select {
			case out <- part:
			case <-ctx.Done():
			}
		}
		var outcomeMu sync.Mutex
		hasFatalFailure := false
		var fatalErr error
		declaredOutcome := UIMessageStreamOutcome{Status: UIMessageStreamOutcomeUnknown}
		setOutcome := func(newOutcome UIMessageStreamOutcome) {
			outcomeMu.Lock()
			defer outcomeMu.Unlock()
			if declaredOutcome.Status == UIMessageStreamOutcomeUnknown && newOutcome.Status != UIMessageStreamOutcomeUnknown {
				declaredOutcome = newOutcome
			}
		}
		failOutcome := func(err error) {
			outcomeMu.Lock()
			defer outcomeMu.Unlock()
			hasFatalFailure = true
			fatalErr = err
		}

		generateID := options.GenerateMessageID
		if generateID == nil {
			// TS default: the built-in generateId (16 alphanumerics, no prefix).
			generateID = GenerateID
		}
		// A panicking GenerateMessageID fails the stream like a throwing
		// callback; a Goexit in it ends this goroutine and reaches done.
		var firstID string
		if f := guard.Call("GenerateMessageID", func() { firstID = generateID() }); f != nil {
			sendUIStreamErr(errCh, uiFaultError(f))
			return
		}
		uiState := newUIMessageCallbackState(options.OriginalMessages, firstID)
		// TS handleUIMessageStreamFinish fixes the injected id up front: the
		// continued assistant message's id, else the generated one. A start
		// chunk that carries its own id does not change it. The generated id
		// is always defined (even when empty); a continued message without an
		// id has none (TS `messageId != null`).
		responseMessageID, hasResponseMessageID := uiState.message["id"].(string)

		onEnd := resolveUIMessageStreamOnEnd(options.OnEnd, options.OnFinish)
		// processingErr is the first chunk the callback state could not apply
		// (TS processUIMessageStream throws a UIMessageStreamError). Only set
		// on the consumer goroutine, read after it is done.
		var processingErr error
		// stepEndFailed: an onError that threw while reporting an onStepEnd
		// error (TS: the throw rejects handleUIMessageStreamFinish's own
		// transform, so the stream errors there: that finish-step and every
		// later chunk are not written, and neither flush nor cancel runs, so
		// onEnd is not called). Only used on the consumer goroutine.
		stepEndFailed := false
		// sourceErrored: an onError that threw while reporting an execute or
		// merge failure (TS handleError's safeError errors the source stream,
		// which discards what is still queued and ends delivery; onEnd then
		// runs through the pipeline's cancel).
		var sourceErrored atomic.Bool
		callOnEnd := func() {
			if onEnd == nil || stepEndFailed {
				return
			}
			outcomeMu.Lock()
			outcome := declaredOutcome
			if processingErr != nil {
				// TS handleUIMessageStreamFinish: a processing failure is the
				// outcome, whatever the stream owner declared.
				outcome = UIMessageStreamOutcome{Status: UIMessageStreamOutcomeFailed, Error: processingErr}
			} else if hasFatalFailure {
				outcome = UIMessageStreamOutcome{Status: UIMessageStreamOutcomeFailed, Error: fatalErr}
			} else if outcome.Status == UIMessageStreamOutcomeUnknown && uiState.isAborted {
				outcome = UIMessageStreamOutcome{Status: UIMessageStreamOutcomeAborted}
			}
			outcomeMu.Unlock()
			isCancelled := ctx.Err() != nil && outcome.Status == UIMessageStreamOutcomeUnknown
			finishEvent := map[string]interface{}{
				"isContinuation":  uiState.continuation(),
				"isAborted":       uiState.isAborted || outcome.Status == UIMessageStreamOutcomeAborted,
				"responseMessage": uiState.responseMessage(),
				"messages":        uiState.messages(),
				"finishReason":    uiState.finishReason,
				"outcome":         uiMessageStreamOutcomeMap(outcome),
			}
			if isCancelled {
				finishEvent["isCancelled"] = true
			}
			// TS handleUIMessageStreamFinish awaits onEnd in the transform's
			// flush/cancel, so an error it throws fails the stream. OnEnd runs
			// from done, where a runtime.Goexit must not skip the close of
			// the channels: isolated, once per stream. The stream's error is the
			// panic value itself when it is an error (uiFaultError).
			if f := guard.CallIsolated(context.Background(), "OnEnd", func() {
				onEnd(finishEvent)
			}, nil); f != nil {
				sendUIStreamErr(errCh, uiFaultError(f))
			}
		}

		onStepEnd := resolveUIMessageStreamOnStepEnd(options.OnStepEnd, options.OnStepFinish)
		callOnStepFinish := func() {
			if onStepEnd == nil {
				return
			}
			stepEvent := map[string]interface{}{
				"isContinuation":  uiState.continuation(),
				"responseMessage": uiState.responseMessage(),
				"messages":        uiState.messages(),
			}
			// TS callOnStepFinish catches what onStepEnd throws and reports it
			// through the stream's onError; the stream keeps going. The panic
			// value is the error onError gets, and a panic of that onError
			// fails the stream with its value (uiFaultError). A Goexit in either
			// ends this goroutine, which was started by guard.Go.
			if f := guard.Call("OnStepEnd", func() { onStepEnd(stepEvent) }); f != nil {
				if rf := guard.Call("OnError", func() { onError(uiFaultError(f)) }); rf != nil {
					stepEndFailed = true
					sendUIStreamErr(errCh, uiFaultError(rf))
				}
			}
		}
		// TS handleUIMessageStreamFinish only processes the chunks (message
		// state, step callbacks) when an end or step-end callback is set.
		processing := onEnd != nil || onStepEnd != nil
		processAndEnqueue := func(part UIMessageChunk) {
			if processingErr != nil || stepEndFailed || sourceErrored.Load() {
				// TS: the processing failure (or a throwing onError) errored
				// the stream.
				return
			}
			if ctx.Err() != nil {
				// A cancelled consumer: TS discards the queued chunks and
				// handleUIMessageStreamFinish's cancel calls onEnd without
				// processing another one, so a chunk that reached chunkCh as
				// the ctx was cancelled (an abort chunk from a source on the
				// same ctx) does not change the message state or the outcome.
				return
			}
			// TS handleUIMessageStreamFinish: a start chunk without a
			// messageId gets the response message id (the continued
			// assistant message's id, else the generated one).
			if part["type"] == "start" {
				// TS: `startChunk.messageId == null && messageId != null`.
				if part["messageId"] == nil && hasResponseMessageID {
					injected := make(UIMessageChunk, len(part)+1)
					for k, v := range part {
						injected[k] = v
					}
					injected["messageId"] = responseMessageID
					part = injected
				}
			}
			if processing {
				if err := applyUIStateChunk(uiState, part, onError); err != nil {
					processingErr = err
					sendUIStreamErr(errCh, err)
					return
				}
				if part["type"] == "finish-step" {
					callOnStepFinish()
					if stepEndFailed {
						return
					}
				}
			}
			safeEnqueue(part)
		}

		// chunkCh fans every chunk -- whether written directly by Execute via
		// writer.Write, or forwarded by a writer.Merge goroutine -- through a
		// single serialized consumer below. uiState's activeText/
		// activeReasoning/partialTools maps are only ever mutated from that
		// one goroutine, matching TS's single-pipeline processing of merged
		// streams and eliminating the concurrent map writes that otherwise
		// occur when Execute merges more than one stream (R1-1).
		chunkCh := make(chan UIMessageChunk)
		consumerDone := make(chan struct{})
		guard.Go("ui message stream consumer", func() {
			for chunk := range chunkCh {
				processAndEnqueue(chunk)
			}
		}, func(f *guard.Fault) {
			if f != nil {
				// A caller callback ended this goroutine with runtime.Goexit
				// (a panic is recovered where it is called): the stream
				// fails, and the chunks still being written are drained so no
				// writer or merge goroutine blocks on chunkCh for ever.
				if processingErr == nil {
					processingErr = uiFaultError(f)
					sendUIStreamErr(errCh, processingErr)
				}
				for range chunkCh {
				}
			}
			close(consumerDone)
		})
		// chunkClosed guards chunkCh: a writer or merge goroutine the caller
		// keeps running after Execute returns must not send on the closed
		// channel. Late chunks are dropped, as safeEnqueue already does for
		// the output stream (and as TS's safeEnqueue ignores them).
		var chunkMu sync.RWMutex
		chunkClosed := false
		sendChunk := func(part UIMessageChunk) {
			chunkMu.RLock()
			defer chunkMu.RUnlock()
			if chunkClosed || ctx.Err() != nil {
				return
			}
			select {
			case chunkCh <- part:
			case <-ctx.Done():
			}
		}

		// enqueueError writes the error chunk through the same pipeline as
		// every other chunk (TS handleError enqueues it on the stream that
		// handleUIMessageStreamFinish processes).
		enqueueError := func(err error) {
			failOutcome(err)
			// TS handleError: an onError that throws fails the stream with
			// that error instead of writing an error chunk. It also runs from
			// done, where a runtime.Goexit in it must not skip the close of
			// the channels: isolated (once per error, never per chunk).
			if f := guard.CallIsolated(context.Background(), "OnError", func() {
				appendErrorChunk(onError, sendChunk, err)
			}, nil); f != nil {
				onErrorErr := uiFaultError(f)
				failOutcome(onErrorErr)
				sourceErrored.Store(true)
				sendUIStreamErr(errCh, onErrorErr)
			}
		}

		// activeMerges counts the running merge goroutines. The stream ends
		// once Execute has returned and the count is zero (TS waits for
		// every ongoing merge, so one merged while another is still open
		// extends the stream); a later merge is dropped. The count and the
		// end are guarded by one mutex, so a Merge from another goroutine as
		// the last merge ends either registers before the end or is
		// dropped (a sync.WaitGroup Add at zero concurrent with Wait is a
		// misuse that panics).
		var mergeMu sync.Mutex
		mergeIdle := sync.NewCond(&mergeMu)
		activeMerges := 0
		mergesEnded := false
		mergeDone := func() {
			mergeMu.Lock()
			activeMerges--
			if activeMerges == 0 {
				mergeIdle.Broadcast()
			}
			mergeMu.Unlock()
		}
		merge := func(stream <-chan UIMessageChunk, errs <-chan error) {
			if stream == nil {
				enqueueError(errors.New("merge stream is nil"))
				return
			}
			mergeMu.Lock()
			if mergesEnded {
				mergeMu.Unlock()
				return
			}
			activeMerges++
			mergeMu.Unlock()
			guard.Go("ui message stream merge", func() {
				for {
					// Check ctx.Done() first (non-blocking) so a consumer
					// cancellation that raced with a chunk already sitting
					// on stream wins immediately, instead of Go's select
					// picking between two simultaneously-ready cases at
					// random — mirrors TS createUIMessageStream's merge
					// fix, where cancelling the reader always stops a
					// pending read before it can resolve with another
					// value (TS #21728).
					select {
					case <-ctx.Done():
						return
					default:
					}
					select {
					case <-ctx.Done():
						return
					case chunk, ok := <-stream:
						if !ok {
							if errs != nil {
								select {
								case err, ok := <-errs:
									if ok && err != nil {
										enqueueError(err)
									}
								case <-ctx.Done():
								}
							}
							return
						}
						sendChunk(chunk)
					}
				}
			}, func(f *guard.Fault) {
				if f != nil {
					enqueueError(uiFaultError(f))
				}
				mergeDone()
			})
		}

		writer := UIMessageStreamWriter{
			writeFn:      sendChunk,
			mergeFn:      merge,
			onError:      onError,
			setOutcomeFn: setOutcome,
		}

		// The orderly end (wait for the merges, close chunkCh, wait for the
		// consumer, run onEnd) runs in done, so that it also runs when Execute
		// ends this goroutine with runtime.Goexit (t.FailNow in a test):
		// otherwise the close of out below would run while the consumer
		// goroutine could still send on out (send on a closed channel:
		// process exit), and a merge goroutine kept writing.
		shutdown := func() {
			mergeMu.Lock()
			for activeMerges > 0 {
				mergeIdle.Wait()
			}
			mergesEnded = true
			mergeMu.Unlock()
			chunkMu.Lock()
			chunkClosed = true
			close(chunkCh)
			chunkMu.Unlock()
			<-consumerDone

			mu.Lock()
			closed = true
			mu.Unlock()

			callOnEnd()
		}
		finish = func(f *guard.Fault) {
			if f != nil {
				enqueueError(uiFaultError(f))
			}
			shutdown()
		}
		// A panic in Execute is an error of the stream, written like any other
		// error (the panic value itself when it is an error); a runtime.Goexit
		// in it ends the body and reaches finish as a fault, which is written
		// the same way.
		if f := guard.Call("Execute", func() { options.Execute(writer) }); f != nil {
			var err error
			if e, ok := f.Value.(error); ok && f.Kind == guard.Panic {
				err = e
			} else {
				err = fmt.Errorf("ui message stream panicked: %s", f.Text)
			}
			enqueueError(err)
		}
	}, func(f *guard.Fault) {
		if finish != nil {
			finish(f)
		} else if f != nil {
			sendUIStreamErr(errCh, uiFaultError(f))
		}
		close(errCh)
		close(out)
	})

	return out, errCh
}

// CreateUIMessageStream converts a StreamTextResult into a channel of UI chunks.
func CreateUIMessageStream(ctx context.Context, result *StreamTextResult, opts ...UIMessageStreamResultOptions) (<-chan UIMessageChunk, <-chan error) {
	if result == nil {
		out := make(chan UIMessageChunk)
		errCh := make(chan error, 1)
		close(out)
		errCh <- fmt.Errorf("result is required")
		close(errCh)
		return out, errCh
	}
	return ToUIMessageStream(ctx, result.uiStream(), result.uiOptionsWithRequestTools(opts)...)
}

// uiOptionsWithRequestTools defaults the UI conversion's Tools to the tool set
// the call was made with (TS toUIMessageStream passes `this.tools`), unless
// the caller supplied its own.
func (r *StreamTextResult) uiOptionsWithRequestTools(opts []UIMessageStreamResultOptions) []UIMessageStreamResultOptions {
	if len(r.requestTools) == 0 || (len(opts) > 0 && len(opts[0].Tools) > 0) {
		return opts
	}
	var options UIMessageStreamResultOptions
	if len(opts) > 0 {
		options = opts[0]
	}
	options.Tools = r.requestTools
	return append([]UIMessageStreamResultOptions{options}, opts[min(len(opts), 1):]...)
}

// uiConsumerCtxKey carries the context a UI stream's consumer was created
// from, when the converter runs on a context derived from it (see
// PipeUIMessageStreamToResponseWithInit).
type uiConsumerCtxKey struct{}

// uiConsumerErr is ctx.Err(), or the error of the consumer context ctx was
// derived from: a cancelled context sets its error before it cancels its
// children, so the consumer's cancellation is seen even while ctx itself is
// still being cancelled.
func uiConsumerErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if parent, ok := ctx.Value(uiConsumerCtxKey{}).(context.Context); ok {
		return parent.Err()
	}
	return nil
}

// ToUIMessageStream converts a text stream into UI message chunks. A source
// whose first part is ChunkTypeStart (StreamText-shaped parts) maps one to one
// as TS toUIMessageStream; a raw provider stream is framed with start,
// finish-step, finish and an incomplete-stream error chunk.
func ToUIMessageStream(ctx context.Context, stream provider.TextStream, opts ...UIMessageStreamResultOptions) (<-chan UIMessageChunk, <-chan error) {
	out := make(chan UIMessageChunk)
	errCh := make(chan error, 1)

	// An OnError, MessageMetadata or conversion callback that panics (or ends
	// the goroutine with runtime.Goexit) fails the stream (TS: an error thrown
	// in the transform errors the stream) instead of crashing the program from
	// this goroutine, and OnEnd runs once with that error as the failed outcome
	// (TS failOutcome, then handleUIMessageStreamFinish's cancel). Both happen
	// in done, before the channels close.
	var endOnPanic func(error)
	guard.Go("ui message stream", func() {
		// A panic or Goexit of a caller callback reaches done as a fault (the
		// panic value itself is the stream's error when it is an error), before
		// the channels close.
		func() {
			if stream == nil {
				errCh <- fmt.Errorf("stream is required")
				return
			}
			var abortWrap *abortAsFinishStream
			if m, ok := stream.(interface{ uiAbortAsFinish() bool }); ok && m.uiAbortAsFinish() {
				// WorkflowAgent run (TS closeOutput): an aborted run ends with `finish`.
				abortWrap = &abortAsFinishStream{base: stream}
				stream = abortWrap
			}

			options := UIMessageStreamResultOptions{}
			if len(opts) > 0 {
				options = opts[0]
			}

			onError := getDefaultMessageErrorHandler(options.OnError)
			sendStart := boolOption(options.SendStart, true)
			sendFinish := boolOption(options.SendFinish, true)
			sendReasoning := boolOption(options.SendReasoning, true)

			// TS toUIMessageStream: the start chunk carries responseMessageId
			// when it is defined; handleUIMessageStreamFinish's messageId is
			// `responseMessageId ?? generateMessageId?.()`, replaced by the
			// continued assistant message's id (undefined when it has none), and
			// is injected into a start chunk without one.
			streamMessageID, hasStreamMessageID := responseUIMessageIDOK(options)
			callbackMessageID, hasCallbackMessageID := streamMessageID, hasStreamMessageID
			if !hasCallbackMessageID && options.GenerateMessageID != nil {
				callbackMessageID, hasCallbackMessageID = options.GenerateMessageID(), true
			}
			if last, ok := lastAssistantUIMessage(options.OriginalMessages); ok {
				callbackMessageID, hasCallbackMessageID = last["id"].(string)
			}

			uiState := newUIMessageCallbackState(options.OriginalMessages, callbackMessageID)

			// sourceOutcome mirrors TS to-ui-message-stream.ts's setSourceOutcome/
			// failOutcome: derives the operation-level outcome from the source
			// stream's own finish/abort/error parts (audit row #103).
			sourceOutcome := UIMessageStreamOutcome{Status: UIMessageStreamOutcomeUnknown}
			hasFatalOutcomeFailure := false
			setSourceOutcome := func(newOutcome UIMessageStreamOutcome) {
				if hasFatalOutcomeFailure ||
					sourceOutcome.Status == UIMessageStreamOutcomeCompleted ||
					sourceOutcome.Status == UIMessageStreamOutcomeAborted ||
					newOutcome.Status == UIMessageStreamOutcomeUnknown ||
					(sourceOutcome.Status != UIMessageStreamOutcomeUnknown && newOutcome.Status == UIMessageStreamOutcomeFailed) {
					return
				}
				sourceOutcome = newOutcome
			}
			failSourceOutcome := func(err error) {
				hasFatalOutcomeFailure = true
				sourceOutcome = UIMessageStreamOutcome{Status: UIMessageStreamOutcomeFailed, Error: err}
			}

			onEnd := resolveUIMessageStreamOnEnd(options.OnEnd, options.OnFinish)
			// processingErr is the first chunk the callback state could not apply
			// (TS processUIMessageStream throws a UIMessageStreamError, which
			// errors the stream and becomes the outcome).
			var processingErr error
			// stepEndFailed: an onError that threw while reporting an onStepEnd
			// error. TS: the throw rejects handleUIMessageStreamFinish's own
			// transform, so the stream errors there; that finish-step and every
			// later chunk are not written, and onEnd is not called (neither flush
			// nor cancel runs).
			stepEndFailed := false
			endCalled := false
			callOnEnd := func() {
				if onEnd == nil || endCalled || stepEndFailed {
					return
				}
				endCalled = true
				// TS handleUIMessageStreamFinish passes state.finishReason: the
				// reason of the last finish chunk the message state applied, so
				// none when SendFinish is false or the stream failed before its
				// finish chunk.
				finishReason := types.FinishReason("")
				switch reason := uiState.finishReason.(type) {
				case string:
					finishReason = types.FinishReason(reason)
				case types.FinishReason:
					finishReason = reason
				}
				if processingErr != nil {
					sourceOutcome = UIMessageStreamOutcome{Status: UIMessageStreamOutcomeFailed, Error: processingErr}
				}
				// isCancelled reflects the consumer stopping (ctx cancelled) before
				// the source stream itself declared an outcome; isAborted reflects
				// the source stream's own abort part. Mirrors CreateUIMessageStream
				// above and TS to-ui-message-stream.ts (audit row #10/#103).
				isCancelled := uiConsumerErr(ctx) != nil && sourceOutcome.Status == UIMessageStreamOutcomeUnknown
				finishEvent := map[string]interface{}{
					"isContinuation":  uiState.continuation(),
					"isAborted":       uiState.isAborted || sourceOutcome.Status == UIMessageStreamOutcomeAborted,
					"responseMessage": uiState.responseMessage(),
					"messages":        uiState.messages(),
					"finishReason":    finishReason,
					"outcome":         uiMessageStreamOutcomeMap(sourceOutcome),
				}
				if isCancelled {
					finishEvent["isCancelled"] = true
				}
				// TS handleUIMessageStreamFinish awaits onEnd in the transform's
				// flush/cancel, so an error it throws fails the stream. OnEnd runs
				// from done as well (endOnPanic), where a runtime.Goexit must not skip the close of
				// the channels: isolated, once per stream. The stream's error is the
				// panic value itself when it is an error (uiFaultError).
				if f := guard.CallIsolated(context.Background(), "OnEnd", func() {
					onEnd(finishEvent)
				}, nil); f != nil {
					sendUIStreamErr(errCh, uiFaultError(f))
				}
			}
			finishReason := types.FinishReason("")
			endOnPanic = func(err error) {
				failSourceOutcome(err)
				callOnEnd()
			}

			onStepEnd := resolveUIMessageStreamOnStepEnd(options.OnStepEnd, options.OnStepFinish)
			callOnStepFinish := func() {
				if onStepEnd == nil {
					return
				}
				stepEvent := map[string]interface{}{
					"isContinuation":  uiState.continuation(),
					"responseMessage": uiState.responseMessage(),
					"messages":        uiState.messages(),
				}
				// TS callOnStepFinish catches what onStepEnd throws and reports it
				// through the stream's onError; the stream keeps going. The panic
				// value is the error onError gets, and a panic of that onError
				// fails the stream with its value (uiFaultError). A Goexit in either
				// ends this goroutine, which was started by guard.Go.
				if f := guard.Call("OnStepEnd", func() { onStepEnd(stepEvent) }); f != nil {
					if rf := guard.Call("OnError", func() { onError(uiFaultError(f)) }); rf != nil {
						stepEndFailed = true
						sendUIStreamErr(errCh, uiFaultError(rf))
					}
				}
			}

			safeEnqueue := func(part UIMessageChunk) {
				// A cancelled ctx wins over a ready reader (non-blocking check
				// first, as the CreateUIMessageStream merge does): once the
				// consumer is cancelled nothing more is written, so a part the
				// source produced after the cancellation (StreamText's abort part
				// when the same ctx drives both) is never written, instead of Go's
				// select picking between the two ready cases at random. TS: a
				// cancelled reader receives no further value.
				if ctx.Err() != nil {
					return
				}
				select {
				case <-ctx.Done():
					return
				case out <- part:
				}
			}

			// TS handleUIMessageStreamFinish only processes the chunks (message
			// state, step callbacks) when an end or step-end callback is set.
			processing := onEnd != nil || onStepEnd != nil
			processChunk := func(chunk UIMessageChunk) {
				if processingErr != nil || stepEndFailed {
					return
				}
				if ctx.Err() != nil {
					// A cancelled consumer: TS processes no further chunk (the
					// message state and step callbacks stop with the stream).
					return
				}
				if processing {
					if err := applyUIStateChunk(uiState, chunk, onError); err != nil {
						processingErr = err
						sendUIStreamErr(errCh, err)
						return
					}
					if chunk["type"] == "finish-step" {
						callOnStepFinish()
						if stepEndFailed {
							return
						}
					}
				}
				safeEnqueue(chunk)
			}
			messageMetadataInput := func(part provider.StreamChunk, overrideType string) map[string]interface{} {
				partType := string(part.Type)
				if overrideType != "" {
					partType = overrideType
				} else {
					switch part.Type {
					case provider.ChunkTypeStreamStart:
						partType = "start-step"
					case provider.ChunkTypeFinish, provider.ChunkTypeStreamFinish:
						partType = "finish-step"
					case provider.ChunkTypeText:
						partType = "text-delta"
					case provider.ChunkTypeReasoning:
						partType = "reasoning-delta"
					case provider.ChunkTypeToolResult:
						// A failed tool result is the TS tool-error part.
						if part.ToolResult != nil && part.ToolResult.Error != nil {
							partType = "tool-error"
						}
					}
				}
				metadataPart := part
				metadataPart.Type = provider.ChunkType(partType)
				return map[string]interface{}{
					"type": partType,
					"part": metadataPart,
				}
			}
			// messageMetadataChunk calls MessageMetadata for part and returns the
			// message-metadata chunk to write for it, if any.
			messageMetadataChunk := func(part provider.StreamChunk) UIMessageChunk {
				// The start part's metadata was taken once, for the start chunk
				// sent before the source is read: TS calls messageMetadata once per
				// part, so the source's own start part does not call it again.
				if options.MessageMetadata == nil || part.Type == provider.ChunkTypeStart {
					return nil
				}
				// Go-only bookkeeping markers are not TS TextStreamParts, so
				// TS messageMetadata never sees them (harness-stream-text-result.ts
				// enqueues no such part).
				if part.Type == provider.ChunkTypeResponseMetadata || part.Type == provider.ChunkTypeFirstChunk {
					return nil
				}
				input := messageMetadataInput(part, "")
				partType, _ := input["type"].(string)
				metadata := options.MessageMetadata(input)
				if metadata != nil && partType != "start" && partType != "finish" {
					return UIMessageChunk{
						"type":            "message-metadata",
						"messageMetadata": metadata,
					}
				}
				return nil
			}
			processMessageMetadata := func(part provider.StreamChunk) {
				if metadataChunk := messageMetadataChunk(part); metadataChunk != nil {
					processChunk(metadataChunk)
				}
			}

			startMessageID, hasStartMessageID := streamMessageID, hasStreamMessageID
			if !hasStartMessageID {
				startMessageID, hasStartMessageID = callbackMessageID, hasCallbackMessageID
			}
			// writeStart writes the UI "start" chunk for a start part (TS
			// toUIMessageChunk 'start': messageMetadata, then messageId), calling
			// messageMetadata once for it even when SendStart is false.
			writeStart := func() {
				var startMetadata map[string]interface{}
				if options.MessageMetadata != nil {
					startMetadata = options.MessageMetadata(messageMetadataInput(provider.StreamChunk{Type: provider.ChunkType("start")}, "start"))
				}
				if !sendStart {
					return
				}
				startEvent := map[string]interface{}{
					"type": "start",
				}
				if hasStartMessageID {
					startEvent["messageId"] = startMessageID
				}
				if startMetadata != nil {
					startEvent["messageMetadata"] = startMetadata
				}
				processChunk(startEvent)
			}

			// oneToOne: the source's first part is a ChunkTypeStart part, so it is
			// a StreamText-shaped TextStreamPart sequence (StreamText,
			// NewStreamTextResultFromParts, harness streams, or a caller's own
			// part slice). TS toUIMessageStream maps such a source one to one:
			// the start part writes the start chunk, the finish part writes the
			// finish chunk where it occurs, and the end of the source adds
			// nothing (no closing of open blocks, no finish-step or finish, no
			// incomplete-stream error). A raw provider stream never starts with
			// a start part and keeps Go's framing below (owner ruling
			// 2026-10-30, option (a)).
			oneToOne := false
			var peeked *provider.StreamChunk
			var peekedErr error
			hasPeeked := false
			select {
			case <-ctx.Done():
			default:
				first, err := stream.Next()
				hasPeeked = true
				peekedErr = err
				if err == nil && first != nil {
					firstCopy := *first
					peeked = &firstCopy
					oneToOne = first.Type == provider.ChunkTypeStart
				}
			}
			if !oneToOne {
				writeStart()
			}

			sawTerminal := false
			sawFinishChunk := false
			sawOutput := false
			// allowStepStartUI dedupes the UI "start-step" part within one step
			// boundary: a stream produced by stream.go's own StreamText loop now
			// carries BOTH the genuine, once-per-step ChunkTypeStartStep chunk
			// AND (when a provider surfaces pre-stream warnings) the older
			// ChunkTypeStreamStart chunk that used to be this package's only
			// source for the "start-step" UI part before ChunkTypeStartStep
			// existed — both map to "start-step". Only the first of either
			// within a step boundary is converted; see the dedup switch below
			// for why "finish-step" is handled differently (not deduped against
			// itself the same way).
			allowStepStartUI := true
			// sawStepFinishStep tracks whether a genuine ChunkTypeFinishStep has
			// already closed the current step boundary. stream.go's own
			// StreamText loop (and the harness bridge) always emits an explicit
			// ChunkTypeFinishStep before the call-level ChunkTypeFinish that
			// follows it, so ChunkTypeFinish must NOT also convert to its own
			// "finish-step" UI part in that case — TS's to-ui-message-chunk.ts
			// maps 'finish-step' and 'finish' to two fully independent UI part
			// types, and a 'finish' part never produces "finish-step". But a
			// bare/raw provider stream with no separate ChunkTypeFinishStep at
			// all (e.g. a hand-built StreamTextResult, or any TextStream fed
			// straight into ToUIMessageStream without going through stream.go's
			// own multi-step processStream loop) has only ChunkTypeFinish as its
			// single step-and-call boundary signal, so in that case it must
			// still convert to "finish-step" the same way a genuine
			// ChunkTypeFinishStep would (existing, pinned contract — see
			// TestStreamTextResult_ToUIMessageStream_OptionsAndCallbacks and
			// TestToUIMessageStream_MessageMetadataReceivesUIPartTypes). Reset to
			// false on every ChunkTypeStartStep/ChunkTypeStreamStart (a new step
			// boundary starting) so a multi-step external/harness stream whose
			// LAST step has no explicit ChunkTypeFinishStep of its own (only a
			// terminal ChunkTypeFinish that carries that step's own new content —
			// see stream_external.go's consumeExternalParts doc comment) still
			// gets its own "finish-step" instead of being wrongly suppressed by
			// an earlier step's ChunkTypeFinishStep (see
			// TestNewStreamTextResultFromParts_ToUIMessageStream).
			sawStepFinishStep := false
			// announcedApprovals holds the approval IDs whose tool-approval-request
			// part the source already carried. StreamText sends the request and
			// response parts itself, then the approved call's tool-result (which
			// still records its ApprovalStatus); TS maps that result to the
			// tool-output chunk only, so the result must not expand into a second
			// request/response pair.
			announcedApprovals := map[string]bool{}
			// sawStartStepChunk marks a source that carries genuine
			// ChunkTypeStartStep parts: a StreamText or NewStreamTextResultFromParts
			// full stream, whose ChunkTypeFinish is always the TS call-level
			// 'finish' part. TS to-ui-message-chunk.ts maps 'finish' to the UI
			// "finish" part only: no "finish-step", and no closing of text or
			// reasoning blocks (a harness turn suspended mid-step ends with a
			// bare 'finish' after its open step was discarded, and leaves those
			// blocks open for the next slice). Only a raw provider stream, which
			// has no ChunkTypeStartStep, still treats ChunkTypeFinish as its
			// step boundary.
			sawStartStepChunk := false
			endedWithCallFinish := false
			// callFinishPart is the source's last ChunkTypeFinish: the TS 'finish'
			// part messageMetadata sees carries the call's finishReason,
			// rawFinishReason and totalUsage.
			var callFinishPart *provider.StreamChunk
			// lastPartErr is the error of the source's previous part when it was
			// an error part carrying one, else nil (the value, not the part: a
			// TextStream may reuse the chunk it returned).
			var lastPartErr error
			// lastPartAbort: the source's previous part was an abort part;
			// sawAbortPart: any part was.
			lastPartAbort := false
			sawAbortPart := false
			// invalidToolCallIDs: client tool calls streamed as invalid. TS
			// toUIMessageStream skips the tool-error StreamText injects after an
			// invalid call, so onError runs once, with the call's own error
			// (tool-input-error).
			invalidToolCallIDs := map[string]bool{}
			// When tool errors are redacted a failed tool call has two error
			// texts: the model receives getErrorMessage(error) with the next
			// step, and the UI receives the OnError result. Reasoning from a
			// later step was produced after the model read its text, so UI
			// messages that contain both no longer reproduce the history that
			// reasoning belongs to (TS ceeee29f9a).
			var mismatchedToolCallIDInCurrentStep, mismatchedToolCallIDInEarlierStep string
			hasWarnedAboutToolErrorMismatch := false
			activeTextIDs := &orderedIDSet{}
			activeReasoningIDs := &orderedIDSet{}
			textID := ""
			reasoningID := ""
			textSeq := 0
			reasoningSeq := 0
			ensureTextStart := func(id string) string {
				if id == "" {
					if textID == "" {
						textSeq++
						textID = fmt.Sprintf("text-%d", textSeq)
					}
					id = textID
				}
				if !activeTextIDs.has(id) {
					activeTextIDs.add(id)
					processChunk(UIMessageChunk{"type": "text-start", "id": id})
				}
				return id
			}
			ensureReasoningStart := func(id string) string {
				if id == "" {
					if reasoningID == "" {
						reasoningSeq++
						reasoningID = fmt.Sprintf("reasoning-%d", reasoningSeq)
					}
					id = reasoningID
				}
				if !activeReasoningIDs.has(id) {
					activeReasoningIDs.add(id)
					processChunk(UIMessageChunk{"type": "reasoning-start", "id": id})
				}
				return id
			}
			closeOpenParts := func() {
				for _, id := range activeTextIDs.snapshot() {
					processChunk(UIMessageChunk{"type": "text-end", "id": id})
					activeTextIDs.remove(id)
				}
				if sendReasoning {
					for _, id := range activeReasoningIDs.snapshot() {
						processChunk(UIMessageChunk{"type": "reasoning-end", "id": id})
						activeReasoningIDs.remove(id)
					}
				} else {
					activeReasoningIDs.clear()
				}
			}
			for {
				if processingErr != nil || stepEndFailed {
					callOnEnd()
					return
				}
				select {
				case <-ctx.Done():
					sendUIStreamErr(errCh, ctx.Err())
					callOnEnd()
					return
				default:
				}
				var chunk *provider.StreamChunk
				var err error
				if hasPeeked {
					chunk, err = peeked, peekedErr
					hasPeeked, peeked, peekedErr = false, nil, nil
				} else {
					chunk, err = stream.Next()
				}
				if consumerErr := uiConsumerErr(ctx); consumerErr != nil {
					// The consumer was cancelled while the read was in flight:
					// the part it returned (StreamText's abort part, or the ctx
					// error of a source on the same ctx) is not processed, so
					// OnEnd always reports the cancellation (isCancelled), not an
					// abort that was never written. TS: a cancelled reader
					// cancels the pipeline, and handleUIMessageStreamFinish's
					// cancel calls onEnd without processing another chunk.
					sendUIStreamErr(errCh, consumerErr)
					callOnEnd()
					return
				}
				if err != nil {
					if err == io.EOF {
						break
					}
					if isAbortErr(ctx, err) {
						setSourceOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeAborted})
						if lastPartAbort {
							// A StreamText run TS ends with an `abort` part closes
							// its Go stream with the abort error after the part:
							// TS's source ends normally there, so the part's own
							// abort chunk is the only one.
							callOnEnd()
							return
						}
						abortPart := provider.StreamChunk{Type: provider.ChunkTypeAbort}
						abortChunk := UIMessageChunk{"type": "abort"}
						if reason := abortReasonMessage(err); reason != "" {
							abortPart.AbortReason = reason
							abortChunk["reason"] = reason
						}
						processChunk(abortChunk)
						processMessageMetadata(abortPart)
						callOnEnd()
						return
					}
					sendUIStreamErr(errCh, err)
					// A StreamText run that TS ends with an `error` part (a model
					// call that fails to open, a failed step preparation, a model
					// stream without output) closes its Go stream with that same
					// error after the part. TS's source stream ends normally
					// there, so the part's own error chunk is the only one and
					// the outcome stays the part's failed outcome.
					if lastPartErr == nil || !errwalk.Is(err, lastPartErr) {
						failSourceOutcome(err)
						appendErrorChunk(onError, safeEnqueue, err)
					}
					callOnEnd()
					return
				}
				lastPartErr = nil
				if chunk.Type == provider.ChunkTypeError {
					lastPartErr = chunk.Err
				}
				lastPartAbort = chunk.Type == provider.ChunkTypeAbort
				if lastPartAbort {
					sawAbortPart = true
				}

				if chunk.Type == provider.ChunkTypeFinish || chunk.Type == provider.ChunkTypeFinishStep {
					sawTerminal = true
					sawFinishChunk = true
					finishReason = chunk.FinishReason
				}
				// The source outcome only goes Completed on the call-level,
				// once-only ChunkTypeFinish — not on a per-step ChunkTypeFinishStep
				// — because setSourceOutcome's guard ignores any update once the
				// outcome is Completed, and an intermediate step's finish-step
				// must not block a later real error in the same call from being
				// recorded as Failed.
				if chunk.Type == provider.ChunkTypeFinish {
					setSourceOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeCompleted})
					finishPart := *chunk
					callFinishPart = &finishPart
				}
				if chunk.Type == provider.ChunkTypeAbort {
					// TS: part.type === 'abort' → setSourceOutcome aborted.
					setSourceOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeAborted})
				}
				if chunk.Type == provider.ChunkTypeError {
					sawTerminal = true
					if finishReason == "" {
						finishReason = types.FinishReasonError
					}
					setSourceOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeFailed, Error: streamChunkError(chunk)})
				}
				if isModelOutputChunkType(chunk.Type) {
					sawOutput = true
				}
				// A StreamText-shaped source maps every text-delta, an empty one
				// included (TS toUIMessageChunk 'text-delta'; StreamText's output
				// stage drops empty deltas of the step's first text block only).
				// A raw provider stream's empty delta is a UI text-delta only
				// when it carries provider metadata (e.g. a Gemini thought
				// signature).
				if !oneToOne && chunk.Type == provider.ChunkTypeText && chunk.Text == "" && len(chunk.ProviderMetadata) == 0 {
					continue
				}
				if oneToOne && chunk.Type == provider.ChunkTypeStart {
					writeStart()
					continue
				}
				if oneToOne && chunk.Type == provider.ChunkTypeFinish {
					// TS 'finish': the call-level finish chunk, where it occurs,
					// with the messageMetadata of the finish part itself.
					var metadata map[string]interface{}
					if options.MessageMetadata != nil {
						finishPart := *chunk
						finishPart.Type = provider.ChunkType("finish")
						metadata = options.MessageMetadata(messageMetadataInput(finishPart, "finish"))
					}
					allowStepStartUI = true
					if sendFinish {
						finishEvent := map[string]interface{}{"type": "finish"}
						if chunk.FinishReason != "" {
							// TS finishReason: undefined is not serialized (the abort
							// `finish` of a WorkflowAgent run has none).
							finishEvent["finishReason"] = string(chunk.FinishReason)
						}
						if metadata != nil {
							finishEvent["messageMetadata"] = metadata
						}
						processChunk(finishEvent)
					}
					continue
				}
				if chunk.Type == provider.ChunkTypeStartStep {
					sawStartStepChunk = true
				}
				callLevelFinish := chunk.Type == provider.ChunkTypeFinish && sawStartStepChunk
				if callLevelFinish {
					endedWithCallFinish = true
				}
				chunkForConversion := *chunk
				if chunk.Type == provider.ChunkTypeToolApprovalRequest && chunk.ToolApprovalRequest != nil {
					announcedApprovals[chunk.ToolApprovalRequest.ApprovalID] = true
				}
				if chunk.Type == provider.ChunkTypeToolResult && chunk.ToolResult != nil &&
					chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusApproved {
					approvalID := chunk.ToolResult.ApprovalID
					if approvalID == "" {
						approvalID = chunk.ToolResult.ToolCallID
					}
					if announcedApprovals[approvalID] {
						result := *chunk.ToolResult
						result.ApprovalStatus = ""
						// The locally executed output of an approved call has no
						// providerExecuted flag in TS (it came from the call).
						if !result.ProviderExecuted {
							result.ProviderExecutedSet = false
						}
						chunkForConversion.ToolResult = &result
					}
				}
				switch chunk.Type {
				case provider.ChunkTypeTextStart:
					id := chunk.ID
					if id == "" {
						textSeq++
						id = fmt.Sprintf("text-%d", textSeq)
						textID = id
					}
					activeTextIDs.add(id)
					chunkForConversion.ID = id
				case provider.ChunkTypeText:
					chunkForConversion.ID = ensureTextStart(chunk.ID)
				case provider.ChunkTypeTextEnd:
					id := chunk.ID
					if id == "" {
						id = textID
					}
					chunkForConversion.ID = id
					activeTextIDs.remove(id)
					if id == textID {
						textID = ""
					}
				case provider.ChunkTypeReasoningStart:
					if !sendReasoning {
						break
					}
					id := chunk.ID
					if id == "" {
						reasoningSeq++
						id = fmt.Sprintf("reasoning-%d", reasoningSeq)
						reasoningID = id
					}
					activeReasoningIDs.add(id)
					chunkForConversion.ID = id
				case provider.ChunkTypeReasoning:
					if sendReasoning {
						chunkForConversion.ID = ensureReasoningStart(chunk.ID)
					}
				case provider.ChunkTypeReasoningEnd:
					if !sendReasoning {
						break
					}
					id := chunk.ID
					if id == "" {
						id = reasoningID
					}
					chunkForConversion.ID = id
					activeReasoningIDs.remove(id)
					if id == reasoningID {
						reasoningID = ""
					}
				case provider.ChunkTypeFinish, provider.ChunkTypeFinishStep:
					// The finish-step of an aborted WorkflowAgent run is TS
					// closeOutput's: it leaves open text, reasoning and tool-input
					// parts open.
					if !callLevelFinish && (abortWrap == nil || !abortWrap.synthetic) {
						closeOpenParts()
					}
				}

				// Dedupe the "start-step" UI part within one step boundary (see
				// allowStepStartUI's doc comment above): a stream produced by
				// stream.go's own StreamText loop now carries the genuine,
				// once-per-step ChunkTypeStartStep chunk in addition to a
				// provider's own ChunkTypeStreamStart chunk (when it has
				// pre-stream warnings) — both map to "start-step" — so only the
				// first of either within a step boundary is converted.
				//
				// ChunkTypeFinish is skipped here ONLY when a genuine
				// ChunkTypeFinishStep already closed the current step boundary
				// (sawStepFinishStep, see its doc comment above): TS's
				// to-ui-message-chunk.ts maps 'finish-step' and 'finish' to two
				// completely independent UI part types, so once a real
				// "finish-step" has already been produced for this step, the
				// call-level ChunkTypeFinish that follows it must not ALSO
				// convert to another one — its own UI "finish" part
				// (finishReason + messageMetadata) is synthesized once below,
				// after the loop ends, from finishReason (kept up to date by
				// every ChunkTypeFinish/ChunkTypeFinishStep chunk above). See
				// TestToUIMessageStream_MultiStepFinishStepAndFinishCounts and
				// pkg/workflow/harness_test.go, whose want slices assert exactly
				// one "finish-step" per real step. ChunkTypeStreamFinish is
				// Go-only and always immediately follows a real ChunkTypeFinish,
				// so it is skipped unconditionally.
				skipStepBoundaryDup := false
				switch chunk.Type {
				case provider.ChunkTypeStartStep, provider.ChunkTypeStreamStart:
					// A new step boundary starts: reset sawStepFinishStep so a
					// later step's own terminal ChunkTypeFinish (with no
					// explicit ChunkTypeFinishStep of its own — see
					// TestNewStreamTextResultFromParts_ToUIMessageStream) is not
					// wrongly skipped because an EARLIER step's FinishStep set
					// the flag.
					sawStepFinishStep = false
					if allowStepStartUI {
						allowStepStartUI = false
					} else {
						skipStepBoundaryDup = true
					}
				case provider.ChunkTypeFinishStep:
					allowStepStartUI = true
					sawStepFinishStep = true
				case provider.ChunkTypeFinish:
					allowStepStartUI = true
					if sawStepFinishStep || callLevelFinish {
						skipStepBoundaryDup = true
					}
				case provider.ChunkTypeStreamFinish:
					skipStepBoundaryDup = true
				}
				if !skipStepBoundaryDup {
					// TS calls messageMetadata for the part before toUIMessageChunk
					// (which calls onError for error and tool-error parts).
					if chunk.Type == provider.ChunkTypeToolCall && chunk.ToolCall != nil && chunk.ToolCall.Invalid {
						invalidToolCallIDs[chunk.ToolCall.ID] = true
					}
					isInvalidToolCallError := false
					if chunk.Type == provider.ChunkTypeToolResult && chunk.ToolResult != nil && chunk.ToolResult.Error != nil &&
						!chunk.ToolResult.ProviderExecuted && invalidToolCallIDs[chunk.ToolResult.ToolCallID] {
						delete(invalidToolCallIDs, chunk.ToolResult.ToolCallID)
						isInvalidToolCallError = true
					}
					metadataChunk := messageMetadataChunk(*chunk)
					var converted []UIMessageChunk
					if !isInvalidToolCallError {
						converted = toUIMessageChunks(chunkForConversion, options)
					}
					switch {
					case chunk.Type == provider.ChunkTypeStartStep || chunk.Type == provider.ChunkTypeStreamStart:
						// the model receives the tool errors of a step with the next step
						if mismatchedToolCallIDInEarlierStep == "" {
							mismatchedToolCallIDInEarlierStep = mismatchedToolCallIDInCurrentStep
						}
						mismatchedToolCallIDInCurrentStep = ""
					case len(converted) > 0 && (converted[0]["type"] == "tool-output-error" || converted[0]["type"] == "tool-input-error") &&
						((chunk.Type == provider.ChunkTypeToolResult && chunk.ToolResult != nil && !chunk.ToolResult.ProviderExecuted) ||
							(chunk.Type == provider.ChunkTypeToolCall && chunk.ToolCall != nil && !chunk.ToolCall.ProviderExecuted)):
						var toolCallID string
						var toolErr error
						if chunk.Type == provider.ChunkTypeToolResult {
							toolCallID, toolErr = chunk.ToolResult.ToolCallID, chunk.ToolResult.Error
						} else {
							toolCallID, toolErr = chunk.ToolCall.ID, chunk.ToolCall.Error
						}
						if errorText, _ := converted[0]["errorText"].(string); errorText != providerutils.ToolErrorText(toolErr) && mismatchedToolCallIDInCurrentStep == "" {
							mismatchedToolCallIDInCurrentStep = toolCallID
						}
					case len(converted) > 0 && converted[0]["type"] == "reasoning-start" && mismatchedToolCallIDInEarlierStep != "" && !hasWarnedAboutToolErrorMismatch:
						hasWarnedAboutToolErrorMismatch = true
						LogWarnings(LogWarningsOptions{Warnings: []types.Warning{{
							Type: "other",
							Message: `The error text sent to the UI for tool call "` + mismatchedToolCallIDInEarlierStep + `" differs from the error text the model received, ` +
								"and reasoning from a later step was sent to the UI. " +
								"Converting these UI messages back to model messages changes the tool result. " +
								"Models that bind reasoning to the preceding messages (for example Anthropic models with preserved thinking) reject that history. " +
								"See https://ai-sdk.dev/docs/ai-sdk-ui/chatbot-tool-usage#tool-error-text-and-message-history",
						}}})
					}
					if chunk.Type == provider.ChunkTypeFinish || chunk.Type == provider.ChunkTypeFinishStep {
						// Apply step metadata before the finish-step boundary, so
						// the OnStepEnd snapshot includes it (TS #22268).
						if metadataChunk != nil {
							processChunk(metadataChunk)
						}
						for _, uiChunk := range converted {
							processChunk(uiChunk)
						}
					} else {
						for _, uiChunk := range converted {
							processChunk(uiChunk)
						}
						if metadataChunk != nil {
							processChunk(metadataChunk)
						}
					}
				}
			}

			if oneToOne || (!sawTerminal && options.PartialStream) {
				callOnEnd()
				return
			}
			if !sawTerminal && sawAbortPart {
				// TS writes the abort part's chunk and nothing after it: an
				// aborted source is not an incomplete one, and has no finish.
				callOnEnd()
				return
			}
			if !sawTerminal {
				if !sawOutput {
					err := newIncompleteModelStreamError()
					setSourceOutcome(UIMessageStreamOutcome{Status: UIMessageStreamOutcomeFailed, Error: err})
					appendErrorChunk(onError, processChunk, err)
					processMessageMetadata(provider.StreamChunk{
						Type: provider.ChunkTypeError,
						Text: err.Error(),
					})
					callOnEnd()
					return
				}
				finishReason = types.FinishReasonOther
			}
			if !endedWithCallFinish {
				closeOpenParts()
			}
			if !sawFinishChunk && finishReason != "" {
				processMessageMetadata(provider.StreamChunk{
					Type:         provider.ChunkTypeFinish,
					FinishReason: finishReason,
				})
				processChunk(UIMessageChunk{"type": "finish-step"})
			}
			var finishMetadata map[string]interface{}
			if options.MessageMetadata != nil {
				finishPart := provider.StreamChunk{}
				if callFinishPart != nil {
					finishPart = *callFinishPart
				}
				finishPart.Type = provider.ChunkType("finish")
				finishPart.FinishReason = finishReason
				finishMetadata = options.MessageMetadata(messageMetadataInput(finishPart, "finish"))
			}
			// TS writes the finish chunk for the source's `finish` part only: a
			// StreamText run that ends without one (a later step that failed to
			// prepare or open ends with its error part) gets none. A raw
			// provider stream has no call-level finish part, so its end writes
			// one.
			if sendFinish && (endedWithCallFinish || !sawStartStepChunk) {
				finishEvent := map[string]interface{}{"type": "finish"}
				if finishReason != "" {
					// TS finishReason is optional: undefined is not serialized.
					finishEvent["finishReason"] = string(finishReason)
				}
				if finishMetadata != nil {
					finishEvent["messageMetadata"] = finishMetadata
				}
				processChunk(finishEvent)
			}
			callOnEnd()
		}()
	}, func(f *guard.Fault) {
		if f != nil {
			failure := uiFaultError(f)
			sendUIStreamErr(errCh, failure)
			if endOnPanic != nil {
				endOnPanic(failure)
			}
		}
		// TS toUIMessageStream releases the source reader after the stream
		// completed, failed or was cancelled: the Go release is Close, done
		// before the channels close so a reader that saw the end sees it.
		if stream != nil {
			_ = stream.Close()
		}
		close(errCh)
		close(out)
	})
	return out, errCh
}

// ToUIMessageChunk converts a single StreamText part into a UI message chunk
// (TS toUIMessageChunk): ChunkTypeStart and ChunkTypeFinish give the start and
// finish chunks (none with SendStart / SendFinish false), ChunkTypeFinishStep
// gives finish-step. The boolean return is false for stream parts that do not
// produce UI message chunks, matching TypeScript's undefined result.
func ToUIMessageChunk(part provider.StreamChunk, opts UIMessageStreamResultOptions) (UIMessageChunk, bool) {
	if part.Type == provider.ChunkTypeStart {
		// TS toUIMessageChunk 'start': undefined when sendStart is false, else
		// the start chunk with the message metadata and responseMessageId.
		if !boolOption(opts.SendStart, true) {
			return nil, false
		}
		chunk := UIMessageChunk{"type": "start"}
		if opts.MessageMetadata != nil {
			if metadata := opts.MessageMetadata(map[string]interface{}{"type": "start", "part": part}); metadata != nil {
				chunk["messageMetadata"] = metadata
			}
		}
		if opts.ResponseMessageID != "" {
			chunk["messageId"] = opts.ResponseMessageID
		}
		return chunk, true
	}
	if part.Type == provider.ChunkTypeFinish {
		// A single part is read in the StreamText part model, where
		// ChunkTypeFinish is the call-level finish (the step end is
		// ChunkTypeFinishStep), as TS toUIMessageChunk's 'finish': undefined
		// when sendFinish is false, else the finish chunk with the finish
		// reason and the message metadata. ToUIMessageStream keeps mapping a
		// raw provider stream's finish to finish-step.
		if !boolOption(opts.SendFinish, true) {
			return nil, false
		}
		chunk := UIMessageChunk{"type": "finish"}
		if part.FinishReason != "" {
			chunk["finishReason"] = string(part.FinishReason)
		}
		if opts.MessageMetadata != nil {
			if metadata := opts.MessageMetadata(map[string]interface{}{"type": "finish", "part": part}); metadata != nil {
				chunk["messageMetadata"] = metadata
			}
		}
		return chunk, true
	}
	chunks := toUIMessageChunks(part, opts)
	if len(chunks) == 0 {
		return nil, false
	}
	// StreamText emits approval requests and responses as standalone parts.
	// For an approved result, return the output independently of those parts.
	if part.Type == provider.ChunkTypeToolResult {
		last := chunks[len(chunks)-1]
		switch last["type"] {
		case "tool-output-available", "tool-output-error":
			return last, true
		}
	}
	return chunks[0], true
}

func toUIMessageChunks(part provider.StreamChunk, opts UIMessageStreamResultOptions) []UIMessageChunk {
	onError := getDefaultMessageErrorHandler(opts.OnError)
	sendReasoning := boolOption(opts.SendReasoning, true)
	sendSources := boolOption(opts.SendSources, false)
	switch part.Type {
	case provider.ChunkTypeStreamStart:
		return []UIMessageChunk{{"type": "start-step"}}
	case provider.ChunkTypeFinish, provider.ChunkTypeFinishStep:
		// A bare/raw provider stream (no separate ChunkTypeFinishStep, e.g. a
		// hand-built StreamTextResult or a TextStream fed straight into
		// ToUIMessageStream without going through stream.go's own multi-step
		// processStream loop) has only ChunkTypeFinish as its single
		// step-and-call boundary signal, so it must still map to "finish-step"
		// here (see TestStreamTextResult_ToUIMessageStream_OptionsAndCallbacks,
		// TestToUIMessageStream_MessageMetadataReceivesUIPartTypes). When a
		// real per-step ChunkTypeFinishStep already closed the step, the main
		// loop's dedup switch skips calling this function for the subsequent
		// call-level ChunkTypeFinish entirely (see sawStepFinishStep below),
		// so this case is never reached redundantly for that chunk.
		return []UIMessageChunk{{"type": "finish-step"}}
	case provider.ChunkTypeAbort:
		chunk := UIMessageChunk{"type": "abort"}
		if part.AbortReason != "" {
			chunk["reason"] = part.AbortReason
		}
		return []UIMessageChunk{chunk}
	}

	chunks := convertProviderChunkToUIMessageChunks(part, resultChunkConversionOptions{
		SendReasoning:    sendReasoning,
		SendSources:      sendSources,
		OnError:          onError,
		RedactToolErrors: redactToolErrors(opts),
		Tools:            opts.Tools,
	})
	return chunks
}

// redactToolErrors resolves the RedactToolErrors option: an OnError that is
// set keeps handling the error text of failed tool calls, as it did before
// they stopped being redacted by default.
func redactToolErrors(opts UIMessageStreamResultOptions) bool {
	if opts.RedactToolErrors != nil {
		return *opts.RedactToolErrors
	}
	return opts.OnError != nil
}

func responseUIMessageID(options UIMessageStreamResultOptions) string {
	id, _ := responseUIMessageIDOK(options)
	return id
}

// responseUIMessageIDOK is TS getResponseUIMessageId as toUIMessageStream
// calls it (only when generateMessageId is set; the Go-only
// ResponseMessageID wins): no original messages give no id, a last
// assistant message gives its id (none when it has no id), otherwise the
// generator's id. ok is false where TS has undefined, so an empty id is
// still an id.
func responseUIMessageIDOK(options UIMessageStreamResultOptions) (string, bool) {
	if options.ResponseMessageID != "" {
		return options.ResponseMessageID, true
	}
	if options.OriginalMessages == nil {
		return "", false
	}
	if last, ok := lastAssistantUIMessage(options.OriginalMessages); ok {
		id, hasID := last["id"].(string)
		return id, hasID
	}
	if options.GenerateMessageID != nil {
		return options.GenerateMessageID(), true
	}
	return "", false
}

// lastAssistantUIMessage returns the last original message when it is an
// assistant message (the one a response continues).
func lastAssistantUIMessage(original []UIMessageChunk) (UIMessageChunk, bool) {
	if len(original) == 0 {
		return nil, false
	}
	last := original[len(original)-1]
	if role, _ := last["role"].(string); role == "assistant" {
		return last, true
	}
	return nil, false
}

type uiMessageCallbackState struct {
	originalMessages []UIMessageChunk
	message          UIMessageChunk
	isContinuation   bool
	// lastMessageID is the id of the continued assistant message.
	lastMessageID   string
	isAborted       bool
	finishReason    interface{}
	activeText      map[string]UIMessageChunk
	activeReasoning map[string]UIMessageChunk
	partialTools    map[string]*uiPartialToolCall

	// resetOnMessageIDChange discards the seeded message (parts, metadata and
	// in-flight part state) when a start chunk carries a different message
	// ID, so a resumed stream for another response does not adopt content
	// from an unrelated assistant turn. Mirrors TS processUIMessageStream's
	// resetStateOnMessageIdChange.
	resetOnMessageIDChange bool

	// resetOnFirstStart rebuilds the message from empty state on the first
	// start chunk only (TS resetStateOnFirstMessageStart: a transport that
	// replays a response from the beginning with the same ID). sawStart
	// records that a start chunk was applied; startReset that the last start
	// chunk reset the state (TS then writes a snapshot).
	resetOnFirstStart bool
	sawStart          bool
	startReset        bool

	// onToolCall receives each tool-input-available chunk of a tool that is
	// not provider-executed, after the part was updated (TS onToolCall);
	// onData receives each data chunk, transient ones included (TS onData).
	// Only the UI message reader sets them.
	onToolCall func(toolCall UIMessageChunk)
	onData     func(dataPart UIMessageChunk)

	// dataSchemas validate data chunks by name (without the `data-` prefix)
	// before they are applied (TS dataPartSchemas). Only the UI message reader
	// sets it.
	dataSchemas map[string]schema.Schema

	// metadataSchema validates the merged message metadata on the start,
	// finish and message-metadata chunks (TS messageMetadataSchema). Only the
	// UI message reader sets it.
	metadataSchema schema.Schema
}

type uiPartialToolCall struct {
	text         string
	toolName     string
	dynamic      bool
	title        interface{}
	toolMetadata interface{}
	// inputEncoding is "text" when the input deltas are raw text rather than
	// partial JSON (TS partialToolCalls[].inputEncoding).
	inputEncoding string
}

func newUIMessageCallbackState(original []UIMessageChunk, messageID string) *uiMessageCallbackState {
	state := &uiMessageCallbackState{
		originalMessages: append([]UIMessageChunk(nil), original...),
		message: UIMessageChunk{
			"id":    messageID,
			"role":  "assistant",
			"parts": []interface{}{},
		},
		activeText:      map[string]UIMessageChunk{},
		activeReasoning: map[string]UIMessageChunk{},
		partialTools:    map[string]*uiPartialToolCall{},
	}
	if len(original) > 0 {
		last := original[len(original)-1]
		if role, _ := last["role"].(string); role == "assistant" {
			state.isContinuation = true
			state.lastMessageID = stringValue(last["id"])
			state.message = cloneUIMessageChunk(last)
			if _, ok := state.message["parts"]; !ok {
				state.message["parts"] = []interface{}{}
			}
			state.partialTools = seedPartialToolCalls(state.message)
		}
	}
	return state
}

// seedPartialToolCalls reconstructs the partial-tool-call accumulator for
// any tool part in message's last step that is still in the
// "input-streaming" state, keyed by toolCallId. This lets a resumed stream
// continue a "tool-input-delta" sequence for a tool call that was already
// partially streamed before a disconnect (the part's "rawInput" carries the
// accumulated raw text) -- the part itself was hydrated from persisted
// history, so no "tool-input-start" chunk precedes the resumed deltas.
// Mirrors TS process-ui-message-stream.ts's createStreamingUIMessageState
// (audit: TS #21480).
func seedPartialToolCalls(message UIMessageChunk) map[string]*uiPartialToolCall {
	partials := map[string]*uiPartialToolCall{}
	parts := uiParts(message)
	start := currentStepStartIndex(parts)
	for _, raw := range parts[start:] {
		part := asUIPartChunk(raw)
		if !isToolPartChunk(part) || stringValue(part["state"]) != "input-streaming" {
			continue
		}
		toolCallID := stringValue(part["toolCallId"])
		if toolCallID == "" {
			continue
		}
		toolName, dynamic := toolInfoFromPart(part)
		partials[toolCallID] = &uiPartialToolCall{
			text:          stringValue(part["rawInput"]),
			toolName:      toolName,
			dynamic:       dynamic,
			title:         part["title"],
			toolMetadata:  part["toolMetadata"],
			inputEncoding: stringValue(part["inputEncoding"]),
		}
	}
	return partials
}

func (s *uiMessageCallbackState) responseMessage() UIMessageChunk {
	return cloneUIMessageChunk(s.message)
}

// continuation reports whether the response continues the last original
// assistant message: TS `state.message.id === lastMessage?.id`, so a start
// chunk that gives the response another id ends the continuation.
func (s *uiMessageCallbackState) continuation() bool {
	return s.isContinuation && stringValue(s.message["id"]) == s.lastMessageID
}

func (s *uiMessageCallbackState) messages() []UIMessageChunk {
	messages := append([]UIMessageChunk(nil), s.originalMessages...)
	if s.continuation() && len(messages) > 0 {
		messages = messages[:len(messages)-1]
	}
	messages = append(messages, s.responseMessage())
	return messages
}

func (s *uiMessageCallbackState) apply(chunk UIMessageChunk, onError func(error) string) {
	chunkType, _ := chunk["type"].(string)
	switch chunkType {
	case "start":
		// TS `chunk.messageId != null`: an empty id is still applied.
		id, hasID := chunk["messageId"].(string)
		reset := (s.resetOnFirstStart && !s.sawStart) ||
			(s.resetOnMessageIDChange && hasID && id != stringValue(s.message["id"]))
		s.sawStart = true
		s.startReset = reset
		if reset {
			// TS keeps the message ID when the replay does not carry one.
			resetID := stringValue(s.message["id"])
			if hasID {
				resetID = id
			}
			s.message = UIMessageChunk{"id": resetID, "role": "assistant", "parts": []interface{}{}}
			s.activeText = map[string]UIMessageChunk{}
			s.activeReasoning = map[string]UIMessageChunk{}
			s.partialTools = map[string]*uiPartialToolCall{}
			s.finishReason = nil
			s.isContinuation = false
		}
		if hasID {
			s.message["id"] = id
		}
		if !s.applyMetadata(chunk, onError) {
			return
		}
	case "finish":
		if reason := chunk["finishReason"]; reason != nil {
			s.finishReason = reason
		}
		if !s.applyMetadata(chunk, onError) {
			return
		}
	case "message-metadata":
		if !s.applyMetadata(chunk, onError) {
			return
		}
	case "abort":
		s.isAborted = true
	case "text-start":
		id, _ := chunk["id"].(string)
		part := UIMessageChunk{"type": "text", "text": "", "state": "streaming"}
		copyIfPresent(part, chunk, "providerMetadata", "providerMetadata")
		s.activeText[id] = part
		s.appendPart(part)
	case "text-delta":
		id, _ := chunk["id"].(string)
		part := s.activeText[id]
		if part == nil {
			reportMissingUIMessagePart(onError, "text-delta", id)
			return
		}
		part["text"] = stringValue(part["text"]) + stringValue(chunk["delta"])
		copyIfPresent(part, chunk, "providerMetadata", "providerMetadata")
	case "text-end":
		id, _ := chunk["id"].(string)
		part := s.activeText[id]
		if part == nil {
			reportMissingUIMessagePart(onError, "text-end", id)
			return
		}
		part["state"] = "done"
		copyIfPresent(part, chunk, "citations", "citations")
		copyIfPresent(part, chunk, "providerMetadata", "providerMetadata")
		delete(s.activeText, id)
	case "reasoning-start":
		id, _ := chunk["id"].(string)
		part := UIMessageChunk{"type": "reasoning", "text": "", "state": "streaming"}
		// TS `id: chunk.id`: an empty id is kept.
		if _, ok := chunk["id"].(string); ok {
			part["id"] = id
		}
		copyIfPresent(part, chunk, "providerMetadata", "providerMetadata")
		s.activeReasoning[id] = part
		s.appendPart(part)
	case "reasoning-delta":
		id, _ := chunk["id"].(string)
		part := s.activeReasoning[id]
		if part == nil {
			reportMissingUIMessagePart(onError, "reasoning-delta", id)
			return
		}
		part["text"] = stringValue(part["text"]) + stringValue(chunk["delta"])
		copyIfPresent(part, chunk, "providerMetadata", "providerMetadata")
	case "reasoning-end":
		id, _ := chunk["id"].(string)
		part := s.activeReasoning[id]
		if part == nil {
			reportMissingUIMessagePart(onError, "reasoning-end", id)
			return
		}
		part["state"] = "done"
		copyIfPresent(part, chunk, "providerMetadata", "providerMetadata")
		delete(s.activeReasoning, id)
	case "file", "reasoning-file":
		part := UIMessageChunk{"type": chunkType}
		copyIfPresent(part, chunk, "mediaType", "mediaType")
		copyIfPresent(part, chunk, "url", "url")
		copyIfPresent(part, chunk, "providerMetadata", "providerMetadata")
		s.appendPart(part)
	case "source-url":
		part := UIMessageChunk{"type": "source-url"}
		copyIfPresent(part, chunk, "sourceId", "sourceId")
		copyIfPresent(part, chunk, "url", "url")
		copyIfPresent(part, chunk, "title", "title")
		copyIfPresent(part, chunk, "providerMetadata", "providerMetadata")
		s.appendPart(part)
	case "source-document":
		part := UIMessageChunk{"type": "source-document"}
		copyIfPresent(part, chunk, "sourceId", "sourceId")
		copyIfPresent(part, chunk, "mediaType", "mediaType")
		copyIfPresent(part, chunk, "title", "title")
		copyIfPresent(part, chunk, "filename", "filename")
		copyIfPresent(part, chunk, "providerMetadata", "providerMetadata")
		s.appendPart(part)
	case "custom":
		part := UIMessageChunk{"type": "custom"}
		copyIfPresent(part, chunk, "kind", "kind")
		copyIfPresent(part, chunk, "providerMetadata", "providerMetadata")
		s.appendPart(part)
	case "steering-message":
		// TS process-ui-message-stream.ts 964-972.
		s.appendPart(UIMessageChunk{"type": "steering-message", "id": chunk["id"], "parts": cloneUIValue(chunk["parts"])})
	case "start-step":
		s.appendPart(UIMessageChunk{"type": "step-start"})
	case "finish-step":
		// Active parts are closed by their explicit end chunks, not by
		// finish-step: a merged stream's step can finish while another
		// stream's text/reasoning part is still active. Mirrors TS
		// process-ui-message-stream.ts's now-empty 'finish-step' case.
	case "reset-step":
		// A model-call step is being retried (e.g. WorkflowAgent). Drop the
		// parts added since the last step-start and clear in-flight state so
		// the retried attempt starts clean. Mirrors TS 'reset-step'.
		start := currentStepStartIndex(uiParts(s.message))
		s.activeText = map[string]UIMessageChunk{}
		s.activeReasoning = map[string]UIMessageChunk{}
		s.partialTools = map[string]*uiPartialToolCall{}
		truncateUIParts(s.message, start)
	case "tool-input-start":
		toolCallID := stringValue(chunk["toolCallId"])
		toolName := stringValue(chunk["toolName"])
		dynamic, _ := chunk["dynamic"].(bool)
		s.partialTools[toolCallID] = &uiPartialToolCall{
			toolName:      toolName,
			dynamic:       dynamic,
			title:         chunk["title"],
			toolMetadata:  chunk["toolMetadata"],
			inputEncoding: stringValue(chunk["inputEncoding"]),
		}
		startUpdate := UIMessageChunk{
			"state":    "input-streaming",
			"input":    uiOmitField,
			"rawInput": uiOmitField,
		}
		if enc := stringValue(chunk["inputEncoding"]); enc != "" {
			startUpdate["inputEncoding"] = enc
		}
		s.updateToolPart(toolCallID, toolName, dynamic, startUpdate, chunk)
	case "tool-input-delta":
		toolCallID := stringValue(chunk["toolCallId"])
		partial := s.partialTools[toolCallID]
		if partial == nil {
			reportMissingToolInput(onError, "tool-input-delta", toolCallID)
			return
		}
		partial.text += stringValue(chunk["inputTextDelta"])
		// rawInput carries the accumulated raw text onto the part itself (not
		// just the in-memory partialTools accumulator) so a persisted/hydrated
		// message can later re-seed partialTools via seedPartialToolCalls and
		// continue streaming after a disconnect. Mirrors TS
		// process-ui-message-stream.ts's tool-input-delta handling (TS #21480).
		// Text-encoded deltas (e.g. OpenAI custom tools) accumulate raw text;
		// everything else is partial JSON (TS inputEncoding === 'text').
		var partialInput interface{}
		if partial.inputEncoding == "text" {
			partialInput = partial.text
		} else {
			partialInput = parseToolInputPartial(partial.text)
		}
		deltaUpdate := UIMessageChunk{
			"state":    "input-streaming",
			"input":    partialInput,
			"rawInput": partial.text,
		}
		if partial.inputEncoding != "" {
			deltaUpdate["inputEncoding"] = partial.inputEncoding
		}
		s.updateToolPart(toolCallID, partial.toolName, partial.dynamic, deltaUpdate, UIMessageChunk{"title": partial.title, "toolMetadata": partial.toolMetadata})
	case "tool-input-available":
		toolCallID := stringValue(chunk["toolCallId"])
		toolName := stringValue(chunk["toolName"])
		dynamic, _ := chunk["dynamic"].(bool)
		s.updateToolPart(toolCallID, toolName, dynamic, UIMessageChunk{
			"state":    "input-available",
			"input":    uiFieldOrOmit(chunk, "input"),
			"rawInput": uiOmitField,
		}, chunk)
		// TS skips onToolCall for a provider-executed tool (already run).
		if providerExecuted, _ := chunk["providerExecuted"].(bool); s.onToolCall != nil && !providerExecuted {
			// A panic in the caller's callback must not end the reader.
			_ = guard.Call("callback", func() { s.onToolCall(chunk) })
		}
	case "tool-input-error":
		toolCallID := stringValue(chunk["toolCallId"])
		toolName := stringValue(chunk["toolName"])
		dynamic, _ := chunk["dynamic"].(bool)
		// When a part already exists for this toolCallId in the current step,
		// honour its type so it is updated in place.
		if existing := s.findCurrentStepToolPart(toolCallID, nil); existing != nil {
			dynamic = existing["type"] == "dynamic-tool"
		}
		// Both dynamic and static tool parts store the failed input in
		// "input" directly, without the deprecated "rawInput" compatibility
		// field: an SDK-generated output-error part must not retain a
		// deprecated field or warn about one. Persisted streams that already
		// carry a legacy rawInput continue to go through the separate
		// validate-ui-messages compatibility path.
		update := UIMessageChunk{"state": "output-error", "errorText": chunk["errorText"], "input": uiFieldOrOmit(chunk, "input")}
		// TS passes no title for tool-input-error (the chunk's title is not
		// applied): a new part has none, an existing part keeps its own.
		s.updateToolPart(toolCallID, toolName, dynamic, update, withoutTitle(chunk))
	case "tool-output-available":
		toolCallID := stringValue(chunk["toolCallId"])
		part := s.findToolPart(toolCallID)
		if part == nil {
			reportMissingToolInvocation(onError, toolCallID)
			return
		}
		toolName, dynamic := toolInfoFromPart(part)
		s.updateExistingToolPart(part, toolName, dynamic, UIMessageChunk{
			"state":       "output-available",
			"input":       uiFieldOrOmit(part, "input"),
			"output":      chunk["output"],
			"preliminary": chunk["preliminary"],
		}, withoutTitle(chunk))
	case "tool-output-error":
		toolCallID := stringValue(chunk["toolCallId"])
		part := s.findToolPart(toolCallID)
		if part == nil {
			reportMissingToolInvocation(onError, toolCallID)
			return
		}
		toolName, dynamic := toolInfoFromPart(part)
		update := UIMessageChunk{
			"state":     "output-error",
			"input":     uiFieldOrOmit(part, "input"),
			"errorText": chunk["errorText"],
		}
		// TS keeps rawInput for static tool parts only.
		if !dynamic {
			update["rawInput"] = part["rawInput"]
		}
		s.updateExistingToolPart(part, toolName, dynamic, update, withoutTitle(chunk))
	case "tool-output-denied":
		toolCallID := stringValue(chunk["toolCallId"])
		if part := s.findToolPart(toolCallID); part != nil {
			part["state"] = "output-denied"
		} else {
			reportMissingToolInvocation(onError, toolCallID)
		}
	case "tool-approval-request":
		toolCallID := stringValue(chunk["toolCallId"])
		if part := s.findToolPart(toolCallID); part != nil {
			part["state"] = "approval-requested"
			approval := UIMessageChunk{"id": chunk["approvalId"]}
			copyIfPresent(approval, chunk, "approvalDescriptor", "descriptor")
			if inputSchemaInput, ok := chunk["inputSchemaInput"]; ok {
				approval["inputSchemaInput"] = inputSchemaInput
			}
			copyIfPresent(approval, chunk, "reason", "requestReason")
			if auto, ok := chunk["isAutomatic"].(bool); ok && auto {
				approval["isAutomatic"] = true
			}
			copyIfPresent(approval, chunk, "signature", "signature")
			part["approval"] = approval
		} else {
			reportMissingToolInvocation(onError, toolCallID)
		}
	case "tool-approval-response":
		approvalID := stringValue(chunk["approvalId"])
		if part := s.findToolPartByApprovalID(approvalID); part != nil {
			part["state"] = "approval-responded"
			// Start from the previous approval so descriptor, requestReason,
			// isAutomatic, signature and inputSchemaInput survive the
			// approval-responded transition (also when the approval was
			// restored from a persisted message).
			approval := UIMessageChunk{}
			if previous, ok := asUIMap(part["approval"]); ok {
				for key, value := range previous {
					approval[key] = value
				}
			}
			approval["id"] = chunk["approvalId"]
			approval["approved"] = chunk["approved"]
			copyIfPresent(approval, chunk, "reason", "reason")
			part["approval"] = approval
			copyIfPresent(part, chunk, "providerExecuted", "providerExecuted")
			copyIfPresent(part, chunk, "providerMetadata", "callProviderMetadata")
		} else {
			reportMissingApproval(onError, approvalID)
		}
	case "error":
		if onError != nil {
			_ = onError(errors.New(stringValue(chunk["errorText"])))
		}
	default:
		if strings.HasPrefix(chunkType, "data-") {
			if err := s.validateDataChunk(chunk); err != nil {
				if onError != nil {
					_ = onError(err)
				}
				return
			}
			if transient, _ := chunk["transient"].(bool); !transient {
				s.upsertDataPart(chunk)
			}
			// TS onData: every data chunk, transient ones included.
			if s.onData != nil {
				_ = guard.Call("callback", func() { s.onData(chunk) })
			}
		}
	}
}

func (s *uiMessageCallbackState) mergeMetadata(metadata interface{}) error {
	// TS updateMessageMetadata skips `metadata == null`: a Go value that
	// encodes as JSON null (a nil map or pointer, json.RawMessage("null")) is
	// null too.
	if isUIJSONNull(metadata) {
		return nil
	}
	existing := s.message["metadata"]
	var merged interface{}
	if isUIJSONNull(existing) {
		merged = cloneUIValue(metadata)
	} else {
		merged = jsMergeUIMetadata(existing, metadata)
	}
	// TS validates the merged metadata before it is set (messageMetadataSchema,
	// field `message.metadata`, entity id the message id); the validated value
	// is not used.
	if !schema.IsNone(s.metadataSchema) {
		if _, err := validateUIDataValue(s.metadataSchema, merged, "message.metadata", "", stringValue(s.message["id"])); err != nil {
			return err
		}
	}
	s.message["metadata"] = merged
	return nil
}

// applyMetadata merges the chunk's messageMetadata; a validation failure is
// reported to onError and false is returned (the chunk is not applied further).
func (s *uiMessageCallbackState) applyMetadata(chunk UIMessageChunk, onError func(error) string) bool {
	if err := s.mergeMetadata(chunk["messageMetadata"]); err != nil {
		if onError != nil {
			_ = onError(err)
		}
		return false
	}
	return true
}

// jsMergeUIMetadata is TS mergeObjects(base, incoming) for two non-null
// JSON values: `{...base}` (an object's keys, a string's or array's index
// keys, nothing for a number or boolean), then incoming's own keys (the same
// rule), nested objects merged deeply. A Go value that encodes as a JSON
// object (a struct, a typed map, json.RawMessage) is an object, like a
// map[string]interface{}. TS evaluates `key in base` for each incoming key,
// which throws a TypeError for a string, number or boolean base; v0.5.2
// replaced the metadata there and the stream went on, so Go keeps that
// (S6: a stream that works in v0.5.2 does not start failing).
func jsMergeUIMetadata(base, incoming interface{}) interface{} {
	baseKeys, basePrimitive := jsSpreadUIValue(base)
	incomingKeys, _ := jsSpreadUIValue(incoming)
	if basePrimitive && len(incomingKeys) > 0 {
		return cloneUIValue(incoming)
	}
	return mergeUIMaps(baseKeys, incomingKeys)
}

// jsSpreadUIValue is the own enumerable keys of a JSON value as JS object
// spread and for...in see them: an object's keys, a string's UTF-16 index
// keys (one code unit each), an array's index keys, none for a number or
// boolean. primitive reports a string, number or boolean (the bases `in`
// rejects).
func jsSpreadUIValue(v interface{}) (keys map[string]interface{}, primitive bool) {
	if m, ok := uiJSONObject(v); ok {
		return m, false
	}
	switch x := v.(type) {
	case string:
		units := utf16.Encode([]rune(x))
		out := make(map[string]interface{}, len(units))
		for i, unit := range units {
			// A lone surrogate half has no Go string; it reads U+FFFD.
			out[strconv.Itoa(i)] = string(rune(unit))
		}
		return out, true
	case []interface{}:
		out := make(map[string]interface{}, len(x))
		for i, el := range x {
			out[strconv.Itoa(i)] = el
		}
		return out, false
	}
	b, err := jsonstr.Marshal(v)
	if err == nil && len(b) > 0 {
		switch b[0] {
		case '"':
			var str string
			if json.Unmarshal(b, &str) == nil {
				return jsSpreadUIValue(str)
			}
		case '[':
			var arr []interface{}
			if json.Unmarshal(b, &arr) == nil {
				return jsSpreadUIValue(arr)
			}
		}
	}
	return map[string]interface{}{}, true
}

// isUIJSONNull reports whether v is nil or a Go value that encodes as JSON
// null.
func isUIJSONNull(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case map[string]interface{}:
		return x == nil
	case UIMessageChunk:
		return x == nil
	case []interface{}:
		return x == nil
	case string, bool, float64, json.Number:
		return false
	}
	b, err := jsonstr.StdMarshalRecovering(v)
	return err == nil && string(b) == "null"
}

// uiJSONObject returns v as a map when it encodes as a JSON object: a
// map[string]interface{} or UIMessageChunk as is, any other Go value (a
// struct, a typed map, json.RawMessage, a pointer to one of them) through
// its JSON encoding. TS mergeObjects treats every such value as an object.
func uiJSONObject(v interface{}) (map[string]interface{}, bool) {
	if m, ok := asUIMap(v); ok {
		return m, true
	}
	switch v.(type) {
	case nil, string, bool, float64, json.Number, []interface{}, []UIMessageChunk:
		return nil, false
	}
	// A value whose JSON form would expand shared values past the limit is not
	// read as an object (the value is kept as it is): the size-limited encoder
	// goes first, the plain one only for a value it could not drop members of.
	b, err := jsonstr.StdMarshalOmittingUnsupported(v)
	var unsupported *json.UnsupportedValueError
	if errwalk.AsTarget(err, &unsupported) {
		b, err = jsonstr.Marshal(v)
	}
	if err != nil || len(b) == 0 || b[0] != '{' {
		return nil, false
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, false
	}
	return m, true
}

func (s *uiMessageCallbackState) appendPart(part UIMessageChunk) {
	if typedParts, ok := s.message["parts"].([]UIMessageChunk); ok {
		parts := make([]interface{}, 0, intsafe.AddCap(len(typedParts), 1))
		for _, typedPart := range typedParts {
			parts = append(parts, typedPart)
		}
		s.message["parts"] = append(parts, part)
		return
	}
	parts, _ := s.message["parts"].([]interface{})
	s.message["parts"] = append(parts, part)
}

// validateDataChunk validates a data chunk against its schema, when one is
// registered for its name. The field index is that of the existing part with
// the same type and id, else the number of parts (TS processUIMessageStream).
func (s *uiMessageCallbackState) validateDataChunk(chunk UIMessageChunk) error {
	if len(s.dataSchemas) == 0 {
		return nil
	}
	chunkType := stringValue(chunk["type"])
	dataSchema := s.dataSchemas[strings.TrimPrefix(chunkType, "data-")]
	if schema.IsNone(dataSchema) {
		return nil
	}
	id, hasID := chunk["id"].(string)
	parts := uiParts(s.message)
	index := len(parts)
	if hasID {
		for i, raw := range parts {
			part := asUIPartChunk(raw)
			if part != nil && part["type"] == chunkType && part["id"] == id {
				index = i
				break
			}
		}
	}
	_, err := validateUIDataValue(dataSchema, chunk["data"], fmt.Sprintf("message.parts[%d].data", index), chunkType, id)
	return err
}

func (s *uiMessageCallbackState) upsertDataPart(chunk UIMessageChunk) {
	// TS `dataChunk.id != null`: an empty id still names a part.
	id, hasID := chunk["id"].(string)
	if hasID {
		for _, raw := range uiParts(s.message) {
			part, ok := raw.(UIMessageChunk)
			if !ok {
				if m, mapOK := raw.(map[string]interface{}); mapOK {
					part = UIMessageChunk(m)
				}
			}
			if part != nil && part["type"] == chunk["type"] && part["id"] == id {
				part["data"] = cloneUIValue(chunk["data"])
				return
			}
		}
	}
	s.appendPart(cloneUIMessageChunk(chunk))
}

// updateToolPart updates the tool part of the same kind (static or dynamic)
// with toolCallID in the current step, or appends a new part. Tool call IDs
// can repeat across steps, so earlier steps are never updated here.
func (s *uiMessageCallbackState) updateToolPart(toolCallID, toolName string, dynamic bool, update UIMessageChunk, source UIMessageChunk) {
	part := s.findCurrentStepToolPart(toolCallID, &dynamic)
	s.applyToolPartUpdate(part, toolCallID, toolName, dynamic, update, source)
}

// updateExistingToolPart updates a tool invocation located by findToolPart.
func (s *uiMessageCallbackState) updateExistingToolPart(part UIMessageChunk, toolName string, dynamic bool, update UIMessageChunk, source UIMessageChunk) {
	s.applyToolPartUpdate(part, stringValue(part["toolCallId"]), toolName, dynamic, update, source)
}

// uiOmitField is a sentinel for applyToolPartUpdate: an update value equal
// to uiOmitField deletes the key from the part instead of setting it to
// Go nil (which would marshal as JSON null). This distinguishes TS's
// `field: undefined` (key entirely absent from the JSON-serialized part,
// e.g. input-streaming/output-error tool parts' "input") from a
// genuinely-null field value, which must round-trip as JSON null. Mirrors
// TS process-ui-message-stream.ts's updateToolPart({input: undefined, ...})
// calls (audit row #2852a84).
var uiOmitField = struct{}{}

func (s *uiMessageCallbackState) applyToolPartUpdate(part UIMessageChunk, toolCallID, toolName string, dynamic bool, update UIMessageChunk, source UIMessageChunk) {
	created := part == nil
	if created {
		if dynamic {
			part = UIMessageChunk{"type": "dynamic-tool", "toolName": toolName, "toolCallId": toolCallID}
		} else {
			part = UIMessageChunk{"type": "tool-" + toolName, "toolCallId": toolCallID}
		}
		s.appendPart(part)
	}
	if toolName != "" && part["type"] == "dynamic-tool" {
		part["toolName"] = toolName
	} else if toolName != "" && !dynamic {
		// A static part adopts the completed tool name (TS #23583): when
		// repairToolCall renamed the tool after input started streaming, the
		// part type must follow so convertToModelMessages rebuilds the
		// repaired name and signed approvals keep verifying.
		part["type"] = "tool-" + toolName
	}
	// TS updateToolPart/updateDynamicToolPart assign output, errorText, rawInput
	// and preliminary on every update, so a field the update does not carry is
	// cleared rather than left over from the previous state.
	for _, key := range []string{"output", "errorText", "rawInput", "preliminary", "inputEncoding"} {
		delete(part, key)
	}
	for key, value := range update {
		if value == uiOmitField {
			delete(part, key)
			continue
		}
		// A nil rawInput/preliminary is TS undefined (absent), not JSON null.
		if value == nil && (key == "rawInput" || key == "preliminary") {
			continue
		}
		part[key] = value
	}
	if created && part["type"] == "dynamic-tool" {
		// TS updateDynamicToolPart pushes a new part without rawInput (only
		// an existing part is assigned it); updateToolPart includes it.
		delete(part, "rawInput")
	}
	copyIfPresent(part, source, "providerExecuted", "providerExecuted")
	copyIfPresent(part, source, "title", "title")
	copyIfPresent(part, source, "toolMetadata", "toolMetadata")
	if _, isOutput := update["output"]; isOutput {
		copyIfPresent(part, source, "providerMetadata", "resultProviderMetadata")
	} else if update["state"] == "output-error" {
		copyIfPresent(part, source, "providerMetadata", "resultProviderMetadata")
	} else {
		copyIfPresent(part, source, "providerMetadata", "callProviderMetadata")
	}
}

// uiFieldOrOmit is m[key], or uiOmitField when m has no such key: TS copies
// an undefined input as undefined (absent), not null.
func uiFieldOrOmit(m UIMessageChunk, key string) interface{} {
	if value, ok := m[key]; ok {
		return value
	}
	return uiOmitField
}

// withoutTitle returns chunk without its title. TS passes no title for
// tool-input-error and the invocation's own title for tool-output-available
// and tool-output-error, so the chunk's title is never applied for them.
func withoutTitle(chunk UIMessageChunk) UIMessageChunk {
	source := make(UIMessageChunk, len(chunk))
	for k, v := range chunk {
		if k != "title" {
			source[k] = v
		}
	}
	return source
}

// applyUIStateChunk applies chunk to the callback state and returns the
// processing failure TS processUIMessageStream throws (a delta, end or tool
// chunk with no matching part), which errors the stream. An `error` chunk is
// reported through onError and is not a failure.
func applyUIStateChunk(state *uiMessageCallbackState, chunk UIMessageChunk, onError func(error) string) (failure error) {
	// An onError that panics for an error chunk fails the processing too
	// (TS: the error thrown in the transform errors the stream). Runs on a
	// goroutine started by guard.Go, so a Goexit is reported there.
	isErrorChunk := chunk["type"] == "error"
	if f := guard.Call("OnError", func() {
		state.apply(chunk, func(err error) string {
			if isErrorChunk {
				return onError(err)
			}
			if failure == nil {
				failure = err
			}
			return ""
		})
	}); f != nil {
		failure = uiFaultError(f)
	}
	return failure
}

// findToolPart returns the tool invocation for toolCallID, preferring the
// current step and falling back to the latest matching part in the message
// (TS getToolInvocation).
func (s *uiMessageCallbackState) findToolPart(toolCallID string) UIMessageChunk {
	if part := s.findCurrentStepToolPart(toolCallID, nil); part != nil {
		return part
	}
	parts := uiParts(s.message)
	for i := len(parts) - 1; i >= 0; i-- {
		part := asUIPartChunk(parts[i])
		if isToolPartChunk(part) && part["toolCallId"] == toolCallID {
			return part
		}
	}
	return nil
}

// currentStepStartIndex returns the index of the first part after the last
// step-start part in parts (0 if there is no step-start). Mirrors TS
// process-ui-message-stream.ts's getCurrentStepParts boundary search.
func currentStepStartIndex(parts []interface{}) int {
	i := len(parts) - 1
	for i >= 0 {
		if part := asUIPartChunk(parts[i]); part != nil && part["type"] == "step-start" {
			break
		}
		i--
	}
	return i + 1
}

// truncateUIParts drops every part at or after start from message's parts
// slice, preserving its concrete slice type ([]UIMessageChunk vs
// []interface{}).
func truncateUIParts(message UIMessageChunk, start int) {
	if typedParts, ok := message["parts"].([]UIMessageChunk); ok {
		if start < len(typedParts) {
			message["parts"] = typedParts[:start]
		}
		return
	}
	if parts, ok := message["parts"].([]interface{}); ok {
		if start < len(parts) {
			message["parts"] = parts[:start]
		}
	}
}

// findCurrentStepToolPart finds a tool part with toolCallID after the last
// step-start part. When dynamic is non-nil, only parts of that kind match.
func (s *uiMessageCallbackState) findCurrentStepToolPart(toolCallID string, dynamic *bool) UIMessageChunk {
	parts := uiParts(s.message)
	start := currentStepStartIndex(parts)
	for _, raw := range parts[start:] {
		part := asUIPartChunk(raw)
		if !isToolPartChunk(part) || part["toolCallId"] != toolCallID {
			continue
		}
		if dynamic != nil && (part["type"] == "dynamic-tool") != *dynamic {
			continue
		}
		return part
	}
	return nil
}

func asUIPartChunk(raw interface{}) UIMessageChunk {
	switch part := raw.(type) {
	case UIMessageChunk:
		return part
	case map[string]interface{}:
		return UIMessageChunk(part)
	}
	return nil
}

func isToolPartChunk(part UIMessageChunk) bool {
	if part == nil {
		return false
	}
	partType := stringValue(part["type"])
	return partType == "dynamic-tool" || strings.HasPrefix(partType, "tool-")
}

func (s *uiMessageCallbackState) findToolPartByApprovalID(approvalID string) UIMessageChunk {
	for _, raw := range uiParts(s.message) {
		part, ok := raw.(UIMessageChunk)
		if !ok {
			if m, ok := raw.(map[string]interface{}); ok {
				part = UIMessageChunk(m)
			}
		}
		if part == nil {
			continue
		}
		approval, _ := part["approval"].(UIMessageChunk)
		if approval == nil {
			if m, ok := part["approval"].(map[string]interface{}); ok {
				approval = UIMessageChunk(m)
			}
		}
		if approval != nil && approval["id"] == approvalID {
			return part
		}
	}
	return nil
}

func toolInfoFromPart(part UIMessageChunk) (string, bool) {
	if part == nil {
		return "", false
	}
	if part["type"] == "dynamic-tool" {
		return stringValue(part["toolName"]), true
	}
	typeName := stringValue(part["type"])
	return strings.TrimPrefix(typeName, "tool-"), false
}

func uiParts(message UIMessageChunk) []interface{} {
	if parts, ok := message["parts"].([]interface{}); ok {
		return parts
	}
	if typedParts, ok := message["parts"].([]UIMessageChunk); ok {
		parts := make([]interface{}, 0, len(typedParts))
		for _, part := range typedParts {
			parts = append(parts, part)
		}
		return parts
	}
	return nil
}

func copyIfPresent(dst UIMessageChunk, src UIMessageChunk, from, to string) {
	if value, ok := src[from]; ok && value != nil {
		dst[to] = value
	}
}

func stringValue(value interface{}) string {
	if s, ok := value.(string); ok {
		return s
	}
	return ""
}

// parseToolInputPartial is TS parsePartialJson(text).value: incomplete JSON
// is repaired, so a streaming tool part shows the input received so far.
// Text that cannot be parsed or repaired gives TS undefined, which
// applyToolPartUpdate treats as no input key (uiOmitField).
func parseToolInputPartial(text string) interface{} {
	result := jsonparser.ParsePartialJSON(text)
	if result.State == jsonparser.ParseStateFailed {
		return uiOmitField
	}
	return result.Value
}

// UIMessageStreamError is the error a UI message stream fails with when it
// contains invalid or out-of-sequence chunks: a delta/end chunk received
// without a corresponding start chunk, or a tool invocation/approval
// response that can't be matched to a toolCallId/approvalId. As in TS, the
// stream checks this only while it builds the message for an OnEnd or
// OnStepEnd callback; ReadUIMessages reports it through OnError. Mirrors TS's
// AI_UIMessageStreamError (error/ui-message-stream-error.ts).
type UIMessageStreamError struct {
	// ChunkType is the type of chunk that caused the error (e.g. "text-delta", "reasoning-end").
	ChunkType string

	// ChunkID is the ID associated with the failing chunk (part ID or toolCallId/approvalId).
	ChunkID string

	// Message describes the error.
	Message string
}

func (e *UIMessageStreamError) Error() string {
	return e.Message
}

// IsUIMessageStreamError reports whether err is a *UIMessageStreamError.
func IsUIMessageStreamError(err error) bool {
	var target *UIMessageStreamError
	return errwalk.AsTarget(err, &target)
}

// The report functions build TS's template-literal messages: the id is quoted
// as is, not escaped.
func reportMissingUIMessagePart(onError func(error) string, chunkType, chunkID string) {
	if onError == nil {
		return
	}
	partType := "text"
	if strings.HasPrefix(chunkType, "reasoning-") {
		partType = "reasoning"
	}
	startType := partType + "-start"
	_ = onError(&UIMessageStreamError{
		ChunkType: chunkType,
		ChunkID:   chunkID,
		Message:   fmt.Sprintf(`Received %s for missing %s part with ID "%s". Ensure a "%s" chunk is sent before any "%s" chunks.`, chunkType, partType, chunkID, startType, chunkType),
	})
}

func reportMissingToolInput(onError func(error) string, chunkType, toolCallID string) {
	if onError == nil {
		return
	}
	_ = onError(&UIMessageStreamError{
		ChunkType: chunkType,
		ChunkID:   toolCallID,
		Message:   fmt.Sprintf(`Received %s for missing tool call with ID "%s". Ensure a "tool-input-start" chunk is sent before any "%s" chunks.`, chunkType, toolCallID, chunkType),
	})
}

func reportMissingToolInvocation(onError func(error) string, toolCallID string) {
	if onError == nil {
		return
	}
	_ = onError(&UIMessageStreamError{
		ChunkType: "tool-invocation",
		ChunkID:   toolCallID,
		Message:   fmt.Sprintf(`No tool invocation found for tool call ID "%s".`, toolCallID),
	})
}

func reportMissingApproval(onError func(error) string, approvalID string) {
	if onError == nil {
		return
	}
	_ = onError(&UIMessageStreamError{
		ChunkType: "tool-approval-response",
		ChunkID:   approvalID,
		Message:   fmt.Sprintf(`No tool invocation found for approval ID "%s".`, approvalID),
	})
}

func cloneUIMessageChunk(in UIMessageChunk) UIMessageChunk {
	return cloneUIMessageChunkPath(in, newCloneCtx())
}

// cloneUIMessageChunkPath deep-copies a chunk. A map or slice that contains
// itself becomes a map or slice of the copy that contains the copy (the copy
// never points back into the caller's value); a value nested past
// cycleguard.MaxDepth stays the caller's own value at that depth.
func cloneUIMessageChunkPath(in UIMessageChunk, c *cloneCtx) UIMessageChunk {
	if in == nil {
		return nil
	}
	if done, ok := cycleguard.CopyOf(c.Copies(), in); ok {
		return done
	}
	ref, err := c.Enter(in)
	if err != nil {
		if own, ok := cycleCopy(c, in, err); ok {
			return own
		}
		return in
	}
	defer c.Leave(ref)
	out := make(UIMessageChunk, len(in))
	c.push(ref, out)
	defer c.pop()
	for key, value := range in {
		out[key] = cloneUIValuePath(value, c)
	}
	cycleguard.RecordCopy(c.Copies(), in, out)
	return out
}

func cloneUIValue(value interface{}) interface{} {
	return cloneUIValuePath(value, newCloneCtx())
}

func cloneUIValuePath(value interface{}, c *cloneCtx) interface{} {
	switch v := value.(type) {
	case UIMessageChunk:
		return cloneUIMessageChunkPath(v, c)
	case map[string]interface{}:
		return cloneUIMessageChunkPath(UIMessageChunk(v), c)
	case []UIMessageChunk:
		if done, ok := cycleguard.CopyOf(c.Copies(), v); ok {
			return done
		}
		ref, err := c.Enter(value) // value already boxes v: no second box
		if err != nil {
			if own, ok := cycleCopy(c, v, err); ok {
				return own
			}
			return v
		}
		defer c.Leave(ref)
		out := make([]UIMessageChunk, len(v))
		// boxed once: the copy under construction and the result are one box
		var boxed interface{} = out
		c.push(ref, boxed)
		defer c.pop()
		for i, item := range v {
			out[i] = cloneUIMessageChunkPath(item, c)
		}
		cycleguard.RecordCopy(c.Copies(), v, out)
		return boxed
	case []interface{}:
		if done, ok := cycleguard.CopyOf(c.Copies(), v); ok {
			return done
		}
		ref, err := c.Enter(value) // value already boxes v: no second box
		if err != nil {
			if own, ok := cycleCopy(c, v, err); ok {
				return own
			}
			return v
		}
		defer c.Leave(ref)
		out := make([]interface{}, len(v))
		// boxed once: the copy under construction and the result are one box
		var boxed interface{} = out
		c.push(ref, boxed)
		defer c.pop()
		for i, item := range v {
			out[i] = cloneUIValuePath(item, c)
		}
		cycleguard.RecordCopy(c.Copies(), v, out)
		return boxed
	default:
		return v
	}
}

func asUIMap(value interface{}) (map[string]interface{}, bool) {
	switch v := value.(type) {
	case UIMessageChunk:
		return map[string]interface{}(v), true
	case map[string]interface{}:
		return v, true
	default:
		return nil, false
	}
}

func mergeUIMaps(base, incoming map[string]interface{}) map[string]interface{} {
	return mergeUIMapsPath(base, incoming, newCloneCtx())
}

// mergesIntoObject reports whether incoming holds an object under key and the
// base value is an object too (the pair mergeUIMapsPath merges recursively).
func mergesIntoObject(key string, base interface{}, incoming map[string]interface{}) bool {
	if key == "__proto__" || key == "constructor" || key == "prototype" {
		return false
	}
	if _, ok := uiJSONObject(base); !ok {
		return false
	}
	in, ok := incoming[key]
	if !ok {
		return false
	}
	_, ok = uiJSONObject(in)
	return ok
}

// mergeUIMapsPath merges incoming into a copy of base. A nested pair whose
// incoming object contains itself (or is nested past cycleguard.MaxDepth) is
// not merged further: the incoming value replaces the base one, kept as the
// caller's own value, so the merge ends instead of recursing forever.
func mergeUIMapsPath(base, incoming map[string]interface{}, path *cloneCtx) map[string]interface{} {
	// the same pair met again (a shared object on both sides) is merged once
	if done, ok := cycleguard.PairOf(path.Copies(), base, incoming); ok {
		return done
	}
	out := make(map[string]interface{}, intsafe.AddCap(len(base), len(incoming)))
	for key, value := range base {
		// An object that the incoming side merges into is read from base
		// below; cloning it here as well made a deep chain quadratic.
		if mergesIntoObject(key, value, incoming) {
			continue
		}
		out[key] = cloneUIValuePath(value, path)
	}
	for key, value := range incoming {
		if key == "__proto__" || key == "constructor" || key == "prototype" {
			continue
		}
		if existing, ok := uiJSONObject(base[key]); ok {
			if next, ok := uiJSONObject(value); ok {
				if ref, err := path.Enter(next); err == nil {
					out[key] = mergeUIMapsPath(existing, next, path)
					path.Leave(ref)
					continue
				}
				out[key] = next
				continue
			}
		}
		out[key] = cloneUIValuePath(value, path)
	}
	cycleguard.RecordPair(path.Copies(), base, incoming, out)
	return out
}

// CreateUIMessageStreamResponse writes UI chunks as SSE to an HTTP response.
func CreateUIMessageStreamResponse(ctx context.Context, result *StreamTextResult, opts ...UIMessageStreamResultOptions) (*http.Response, error) {
	return CreateUIMessageStreamResponseWithInit(ctx, result, nil, opts...)
}

// UIMessageStreamHeaders returns the headers a UI message stream response
// carries: SSE content type, no caching or proxy buffering, and the
// X-Vercel-AI-UI-Message-Stream protocol version that useChat expects. The
// Pipe* helpers set them on an http.ResponseWriter for you. Mirrors TS
// UI_MESSAGE_STREAM_HEADERS.
func UIMessageStreamHeaders() http.Header {
	// Set canonicalizes the keys; a map literal with "X-Vercel-AI-UI-..."
	// would be invisible to Header.Get.
	h := http.Header{}
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Vercel-AI-UI-Message-Stream", "v1")
	h.Set("X-Accel-Buffering", "no")
	return h
}

// validateUIMessageStreamKeepAlive rejects a KeepAliveMs that is not a
// positive timer duration of at most 2147483647ms, as TS
// createSseStreamWithKeepAlive throws before the response starts.
func validateUIMessageStreamKeepAlive(init *UIMessageStreamResponseInit) error {
	if init == nil || init.KeepAliveMs == nil {
		return nil
	}
	if d := *init.KeepAliveMs; d <= 0 || d > 2147483647*time.Millisecond {
		return errors.New("keepAliveMs must be a positive finite timer duration no greater than 2147483647")
	}
	return nil
}

// uiMessageStreamResponseHead resolves the status and headers for a UI
// message stream response from the defaults and init. As TS prepareHeaders, a
// header the caller sets (in Headers or Header) replaces the default of the
// same name, and the defaults fill only the names the caller left unset.
func uiMessageStreamResponseHead(init *UIMessageStreamResponseInit) (int, string, http.Header) {
	status := http.StatusOK
	statusText := ""
	headers := http.Header{}
	if init != nil {
		if init.Status != 0 {
			status = init.Status
		}
		statusText = init.StatusText
		for key, value := range init.Headers {
			headers.Set(key, value)
		}
		for key, values := range init.Header {
			for _, value := range values {
				headers.Add(key, value)
			}
		}
	}
	for key, values := range UIMessageStreamHeaders() {
		if len(headers.Values(key)) == 0 {
			headers[key] = values
		}
	}
	return status, statusText, headers
}

// CreateUIMessageStreamResponseWithInit writes UI chunks as SSE to an HTTP response
// with optional status/statusText/headers. A failed UI conversion ends the
// body with that error, without "data: [DONE]" (TS: the body stream errors).
func CreateUIMessageStreamResponseWithInit(ctx context.Context, result *StreamTextResult, init *UIMessageStreamResponseInit, opts ...UIMessageStreamResultOptions) (*http.Response, error) {
	if result == nil {
		return nil, fmt.Errorf("result is required")
	}
	if err := validateUIMessageStreamKeepAlive(init); err != nil {
		return nil, err
	}

	status, statusText, headers := uiMessageStreamResponseHead(init)

	pr, pw := io.Pipe()
	go func() {
		// The body ends after the last SSE event, without waiting for a
		// ConsumeSSEStream callback (TS does not await consumeSseStream). A
		// failed UI conversion ends it with that error, without
		// "data: [DONE]" (TS: the response body stream errors).
		// A cancelled ctx also ends a write blocked on an unread body.
		stop := context.AfterFunc(ctx, func() { _ = pw.CloseWithError(context.Cause(ctx)) })
		defer stop()
		_ = pw.CloseWithError(PipeUIMessageStreamToResponseWithInit(ctx, result, pw, init, opts...))
	}()
	return &http.Response{
		StatusCode: status,
		Status:     statusText,
		Header:     headers,
		Body:       pr,
	}, nil
}

// PipeUIMessageStreamToResponse writes UI chunks to the given writer as SSE.
// When w is an http.ResponseWriter it first sets UIMessageStreamHeaders and
// writes status 200, like TS pipeUIMessageStreamToResponse.
func PipeUIMessageStreamToResponse(ctx context.Context, result *StreamTextResult, w io.Writer, opts ...UIMessageStreamResultOptions) error {
	return PipeUIMessageStreamToResponseWithInit(ctx, result, w, nil, opts...)
}

// writeUIMessageSSEChunk JSON-encodes and writes a single UI message chunk
// as one SSE "data: ...\n\n" event, then flushes it.
func writeUIMessageSSEChunk(bw *bufio.Writer, flush func() error, chunk UIMessageChunk) error {
	event, err := uiSSEEventBytes(chunk)
	if err != nil {
		return err
	}
	if _, err := bw.Write(event); err != nil {
		return err
	}
	return flush()
}

// uiSSEEventBytes is the SSE data event of one UI message chunk.
func uiSSEEventBytes(chunk UIMessageChunk) ([]byte, error) {
	b, err := marshalUIChunkInTSOrder(chunk)
	if err != nil {
		return nil, err
	}
	event := make([]byte, 0, len(b)+8)
	event = append(event, "data: "...)
	event = append(event, b...)
	return append(event, "\n\n"...), nil
}

// uiChunkTSKeyOrders is the key order of each UI message chunk type as TS
// builds it (to-ui-message-chunk.ts object literals, the start / finish
// chunks of handle-ui-message-stream-finish.ts, the error chunk of
// create-ui-message-stream.ts), so JSON.stringify in JsonToSseTransformStream
// writes the keys in this order.
var uiChunkTSKeyOrders = map[string][]string{
	"text-start":             {"type", "id", "providerMetadata"},
	"text-delta":             {"type", "id", "delta", "providerMetadata"},
	"text-end":               {"type", "id", "citations", "providerMetadata"},
	"reasoning-start":        {"type", "id", "providerMetadata"},
	"reasoning-delta":        {"type", "id", "delta", "providerMetadata"},
	"reasoning-end":          {"type", "id", "providerMetadata"},
	"file":                   {"type", "mediaType", "url", "providerMetadata"},
	"reasoning-file":         {"type", "mediaType", "url", "providerMetadata"},
	"source-url":             {"type", "sourceId", "url", "title", "providerMetadata"},
	"source-document":        {"type", "sourceId", "mediaType", "title", "filename", "providerMetadata"},
	"custom":                 {"type", "kind", "providerMetadata"},
	"tool-input-start":       {"type", "toolCallId", "toolName", "inputEncoding", "providerExecuted", "providerMetadata", "toolMetadata", "dynamic", "title"},
	"tool-input-delta":       {"type", "toolCallId", "inputTextDelta"},
	"tool-input-available":   {"type", "toolCallId", "toolName", "input", "providerExecuted", "providerMetadata", "toolMetadata", "dynamic", "title"},
	"tool-input-error":       {"type", "toolCallId", "toolName", "input", "providerExecuted", "providerMetadata", "toolMetadata", "dynamic", "errorText", "title"},
	"tool-approval-request":  {"type", "approvalId", "toolCallId", "approvalDescriptor", "inputSchemaInput", "reason", "isAutomatic", "signature"},
	"tool-approval-response": {"type", "approvalId", "approved", "reason", "providerExecuted"},
	"tool-output-available":  {"type", "toolCallId", "output", "providerExecuted", "providerMetadata", "toolMetadata", "preliminary", "dynamic"},
	"tool-output-error":      {"type", "toolCallId", "errorText", "providerExecuted", "providerMetadata", "toolMetadata", "dynamic"},
	"tool-output-denied":     {"type", "toolCallId"},
	"error":                  {"type", "errorText"},
	"start":                  {"type", "messageMetadata", "messageId"},
	"finish":                 {"type", "finishReason", "messageMetadata"},
	"abort":                  {"type", "reason"},
	"message-metadata":       {"type", "messageMetadata"},
	"steering-message":       {"type", "id", "parts"},
}

// uiSteeringPartTSKeyOrders is the key order of the parts of a
// steering-message chunk (to-ui-message-chunk.ts convertUserMessageToUIParts:
// the file part spreads its fields before the url).
var uiSteeringPartTSKeyOrders = map[string][]string{
	"text": {"type", "text", "providerMetadata"},
	"file": {"type", "mediaType", "filename", "providerMetadata", "url", "providerReference"},
}

// steeringMessageUIParts converts a steering user message to UI text and file
// parts (TS to-ui-message-chunk.ts convertUserMessageToUIParts).
func steeringMessageUIParts(message *types.Message) []interface{} {
	parts := make([]interface{}, 0)
	if message == nil {
		return parts
	}
	for _, content := range message.Content {
		var providerOptions map[string]interface{}
		var file types.FileContent
		var declared string
		isFile := false
		// urlInput: the part's data is a URL (a data: URL's media type
		// wins, TS convertUrlToFilePartData).
		urlInput := false
		switch c := content.(type) {
		case types.TextContent:
			parts = append(parts, steeringTextUIPart(c))
			continue
		case *types.TextContent:
			if c != nil {
				parts = append(parts, steeringTextUIPart(*c))
			}
			continue
		case types.FileContent:
			file, providerOptions, isFile = c, c.ProviderOptions, true
			declared = firstNonEmptyString(c.MediaType, c.MimeType, c.FileData.MediaType)
			urlInput = c.FileData.Type == types.FileDataTypeURL || (c.FileData.IsZero() && len(c.Data) == 0 && c.URL != "")
		case *types.FileContent:
			if c != nil {
				file, providerOptions, isFile = *c, c.ProviderOptions, true
				declared = firstNonEmptyString(c.MediaType, c.MimeType, c.FileData.MediaType)
				urlInput = c.FileData.Type == types.FileDataTypeURL || (c.FileData.IsZero() && len(c.Data) == 0 && c.URL != "")
			}
		case types.ImageContent:
			providerOptions, declared, urlInput = c.ProviderOptions, c.MimeType, c.URL != ""
			converted, err := prompt.NormalizeImageContent(c)
			if err == nil {
				file, isFile = converted, true
			}
		case *types.ImageContent:
			if c != nil {
				providerOptions, declared, urlInput = c.ProviderOptions, c.MimeType, c.URL != ""
				converted, err := prompt.NormalizeImageContent(*c)
				if err == nil {
					file, isFile = converted, true
				}
			}
		}
		if !isFile {
			continue
		}
		normalized, err := prompt.NormalizeFileContent(file)
		if err != nil {
			// The model call already converted this message, so its file
			// data is valid; skip a part that is not.
			continue
		}
		data := normalized.FileData
		// TS: mediaType = dataUrlMediaType ?? part.mediaType ?? 'image'.
		mediaType := declared
		if urlInput && data.Type == types.FileDataTypeData {
			mediaType = data.MediaType
		} else if mediaType == "" {
			mediaType = "image"
		}
		part := map[string]interface{}{"type": "file", "mediaType": mediaType}
		if file.Filename != "" {
			part["filename"] = file.Filename
		}
		if providerOptions != nil {
			part["providerMetadata"] = uiPlainJSON(providerOptions)
		}
		switch data.Type {
		case types.FileDataTypeURL:
			part["url"] = data.URL
		case types.FileDataTypeData:
			encoded := data.DataString
			if encoded == "" {
				encoded = base64.StdEncoding.EncodeToString(data.Data)
			}
			part["url"] = "data:" + mediaType + ";base64," + encoded
		case types.FileDataTypeText:
			part["url"] = "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString([]byte(data.Text))
		case types.FileDataTypeReference:
			// The provider reference takes precedence over the url in
			// model messages.
			reference := make(map[string]interface{}, len(data.Reference))
			for k, v := range data.Reference {
				reference[k] = v
			}
			part["url"] = ""
			part["providerReference"] = reference
		default:
			continue
		}
		parts = append(parts, part)
	}
	return parts
}

func steeringTextUIPart(c types.TextContent) map[string]interface{} {
	part := map[string]interface{}{"type": "text", "text": c.Text}
	if c.ProviderOptions != nil {
		part["providerMetadata"] = uiPlainJSON(c.ProviderOptions)
	}
	return part
}

// uiPlainJSON returns v as plain JSON values (maps, slices, strings, float64,
// bools), as a UI chunk holds them after a JSON round trip.
func uiPlainJSON(v interface{}) interface{} {
	b, err := jsonstr.Marshal(v)
	if err != nil {
		return v
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		return v
	}
	return out
}

// uiDataChunkTSKeyOrder is the key order of a data-* chunk (the
// uiMessageChunkSchema field order, the order writer.write callers use).
var uiDataChunkTSKeyOrder = []string{"type", "id", "data", "transient"}

// marshalUIChunkInTSOrder is JSON.stringify of a UI message chunk: its keys
// in the order TS creates them (uiChunkTSKeyOrders), then any other key in
// sorted order, with array-index keys first as a JS object enumerates them.
// Nested objects (provider metadata, tool input and output) keep Go's
// encoding of their values.
func marshalUIChunkInTSOrder(chunk UIMessageChunk) ([]byte, error) {
	if chunk == nil {
		return []byte("null"), nil
	}
	typ, _ := chunk["type"].(string)
	order, ok := uiChunkTSKeyOrders[typ]
	if !ok {
		if strings.HasPrefix(typ, "data-") {
			order = uiDataChunkTSKeyOrder
		} else {
			order = []string{"type"}
		}
	}
	keys := make([]string, 0, len(chunk))
	for _, key := range order {
		if _, present := chunk[key]; present {
			keys = append(keys, key)
		}
	}
	if len(keys) < len(chunk) {
		known := make(map[string]bool, len(order))
		for _, key := range order {
			known[key] = true
		}
		rest := make([]string, 0, len(chunk)-len(keys))
		for key := range chunk {
			if !known[key] {
				rest = append(rest, key)
			}
		}
		sort.Strings(rest)
		keys = append(keys, rest...)
	}
	keys = jsonorder.JSKeyOrder(keys)
	buf := make([]byte, 0, 64)
	buf = append(buf, '{')
	for i, key := range keys {
		if i > 0 {
			buf = append(buf, ',')
		}
		k, err := jsonstr.Marshal(key)
		if err != nil {
			return nil, err
		}
		var v []byte
		if typ == "steering-message" && key == "parts" {
			v, err = marshalSteeringPartsInTSOrder(chunk[key])
		} else {
			v, err = jsonstr.Marshal(chunk[key])
		}
		if err != nil {
			return nil, err
		}
		buf = append(buf, k...)
		buf = append(buf, ':')
		buf = append(buf, v...)
	}
	return append(buf, '}'), nil
}

// marshalSteeringPartsInTSOrder writes a steering-message chunk's parts with
// each part's keys in TS order.
func marshalSteeringPartsInTSOrder(value interface{}) ([]byte, error) {
	parts, ok := value.([]interface{})
	if !ok {
		return jsonstr.Marshal(value)
	}
	out := make([]json.RawMessage, 0, len(parts))
	for _, raw := range parts {
		part, ok := asUIMap(raw)
		if !ok {
			b, err := jsonstr.Marshal(raw)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
			continue
		}
		typ, _ := part["type"].(string)
		order := uiSteeringPartTSKeyOrders[typ]
		if order == nil {
			order = []string{"type"}
		}
		b, err := marshalUIChunkWithOrder(part, order)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return jsonstr.Marshal(out)
}

// marshalUIChunkWithOrder writes m with the keys of order first, then the
// other keys sorted (JS enumeration order for array-index keys).
func marshalUIChunkWithOrder(m map[string]interface{}, order []string) ([]byte, error) {
	keys := make([]string, 0, len(m))
	known := make(map[string]bool, len(order))
	for _, key := range order {
		known[key] = true
		if _, present := m[key]; present {
			keys = append(keys, key)
		}
	}
	rest := make([]string, 0)
	for key := range m {
		if !known[key] {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	keys = jsonorder.JSKeyOrder(append(keys, rest...))
	buf := []byte{'{'}
	for i, key := range keys {
		if i > 0 {
			buf = append(buf, ',')
		}
		k, err := jsonstr.Marshal(key)
		if err != nil {
			return nil, err
		}
		v, err := jsonstr.Marshal(m[key])
		if err != nil {
			return nil, err
		}
		buf = append(buf, k...)
		buf = append(buf, ':')
		buf = append(buf, v...)
	}
	return append(buf, '}'), nil
}

// PipeUIMessageStreamToResponseWithInit supports optional SSE side-channel consumption.
//
// If writing to w fails (for example because the client disconnected), the
// internal source stream is cancelled before returning so its background
// producer goroutine and any upstream provider resources it holds are
// released instead of leaking (blocked forever trying to send a chunk to a
// reader that has stopped listening). Mirrors TS
// write-to-server-response.ts's client-disconnect handling, which cancels
// the ReadableStream's reader on a premature close (TS #21578). With an
// init.ConsumeSSEStream callback that is still reading, the source keeps
// running for the callback's copy instead (TS cancels only the response
// branch of the tee) and is cancelled once the copy ends or the callback
// returns.
//
// It returns once the response is written, without waiting for an
// init.ConsumeSSEStream callback (TS pipeUIMessageStreamToResponse does not
// await consumeSseStream); the callback keeps reading its buffered copy in its
// own goroutine, and its error is not returned.
//
// A failed UI conversion (for example a callback that panics) ends the SSE
// stream without "data: [DONE]" and is returned; the callback's copy ends
// with that error too. TS's errored stream never reaches the
// JsonToSseTransformStream flush that writes [DONE].
func PipeUIMessageStreamToResponseWithInit(ctx context.Context, result *StreamTextResult, w io.Writer, init *UIMessageStreamResponseInit, opts ...UIMessageStreamResultOptions) error {
	if result == nil {
		return fmt.Errorf("result is required")
	}
	if w == nil {
		return fmt.Errorf("writer is required")
	}
	if err := validateUIMessageStreamKeepAlive(init); err != nil {
		return err
	}

	// streamCtx is cancelled once the chunks are no longer read: when the
	// writes end, or after a write failure once a ConsumeSSEStream callback
	// stops reading its copy. So the CreateUIMessageStream producer
	// goroutine stops promptly instead of relying solely on the caller's
	// ctx, which may never be cancelled.
	streamCtx, cancelStream := context.WithCancel(ctx)
	// The converter also checks ctx itself (uiConsumerErr): when ctx is
	// cancelled, Go closes its Done channel before it cancels the derived
	// contexts, in map order, so StreamText's own child of ctx can deliver
	// its abort part while streamCtx still looks live. TS cancels the reader
	// and aborts the request in the same tick, so the abort part is never
	// read and OnEnd reports isCancelled.
	chunks, errCh := CreateUIMessageStream(context.WithValue(streamCtx, uiConsumerCtxKey{}, ctx), result, opts...)
	status, _, headers := uiMessageStreamResponseHead(init)
	writeResponseHead(w, status, headers)
	// The UI conversion's failure is in errCh by the time chunks closes.
	var failureOnce sync.Once
	var conversionErr error
	failure := func() error {
		failureOnce.Do(func() {
			select {
			case conversionErr = <-errCh:
			default:
			}
		})
		return conversionErr
	}
	return writeUIMessageChunksSSE(chunks, w, init, cancelStream, failure)
}

// PipeUIMessageChunksToResponse writes any stream of UI message chunks to w
// as Server-Sent Events, ending with "data: [DONE]". Use it for streams that
// don't come from a single StreamTextResult, such as the output of
// CreateUIMessageStreamWithOptions or CreateAgentUIStreamFromUIMessages.
// Mirrors TS pipeUIMessageStreamToResponse({ response, stream }). Pass the
// stream's error channel as init.StreamErrors so a failed stream ends
// without "data: [DONE]" and its error is returned, as in TS.
//
// When w is an http.ResponseWriter it first sets the UI message stream
// headers (UIMessageStreamHeaders, overridden by init's) and writes the
// status (200 unless init sets one). Other writers get only the body. init
// may be nil.
//
// If writing fails, PipeUIMessageChunksToResponse returns without draining
// chunks. Create the stream with a ctx you cancel when this returns (an
// http.Request's context is cancelled when the client disconnects) so its
// producer stops instead of blocking. With an init.ConsumeSSEStream callback
// that is still reading, chunks are drained into the callback's copy in the
// background until they end or the callback returns (TS cancels only the
// response branch of the tee).
//
// It returns once the response is written, without waiting for an
// init.ConsumeSSEStream callback (TS does not await consumeSseStream), and
// returns only write errors.
func PipeUIMessageChunksToResponse(chunks <-chan UIMessageChunk, w io.Writer, init *UIMessageStreamResponseInit) error {
	if chunks == nil {
		return fmt.Errorf("stream is required")
	}
	if w == nil {
		return fmt.Errorf("writer is required")
	}
	if err := validateUIMessageStreamKeepAlive(init); err != nil {
		return err
	}
	status, _, headers := uiMessageStreamResponseHead(init)
	writeResponseHead(w, status, headers)
	return writeUIMessageChunksSSE(chunks, w, init, nil, uiChunkStreamFailure(init))
}

// uiChunkStreamFailure reads the failure of a bare chunk stream from
// init.StreamErrors (once, without blocking), or nil without one.
func uiChunkStreamFailure(init *UIMessageStreamResponseInit) func() error {
	if init == nil || init.StreamErrors == nil {
		return nil
	}
	errs := init.StreamErrors
	var once sync.Once
	var failure error
	return func() error {
		once.Do(func() {
			select {
			case failure = <-errs:
			default:
			}
		})
		return failure
	}
}

// CreateUIMessageChunksResponse returns an *http.Response that streams any
// UI message chunk stream as Server-Sent Events, with the same status and
// headers as CreateUIMessageStreamResponse. Mirrors TS
// createUIMessageStreamResponse({ stream }).
func CreateUIMessageChunksResponse(chunks <-chan UIMessageChunk, init *UIMessageStreamResponseInit) (*http.Response, error) {
	return CreateUIMessageChunksResponseWithContext(context.Background(), chunks, init)
}

// CreateUIMessageChunksResponseWithContext is CreateUIMessageChunksResponse
// whose response ends when ctx is done: the body then fails with the cause of
// ctx, also while the chunk source is idle and while a write waits for a
// reader. Closing the body ends it as well (the consumer has gone), whether
// or not the source sends again. ctx must not be nil.
func CreateUIMessageChunksResponseWithContext(ctx context.Context, chunks <-chan UIMessageChunk, init *UIMessageStreamResponseInit) (*http.Response, error) {
	if chunks == nil {
		return nil, fmt.Errorf("stream is required")
	}
	if err := validateUIMessageStreamKeepAlive(init); err != nil {
		return nil, err
	}
	status, statusText, headers := uiMessageStreamResponseHead(init)
	pr, pw := io.Pipe()
	bodyStop := make(chan struct{})
	var stopOnce sync.Once
	signalStop := func() { stopOnce.Do(func() { close(bodyStop) }) }
	body := &uiChunksBody{PipeReader: pr, signalStop: signalStop}
	go func() {
		stopWatch := context.AfterFunc(ctx, func() {
			_ = pw.CloseWithError(context.Cause(ctx))
			signalStop()
		})
		defer stopWatch()
		// A failing or slow ConsumeSSEStream callback does not affect the
		// response body (TS tees the stream and does not await
		// consumeSseStream): the body ends after the last SSE event, and
		// only a write failure ends it with an error.
		_ = pw.CloseWithError(writeUIMessageChunksSSEUntil(ctx, chunks, pw, init, nil, uiChunkStreamFailure(init), bodyStop))
	}()
	return &http.Response{
		StatusCode: status,
		Status:     statusText,
		Header:     headers,
		Body:       body,
	}, nil
}

// uiChunksBody is the body of a chunk stream response: closing it also stops
// the goroutine that feeds it.
type uiChunksBody struct {
	*io.PipeReader
	signalStop func()
}

func (b *uiChunksBody) Close() error {
	b.signalStop()
	return b.PipeReader.Close()
}

// uiSSETeeBuffer is the ConsumeSSEStream branch of the SSE tee. Writes never
// block: the bytes queue in memory until the consumer reads them, as each
// branch of a TS ReadableStream tee() reads at its own pace, so a slow
// consumer cannot hold up the response. Once the consumer returns, later
// writes are dropped.
type uiSSETeeBuffer struct {
	mu      sync.Mutex
	cond    *sync.Cond
	buf     []byte
	closed  bool
	discard bool
	// err ends the consumer's stream instead of io.EOF (the source failed).
	err error
	// done is closed by stop.
	done chan struct{}
}

func newUISSETeeBuffer() *uiSSETeeBuffer {
	b := &uiSSETeeBuffer{done: make(chan struct{})}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func (b *uiSSETeeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.discard && !b.closed {
		b.buf = append(b.buf, p...)
		b.cond.Broadcast()
	}
	return len(p), nil
}

func (b *uiSSETeeBuffer) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(b.buf) == 0 && !b.closed {
		b.cond.Wait()
	}
	if len(b.buf) == 0 {
		if b.err != nil {
			return 0, b.err
		}
		return 0, io.EOF
	}
	n := copy(p, b.buf)
	b.buf = b.buf[n:]
	if len(b.buf) == 0 {
		b.buf = nil
	}
	return n, nil
}

// Close ends the consumer's stream after the bytes already queued.
func (b *uiSSETeeBuffer) Close() {
	b.closeWithError(nil)
}

// closeWithError ends the consumer's stream after the bytes already queued;
// a non-nil err is what its next Read returns instead of io.EOF.
func (b *uiSSETeeBuffer) closeWithError(err error) {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		b.err = err
	}
	b.cond.Broadcast()
	b.mu.Unlock()
}

// abortWith ends the branch for good: later writes are dropped and the reader,
// after the bytes already queued, gets err instead of io.EOF. The drain (stop
// channel done) ends. A branch already closed keeps its own end.
func (b *uiSSETeeBuffer) abortWith(err error) {
	b.mu.Lock()
	if !b.discard {
		b.discard = true
		close(b.done)
	}
	if !b.closed {
		b.closed = true
		b.err = err
	}
	b.cond.Broadcast()
	b.mu.Unlock()
}

// stop drops the queued bytes and every later write (the consumer returned).
func (b *uiSSETeeBuffer) stop() {
	b.mu.Lock()
	if !b.discard {
		b.discard = true
		close(b.done)
	}
	b.buf = nil
	b.mu.Unlock()
}

// stopped reports whether the consumer returned.
func (b *uiSSETeeBuffer) stopped() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.discard
}

// writeUIMessageChunksSSE is the shared SSE writer behind the Pipe* and
// response helpers and returns the first write error. A ConsumeSSEStream
// callback runs in its own goroutine on a buffered copy (uiSSETeeBuffer);
// nothing waits for it (TS calls consumeSseStream without awaiting it). Only
// this function and the drain it starts write to w or the copy, so the
// callback never touches w.
//
// The copy gets each SSE event before w does. When a write to w fails (the
// client disconnected) while the callback is still reading, the function
// returns the write error but keeps reading chunks into the copy in the
// background until they end or the callback returns: TS tees the SSE stream,
// and cancelling the response branch does not cancel the source while the
// consumeSseStream branch still reads it. release is called once chunks are
// no longer read (at return, or when that drain ends); it may be nil.
//
// failure, when set, reports whether the source of chunks failed once chunks
// closes. A failed source ends the SSE stream without "data: [DONE]" (TS
// JsonToSseTransformStream writes it only in flush, which an errored stream
// skips), the copy's reader gets that error, and it is returned.
func writeUIMessageChunksSSE(chunks <-chan UIMessageChunk, w io.Writer, init *UIMessageStreamResponseInit, release func(), failure func() error) error {
	return writeUIMessageChunksSSEUntil(context.Background(), chunks, w, init, release, failure, nil)
}

// writeUIMessageChunksSSEUntil is writeUIMessageChunksSSE that also ends when
// bodyStop closes (a nil bodyStop never does): the consumer of the response
// body has gone, which a write would only find out at the next event. A non-nil
// ctx that is done ends the ConsumeSSEStream branch as well: its reader gets
// the bytes already queued, then the cause of ctx (the whole call is over, so
// nothing keeps draining the source). Without ctx (Body.Close alone) that
// branch lives until the source ends.
func writeUIMessageChunksSSEUntil(ctx context.Context, chunks <-chan UIMessageChunk, w io.Writer, init *UIMessageStreamResponseInit, release func(), failure func() error, bodyStop <-chan struct{}) error {
	drainStarted := false
	if release == nil {
		release = func() {}
	}
	var side *uiSSETeeBuffer
	if init != nil && init.ConsumeSSEStream != nil {
		side = newUISSETeeBuffer()
		consume := init.ConsumeSSEStream
		// A panic in the caller's callback must not end the process; like its
		// error, it is not reported (TS does not await it). A consumer that
		// stops reading early must not keep the rest of the response queued:
		// the stop is in done, which also runs when the callback panics or
		// calls runtime.Goexit.
		guard.Go("ConsumeSSEStream", func() {
			// The callback's error is not returned (TS does not await it).
			_ = consume(side)
		}, func(*guard.Fault) { side.stop() })
	}

	var stopCtxWatch = func() bool { return true }
	if side != nil && ctx != nil {
		stopCtxWatch = context.AfterFunc(ctx, func() { side.abortWith(context.Cause(ctx)) })
	}
	defer func() {
		// the drain, when it started, owns the watch until it ends
		if !drainStarted {
			stopCtxWatch()
		}
	}()

	var keepAlive time.Duration
	if init != nil && init.KeepAliveMs != nil {
		keepAlive = *init.KeepAliveMs
	}

	bw := bufio.NewWriter(w)
	// The flush error is returned instead of discarded (TS
	// write-to-server-response.ts's pipe helpers return a promise that
	// rejects on a write/flush failure), and the underlying writer's Flush
	// is called when it implements http.Flusher so an SSE consumer receives
	// each event immediately instead of in ~4KiB batches (audit rows
	// #56/#76).
	flusher, _ := w.(http.Flusher)
	emit := func(event []byte) error {
		if side != nil {
			_, _ = side.Write(event)
		}
		if _, err := bw.Write(event); err != nil {
			return err
		}
		if err := bw.Flush(); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}

	var newTimer func(time.Duration) uiKeepAliveTimer
	if init != nil {
		newTimer = init.newKeepAliveTimer
	}
	sawDone := false
	writeFailed, err := writeUISSEEvents(chunks, keepAlive, true, bodyStop, failure, func(event []byte) error {
		if string(event) == uiSSEDoneEvent {
			sawDone = true
		}
		return emit(event)
	}, newTimer)
	if !writeFailed && err == nil && !sawDone && bodyStop != nil {
		select {
		case <-bodyStop:
			// The response body has gone: like a failed write, and the rest
			// of the chunks still belong to the ConsumeSSEStream branch.
			writeFailed = true
		default:
		}
	}
	// sawDone: the copy already got the closing [DONE] (emit queues for it before
	// the response write that failed), and the source has ended: a drain would
	// queue a second one.
	if !writeFailed || side == nil || side.stopped() || sawDone {
		if side != nil {
			if ctx != nil && ctx.Err() != nil {
				side.abortWith(context.Cause(ctx))
			}
			if writeFailed {
				side.Close()
			} else {
				side.closeWithError(err)
			}
		}
		release()
		return err
	}
	drainStarted = true
	go func() {
		defer release()
		defer stopCtxWatch()
		_, drainErr := writeUISSEEvents(chunks, keepAlive, false, side.done, failure, func(event []byte) error {
			_, _ = side.Write(event)
			return nil
		}, newTimer)
		side.closeWithError(drainErr)
	}()
	return err
}

const uiSSEDoneEvent = "data: [DONE]\n\n"

// writeUISSEEvents emits the SSE events of chunks: the opening comment (when
// open and keep-alive is on), one data event per chunk, keep-alive comments
// after keepAlive without a chunk (0 turns them off), and "data: [DONE]"
// once chunks closes, unless failure reports that their source failed (that
// error is returned instead). It stops early when stop closes. writeFailed
// reports whether err came from emit rather than from the source or from
// encoding a chunk.
//
// newTimer makes the keep-alive timer (nil: a time.Timer); tests inject one
// they fire and observe themselves.
func writeUISSEEvents(chunks <-chan UIMessageChunk, keepAlive time.Duration, open bool, stop <-chan struct{}, failure func() error, emit func([]byte) error, newTimer func(time.Duration) uiKeepAliveTimer) (writeFailed bool, err error) {
	if keepAlive > 0 && open {
		// Flush an opening comment immediately, before the first real chunk
		// is available, so a reverse proxy sees the response start right
		// away instead of timing out an idle connection. Mirrors TS
		// createSseStreamWithKeepAlive's STREAM_OPEN_COMMENT.
		if err := emit([]byte(sseStreamOpenComment)); err != nil {
			return true, err
		}
	}
	var tick <-chan time.Time
	var timer uiKeepAliveTimer
	if keepAlive > 0 {
		if newTimer != nil {
			timer = newTimer(keepAlive)
		} else {
			timer = realUIKeepAliveTimer{time.NewTimer(keepAlive)}
		}
		defer timer.Stop()
		tick = timer.C()
	}
	for {
		// A stop wins over a chunk or a keep-alive tick that is ready at the
		// same time (select picks among ready cases at random): TS cancel
		// clears the keep-alive interval and releases the reader at once, so
		// nothing is written after it (stop closed by emit itself included).
		select {
		case <-stop:
			return false, nil
		default:
		}
		select {
		case chunk, ok := <-chunks:
			if !ok {
				if failure != nil {
					if err := failure(); err != nil {
						return false, err
					}
				}
				if err := emit([]byte(uiSSEDoneEvent)); err != nil {
					return true, err
				}
				return false, nil
			}
			event, err := uiSSEEventBytes(chunk)
			if err != nil {
				return false, err
			}
			if err := emit(event); err != nil {
				return true, err
			}
			if timer != nil {
				timer.Reset(keepAlive)
			}
		case <-tick:
			if err := emit([]byte(sseKeepAliveComment)); err != nil {
				return true, err
			}
			timer.Reset(keepAlive)
		case <-stop:
			return false, nil
		}
	}
}

// uiKeepAliveTimer is the timer of the SSE keep-alive comments: a *time.Timer
// in production, a hand-fired one in tests.
type uiKeepAliveTimer interface {
	C() <-chan time.Time
	Reset(time.Duration)
	Stop()
}

type realUIKeepAliveTimer struct{ t *time.Timer }

func (r realUIKeepAliveTimer) C() <-chan time.Time   { return r.t.C }
func (r realUIKeepAliveTimer) Reset(d time.Duration) { r.t.Reset(d) }
func (r realUIKeepAliveTimer) Stop()                 { r.t.Stop() }

// ReadUIMessageStream reads Server-Sent Events whose data are JSON UI
// message chunks, as TS DefaultChatTransport does with parseJsonEventStream:
// the bytes are decoded as UTF-8 the way TextDecoderStream decodes them (a
// leading byte order mark dropped, each invalid subpart one U+FFFD), events
// are framed like eventsource-parser (LF, CRLF and bare CR line endings,
// multi-line data joined with "\n", an event dispatched only at a blank
// line), and a `[DONE]` event is skipped. Data that is not valid JSON is an
// error.
func ReadUIMessageStream(r io.Reader) ([]UIMessageChunk, error) {
	if r == nil {
		return nil, fmt.Errorf("reader is required")
	}
	// The parser drops one leading byte order mark, as TextDecoderStream
	// (ignoreBOM false) does; a second one stays, so the first line is no
	// data field (TS: eventsource-parser strips only the mis-decoded
	// "\xEF\xBB\xBF" characters).
	parser := streaming.NewSSEParser(r)
	chunks := make([]UIMessageChunk, 0)
	for {
		event, err := parser.Next()
		if err == io.EOF {
			return chunks, nil
		}
		if err != nil {
			return nil, err
		}
		data := decodeSSEDataUTF8(event.Data)
		if data == "[DONE]" {
			continue
		}
		var value interface{}
		if err := jsonexact.Unmarshal([]byte(data), &value); err != nil {
			return nil, err
		}
		// TS parseJsonEventStream validates each chunk against
		// uiMessageChunkSchema (objects only): null, a number, a string or an
		// array fails with a TypeValidationError.
		chunk, ok := value.(map[string]interface{})
		if !ok {
			return nil, providererrors.NewValidationErrorWithContext(value, "Invalid UI message chunk: expected an object", nil, &providererrors.ValidationContext{})
		}
		if typ, _ := chunk["type"].(string); !isKnownUIMessageChunkType(typ) {
			return nil, providererrors.NewValidationErrorWithContext(value, "Invalid UI message chunk: unknown type", nil, &providererrors.ValidationContext{})
		}
		chunks = append(chunks, UIMessageChunk(chunk))
	}
}

// isKnownUIMessageChunkType reports a chunk type of TS uiMessageChunkSchema:
// the types of uiChunkTSKeyOrders, the step markers and any data-* type. The
// schema is a union of strict types, so a type the client does not know is a
// TypeValidationError, not a chunk to pass on.
func isKnownUIMessageChunkType(typ string) bool {
	if _, ok := uiChunkTSKeyOrders[typ]; ok {
		return true
	}
	switch typ {
	case "start-step", "finish-step", "reset-step":
		return true
	}
	return strings.HasPrefix(typ, "data-")
}

// decodeSSEDataUTF8 replaces invalid UTF-8 in one event's data as WHATWG
// TextDecoder does (one U+FFFD per maximal invalid subpart). Line
// terminators always end an incomplete sequence, so decoding the data of
// each event equals decoding the whole stream. A byte order mark inside the
// data is kept: prompt.DecodeUTF8Text drops a leading one, so it decodes the
// data behind one ASCII byte.
func decodeSSEDataUTF8(data string) string {
	if utf8.ValidString(data) {
		return data
	}
	return prompt.DecodeUTF8Text(append([]byte{' '}, data...))[1:]
}

type resultChunkConversionOptions struct {
	SendReasoning bool
	SendSources   bool
	OnError       func(error) string
	// RedactToolErrors sends the error text of failed tool calls through
	// OnError instead of the text the model received.
	RedactToolErrors bool
	Tools            []types.Tool
}

func convertProviderChunkToUIMessageChunks(chunk provider.StreamChunk, opts resultChunkConversionOptions) []UIMessageChunk {
	out := make([]UIMessageChunk, 0, 2)

	withMeta := func(part map[string]interface{}) {
		if len(chunk.ProviderMetadata) == 0 {
			return
		}
		var providerMetadata map[string]interface{}
		// TS part.providerMetadata is the part's object as is (no second
		// parse): a __proto__ key it holds stays (UnmarshalPlain).
		if err := jsonexact.UnmarshalPlain(chunk.ProviderMetadata, &providerMetadata); err == nil && len(providerMetadata) > 0 {
			part["providerMetadata"] = providerMetadata
		}
	}
	// Mirrors TS toUIMessageChunk isDynamic: a registered tool decides on its
	// own type (so an invalid call to a static tool stays a static UI part);
	// only tools missing from the tool set (provider-executed dynamic tools,
	// NoSuchTool calls) fall back to the part's own dynamic flag.
	isDynamicTool := func(toolName string, dynamic bool) bool {
		for _, tool := range opts.Tools {
			if tool.Name == toolName {
				return tool.Type == types.ToolTypeDynamic
			}
		}
		return dynamic
	}

	// The error text of a failed tool call is not altered by default (TS
	// getToolErrorText). In a multi-step call the model has already received
	// this text and may have reasoned about it; the UI message is the record
	// convertToModelMessages sends back on the next request, so replacing the
	// text would change the history after the fact and would not keep the
	// text from the client either (the model's reasoning and answer reach it
	// too).
	getToolErrorText := func(err error) string {
		if opts.RedactToolErrors {
			return opts.OnError(err)
		}
		return providerutils.ToolErrorText(err)
	}

	switch chunk.Type {
	case provider.ChunkTypeRaw, provider.ChunkTypePing:
		// TS toUIMessageChunk: raw and ping parts have no UI chunk.
		break
	case provider.ChunkTypeResponseMetadata, provider.ChunkTypeFirstChunk:
		break
	case provider.ChunkTypeSteeringMessage:
		// TS to-ui-message-chunk.ts 363-369.
		out = append(out, UIMessageChunk{
			"type":  "steering-message",
			"id":    chunk.ID,
			"parts": steeringMessageUIParts(chunk.SteeringMessage),
		})
	case provider.ChunkTypeTextStart:
		part := map[string]interface{}{"type": "text-start", "id": chunk.ID}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeText:
		part := map[string]interface{}{"type": "text-delta", "id": chunk.ID, "delta": chunk.Text}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeTextEnd:
		part := map[string]interface{}{"type": "text-end", "id": chunk.ID}
		if len(chunk.Citations) > 0 {
			// Round-trip through JSON so the chunk holds the same generic
			// shape as a decoded wire chunk.
			if raw, err := jsonstr.Marshal(chunk.Citations); err == nil {
				var citations []interface{}
				if json.Unmarshal(raw, &citations) == nil {
					part["citations"] = citations
				}
			}
		}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeReasoningStart:
		if !opts.SendReasoning {
			break
		}
		part := map[string]interface{}{"type": "reasoning-start", "id": chunk.ID}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeReasoningEnd:
		if !opts.SendReasoning {
			break
		}
		part := map[string]interface{}{"type": "reasoning-end", "id": chunk.ID}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeReasoning:
		if !opts.SendReasoning {
			break
		}
		delta := chunk.Reasoning
		if delta == "" {
			delta = chunk.Text
		}
		part := map[string]interface{}{"type": "reasoning-delta", "id": chunk.ID, "delta": delta}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeSource:
		if chunk.SourceContent == nil || !opts.SendSources {
			break
		}
		// TS part.providerMetadata is the source's own metadata; providers
		// keep it on SourceContent (a chunk-level copy wins).
		if len(chunk.ProviderMetadata) == 0 {
			chunk.ProviderMetadata = chunk.SourceContent.ProviderMetadata
		}
		if chunk.SourceContent.SourceType == "url" {
			part := map[string]interface{}{
				"type":     "source-url",
				"sourceId": chunk.SourceContent.ID,
				"url":      chunk.SourceContent.URL,
			}
			if chunk.SourceContent.Title != "" {
				part["title"] = chunk.SourceContent.Title
			}
			withMeta(part)
			out = append(out, part)
			break
		}
		if chunk.SourceContent.SourceType == "document" {
			// A document source's title is a required string (TS writes
			// it even when empty; the UI message schema requires it).
			part := map[string]interface{}{
				"type":      "source-document",
				"sourceId":  chunk.SourceContent.ID,
				"mediaType": chunk.SourceContent.MediaType,
				"title":     chunk.SourceContent.Title,
			}
			if chunk.SourceContent.Filename != "" {
				part["filename"] = chunk.SourceContent.Filename
			}
			withMeta(part)
			out = append(out, part)
		}
	case provider.ChunkTypeFile:
		fileContent := chunk.GeneratedFileContent
		if fileContent == nil {
			break
		}
		// TS part.providerMetadata is the file's own metadata (as for a
		// source, a chunk-level copy wins).
		if len(chunk.ProviderMetadata) == 0 {
			chunk.ProviderMetadata = fileContent.ProviderMetadata
		}
		part := map[string]interface{}{
			"type":      "file",
			"mediaType": fileContent.MediaType,
			"url":       deriveFileURL(fileContent.MediaType, fileContent),
		}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeReasoningFile:
		if !opts.SendReasoning {
			break
		}
		fileContent := chunk.ReasoningFileContent
		if fileContent == nil {
			break
		}
		if len(chunk.ProviderMetadata) == 0 {
			chunk.ProviderMetadata = fileContent.ProviderMetadata
		}
		part := map[string]interface{}{
			"type":      "reasoning-file",
			"mediaType": fileContent.MediaType,
			"url":       deriveFileURLFromReasoning(fileContent, fileContent.MediaType),
		}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeCustom:
		if chunk.CustomContent == nil {
			break
		}
		// TS part.providerMetadata is the custom part's own metadata;
		// providers keep it on CustomContent (a chunk-level copy wins).
		if len(chunk.ProviderMetadata) == 0 {
			chunk.ProviderMetadata = chunk.CustomContent.ProviderMetadata
		}
		part := map[string]interface{}{
			"type": "custom",
			"kind": chunk.CustomContent.Kind,
		}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeToolCall:
		if chunk.ToolCall == nil {
			break
		}
		if chunk.ToolCall.Invalid {
			invalidCallErrorText := ""
			if chunk.ToolCall.ProviderExecuted {
				invalidCallErrorText = opts.OnError(chunk.ToolCall.Error)
			} else {
				invalidCallErrorText = getToolErrorText(chunk.ToolCall.Error)
			}
			part := map[string]interface{}{
				"type":       "tool-input-error",
				"toolCallId": chunk.ToolCall.ID,
				"toolName":   chunk.ToolCall.ToolName,
				"input":      invalidToolCallInput(*chunk.ToolCall),
				// streamText sends the model a tool result for an invalid
				// tool call only when the tool is not provider-executed.
				"errorText": invalidCallErrorText,
			}
			if chunk.ToolCall.ProviderExecuted || chunk.ToolCall.ProviderExecutedSet {
				part["providerExecuted"] = chunk.ToolCall.ProviderExecuted
			}
			if chunk.ToolCall.ToolMetadata != nil {
				part["toolMetadata"] = chunk.ToolCall.ToolMetadata
			}
			if isDynamicTool(chunk.ToolCall.ToolName, chunk.ToolCall.Dynamic) {
				part["dynamic"] = true
			}
			if chunk.ToolCall.Title != "" {
				part["title"] = chunk.ToolCall.Title
			}
			if len(chunk.ToolCall.ProviderMetadata) > 0 {
				part["providerMetadata"] = chunk.ToolCall.ProviderMetadata
			}
			withMeta(part)
			out = append(out, part)
			break
		}
		part := map[string]interface{}{
			"type":       "tool-input-available",
			"toolCallId": chunk.ToolCall.ID,
			"toolName":   chunk.ToolCall.ToolName,
			"input":      chunk.ToolCall.Arguments,
		}
		// TS forwards providerExecuted whenever it is not undefined, so an
		// explicit false (ProviderExecutedSet) is kept.
		if chunk.ToolCall.ProviderExecuted || chunk.ToolCall.ProviderExecutedSet {
			part["providerExecuted"] = chunk.ToolCall.ProviderExecuted
		}
		if chunk.ToolCall.ToolMetadata != nil {
			part["toolMetadata"] = chunk.ToolCall.ToolMetadata
		}
		if isDynamicTool(chunk.ToolCall.ToolName, chunk.ToolCall.Dynamic) {
			part["dynamic"] = true
		}
		if chunk.ToolCall.Title != "" {
			part["title"] = chunk.ToolCall.Title
		}
		if len(chunk.ToolCall.ProviderMetadata) > 0 {
			part["providerMetadata"] = chunk.ToolCall.ProviderMetadata
		}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeToolInputStart:
		if chunk.ToolCall == nil {
			break
		}
		part := map[string]interface{}{
			"type":       "tool-input-start",
			"toolCallId": chunk.ToolCall.ID,
			"toolName":   chunk.ToolCall.ToolName,
		}
		if chunk.ToolCall.InputEncoding != "" {
			part["inputEncoding"] = chunk.ToolCall.InputEncoding
		}
		// TS forwards providerExecuted whenever it is not undefined, so an
		// explicit false (ProviderExecutedSet) is kept.
		if chunk.ToolCall.ProviderExecuted || chunk.ToolCall.ProviderExecutedSet {
			part["providerExecuted"] = chunk.ToolCall.ProviderExecuted
		}
		if chunk.ToolCall.ToolMetadata != nil {
			part["toolMetadata"] = chunk.ToolCall.ToolMetadata
		}
		// TS streamText gives every tool-input-start a boolean dynamic
		// (`chunk.dynamic ?? tool?.type === 'dynamic'`), and toUIMessageChunk
		// copies it for a tool missing from the tool set, so an unknown or
		// provider-executed tool that is not in the set writes dynamic: false.
		if hasUITool(opts.Tools, chunk.ToolCall.ToolName) {
			if isDynamicTool(chunk.ToolCall.ToolName, chunk.ToolCall.Dynamic) {
				part["dynamic"] = true
			}
		} else {
			part["dynamic"] = chunk.ToolCall.Dynamic
		}
		if chunk.ToolCall.Title != "" {
			part["title"] = chunk.ToolCall.Title
		}
		if len(chunk.ToolCall.ProviderMetadata) > 0 {
			part["providerMetadata"] = chunk.ToolCall.ProviderMetadata
		}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeToolInputDelta:
		part := map[string]interface{}{
			"type":           "tool-input-delta",
			"toolCallId":     chunk.ID,
			"inputTextDelta": chunk.Text,
		}
		out = append(out, part)
	case provider.ChunkTypeToolInputEnd:
		break
	case provider.ChunkTypeToolApprovalRequest:
		if chunk.ToolApprovalRequest == nil {
			break
		}
		part := map[string]interface{}{
			"type":       "tool-approval-request",
			"approvalId": chunk.ToolApprovalRequest.ApprovalID,
			"toolCallId": chunk.ToolApprovalRequest.ToolCallID,
		}
		if part["toolCallId"] == "" {
			part["toolCallId"] = chunk.ToolApprovalRequest.ToolCall.ID
		}
		if chunk.ToolApprovalRequest.IsAutomatic {
			part["isAutomatic"] = true
		}
		if chunk.ToolApprovalRequest.Signature != "" {
			part["signature"] = chunk.ToolApprovalRequest.Signature
		}
		// TS: only when the schema input differs from the (transformed)
		// tool call input.
		if input := chunk.ToolApprovalRequest.InputSchemaInput; input != nil && !isDeepEqualJSONData(input, chunk.ToolApprovalRequest.ToolCall.Arguments) {
			part["inputSchemaInput"] = input
		}
		// TS forwards `reason` when it is not undefined: a given "" is kept.
		if chunk.ToolApprovalRequest.HasReason() {
			part["reason"] = chunk.ToolApprovalRequest.Reason
		}
		out = append(out, part)
	case provider.ChunkTypeToolApprovalResponse:
		if chunk.ToolApprovalResponse == nil {
			break
		}
		part := map[string]interface{}{
			"type":       "tool-approval-response",
			"approvalId": chunk.ToolApprovalResponse.ApprovalID,
			"approved":   chunk.ToolApprovalResponse.Approved,
		}
		if chunk.ToolApprovalResponse.HasReason() {
			part["reason"] = chunk.ToolApprovalResponse.Reason
		}
		// TS forwards providerExecuted when it is not undefined, so an
		// explicit false (ProviderExecutedSet) is kept.
		if chunk.ToolApprovalResponse.ProviderExecuted || chunk.ToolApprovalResponse.ProviderExecutedSet {
			part["providerExecuted"] = chunk.ToolApprovalResponse.ProviderExecuted
		}
		out = append(out, part)
	case provider.ChunkTypeToolOutputDenied:
		toolCallID := ""
		if chunk.ToolResult != nil {
			toolCallID = chunk.ToolResult.ToolCallID
		}
		out = append(out, map[string]interface{}{
			"type":       "tool-output-denied",
			"toolCallId": toolCallID,
		})
	case provider.ChunkTypeToolResult:
		if chunk.ToolResult == nil {
			break
		}
		approvalID := chunk.ToolResult.ApprovalID
		if approvalID == "" {
			approvalID = chunk.ToolResult.ToolCallID
		}
		if chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusUserApproval ||
			chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusApproved ||
			chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusDenied {
			request := map[string]interface{}{
				"type":       "tool-approval-request",
				"approvalId": approvalID,
				"toolCallId": chunk.ToolResult.ToolCallID,
			}
			if chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusApproved ||
				chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusDenied {
				request["isAutomatic"] = true
			}
			if chunk.ToolResult.ApprovalSignature != "" {
				request["signature"] = chunk.ToolResult.ApprovalSignature
			}
			if chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusUserApproval && chunk.ToolResult.ApprovalReason != nil {
				request["reason"] = *chunk.ToolResult.ApprovalReason
			}
			out = append(out, request)
			if chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusUserApproval {
				break
			}
			response := map[string]interface{}{
				"type":       "tool-approval-response",
				"approvalId": approvalID,
				"approved":   chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusApproved,
			}
			if chunk.ToolResult.ApprovalReason != nil {
				response["reason"] = *chunk.ToolResult.ApprovalReason
			}
			if chunk.ToolResult.ProviderExecuted || chunk.ToolResult.ProviderExecutedSet {
				response["providerExecuted"] = chunk.ToolResult.ProviderExecuted
			}
			out = append(out, response)
			if chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusDenied {
				out = append(out, map[string]interface{}{
					"type":       "tool-output-denied",
					"toolCallId": chunk.ToolResult.ToolCallID,
				})
				break
			}
			if chunk.ToolResult.ProviderExecuted && chunk.ToolResult.Result == nil && chunk.ToolResult.Error == nil {
				break
			}
		}
		if chunk.ToolResult.ApprovalStatus == types.ToolApprovalStatusDenied {
			part := map[string]interface{}{
				"type":       "tool-output-denied",
				"toolCallId": chunk.ToolResult.ToolCallID,
			}
			out = append(out, part)
			break
		}
		partType := "tool-output-available"
		part := map[string]interface{}{
			"type":       partType,
			"toolCallId": chunk.ToolResult.ToolCallID,
			"output":     chunk.ToolResult.Result,
		}
		if chunk.ToolResult.ToolMetadata != nil {
			part["toolMetadata"] = chunk.ToolResult.ToolMetadata
		}
		if chunk.ToolResult.Error != nil {
			var errorText string
			if !chunk.ToolResult.ProviderExecuted {
				errorText = getToolErrorText(chunk.ToolResult.Error)
			} else {
				// TS: typeof error === 'string' ? error : JSON.stringify(error),
				// without calling onError. A structured provider error travels
				// in Result.
				errorText = chunk.ToolResult.Error.Error()
				switch v := chunk.ToolResult.Result.(type) {
				case nil:
				case string:
					errorText = v
				default:
					if b, err := jsonstr.Marshal(v); err == nil {
						errorText = string(b)
					}
				}
			}
			partType = "tool-output-error"
			part = map[string]interface{}{
				"type":       partType,
				"toolCallId": chunk.ToolResult.ToolCallID,
				"errorText":  errorText,
			}
			if chunk.ToolResult.ProviderExecuted && chunk.ToolResult.Result == nil && errwalk.Is(chunk.ToolResult.Error, errProviderToolNoValue) {
				// TS JSON.stringify(undefined) for a provider tool error
				// without a value: the chunk has no errorText.
				delete(part, "errorText")
			}
			if chunk.ToolResult.ToolMetadata != nil {
				part["toolMetadata"] = chunk.ToolResult.ToolMetadata
			}
		}
		// TS forwards providerExecuted when it is not undefined. An approved
		// result's flag came from its tool call (for the approval response);
		// the locally executed output itself has none in TS.
		if chunk.ToolResult.ProviderExecuted {
			part["providerExecuted"] = true
		} else if chunk.ToolResult.ProviderExecutedSet && chunk.ToolResult.ApprovalStatus != types.ToolApprovalStatusApproved {
			part["providerExecuted"] = false
		}
		if isDynamicTool(chunk.ToolResult.ToolName, chunk.ToolResult.Dynamic) {
			part["dynamic"] = true
		}
		if chunk.ToolResult.Preliminary {
			part["preliminary"] = true
		}
		if len(chunk.ToolResult.ProviderMetadata) > 0 {
			part["providerMetadata"] = chunk.ToolResult.ProviderMetadata
		}
		withMeta(part)
		out = append(out, part)
	case provider.ChunkTypeError:
		out = append(out, map[string]interface{}{
			"type":      "error",
			"errorText": opts.OnError(streamChunkError(&chunk)),
		})
	// ChunkTypeFinish is handled by toUIMessageChunks' own switch (alongside
	// ChunkTypeFinishStep) before this function is ever reached, so it is
	// intentionally absent here.
	default:
		if chunk.Type == "start-step" {
			out = append(out, map[string]interface{}{"type": "start-step"})
			break
		}
		if chunk.Type == provider.ChunkTypeStreamStart {
			out = append(out, map[string]interface{}{"type": "start-step"})
			break
		}
		if chunk.Type == provider.ChunkTypeStreamFinish {
			out = append(out, map[string]interface{}{"type": "finish-step"})
			break
		}
		if !knownChunkTypes[chunk.Type] {
			// TS toUIMessageChunk's exhaustive default throws. A UI message
			// stream's guard turns the panic into the stream error.
			panic(&UnknownChunkTypeError{Type: chunk.Type})
		}
	}
	return out
}

// hasUITool reports whether the UI conversion's tool set has a tool named
// toolName (TS `tools?.[toolName] != null`).
func hasUITool(tools []types.Tool, toolName string) bool {
	for _, tool := range tools {
		if tool.Name == toolName {
			return true
		}
	}
	return false
}

// deriveFileURL is the UI file part url: TS `data:${mediaType};base64,${file.base64}`.
// StreamText downloads URL-backed files first, so they carry bytes; a file
// that still holds only a URL (a raw provider stream passed straight to
// ToUIMessageStream) keeps that URL rather than embedding it in a data URL.
func deriveFileURL(mediaType string, file *types.GeneratedFileContent) string {
	if file == nil {
		return ""
	}
	if data, ok := inlineFileBase64(file.FileData, file.Data); ok {
		return "data:" + mediaType + ";base64," + data
	}
	if file.FileData.Type == types.FileDataTypeURL && file.FileData.URL != "" {
		return file.FileData.URL
	}
	if file.URL != "" {
		return file.URL
	}
	return "data:" + mediaType + ";base64,"
}

// inlineFileBase64 returns the base64 of a file's inline bytes, if any.
func inlineFileBase64(fileData types.FileData, data []byte) (string, bool) {
	if fileData.Type == types.FileDataTypeData {
		if fileData.DataString != "" {
			return fileData.DataString, true
		}
		if len(fileData.Data) > 0 {
			return base64.StdEncoding.EncodeToString(fileData.Data), true
		}
	}
	if len(data) > 0 {
		return base64.StdEncoding.EncodeToString(data), true
	}
	return "", false
}

func deriveFileURLFromReasoning(file *types.ReasoningFileContent, mediaType string) string {
	if file == nil {
		return ""
	}
	if data, ok := inlineFileBase64(file.FileData, file.Data); ok {
		return "data:" + mediaType + ";base64," + data
	}
	if file.FileData.Type == types.FileDataTypeURL && file.FileData.URL != "" {
		return file.FileData.URL
	}
	return "data:" + mediaType + ";base64,"
}

// streamChunkError returns the error carried by an error chunk: chunk.Err when
// the provider set it (keeping its type for errors.As in onError handlers),
// else an error built from chunk.Text.
func streamChunkError(chunk *provider.StreamChunk) error {
	if chunk.Err != nil {
		return chunk.Err
	}
	return errors.New(chunk.Text)
}

// invalidToolCallInput is the input of an invalid tool call as TS reports it
// in a tool-input-error chunk: the parsed value when the model's input text
// parsed, the text itself otherwise (parseToolCall's catch block).
func invalidToolCallInput(call types.ToolCall) interface{} {
	if call.Arguments != nil {
		return call.Arguments
	}
	// TS toolCall.input is always text: "" when the model sent none.
	return call.RawArguments
}

// orderedIDSet is a set of open block ids that remembers insertion order, so
// the text-end/reasoning-end parts synthesized when a step closes come out in
// the order the blocks were opened instead of in random map order.
type orderedIDSet struct {
	order []string
	set   map[string]bool
}

func (s *orderedIDSet) has(id string) bool { return s.set[id] }

func (s *orderedIDSet) add(id string) {
	if s.set == nil {
		s.set = map[string]bool{}
	}
	if !s.set[id] {
		s.set[id] = true
		s.order = append(s.order, id)
	}
}

func (s *orderedIDSet) remove(id string) {
	if !s.set[id] {
		return
	}
	delete(s.set, id)
	for i, v := range s.order {
		if v == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
}

func (s *orderedIDSet) snapshot() []string { return append([]string(nil), s.order...) }

func (s *orderedIDSet) clear() { s.order, s.set = nil, nil }
