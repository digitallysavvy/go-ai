package workflow

import (
	"context"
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

// workflowStreamWriter writes one call to its Writable (not implemented
// yet).
type workflowStreamWriter struct{}

func (sw *workflowStreamWriter) wait(context.Context) error { return nil }
