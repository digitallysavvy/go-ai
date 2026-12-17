package workflow

import (
	"context"
	"errors"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// ModelCallStreamPart is one part of a durable workflow model-call stream,
// the Go counterpart of TS `ModelCallStreamPart` from
// `packages/workflow/src/model-call.ts`. It is a provider stream chunk; the two
// extra TS members map to ChunkTypeToolApprovalRequest (with Signature and
// InputSchemaInput) and ChunkTypeResetStep.
type ModelCallStreamPart = provider.StreamChunk

// ChunkTypeResetStep marks a retried model-call step: parts streamed by the
// invalidated attempt must be forgotten (TS `{ type: 'reset-step' }`).
const ChunkTypeResetStep provider.ChunkType = "reset-step"

// ChunkTypeCommitStep names, in CommitAttemptID, the execution of the last
// model step that the workflow continued with, when no other part is written
// to carry the commit (TS `{ type: 'commit-step', commitAttemptId }`). It has
// no UI representation.
const ChunkTypeCommitStep provider.ChunkType = "commit-step"

// ToUIMessageChunkOptions configures conversion of workflow model-call parts.
type ToUIMessageChunkOptions struct {
	SendReasoning    *bool
	SendSources      *bool
	OnError          func(error) string
	RedactToolErrors *bool
}

// ToUIMessageChunk converts a workflow model-call part to a UI message chunk.
// It returns false for parts that have no UI representation.
func ToUIMessageChunk(part ModelCallStreamPart) (ai.UIMessageChunk, bool) {
	return ToUIMessageChunkWithOptions(part, ToUIMessageChunkOptions{})
}

// ToUIMessageChunkWithOptions converts a model-call part using the given options.
func ToUIMessageChunkWithOptions(part ModelCallStreamPart, opts ToUIMessageChunkOptions) (ai.UIMessageChunk, bool) {
	switch part.Type {
	case ChunkTypeResetStep:
		return ai.UIMessageChunk{"type": "reset-step"}, true
	case provider.ChunkTypeToolApprovalRequest:
		req := part.ToolApprovalRequest
		if req == nil {
			return nil, false
		}
		id := req.ToolCallID
		if id == "" {
			id = req.ToolCall.ID
		}
		c := ai.UIMessageChunk{"type": "tool-approval-request", "approvalId": req.ApprovalID, "toolCallId": id}
		if req.InputSchemaInput != nil {
			c["inputSchemaInput"] = req.InputSchemaInput
		}
		if req.Signature != "" {
			c["signature"] = req.Signature
		}
		return c, true

	// Step boundaries are written by the WorkflowAgent between tool execution
	// and the next model step so convertToModelMessages splits messages.
	case provider.ChunkTypeFinishStep:
		return ai.UIMessageChunk{"type": "finish-step"}, true
	case provider.ChunkTypeStartStep:
		return ai.UIMessageChunk{"type": "start-step"}, true
	case provider.ChunkTypeToolOutputDenied:
		id := ""
		if part.ToolResult != nil {
			id = part.ToolResult.ToolCallID
		}
		return ai.UIMessageChunk{"type": "tool-output-denied", "toolCallId": id}, true
	case provider.ChunkTypeStart, provider.ChunkTypeFinish, provider.ChunkTypeStreamStart, provider.ChunkTypeStreamFinish:
		// The workflow transform supplies the outer start and finish.
		return nil, false
	}

	options := ai.UIMessageStreamResultOptions{
		SendReasoning: opts.SendReasoning, SendSources: opts.SendSources,
		OnError: opts.OnError, RedactToolErrors: opts.RedactToolErrors,
	}
	// Caller error methods and OnError can panic or call runtime.Goexit.
	// Isolate these conversions so the transform can still flush its stream.
	switch {
	case part.Type == provider.ChunkTypeError && options.OnError != nil,
		part.Type == provider.ChunkTypeToolCall && part.ToolCall != nil && part.ToolCall.Invalid,
		part.Type == provider.ChunkTypeToolResult && part.ToolResult != nil && part.ToolResult.Error != nil:
		var chunk ai.UIMessageChunk
		var ok bool
		if fault := guard.CallIsolated(context.Background(), "workflow UI error", func() {
			chunk, ok = ai.ToUIMessageChunk(part, options)
		}, nil); fault != nil {
			return ai.UIMessageChunk{"type": "error", "errorText": "An error occurred."}, true
		}
		return chunk, ok
	default:
		return ai.ToUIMessageChunk(part, options)
	}
}

// ModelCallToUIChunkTransformOptions configures CreateModelCallToUIChunkTransform.
type ModelCallToUIChunkTransformOptions struct {
	// UIStartIndex is the number of transformed UI chunks to omit from the
	// output when resuming. Replay the source ModelCallStreamPart stream from
	// index 0: raw parts and UI chunks are not one-to-one, so a UI chunk index
	// must not be used as the source stream's start index. Must be >= 0.
	UIStartIndex     int
	SendReasoning    *bool
	SendSources      *bool
	OnError          func(error) string
	RedactToolErrors *bool
}

// ModelCallToUIChunkTransform converts ModelCallStreamPart to UI message
// chunks, wrapping them with start/start-step and finish-step/finish
// lifecycle chunks (TS `createModelCallToUIChunkTransform`). It is stateful
// and single use.
type ModelCallToUIChunkTransform struct {
	uiStartIndex int
	uiChunkIndex int
	options      ToUIMessageChunkOptions
}

// CreateModelCallToUIChunkTransform validates the options and returns a new
// transform. TS throws RangeError for an invalid uiStartIndex; Go returns the
// same message as an error.
func CreateModelCallToUIChunkTransform(opts ...ModelCallToUIChunkTransformOptions) (*ModelCallToUIChunkTransform, error) {
	var o ModelCallToUIChunkTransformOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	// TS: Number.isSafeInteger, so 2 ** 53 and above are rejected too.
	if o.UIStartIndex < 0 || int64(o.UIStartIndex) > 1<<53-1 {
		return nil, errors.New("uiStartIndex must be a non-negative safe integer")
	}
	return &ModelCallToUIChunkTransform{
		uiStartIndex: o.UIStartIndex,
		options: ToUIMessageChunkOptions{
			SendReasoning:    o.SendReasoning,
			SendSources:      o.SendSources,
			OnError:          o.OnError,
			RedactToolErrors: o.RedactToolErrors,
		},
	}, nil
}

func (t *ModelCallToUIChunkTransform) emit(chunks ...ai.UIMessageChunk) []ai.UIMessageChunk {
	var out []ai.UIMessageChunk
	for _, c := range chunks {
		if t.uiChunkIndex >= t.uiStartIndex {
			out = append(out, c)
		}
		t.uiChunkIndex++
	}
	return out
}

// Start returns the lifecycle chunks that open the stream (start, start-step).
func (t *ModelCallToUIChunkTransform) Start() []ai.UIMessageChunk {
	return t.emit(ai.UIMessageChunk{"type": "start"}, ai.UIMessageChunk{"type": "start-step"})
}

// Transform converts one part; it returns nil when the part produces no UI
// chunk or the chunk falls before UIStartIndex.
func (t *ModelCallToUIChunkTransform) Transform(part ModelCallStreamPart) []ai.UIMessageChunk {
	c, ok := ToUIMessageChunkWithOptions(part, t.options)
	if !ok {
		return nil
	}
	return t.emit(c)
}

// Flush returns the lifecycle chunks that close the stream (finish-step,
// finish).
func (t *ModelCallToUIChunkTransform) Flush() []ai.UIMessageChunk {
	return t.emit(ai.UIMessageChunk{"type": "finish-step"}, ai.UIMessageChunk{"type": "finish"})
}

// Pipe runs the transform over a part channel: Start, Transform per part, then
// Flush when in closes. The output closes after Flush, or early when ctx is
// cancelled (without Flush).
func (t *ModelCallToUIChunkTransform) Pipe(ctx context.Context, in <-chan ModelCallStreamPart) <-chan ai.UIMessageChunk {
	out := make(chan ai.UIMessageChunk)
	go func() {
		defer close(out)
		send := func(chunks []ai.UIMessageChunk) bool {
			for _, c := range chunks {
				select {
				case out <- c:
				case <-ctx.Done():
					return false
				}
			}
			return true
		}
		if !send(t.Start()) {
			return
		}
		for {
			select {
			case part, ok := <-in:
				if !ok {
					send(t.Flush())
					return
				}
				if !send(t.Transform(part)) {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// NormalizeUIMessageStreamParts repairs the part framing of a UI message
// chunk stream so it is well formed for the UI stream consumer (TS
// `normalizeUIMessageStreamParts`): a missing "*-start" is synthesized for an
// orphaned delta or end, re-delivered start/delta/end chunks for an already
// open or ended part are dropped, and reset-step starts a new frame. A
// well-formed stream passes through unchanged. The output closes when in
// closes or ctx is cancelled.
func NormalizeUIMessageStreamParts(ctx context.Context, in <-chan ai.UIMessageChunk) <-chan ai.UIMessageChunk {
	out := make(chan ai.UIMessageChunk)
	go func() {
		defer close(out)
		n := newUIStreamNormalizer()
		for {
			select {
			case chunk, ok := <-in:
				if !ok {
					return
				}
				for _, c := range n.normalize(chunk) {
					select {
					case out <- c:
					case <-ctx.Done():
						return
					}
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}
