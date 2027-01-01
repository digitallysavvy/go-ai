package workflow

import (
	"context"
	"fmt"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/aibridge"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// ModelCallStreamWriter receives the raw parts of a WorkflowAgent stream
// call (WorkflowStreamOptions.Writable), the Go form of TS
// `WritableStream<ModelCallStreamPart>`. Convert them to UI message chunks
// at the response boundary with CreateModelCallToUIChunkTransform.
//
// Write and Close are never called concurrently: one goroutine per agent
// call makes every call, in stream order, and Close is its last call. ctx
// is done when the agent call is cancelled while it runs; a Write that may
// block should return when it is.
type ModelCallStreamWriter interface {
	Write(ctx context.Context, part ModelCallStreamPart) error
	Close() error
}

// attemptIDGenerator is TS do-stream-step.ts generateAttemptId,
// createIdGenerator({ size: 8 }): short, because the id is repeated on every
// part of a response and only has to tell apart the executions of one model
// call.
var attemptIDGenerator, _ = ai.CreateIDGenerator(ai.CreateIDGeneratorOptions{Size: 8})

// writeIDPrefixGenerator is TS stream-outbox.ts generateId() (16 characters).
var writeIDPrefixGenerator, _ = ai.CreateIDGenerator()

// streamOutbox is TS StreamOutbox (stream-outbox.ts): stream parts that the
// workflow wants on the agent's stream, held until a step writes them. The
// next model step writes them before its announcement, and the end of the
// call writes what is left. It is used by one agent call, under its
// writer's lock.
//
// Bounded by construction: a model step takes everything held before it
// starts, so the outbox holds at most the workflow parts of one step (its
// local tool results, denials and approval requests: one per tool call of
// one model response), two step boundaries and the finish part.
type streamOutbox struct {
	held          []ModelCallStreamPart
	committed     string
	writeIDPrefix string
	writeCount    int
}

func (o *streamOutbox) push(parts ...ModelCallStreamPart) { o.held = append(o.held, parts...) }

// commit names the execution of the last model step that the call continued
// with. It is written on the next part, or on a commit-step part of its own
// if nothing else is written.
func (o *streamOutbox) commit(attemptID string) {
	if attemptID != "" {
		o.committed = attemptID
	}
}

// take removes and returns what is held, the commit on the first part, every
// part with a write id. nil when nothing is held.
func (o *streamOutbox) take() []ModelCallStreamPart {
	parts := o.held
	o.held = nil
	if o.committed != "" {
		// On the first part, so that the commit costs no write of its own.
		if len(parts) > 0 {
			parts[0].CommitAttemptID = o.committed
		} else {
			parts = []ModelCallStreamPart{{Type: ChunkTypeCommitStep, CommitAttemptID: o.committed}}
		}
		o.committed = ""
	}
	if len(parts) == 0 {
		return nil
	}
	if o.writeIDPrefix == "" {
		o.writeIDPrefix = writeIDPrefixGenerator()
	}
	for i := range parts {
		parts[i].WriteID = fmt.Sprintf("%s-%d", o.writeIDPrefix, o.writeCount)
		o.writeCount++
	}
	return parts
}

// writerItem is one queued call of the writer: a part, or Close.
type writerItem struct {
	part  ModelCallStreamPart
	close bool
}

// workflowStreamWriter writes one WorkflowAgent stream call to its
// Writable, as TS doStreamStep and WorkflowAgent do with their writable:
//
//   - before each model call: the parts the workflow held back (the outbox),
//     then {type: reset-step, attemptId} announcing this execution of the
//     model step (a new 8-character id per execution);
//   - every part of the model's response, tagged with that attemptId;
//   - local tool results, denials and approval requests, and the step
//     boundaries between steps, into the outbox (they carry a write id when
//     written, and the first written after a model step names it in
//     commitAttemptId);
//   - at the end: what is still held, then {type: finish} (SendFinish), then
//     Close (unless PreventClose).
//
// The parts come from the run's public stream (ai.InternalOptions
// .StreamPartTap) and the announcement from the step start hook, both on
// the run's goroutine, so they are queued in stream order. One goroutine
// (started by start) drains the queue into the Writable.
//
// Rules (Go differs from TS here, where TS awaits every write):
//   - The agent never waits for the Writable. Parts are queued and written
//     in order by the writer goroutine, so a Writable that blocks, errors,
//     panics or is closed early cannot stall, fail or change the agent's run:
//     its result, its error (the model's own error included) and its
//     callbacks are what they are without a Writable.
//   - The queue is bounded by construction: it holds at most the parts of
//     this call's public stream (which the run's result keeps for its own
//     readers) plus the boundaries, commit and finish parts.
//   - A Write that returns an error or panics (or calls runtime.Goexit) stops
//     the writing: nothing more is written, Close is called (unless
//     PreventClose) and the error is what WorkflowStreamResult.WaitWritable
//     returns.
//   - When the call's ctx ends while the call runs (cancel), the parts not
//     yet written are dropped, Close is called (unless PreventClose) and the
//     ctx passed to Write is done, so a Write that blocks on it returns. TS
//     writes the held parts and the finish part after an abort; Go does not
//     write after cancel. A cancel after the run ended does not stop the
//     writing.
//   - A Write or Close that never returns keeps the writer goroutine (and
//     only it) until it returns: Go cannot interrupt a call.
type workflowStreamWriter struct {
	writable     ModelCallStreamWriter
	sendFinish   bool
	preventClose bool

	mu sync.Mutex
	// outbox holds the workflow's parts; queue the calls not yet made.
	outbox streamOutbox
	queue  []writerItem
	// attempt is the execution id of the model step in progress ("" between
	// steps); attempts are the ids by step number (StepResult.AttemptID).
	attempt  string
	attempts map[int]string
	// stepLocalResults / stepLocalApproval: the step in progress produced a
	// local tool result or denial / a local approval request. boundaryHeld:
	// the boundaries after the last step are held already.
	stepLocalResults  bool
	stepLocalApproval bool
	boundaryHeld      bool
	// stepPendingCalls: the local tool calls of the step in progress that
	// have no result, denial or approval request yet. When the step ends
	// with one of them (a client-side tool, TS pausedToolCalls), the loop
	// stops and its tool results are written without step boundaries, as TS
	// does.
	stepPendingCalls map[string]bool
	// prefixParts is how many parts at the head of step 0 are the results
	// of resumed approvals, held before step 0 already.
	prefixParts int
	// ended: the end of the call is queued; stopped: writing stopped
	// (cancel, discard, a failed Write).
	ended   bool
	stopped bool
	closing bool
	err     error

	wake   chan struct{}
	done   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	// stopAfter undoes the context.AfterFunc that stops the writer on cancel.
	stopAfter func() bool
}

// newWorkflowStreamWriter builds the writer of one call. writeIDPrefix ""
// means one generated for this call (the first time a held part is
// written).
func newWorkflowStreamWriter(writable ModelCallStreamWriter, sendFinish *bool, preventClose bool, writeIDPrefix string) *workflowStreamWriter {
	return &workflowStreamWriter{
		writable:     writable,
		sendFinish:   sendFinish == nil || *sendFinish,
		preventClose: preventClose,
		outbox:       streamOutbox{writeIDPrefix: writeIDPrefix},
		attempts:     map[int]string{},
		wake:         make(chan struct{}, 1),
		done:         make(chan struct{}),
	}
}

// holdResumedApprovals holds the stream parts of the approvals the call
// resumed (tool results and denials), with the step boundaries after them,
// for the first model step to write (TS WorkflowAgent pushes them to the
// outbox before the loop). The same parts reach the run's stream at the
// head of step 0; they are not written again.
func (sw *workflowStreamWriter) holdResumedApprovals(prefix []provider.StreamChunk) {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	n := 0
	for _, c := range prefix {
		if c.Type == provider.ChunkTypeToolResult || c.Type == provider.ChunkTypeToolOutputDenied {
			sw.outbox.push(writerPart(c))
			n++
		}
	}
	if n > 0 {
		sw.outbox.push(ModelCallStreamPart{Type: provider.ChunkTypeFinishStep}, ModelCallStreamPart{Type: provider.ChunkTypeStartStep})
		sw.prefixParts = n
	}
}

// start starts the writer goroutine. Cancelling ctx while the call runs
// stops the writing (see the type documentation).
func (sw *workflowStreamWriter) start(ctx context.Context) {
	sw.ctx, sw.cancel = context.WithCancel(context.WithoutCancel(ctx))
	sw.stopAfter = context.AfterFunc(ctx, sw.stop)
	guard.Go("WorkflowStreamOptions.Writable", sw.run, sw.finished)
}

// stop stops the writing unless the end of the call is queued already (a
// cancel after the run ended): the parts not written are dropped and Close
// is queued (unless PreventClose).
func (sw *workflowStreamWriter) stop() {
	sw.mu.Lock()
	if sw.ended {
		sw.mu.Unlock()
		return
	}
	sw.stopLocked()
	sw.mu.Unlock()
	sw.signal()
}

// stopLocked drops what is not written, queues Close (unless PreventClose)
// and makes the ctx passed to Write done.
func (sw *workflowStreamWriter) stopLocked() {
	sw.stopped, sw.ended = true, true
	sw.queue = sw.queue[:0]
	if !sw.preventClose {
		sw.queue = append(sw.queue, writerItem{close: true})
	}
	if sw.cancel != nil {
		sw.cancel()
	}
}

// discard ends a writer whose call failed before its run started: nothing
// is written and the Writable is not closed (TS: stream() rejects before
// the writable is touched).
func (sw *workflowStreamWriter) discard() {
	sw.mu.Lock()
	sw.ended, sw.stopped = true, true
	sw.queue = nil
	sw.mu.Unlock()
	if sw.stopAfter != nil {
		sw.stopAfter()
	}
	if sw.cancel != nil {
		sw.cancel()
	}
	sw.signal()
}

func (sw *workflowStreamWriter) signal() {
	select {
	case sw.wake <- struct{}{}:
	default:
	}
}

// enqueueLocked queues parts for the writer goroutine.
func (sw *workflowStreamWriter) enqueueLocked(parts ...ModelCallStreamPart) {
	if sw.ended {
		return
	}
	for _, p := range parts {
		sw.queue = append(sw.queue, writerItem{part: p})
	}
}

// writerPart is a copy of a run part with the execution ids cleared: only
// the writer sets them.
func writerPart(c provider.StreamChunk) ModelCallStreamPart {
	c.AttemptID, c.CommitAttemptID, c.WriteID = "", "", ""
	return c
}

// stepStart runs before the model call of step stepNumber (after the
// caller's OnStepStart): the held parts, then the announcement of this
// execution (TS streamModelStep: prelude, then reset-step, before the model
// is called).
func (sw *workflowStreamWriter) stepStart(_ context.Context, e ai.OnStepStartEvent) {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if e.StepNumber > 0 && !sw.boundaryHeld {
		// A step that follows one without local tool results (TS continues
		// only after tool results, which hold the boundaries).
		sw.outbox.push(ModelCallStreamPart{Type: provider.ChunkTypeFinishStep}, ModelCallStreamPart{Type: provider.ChunkTypeStartStep})
	}
	sw.boundaryHeld = false
	sw.stepLocalResults, sw.stepLocalApproval = false, false
	sw.stepPendingCalls = nil
	sw.enqueueLocked(sw.outbox.take()...)
	sw.attempt = attemptIDGenerator()
	sw.attempts[e.StepNumber] = sw.attempt
	sw.enqueueLocked(ModelCallStreamPart{Type: ChunkTypeResetStep, AttemptID: sw.attempt})
	sw.signal()
}

// attemptOf is the AttemptID of step stepNumber.
func (sw *workflowStreamWriter) attemptOf(stepNumber int) string {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	return sw.attempts[stepNumber]
}

// localWorkflowPart reports whether a run part is written by the workflow
// rather than by the model: results and errors of locally executed tools,
// denials, and approval requests.
func localWorkflowPart(c provider.StreamChunk) bool {
	switch c.Type {
	case provider.ChunkTypeToolResult:
		return c.ToolResult == nil || !c.ToolResult.ProviderExecuted
	case provider.ChunkTypeToolOutputDenied:
		return true
	case provider.ChunkTypeToolApprovalRequest:
		// Every approval request is held. TS writes the approval request of
		// a provider-executed tool with the model's parts; telling it apart
		// here needs the client-call predicate, whose call sites the
		// client-dispatch inventory lists (change request), so Go writes it
		// with the workflow's held parts after the model step.
		return true
	}
	return false
}

// part handles one part of the run's public stream (StreamPartTap).
func (sw *workflowStreamWriter) part(c provider.StreamChunk) {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if c.Type == provider.ChunkTypeToolResult && c.ToolResult != nil && c.ToolResult.Preliminary {
		// TS WorkflowAgent writes only a generator tool's final result to the
		// writable; the preliminary ones stay on the run's own stream (and do
		// not settle a pending call).
		return
	}
	sw.trackPendingCall(c)
	switch c.Type {
	case provider.ChunkTypeStart, provider.ChunkTypeStartStep, provider.ChunkTypeFinish,
		provider.ChunkTypeAbort, provider.ChunkTypePing, provider.ChunkTypeSteeringMessage,
		provider.ChunkTypeToolApprovalResponse:
		// The reader supplies start, the first start-step, the last
		// finish-step and finish; the step boundaries between steps are held
		// below. TS writes no abort, ping, steering or approval response part.
		return
	case provider.ChunkTypeFinishStep:
		// The model step's result is the one the call continues with (TS
		// iterator: streamOutbox.commit(modelCallResult.attemptId)).
		sw.outbox.commit(sw.attempt)
		sw.attempt = ""
		if sw.stepLocalResults && !sw.stepLocalApproval && len(sw.stepPendingCalls) == 0 {
			// TS pushes the step boundaries with the tool results.
			sw.outbox.push(ModelCallStreamPart{Type: provider.ChunkTypeFinishStep}, ModelCallStreamPart{Type: provider.ChunkTypeStartStep})
			sw.boundaryHeld = true
		}
		return
	}
	if localWorkflowPart(c) {
		if sw.prefixParts > 0 && (c.Type == provider.ChunkTypeToolResult || c.Type == provider.ChunkTypeToolOutputDenied) {
			// A resumed approval's part, held before step 0 already.
			sw.prefixParts--
			return
		}
		if c.Type == provider.ChunkTypeToolApprovalRequest {
			sw.stepLocalApproval = true
		} else {
			sw.stepLocalResults = true
		}
		sw.outbox.push(writerPart(c))
		return
	}
	p := writerPart(c)
	if sw.attempt == "" {
		// Outside a model step: the workflow's part.
		sw.outbox.push(p)
		return
	}
	p.AttemptID = sw.attempt
	sw.enqueueLocked(p)
	sw.signal()
}

// end queues the end of the call (TS closeOutput): the model step in
// progress is committed, then what is held, the finish part (SendFinish)
// and Close (unless PreventClose). An aborted call stops the writing
// instead (see the type documentation).
func (sw *workflowStreamWriter) end(aborted bool) {
	sw.mu.Lock()
	if sw.ended {
		sw.mu.Unlock()
		return
	}
	if aborted {
		// Cancel closes everything; nothing more is written.
		sw.stopLocked()
		sw.mu.Unlock()
		sw.signal()
		return
	}
	if sw.attempt != "" {
		sw.outbox.commit(sw.attempt)
	}
	sw.attempt = ""
	if sw.sendFinish {
		sw.outbox.push(ModelCallStreamPart{Type: provider.ChunkTypeFinish})
	}
	sw.enqueueLocked(sw.outbox.take()...)
	if !sw.preventClose {
		sw.queue = append(sw.queue, writerItem{close: true})
	}
	sw.ended = true
	sw.mu.Unlock()
	sw.signal()
}

// next waits for the next queued call; ok is false when there is none left.
func (sw *workflowStreamWriter) next() (writerItem, bool) {
	for {
		sw.mu.Lock()
		if len(sw.queue) > 0 {
			item := sw.queue[0]
			sw.queue[0] = writerItem{}
			sw.queue = sw.queue[1:]
			sw.mu.Unlock()
			return item, true
		}
		ended := sw.ended
		sw.mu.Unlock()
		if ended {
			return writerItem{}, false
		}
		<-sw.wake
	}
}

// run is the writer goroutine's body: every Write and Close of the call.
func (sw *workflowStreamWriter) run() {
	for {
		item, ok := sw.next()
		if !ok {
			return
		}
		if item.close {
			sw.closeWritable()
			return
		}
		var err error
		if fault := guard.Call("WorkflowStreamOptions.Writable.Write", func() { err = sw.writable.Write(sw.ctx, item.part) }); fault != nil {
			err = fault
		}
		if err != nil {
			sw.fail(err)
			return
		}
	}
}

// fail records a failed Write and closes the Writable (unless
// PreventClose); nothing more is written.
func (sw *workflowStreamWriter) fail(err error) {
	sw.mu.Lock()
	if sw.err == nil {
		sw.err = err
	}
	sw.stopped, sw.ended = true, true
	sw.queue = nil
	sw.mu.Unlock()
	if !sw.preventClose {
		sw.closeWritable()
	}
}

// closeWritable calls Close once.
func (sw *workflowStreamWriter) closeWritable() {
	sw.mu.Lock()
	if sw.closing {
		sw.mu.Unlock()
		return
	}
	sw.closing = true
	sw.mu.Unlock()
	var err error
	if fault := guard.Call("WorkflowStreamOptions.Writable.Close", func() { err = sw.writable.Close() }); fault != nil {
		err = fault
	}
	if err != nil {
		sw.mu.Lock()
		if sw.err == nil {
			sw.err = err
		}
		sw.mu.Unlock()
	}
}

// finished is the writer goroutine's done: a Goexit in Write or Close ends
// the goroutine and arrives here as a fault.
func (sw *workflowStreamWriter) finished(fault *guard.Fault) {
	if fault != nil {
		sw.mu.Lock()
		if sw.err == nil {
			sw.err = fault
		}
		sw.stopped, sw.ended = true, true
		sw.queue = nil
		sw.mu.Unlock()
		if !sw.preventClose {
			sw.closeWritable()
		}
	}
	if sw.stopAfter != nil {
		sw.stopAfter()
	}
	sw.cancel()
	close(sw.done)
}

// wait waits until the writer goroutine has made its last call, or ctx ends.
func (sw *workflowStreamWriter) wait(ctx context.Context) error {
	select {
	case <-sw.done:
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	sw.mu.Lock()
	defer sw.mu.Unlock()
	return sw.err
}

// trackPendingCall keeps stepPendingCalls for part c: a local, valid tool
// call is pending until its result, denial or approval request.
func (sw *workflowStreamWriter) trackPendingCall(c provider.StreamChunk) {
	id := ""
	switch c.Type {
	case provider.ChunkTypeToolCall:
		if c.ToolCall != nil && !c.ToolCall.Invalid && aibridge.IsClientToolCall(*c.ToolCall, nil) {
			if sw.stepPendingCalls == nil {
				sw.stepPendingCalls = map[string]bool{}
			}
			sw.stepPendingCalls[c.ToolCall.ID] = true
		}
		return
	case provider.ChunkTypeToolResult, provider.ChunkTypeToolOutputDenied:
		if c.ToolResult != nil {
			id = c.ToolResult.ToolCallID
		}
	case provider.ChunkTypeToolApprovalRequest:
		if c.ToolApprovalRequest != nil {
			id = c.ToolApprovalRequest.ToolCallID
			if id == "" {
				id = c.ToolApprovalRequest.ToolCall.ID
			}
		}
	}
	if id != "" {
		delete(sw.stepPendingCalls, id)
	}
}
