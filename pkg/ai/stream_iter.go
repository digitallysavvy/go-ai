package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"sync/atomic"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// errNilStream is yielded by the stream iterators when they are given no
// stream to read.
var errNilStream = errors.New("ai: nil stream")

// StreamChunks adapts any provider.TextStream to a range-over-func iterator:
//
//	for chunk, err := range ai.StreamChunks(stream) {
//	    if err != nil {
//	        return err
//	    }
//	    // use chunk
//	}
//
// Every chunk is yielded with a nil error. io.EOF ends the loop without an
// error. Any other error from Next is yielded once as (nil, err) and ends the
// loop. The iterator takes ownership of the stream: Close is called exactly
// once when the loop ends, whether it ran to the end, hit an error, or the
// caller left it early with break, return or a panic. An error returned by
// Close is discarded. No goroutine is started.
//
// The returned iterator is single-use, like the stream it wraps: ranging over
// it a second time reads whatever the (already closed) stream returns.
func StreamChunks(stream provider.TextStream) iter.Seq2[*provider.StreamChunk, error] {
	return func(yield func(*provider.StreamChunk, error) bool) {
		if stream == nil {
			yield(nil, errNilStream)
			return
		}
		defer func() { _ = stream.Close() }()
		for {
			chunk, err := stream.Next()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					yield(nil, err)
				}
				return
			}
			if !yield(chunk, nil) {
				return
			}
		}
	}
}

// StreamTextDeltas is StreamChunks restricted to the text deltas of the
// stream: it yields the Text of every provider.ChunkTypeText chunk that has
// text, in order, and ignores every other chunk type. Error, end-of-stream and
// Close semantics are those of StreamChunks.
func StreamTextDeltas(stream provider.TextStream) iter.Seq2[string, error] {
	return textDeltas(StreamChunks(stream))
}

// textDeltas keeps the non-empty text deltas of a chunk iterator.
func textDeltas(chunks iter.Seq2[*provider.StreamChunk, error]) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		for chunk, err := range chunks {
			if err != nil {
				yield("", err)
				return
			}
			if chunk.Type == provider.ChunkTypeText && chunk.Text != "" {
				if !yield(chunk.Text, nil) {
					return
				}
			}
		}
	}
}

// AllChunks returns an iterator over the full, processed multi-step chunk
// sequence, the range-over-func form of ChunksContext. Chunks are yielded with
// a nil error; the loop ends when the stream ends or the result is closed.
// A stream error, or ctx being cancelled, is yielded once as (nil, err) and
// ends the loop. Closing the result (from the loop body or another goroutine)
// ends the loop without an error.
//
// It reads the same shared cursor as Stream, Chunks and ChunksContext
// (obtained when ranging starts), so:
//
//   - ranging again, or mixing with Stream or Chunks, resumes where the
//     previous reader stopped; it does not replay. Use NewStream for an
//     independent replaying cursor.
//   - leaving the loop early (break, return, cancelled ctx) releases only this
//     iterator: the shared cursor stays attached and no chunk is lost, exactly
//     as for ChunksContext. Close the result to stop the generation.
//   - other accessors that own their own cursor (NewStream, ReadAll, Text,
//     ElementStream, ...) can run concurrently.
//
// On a result built by StreamText, no goroutine outlives the loop.
func (r *StreamTextResult) AllChunks(ctx context.Context) iter.Seq2[*provider.StreamChunk, error] {
	return func(yield func(*provider.StreamChunk, error) bool) {
		// A local copy: the iterator value may be ranged by several
		// goroutines, which must not write the captured ctx.
		ctx := ctx
		if ctx == nil {
			ctx = context.Background()
		}
		r.rangeSharedCursor(ctx, r.Stream(), yield)
	}
}

// TextDeltas returns an iterator over the text deltas of the full multi-step
// stream: AllChunks restricted to non-empty provider.ChunkTypeText chunks.
// Cursor sharing, early exit and error rules are those of AllChunks.
func (r *StreamTextResult) TextDeltas(ctx context.Context) iter.Seq2[string, error] {
	return textDeltas(r.AllChunks(ctx))
}

