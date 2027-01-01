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
