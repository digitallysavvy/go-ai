package workflow

import (
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// StreamTextIterator provides lazy iteration over workflow steps.
//
// Close may be called from another goroutine while Next runs: it ends the
// iteration (Next returns io.EOF) and wakes a Next that is waiting on a live
// channel. Next itself is meant for one goroutine at a time.
type StreamTextIterator struct {
	steps     []types.StepResult
	ch        <-chan types.StepResult
	idx       int
	closed    atomic.Bool
	done      chan struct{}
	closeOnce sync.Once
}

// NewStreamTextIterator creates an iterator over step results.
func NewStreamTextIterator(steps []types.StepResult) *StreamTextIterator {
	copied := make([]types.StepResult, len(steps))
	copy(copied, steps)
	return &StreamTextIterator{steps: copied, done: make(chan struct{})}
}

// NewStreamTextIteratorFromResult creates an iterator from a workflow result.
func NewStreamTextIteratorFromResult(result *WorkflowResult) *StreamTextIterator {
	if result == nil || result.AgentResult == nil {
		return NewStreamTextIterator(nil)
	}
	return NewStreamTextIterator(result.Steps)
}

// NewStreamTextIteratorFromChannel creates a live iterator over step results.
func NewStreamTextIteratorFromChannel(ch <-chan types.StepResult) *StreamTextIterator {
	return &StreamTextIterator{ch: ch, done: make(chan struct{})}
}

// Next returns the next step result, or io.EOF when exhausted.
func (it *StreamTextIterator) Next(ctx context.Context) (*types.StepResult, error) {
	if it == nil || it.closed.Load() {
		return nil, io.EOF
	}
	if it.ch != nil {
		var ctxDone <-chan struct{}
		if ctx != nil {
			ctxDone = ctx.Done()
		}
		// it.done is nil for a zero-value iterator: that case never fires.
		select {
		case <-it.done:
			return nil, io.EOF
		case <-ctxDone:
			return nil, ctx.Err()
		case step, ok := <-it.ch:
			if !ok {
				return nil, io.EOF
			}
			return &step, nil
		}
	}
	if ctx != nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
	}
	if it.idx >= len(it.steps) {
		return nil, io.EOF
	}
	step := it.steps[it.idx]
	it.idx++
	return &step, nil
}

// Close marks the iterator as closed and wakes a Next waiting on a live
// channel. It is safe to call from another goroutine and more than once.
func (it *StreamTextIterator) Close() error {
	if it == nil {
		return fmt.Errorf("workflow: nil iterator")
	}
	it.closed.Store(true)
	it.closeOnce.Do(func() {
		if it.done != nil {
			close(it.done)
		}
	})
	return nil
}
