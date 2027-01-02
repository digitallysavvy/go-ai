package ai

import "github.com/digitallysavvy/go-ai/pkg/provider"

// UnknownChunkTypeError is TS toUIMessageChunk's
// `new Error(`Unknown chunk type: ${type}`)`: a stream part whose type is not
// a provider.ChunkType constant. ToUIMessageChunk panics with it (TS throws
// from a synchronous call); a UI message stream fails with it.
type UnknownChunkTypeError struct {
	Type provider.ChunkType
}

func (e *UnknownChunkTypeError) Error() string {
	return "Unknown chunk type: " + string(e.Type)
}

// knownChunkTypes holds every provider.ChunkType constant: the TS stream part
// types and the Go-only ones (usage, stream-start, response-metadata, ...),
// which give no UI chunk where TS has no counterpart.
var knownChunkTypes = map[provider.ChunkType]bool{
	provider.ChunkTypeText: true, provider.ChunkTypeReasoning: true, provider.ChunkTypeToolCall: true,
	provider.ChunkTypeUsage: true, provider.ChunkTypeStart: true, provider.ChunkTypeStartStep: true,
	provider.ChunkTypeFinish: true, provider.ChunkTypeFinishStep: true, provider.ChunkTypeError: true,
	provider.ChunkTypeAbort: true, provider.ChunkTypeToolResult: true, provider.ChunkTypeToolApprovalRequest: true,
	provider.ChunkTypeToolApprovalResponse: true, provider.ChunkTypeToolOutputDenied: true, provider.ChunkTypeTextStart: true,
	provider.ChunkTypeTextEnd: true, provider.ChunkTypeReasoningStart: true, provider.ChunkTypeReasoningEnd: true,
	provider.ChunkTypeCustom: true, provider.ChunkTypeReasoningFile: true, provider.ChunkTypeSource: true,
	provider.ChunkTypeFile: true, provider.ChunkTypePing: true, provider.ChunkTypeSteeringMessage: true,
	provider.ChunkTypeRaw: true, provider.ChunkTypeToolInputStart: true, provider.ChunkTypeToolInputDelta: true,
	provider.ChunkTypeToolInputEnd: true, provider.ChunkTypeStreamStart: true, provider.ChunkTypeResponseMetadata: true,
	provider.ChunkTypeFirstChunk: true, provider.ChunkTypeStreamFinish: true, provider.ChunkTypeDiscardStep: true,
}

// IsKnownChunkType reports whether ToUIMessageChunk accepts parts of type t
// (it panics with *UnknownChunkTypeError for any other). A converter that,
// like TS workflow toUIMessageChunk, gives no chunk for a type it does not
// know checks this first.
func IsKnownChunkType(t provider.ChunkType) bool { return knownChunkTypes[t] }
