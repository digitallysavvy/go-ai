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
	case ChunkTypeCommitStep:
		// A commit marker has no UI chunk (the transform acts on it).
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
		return workflowKnownUIMessageChunk(part, options)
	}
}

// workflowKnownUIMessageChunk is ai.ToUIMessageChunk for a part the workflow
// did not convert itself. TS workflow toUIMessageChunk returns undefined for
// a part type it does not know (model-call-start, model-call-end, ...), where
// ai.ToUIMessageChunk throws "Unknown chunk type": such a part gives no chunk
// here. Any other panic is passed on.
func workflowKnownUIMessageChunk(part ModelCallStreamPart, options ai.UIMessageStreamResultOptions) (chunk ai.UIMessageChunk, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, unknown := r.(*ai.UnknownChunkTypeError); !unknown {
				panic(r)
			}
			chunk, ok = nil, false
		}
	}()
	return ai.ToUIMessageChunk(part, options)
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
// and single use, and not safe for concurrent use.
//
// A model step can run more than once, and two executions can write to the
// stream at the same time. Each execution tags its parts with AttemptID and
// announces itself with a reset-step part. The transform forwards the parts
// of the latest announced execution and withholds those of the others. When
// the workflow names another execution as the one it continued with
// (CommitAttemptID, on a commit-step part or any other part), the transform
// resets the step and forwards that execution's parts instead. An
// execution's error part ends the reader's chat, so it is withheld, with the
// parts after it, until the workflow names that execution or the stream ends
// (Flush). Parts without an AttemptID (written by v0.5.3 or by a writer that
// does not identify executions) are always forwarded in place.
//
// A step that writes parts on behalf of the workflow can also run more than
// once. Those parts carry a WriteID, and the transform forwards each of them
// once.
//
// Bounds (as TS): the parts of at most 3 executions are retained
// (maxRetainedAttempts). When a fourth is announced without a commit, the
// earliest announced one is forgotten: a later commit naming it is ignored
// and its later parts are dropped. At most 1024 write ids are remembered
// (maxRetainedWriteIDs), oldest first out: a repeat of a part whose id was
// forgotten is forwarded again. The parts of one retained execution are not
// bounded (one model response).
type ModelCallToUIChunkTransform struct {
	uiStartIndex int
	uiChunkIndex int
	options      ToUIMessageChunkOptions

	// attempts holds the parts of the executions of the model call in
	// progress, by attempt id; attemptOrder is their announcement order (TS
	// Map insertion order: re-announcing keeps the position).
	attempts     map[string][]ModelCallStreamPart
	attemptOrder []string
	// forwarded is the execution whose parts are being forwarded ("" none).
	forwarded string
	// withheldFrom is where the forwarded execution's withheld parts start
	// in its retained parts (its first error part); -1 when none.
	withheldFrom int
	// seenBoundary is false until the stream shows where an execution starts
	// or ends; a reader that joins in the middle of an execution adopts it.
	seenBoundary bool
	// seenWriteIDs are the ids of the workflow-written parts already seen;
	// writeIDOrder is their arrival order, for eviction.
	seenWriteIDs map[string]struct{}
	writeIDOrder []string
}

// maxRetainedAttempts is how many executions of a model call the transform
// retains at once (TS MAX_RETAINED_ATTEMPTS). More than two executions of
// one model call are not expected.
const maxRetainedAttempts = 3

// maxRetainedWriteIDs is how many ids of written parts the transform
// remembers (TS MAX_RETAINED_WRITE_IDS). A repeated part follows the
// original closely, since both come from executions of one step.
const maxRetainedWriteIDs = 1024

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
		attempts:     map[string][]ModelCallStreamPart{},
		withheldFrom: -1,
		seenWriteIDs: map[string]struct{}{},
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

// forward converts one part and appends its UI chunk (if any) to out.
func (t *ModelCallToUIChunkTransform) forward(out []ai.UIMessageChunk, part ModelCallStreamPart) []ai.UIMessageChunk {
	c, ok := ToUIMessageChunkWithOptions(part, t.options)
	if !ok {
		return out
	}
	return append(out, t.emit(c)...)
}

// forwardWithheld forwards the forwarded execution's withheld parts.
func (t *ModelCallToUIChunkTransform) forwardWithheld(out []ai.UIMessageChunk) []ai.UIMessageChunk {
	if t.withheldFrom < 0 || t.forwarded == "" {
		return out
	}
	parts := t.attempts[t.forwarded]
	if t.withheldFrom < len(parts) {
		for _, p := range parts[t.withheldFrom:] {
			out = t.forward(out, p)
		}
	}
	t.withheldFrom = -1
	return out
}

