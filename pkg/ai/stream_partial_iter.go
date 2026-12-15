package ai

import (
	"context"
	"errors"
	"io"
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
// everything it holds and does not touch the result. Cancelling ctx ends the
// loop with ctx.Err() and closes the result, as for AllElements. Closing the
// result ends the loop without an error.
//
// It is safe to use while the stream runs and next to ConsumeStream and the
// other accessors. The result keeps every published partial for this
// iterator (see StreamText); a result with no partial log (StreamTextLowMemory
// results, harness results) yields one UnsupportedFunctionalityError.
func (r *StreamTextResult) AllPartialOutputs(ctx context.Context) iter.Seq2[any, error] {
	return func(yield func(any, error) bool) {
		log := r.partials
		if log == nil {
			yield(nil, partialOutputsUnsupported("partialOutputStream without a replayable stream"))
			return
		}
		seq := rangeElements[any](ctx, r, func(emit func(ElementStreamResult[any]) bool) error {
			closed := r.closedSignal()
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
// another accessor did) and derives the partials from the chunks it reads,
// retaining nothing: it yields the same sequence, except that the reset a
// stream retry does to the output stage is not visible in the chunks.
// Early exit, an error and a cancelled ctx close the result, as for
// AllElementsSingleConsumer.
func (s *StreamTextSingleConsumerResult) AllPartialOutputs(ctx context.Context) iter.Seq2[any, error] {
	return func(yield func(any, error) bool) {
		if !s.r.hasOutputSpec {
			yield(nil, partialOutputsUnsupported("partialOutputStream without an explicit output specification with experimental_streamTextLowMemory"))
			return
		}
		if err := s.claim(); err != nil {
			yield(nil, err)
			return
		}
		if ctx == nil {
			ctx = context.Background()
		}
		ranToEnd := false
		defer func() {
			if !ranToEnd {
				_ = s.r.Close()
			}
		}()
		stream := s.r.Stream()
		var tracker partialOutputTracker
		for {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			chunk, err := stream.Next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					ranToEnd = true
				} else {
					yield(nil, err)
				}
				return
			}
			if s.r.partialSpec == nil {
				continue
			}
			partial, ok, perr := tracker.observe(ctx, s.r.partialSpec, *chunk)
			if perr != nil || !ok {
				continue
			}
			if !yield(partial, nil) {
				return
			}
		}
	}
}

func partialOutputsUnsupported(what string) error {
	return &providererrors.UnsupportedFunctionalityError{Functionality: what}
}