// rangeSharedCursor yields the chunks of the shared cursor stream until it
// ends, fails, ctx is cancelled, the result is closed or yield returns false.
// It mirrors ChunksContext without the channel and the producer goroutine:
// only a watcher goroutine that wakes a blocked read, which has exited when
// it returns.
func (r *StreamTextResult) rangeSharedCursor(ctx context.Context, stream provider.TextStream, yield func(*provider.StreamChunk, error) bool) {
	buf, _ := stream.(*chunkBufferReader)
	closed := r.closedSignal()
	var ctxDone atomic.Bool
	finished := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-ctx.Done():
			if buf != nil {
				ctxDone.Store(true)
				buf.buf.wake()
			} else {
				_ = stream.Close()
			}
		case <-closed:
			_ = stream.Close()
		case <-finished:
		}
	}()
	defer func() {
		close(finished)
		<-exited
	}()
	if buf == nil {
		// A stream without the shared buffer cannot be detached: leaving
		// early closes it, as ChunksContext does.
		defer func() { _ = stream.Close() }()
	}
	for {
		var chunk *provider.StreamChunk
		var err error
		if buf != nil {
			chunk, err = buf.nextUnless(ctxDone.Load)
		} else {
			chunk, err = stream.Next()
		}
		if err != nil {
			switch {
			case ctx.Err() != nil && (errors.Is(err, errReadAborted) || errors.Is(err, io.EOF)):
				yield(nil, ctx.Err())
			case errors.Is(err, io.EOF):
			default:
				yield(nil, err)
			}
			return
		}
		// A cancelled ctx wins over a ready chunk: the chunk goes back to
		// the shared cursor instead of to a consumer that stopped.
		if ctx.Err() != nil {
			if buf != nil {
				buf.unread()
			}
			yield(nil, ctx.Err())
			return
		}
		if !yield(chunk, nil) {
			return
		}
	}
}

// closedNow reports whether Close has been called on the result.
func (r *StreamTextResult) closedNow() bool {
	select {
	case <-r.closedSignal():
		return true
	default:
		return false
	}
}

// AllChunks claims the only cursor over the full chunk stream when ranging
// starts and yields its chunks, the range-over-func form of Stream. Rules:
//
//   - a second accessor, response helper or iterator on the same result (also
//     a second range over this iterator) yields ErrStreamAlreadyConsumed as
//     its only element, as TS AI_StreamAlreadyConsumedError;
//   - leaving the loop early or cancelling ctx closes the stream and cancels
//     the generation, as closing the stream returned by Stream does;
//   - a stream error ends the loop with (nil, err).
//
// The producer waits for the loop (backpressure), so range it promptly.
func (s *StreamTextSingleConsumerResult) AllChunks(ctx context.Context) iter.Seq2[*provider.StreamChunk, error] {
	return func(yield func(*provider.StreamChunk, error) bool) {
		ctx := ctx // local copy, see StreamTextResult.AllChunks
		if ctx == nil {
			ctx = context.Background()
		}
		stream, err := s.Stream()
		if err != nil {
			yield(nil, err)
			return
		}
		// The cancel watcher closes the stream on its own goroutine: the
		// result's Close calls the model's stream Close, so a panic there is
		// caught and reported as the loop's error instead of ending the
		// process.
		closeFault := newAfterFuncFault()
		stop := context.AfterFunc(ctx, closeFault.run(func() { _ = stream.Close() }))
		defer stop()
		for chunk, err := range StreamChunks(stream) {
			if err == nil && ctx.Err() != nil {
				yield(nil, ctx.Err())
				return
			}
			if !yield(chunk, err) {
				return
			}
		}
		// A cancelled ctx closes the stream, which then reads as a clean end.
		if ctx.Err() != nil {
			if ferr := closeFault.wait(stop); ferr != nil {
				yield(nil, ferr)
				return
			}
			yield(nil, ctx.Err())
		}
	}
}

// TextDeltas is AllChunks restricted to non-empty text deltas. Claiming,
// early exit and error rules are those of AllChunks.
func (s *StreamTextSingleConsumerResult) TextDeltas(ctx context.Context) iter.Seq2[string, error] {
	return textDeltas(s.AllChunks(ctx))
}

// AllElements is the range-over-func form of ElementStream: it yields the
// elements of a streamed array as they complete (the element still being
// streamed is held back), following the same per-step rules as ElementStream.
// A stream or maxItems validation error is yielded once as (zero, err) and
// ends the loop. Closing the result ends the loop without an error.
//
// The OnElement, OnError and OnComplete callbacks of opts are not used: the
// loop body and the yielded error replace them.
//
// The loop reads its own cursor, so it can run alongside Stream, Chunks and
// the other accessors. Leaving it early releases everything it holds and does
// not touch the result. Cancelling ctx ends the loop with ctx.Err() and
// closes the result (cancelling the generation), the only way to unblock a
// read waiting for the model, as for ElementStream.
func AllElements[ELEMENT any](ctx context.Context, result *StreamTextResult, opts ElementStreamOptions[ELEMENT]) iter.Seq2[ElementStreamResult[ELEMENT], error] {
	return rangeElements(ctx, result, func(emit func(ElementStreamResult[ELEMENT]) bool) error {
		arr := &arrayOutput[ELEMENT]{elementSchema: opts.ElementSchema, maxItems: opts.MaxItems}
		return streamArrayElements(result, nil, arr, arr.ParsePartialOutput, arr.maxItems, emit)
	})
}

// AllElementsWithOutput is AllElements for a result whose elements come from
// an ArrayOutput, the range-over-func form of ElementStreamWithOutput. The
// output's MaxItems bound applies.
func AllElementsWithOutput[ELEMENT any](ctx context.Context, result *StreamTextResult, output Output[[]ELEMENT, []ELEMENT]) iter.Seq2[ElementStreamResult[ELEMENT], error] {
	return rangeElements(ctx, result, func(emit func(ElementStreamResult[ELEMENT]) bool) error {
		var maxItems *int
		if arr, ok := output.(*arrayOutput[ELEMENT]); ok {
			maxItems = arr.maxItems
		}
		spec, _ := output.(outputProcessor)
		return streamArrayElements(result, output, spec, output.ParsePartialOutput, maxItems, emit)
	})
}

