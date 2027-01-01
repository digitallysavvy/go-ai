package telemetry

import "context"

// ToolCall identifies the tool call an ExecuteTool wrapper is running: the
// callId of the generateText/streamText call and the toolCallId of the model's
// tool call. TS passes both to executeTool as {callId, toolCallId, execute};
// Go's ExecuteTool takes the tool name and arguments, so the identifiers
// travel on the context.
type ToolCall struct {
	CallID     string
	ToolCallID string
}

type toolCallKey struct{}

// ContextWithToolCall returns ctx carrying the identifiers of the tool call
// about to run. The code that calls FireExecuteToolWithSettings sets it so
// ExecuteTool wrappers can read it with ToolCallFromContext.
func ContextWithToolCall(ctx context.Context, call ToolCall) context.Context {
	return context.WithValue(ctx, toolCallKey{}, call)
}

// ToolCallFromContext returns the identifiers set by ContextWithToolCall.
// ok is false for a context that carries none.
func ToolCallFromContext(ctx context.Context) (call ToolCall, ok bool) {
	call, ok = ctx.Value(toolCallKey{}).(ToolCall)
	return call, ok
}
