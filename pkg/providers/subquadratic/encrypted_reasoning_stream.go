package subquadratic

import (
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// traceMatcher recognizes an encrypted reasoning trace incrementally. It
// accepts exactly the prefixes of ^rt1\.\d+\.[A-Za-z0-9+/=]+$ (TS
// encryptedReasoningPrefix) and reports full matches (TS encryptedReasoning),
// in one pass over the new bytes, so holding many small deltas stays linear.
type traceMatcher struct {
	text  strings.Builder
	state int
	dead  bool
}

const (
	// States 0..4 are the literal prefixes "", "r", "rt", "rt1", "rt1.".
	stateDigits  = 5 // "rt1." and at least one digit
	stateB64Dot  = 6 // after the second dot, no base64 character yet
	stateB64Body = 7 // at least one base64 character: a full match
)

const traceLiteral = "rt1."

// add extends the held text and reports whether it is still a prefix of a
// trace. Once false it stays false.
func (t *traceMatcher) add(s string) bool {
	if t.dead {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case t.state < len(traceLiteral):
			if c != traceLiteral[t.state] {
				t.dead = true
				return false
			}
			t.state++
		case t.state == len(traceLiteral) || t.state == stateDigits:
			switch {
			case c >= '0' && c <= '9':
				t.state = stateDigits
			case c == '.' && t.state == stateDigits:
				t.state = stateB64Dot
			default:
				t.dead = true
				return false
			}
		default: // stateB64Dot, stateB64Body
			if !isBase64Byte(c) {
				t.dead = true
				return false
			}
			t.state = stateB64Body
		}
	}
	t.text.WriteString(s)
	return true
}

func (t *traceMatcher) complete() bool { return !t.dead && t.state == stateB64Body }

func isBase64Byte(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '='
}

// encryptedReasoningStream is TS createEncryptedReasoningTransform: reasoning
// deltas are held while they can still be an encrypted trace. Once a delta
// stops matching, the held text is released as one delta; at reasoning-end a
// complete trace is emitted on the reasoning-end part as
// providerMetadata.subquadratic.encryptedContent, and a held text that is not
// a trace is emitted as a reasoning delta before the end.
type encryptedReasoningStream struct {
	inner   provider.TextStream
	held    map[string]*traceMatcher
	pending []*provider.StreamChunk
}

func (s *encryptedReasoningStream) Next() (*provider.StreamChunk, error) {
	for {
		if len(s.pending) > 0 {
			chunk := s.pending[0]
			s.pending = s.pending[1:]
			return chunk, nil
		}
		chunk, err := s.inner.Next()
		if err != nil || chunk == nil {
			return chunk, err
		}
		switch chunk.Type {
		case provider.ChunkTypeReasoningStart:
			s.held[chunk.ID] = &traceMatcher{}
			return chunk, nil
		case provider.ChunkTypeReasoning:
			matcher := s.held[chunk.ID]
			if matcher == nil {
				return chunk, nil
			}
			if matcher.add(chunk.Reasoning) {
				continue
			}
			// The held text plus this delta, as one delta.
			released := *chunk
			released.Reasoning = matcher.text.String() + chunk.Reasoning
			delete(s.held, chunk.ID)
			return &released, nil
		case provider.ChunkTypeReasoningEnd:
			matcher := s.held[chunk.ID]
			delete(s.held, chunk.ID)
			if matcher != nil && matcher.complete() {
				metadata, merr := withEncryptedContent(chunk.ProviderMetadata, matcher.text.String())
				if merr != nil {
					return nil, merr
				}
				ended := *chunk
				ended.ProviderMetadata = metadata
				return &ended, nil
			}
			if matcher != nil && matcher.text.Len() > 0 {
				s.pending = append(s.pending, chunk)
				return &provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: chunk.ID, Reasoning: matcher.text.String()}, nil
			}
			return chunk, nil
		default:
			return chunk, nil
		}
	}
}

func (s *encryptedReasoningStream) Err() error   { return s.inner.Err() }
func (s *encryptedReasoningStream) Close() error { return s.inner.Close() }

// RequestBody implements provider.StreamRequestBody by delegating to the
// wrapped stream.
func (s *encryptedReasoningStream) RequestBody() interface{} {
	if rb, ok := s.inner.(provider.StreamRequestBody); ok {
		return rb.RequestBody()
	}
	return nil
}

// RequestURL implements provider.StreamRequestURL by delegating to the
// wrapped stream.
func (s *encryptedReasoningStream) RequestURL() string {
	if ru, ok := s.inner.(provider.StreamRequestURL); ok {
		return ru.RequestURL()
	}
	return ""
}

// ResponseHeaders implements provider.StreamResponseHeaders by delegating to
// the wrapped stream.
func (s *encryptedReasoningStream) ResponseHeaders() map[string]string {
	if rh, ok := s.inner.(provider.StreamResponseHeaders); ok {
		return rh.ResponseHeaders()
	}
	return nil
}
