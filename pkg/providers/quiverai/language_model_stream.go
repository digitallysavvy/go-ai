package quiverai

import (
	"io"
	"sync/atomic"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// quiverAIStream wraps the underlying Open Responses stream to merge
// QuiverAI's own per-call warnings (from prepareQuiverAICall) into the
// stream-start chunk's warnings, mirroring the TS SDK's doStream
// TransformStream: `{...part, warnings: [...prepared.warnings, ...part.warnings]}`
// for the first `stream-start` part. Open Responses' own stream does not
// currently emit a stream-start chunk of its own, so this wrapper
// synthesizes one carrying just QuiverAI's warnings when the inner stream's
// first chunk isn't one; if the inner stream ever does emit its own
// stream-start first, the two warning lists are merged onto it instead of
// emitting a duplicate.
type quiverAIStream struct {
	inner    provider.TextStream
	warnings []types.Warning

	started      bool
	hasPending   bool
	pendingChunk *provider.StreamChunk
	pendingErr   error

	// closed is set by Close, which may run on another goroutine while Next
	// is consuming the stream.
	closed atomic.Bool
}

func (s *quiverAIStream) Next() (*provider.StreamChunk, error) {
	if s.closed.Load() {
		return nil, io.EOF
	}
	if !s.started {
		s.started = true
		chunk, err := s.inner.Next()
		if err == nil && chunk != nil && chunk.Type == provider.ChunkTypeStreamStart {
			merged := make([]types.Warning, 0, len(s.warnings)+len(chunk.Warnings))
			merged = append(merged, s.warnings...)
			merged = append(merged, chunk.Warnings...)
			chunk.Warnings = merged
			return chunk, nil
		}
		s.pendingChunk, s.pendingErr, s.hasPending = chunk, err, true
		return &provider.StreamChunk{Type: provider.ChunkTypeStreamStart, Warnings: s.warnings}, nil
	}
	if s.hasPending {
		s.hasPending = false
		chunk, err := s.pendingChunk, s.pendingErr
		s.pendingChunk, s.pendingErr = nil, nil
		return chunk, err
	}
	return s.inner.Next()
}

func (s *quiverAIStream) Err() error { return s.inner.Err() }
func (s *quiverAIStream) Close() error {
	s.closed.Store(true)
	return s.inner.Close()
}

// RequestBody implements provider.StreamRequestBody by delegating to inner
// when inner implements it, so wrapping the Open Responses stream doesn't
// hide the capability (hand-off: "stream request body field").
func (s *quiverAIStream) RequestBody() interface{} {
	if rb, ok := s.inner.(provider.StreamRequestBody); ok {
		return rb.RequestBody()
	}
	return nil
}

// RequestURL implements provider.StreamRequestURL by delegating to the
// wrapped stream.
func (s *quiverAIStream) RequestURL() string {
	if ru, ok := s.inner.(provider.StreamRequestURL); ok {
		return ru.RequestURL()
	}
	return ""
}

// ResponseHeaders implements provider.StreamResponseHeaders by delegating to
// the wrapped stream (TS doStream response.headers, review round 87e).
func (s *quiverAIStream) ResponseHeaders() map[string]string {
	if rh, ok := s.inner.(provider.StreamResponseHeaders); ok {
		return rh.ResponseHeaders()
	}
	return nil
}