// AllElementsSingleConsumer is AllElements for a single-consumer result. It
// claims the stream when ranging starts: if another accessor already did, the
// only element is (zero, ErrStreamAlreadyConsumed), as for
// ElementStreamSingleConsumer.
//
// The claim is the only consumer, so leaving the loop early (break, return, a
// panic in the body), an error and a cancelled ctx close the result: the
// generation is cancelled and the provider connection released, as for
// AllChunks. A loop that ran to the end leaves the result as it is.
func AllElementsSingleConsumer[ELEMENT any](ctx context.Context, s *StreamTextSingleConsumerResult, opts ElementStreamOptions[ELEMENT]) iter.Seq2[ElementStreamResult[ELEMENT], error] {
	return func(yield func(ElementStreamResult[ELEMENT], error) bool) {
		if err := s.claim(); err != nil {
			yield(ElementStreamResult[ELEMENT]{}, err)
			return
		}
		// ranToEnd stays false on a panic in the loop body (the assignment
		// below is never reached) as well as on break and on an error.
		ranToEnd := false
		defer func() {
			if !ranToEnd {
				_ = s.r.Close()
			}
		}()
		clean := true
		AllElements[ELEMENT](ctx, s.r, opts)(func(e ElementStreamResult[ELEMENT], err error) bool {
			if err != nil {
				clean = false
			}
			if !yield(e, err) {
				clean = false
				return false
			}
			return true
		})
		ranToEnd = clean
	}
}

// rangeElements runs a synchronous element producer as an iterator. run calls
// emit for each element and stops when emit returns false.
func rangeElements[ELEMENT any](ctx context.Context, result *StreamTextResult, run func(emit func(ElementStreamResult[ELEMENT]) bool) error) iter.Seq2[ElementStreamResult[ELEMENT], error] {
	return func(yield func(ElementStreamResult[ELEMENT], error) bool) {
		var zero ElementStreamResult[ELEMENT]
		ctx := ctx // local copy, see StreamTextResult.AllChunks
		if ctx == nil {
			ctx = context.Background()
		}
		if err := ctx.Err(); err != nil {
			yield(zero, err)
			return
		}
		closeFault := newAfterFuncFault()
		stop := context.AfterFunc(ctx, closeFault.run(func() { _ = result.Close() }))
		defer stop()
		abandoned := false
		err := run(func(e ElementStreamResult[ELEMENT]) bool {
			if ctx.Err() != nil {
				return false
			}
			if !yield(e, nil) {
				abandoned = true
				return false
			}
			return true
		})
		if abandoned {
			return
		}
		if err != nil && errors.Is(err, context.Canceled) && result.closedNow() {
			// The caller closed the result: the cancellation Close caused
			// ends the loop, it is not a failure to report.
			err = nil
		}
		if err == nil {
			err = ctx.Err()
		}
		if ctx.Err() != nil {
			if ferr := closeFault.wait(stop); ferr != nil {
				err = ferr
			}
		}
		if err != nil {
			yield(zero, err)
		}
	}
}

// afterFuncFault runs a context.AfterFunc callback that calls a caller's
// function (the model stream's Close, through the result) on its own
// goroutine: a panic ends the process from there, and runtime.Goexit would
// leave the iterator unaware. Both are kept and handed to the iterator, which
// reports them as its error.
type afterFuncFault struct {
	done chan struct{}
	err  error
	cb   func()
}

func newAfterFuncFault() *afterFuncFault { return &afterFuncFault{done: make(chan struct{})} }

// run wraps fn for context.AfterFunc.
func (f *afterFuncFault) run(fn func()) func() {
	f.cb = func() {
		returned := false
		defer func() {
			if r := recover(); r != nil {
				f.err = fmt.Errorf("stream Close panicked: %s", cycleguard.Sprint(r))
			} else if !returned {
				f.err = errors.New("stream Close ended its goroutine without returning")
			}
			close(f.done)
		}()
		fn()
		returned = true
	}
	return f.cb
}

// wait is called once ctx is done and never waits for caller code: the end of
// the loop does not depend on how long the caller's Close takes. It returns
// the fault of the callback when the callback has already finished with one.
// stop is the AfterFunc's stop function, which reports true when the callback
// had not been started yet (ctx is done, the runtime starts the callback a
// moment later): the callback is then started here, as it would have been, so
// a cancelled ctx always closes.
func (f *afterFuncFault) wait(stop func() bool) error {
	if stop() {
		go f.cb() // the callback recovers and handles Goexit itself
		return nil
	}
	select {
	case <-f.done:
		return f.err
	default:
		return nil
	}
}