func (t *ModelCallToUIChunkTransform) clearAttempts() {
	clear(t.attempts)
	t.attemptOrder = t.attemptOrder[:0]
	t.forwarded = ""
}

// announce starts retaining the parts of execution id and forwards it.
func (t *ModelCallToUIChunkTransform) announce(id string) {
	if _, ok := t.attempts[id]; !ok {
		t.attemptOrder = append(t.attemptOrder, id)
	}
	t.attempts[id] = []ModelCallStreamPart{}
	t.forwarded = id
}

// rememberWriteID reports whether id was seen before, and remembers it.
func (t *ModelCallToUIChunkTransform) rememberWriteID(id string) bool {
	if _, seen := t.seenWriteIDs[id]; seen {
		return true
	}
	t.seenWriteIDs[id] = struct{}{}
	t.writeIDOrder = append(t.writeIDOrder, id)
	if len(t.seenWriteIDs) > maxRetainedWriteIDs {
		delete(t.seenWriteIDs, t.writeIDOrder[0])
		t.writeIDOrder = t.writeIDOrder[1:]
	}
	return false
}

// Transform converts one part; it returns nil when the part produces no UI
// chunk, is withheld or dropped (see the type documentation), or falls
// before UIStartIndex. A commit can return the reset-step and the replayed
// parts of the committed execution.
func (t *ModelCallToUIChunkTransform) Transform(part ModelCallStreamPart) []ai.UIMessageChunk {
	var out []ai.UIMessageChunk

	if part.WriteID != "" {
		// A step that writes parts for the workflow can run again.
		if t.rememberWriteID(part.WriteID) {
			return nil
		}
	}

	if part.CommitAttemptID != "" {
		t.seenBoundary = true
		// A commit for an execution that is not retained was applied before,
		// or names a model call this reader did not see. A step that writes a
		// commit can run again, so a repeated commit must not end the model
		// call that is in progress by then.
		if committed, ok := t.attempts[part.CommitAttemptID]; ok {
			if part.CommitAttemptID != t.forwarded {
				// The reader was shown another execution. Replace it.
				out = append(out, t.emit(ai.UIMessageChunk{"type": "reset-step"})...)
				for _, p := range committed {
					out = t.forward(out, p)
				}
			} else {
				out = t.forwardWithheld(out)
			}
			t.clearAttempts()
			t.withheldFrom = -1
		}
	}

	if part.Type == ChunkTypeCommitStep {
		return out
	}

	attemptID := part.AttemptID

	if part.Type == ChunkTypeResetStep {
		t.seenBoundary = true
		// Another execution replaces the forwarded one.
		t.withheldFrom = -1
		if attemptID == "" {
			// Written by a version that does not identify executions.
			t.clearAttempts()
		} else {
			t.announce(attemptID)
			// Without a commit, executions of earlier model calls stay here.
			// Keep the few that can still be named.
			for len(t.attempts) > maxRetainedAttempts {
				delete(t.attempts, t.attemptOrder[0])
				t.attemptOrder = t.attemptOrder[1:]
			}
		}
		return t.forward(out, part)
	}

	if attemptID == "" {
		return t.forward(out, part)
	}

	if !t.seenBoundary {
		t.seenBoundary = true
		t.announce(attemptID)
	}

	// Parts of an execution that was never announced here, or that belongs
	// to a model call the workflow has moved past, are dropped.
	retained, ok := t.attempts[attemptID]
	if ok {
		retained = append(retained, part)
		t.attempts[attemptID] = retained
	}
	if attemptID == t.forwarded {
		if part.Type == provider.ChunkTypeError && ok && t.withheldFrom < 0 {
			t.withheldFrom = len(retained) - 1
		}
		if t.withheldFrom < 0 {
			out = t.forward(out, part)
		}
	}
	return out
}

// Flush returns the forwarded execution's withheld parts (its error and what
// followed it), then the lifecycle chunks that close the stream (finish-step,
// finish).
func (t *ModelCallToUIChunkTransform) Flush() []ai.UIMessageChunk {
	out := t.forwardWithheld(nil)
	return append(out, t.emit(ai.UIMessageChunk{"type": "finish-step"}, ai.UIMessageChunk{"type": "finish"})...)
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
