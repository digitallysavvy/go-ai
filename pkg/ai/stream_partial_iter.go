package ai

import (
	"context"
	"errors"
	"iter"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// AllPartialOutputs is the Go form of TS partialOutputStream: it yields every
// partial output the output stage publishes, in order, none coalesced. A
// published JSON null is the value nil, so it is told from no publication by
// the loop running (or not). The output kind is the call's Output (text for a
// call without one); the value types are those of PartialOutput().
//
// Every loop starts from the first publication, also when the stream already
// produced some (TS tees the stream), and several loops each get the whole
// sequence. The loop ends when the stream ends; a stream error is yielded once
// as (nil, err), as AllElements does. Leaving the loop early releases
// everything it holds and does not touch the result.
//
// Ending the loop from outside: cancelling ctx ends the loop with ctx.Err()
// and closes the result (cancelling the generation), as for AllElements. Calling
// Close on the result ends the loops without an error. When another reader's
// cancelled ctx closes the result while the stream was still producing, the
// loops that are still running end with ErrResultClosedByReader, after the
// values published so far: the sequence is truncated. A loop that has read
// everything the stream published before such a close (the step loop had
// finished publishing) or a stream that already ended ends without that error.
//
// It is safe to use while the stream runs and next to ConsumeStream and the
// other accessors. The result keeps every published partial for this
// iterator (see StreamText); a result with no partial log (StreamTextLowMemory
// results, harness results) yields one UnsupportedFunctionalityError.
func (r *StreamTextResult) AllPartialOutputs(ctx context.Context) iter.Seq2[any, error] {
	return r.allPartialOutputs(ctx, false)
}

// allPartialOutputs is AllPartialOutputs. With drain (a low-memory result,
// whose caller claimed the stream) the loop is the only consumer of the chunk
// stream: it reads the log, and when no entry is ready it takes chunks from
// the chunk buffer, which lets the producer go on and, when the loop stops
// taking them, makes the producer wait (backpressure). The log is fed by the
// output stage itself, before the chunk of a publication is pushed, so retry
// and step resets show in it; the chunks themselves are dropped here.
func (r *StreamTextResult) allPartialOutputs(ctx context.Context, drain bool) iter.Seq2[any, error] {
	return func(yield func(any, error) bool) {
		log := r.partials
		if log == nil {
			yield(nil, partialOutputsUnsupported("partialOutputStream without a replayable stream"))
			return
		}
		seq := rangeElements[any](ctx, r, func(emit func(ElementStreamResult[any]) bool) error {
			closed := r.closedSignal()
			var chunks *chunkBufferReader
			if drain {
				var ok bool
				if chunks, ok = r.Stream().(*chunkBufferReader); !ok {
					return ErrStreamAlreadyConsumed
				}
			}
			finished := make(chan struct{})
			defer close(finished)
			go func() {
				select {
				case <-closed:
					log.wake()
				case <-finished:
				}
			}()
			isClosed := func() bool {
				select {
				case <-closed:
					return true
				default:
					return false
				}
			}
			for i := 0; ; i++ {
				for chunks != nil && !log.ready(i) {
					// Take chunks (they carry nothing this loop needs) until
					// an entry is ready, the buffer ends or the result closes;
					// then next below returns or waits for the end of the log.
					if _, err := chunks.nextUnless(func() bool { return log.ready(i) }); err != nil && !errors.Is(err, errReadAborted) {
						break
					}
				}
				v, ok, err := log.next(i, isClosed)
				if !ok {
					return err
				}
				if !emit(ElementStreamResult[any]{Element: v, Index: i}) {
					return nil
				}
			}
		})
		seq(func(e ElementStreamResult[any], err error) bool {
			if err != nil {
				return yield(nil, err)
			}
			return yield(e.Element, nil)
		})
	}
}

// AllPartialOutputsAs is AllPartialOutputs with the partial typed as PARTIAL
// (the PARTIAL of the call's Output). A JSON null or a value of another type
// is yielded as the zero PARTIAL.
func AllPartialOutputsAs[PARTIAL any](ctx context.Context, result *StreamTextResult) iter.Seq2[PARTIAL, error] {
	return func(yield func(PARTIAL, error) bool) {
		result.AllPartialOutputs(ctx)(func(v any, err error) bool {
			var p PARTIAL
			if err == nil {
				p, _ = v.(PARTIAL)
			}
			return yield(p, err)
		})
	}
}

// AllPartialOutputs is AllPartialOutputs for a single-consumer result (TS
// partialOutputStream of experimental_streamTextLowMemory). It needs an Output
// option: without one the only element is an UnsupportedFunctionalityError
// (TS throws it), and the stream stays unclaimed. Otherwise it claims the
// stream when ranging starts (ErrStreamAlreadyConsumed as the only element if
// another accessor did) and yields the same sequence as a StreamTextResult
// (the output stage's own publications, stream retries included); entries are
// dropped as they are read. The loop is also the stream's only consumer: it
// takes the chunks off the chunk buffer, so the producer runs while the loop
// reads and waits when it stops. Retained: at most singleConsumerBufferLimit+2
// unread log entries (48 bytes each), the unread chunks (at most
// singleConsumerBufferLimit), and the text of the steps the publications are
// parsed from (the Output needs that text anyway), whatever the number of
// deltas. Early exit, an error and a cancelled ctx close the result, as for
// AllElementsSingleConsumer, with the same ErrResultClosedByReader rule as
// StreamTextResult.AllPartialOutputs.
func (s *StreamTextSingleConsumerResult) AllPartialOutputs(ctx context.Context) iter.Seq2[any, error] {
	return func(yield func(any, error) bool) {
		if !s.r.hasOutputSpec {
			yield(nil, partialOutputsUnsupported("partialOutputStream without an explicit output specification with experimental_streamTextLowMemory"))
			return
		}
		if err := s.claimKeepingPartials(); err != nil {
			yield(nil, err)
			return
		}
		ranToEnd := false
		defer func() {
			if !ranToEnd {
				_ = s.r.Close()
			}
		}()
		clean := true
		s.r.allPartialOutputs(ctx, true)(func(v any, err error) bool {
			if err != nil {
				clean = false
			}
			if !yield(v, err) {
				clean = false
				return false
			}
			return true
		})
		ranToEnd = clean
	}
}

func partialOutputsUnsupported(what string) error {
	return &providererrors.UnsupportedFunctionalityError{Functionality: what}
}
