package ai

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ChunkDetector finds the first complete chunk at the start of buffer.
// It returns the matched prefix and true when a chunk was found, or
// ("", false) when the buffer does not yet contain a complete chunk.
//
// Mirrors the TypeScript SDK's smoothStream ChunkDetector type
// (`(buffer: string) => string | undefined | null`).
type ChunkDetector func(buffer string) (string, bool)

var (
	smoothStreamWordRegexp = regexp.MustCompile(`[^` + providerutils.JSRegexpSpaceChars + `]+` + providerutils.JSRegexpSpace + `+`) // JS /\S+\s+/m
	smoothStreamLineRegexp = regexp.MustCompile(`\n+`)
)

// streamTransformFailure marks an error part with which a built-in transform
// reports that it failed (TS: the transform throws, so the stream errors).
// StreamText ends the run with the wrapped error instead of forwarding the
// part.
type streamTransformFailure struct{ err error }

func (f *streamTransformFailure) Error() string { return f.err.Error() }
func (f *streamTransformFailure) Unwrap() error { return f.err }

// SmoothStreamOptions configures SmoothStream.
//
// Mirrors the TypeScript SDK's smoothStream options (generate-text/smooth-stream.ts),
// minus Intl.Segmenter chunking (ICU word segmentation, which Go's standard
// library does not have; pass a ChunkDetector instead) and the browser-only
// hidden-document handling.
type SmoothStreamOptions struct {
	// DelayInMs is the delay between emitted chunks. nil means unset and
	// defaults to 10ms (TS default); a non-nil pointer to 0 disables the
	// delay entirely (TS `delayInMs: null`). This mirrors the *int
	// "unset vs explicit zero" convention used elsewhere in this package
	// (see GenerateTextOptions.MaxRetries), applied to TS's `number | null`.
	DelayInMs *int

	// Chunking controls how text is split for streaming. One of:
	//   - "word" (default): split on `\S+\s+` (word boundaries).
	//   - "line": split on `\n+`.
	//   - a *regexp.Regexp: must not match an empty string.
	//   - a ChunkDetector function.
	Chunking interface{}

	// internalDelay overrides the delay function. Test-only.
	internalDelay func(ctx context.Context, delayInMs *int)
}

// smoothStreamDetector is the internal, error-aware detector used once
// Chunking has been resolved and validated. A non-nil error means the
// buffer contains an invalid match (empty regex match, or a caller-supplied
// ChunkDetector that violated its contract) and streaming must stop.
type smoothStreamDetector func(buffer string) (match string, err error)

func regexSmoothStreamDetector(re *regexp.Regexp) smoothStreamDetector {
	return func(buffer string) (string, error) {
		loc := re.FindStringIndex(buffer)
		if loc == nil {
			return "", nil
		}
		if loc[1] == loc[0] {
			return "", fmt.Errorf("Chunking RegExp must not match an empty string.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		return buffer[:loc[1]], nil
	}
}

func customSmoothStreamDetector(fn ChunkDetector) smoothStreamDetector {
	return func(buffer string) (string, error) {
		match, ok := fn(buffer)
		if !ok {
			return "", nil
		}
		if match == "" {
			return "", fmt.Errorf("Chunking function must return a non-empty string.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		if !strings.HasPrefix(buffer, match) {
			return "", fmt.Errorf("Chunking function must return a match that is a prefix of the buffer. Received: \"%s\" which is not a prefix of buffer \"%s\"", match, buffer) //nolint:staticcheck // matches TS SDK's exact error text
		}
		return match, nil
	}
}

func resolveSmoothStreamDetector(chunking interface{}) (smoothStreamDetector, error) {
	switch c := chunking.(type) {
	case nil:
		return regexSmoothStreamDetector(smoothStreamWordRegexp), nil
	case string:
		switch c {
		case "word":
			return regexSmoothStreamDetector(smoothStreamWordRegexp), nil
		case "line":
			return regexSmoothStreamDetector(smoothStreamLineRegexp), nil
		default:
			return nil, newSmoothStreamChunkingError(chunking)
		}
	case *regexp.Regexp:
		return regexSmoothStreamDetector(c), nil
	case ChunkDetector:
		return customSmoothStreamDetector(c), nil
	case func(string) (string, bool):
		return customSmoothStreamDetector(c), nil
	default:
		return nil, newSmoothStreamChunkingError(chunking)
	}
}

// newSmoothStreamChunkingError mirrors TS smoothStream's
// `throw new InvalidArgumentError({argument: 'chunking', message: ...})`.
func newSmoothStreamChunkingError(chunking interface{}) error {
	return &providererrors.InvalidArgumentError{
		Field:   "chunking",
		Message: cycleguard.Sprintf("chunking must be \"word\", \"line\", a *regexp.Regexp, or a ChunkDetector function. Received: %v", chunking),
	}
}

// smoothStreamSleep sleeps for delayInMs, honoring ctx cancellation. A nil
// delayInMs skips the delay entirely (TS `delayInMs: null`).
func smoothStreamSleep(ctx context.Context, delayInMs *int) {
	if delayInMs == nil || *delayInMs <= 0 {
		return
	}
	timer := time.NewTimer(time.Duration(*delayInMs) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// SmoothStream returns a StreamTransformFunc that smooths text and
// reasoning streaming output by buffering deltas and re-emitting them in
// smaller, evenly-paced chunks (word by word, line by line, or per a custom
// pattern/detector). Create one instance per StreamText call: the returned
// function is stateful (it holds a buffer across calls).
//
// Mirrors the TypeScript SDK's smoothStream (generate-text/smooth-stream.ts):
// the TS transform emits each detected chunk to the consumer immediately and
// then awaits the delay before looking for the next one, so downstream
// readers see chunks trickle in over time rather than arriving all at once.
//
// When called by StreamText (which installs an emitter via
// WithStreamTransformEmitter around every ExperimentalTransform invocation),
// this function emits each match through that emitter immediately and sleeps
// between them, matching TS's per-chunk pacing. Called directly without an
// installed emitter (e.g. in a test, or from any other caller), it falls
// back to the batch behavior: every chunk produced from a single input delta
// is still paced internally with the same delay and call counts, but is
// returned together as a slice once the whole delta has been processed.
func SmoothStream(opts SmoothStreamOptions) (StreamTransformFunc, error) {
	detect, err := resolveSmoothStreamDetector(opts.Chunking)
	if err != nil {
		return nil, err
	}

	delayInMs := opts.DelayInMs
	if delayInMs == nil {
		ten := 10
		delayInMs = &ten
	}

	sleep := opts.internalDelay
	if sleep == nil {
		sleep = smoothStreamSleep
	}

	var (
		buffer      strings.Builder
		id          string
		chunkType   provider.ChunkType
		metadata    []byte
		streamEnded bool
	)

	// makeDeltaChunk builds an output text-delta/reasoning-delta chunk,
	// writing the payload into the field the chunk type carries content in
	// (Text for ChunkTypeText, Reasoning for ChunkTypeReasoning).
	makeDeltaChunk := func(t provider.ChunkType, chunkID, text string) provider.StreamChunk {
		out := provider.StreamChunk{Type: t, ID: chunkID}
		if t == provider.ChunkTypeReasoning {
			out.Reasoning = text
		} else {
			out.Text = text
		}
		return out
	}

	flush := func() []provider.StreamChunk {
		if chunkType == "" || (buffer.Len() == 0 && metadata == nil) {
			return nil
		}
		out := makeDeltaChunk(chunkType, id, buffer.String())
		if metadata != nil {
			out.ProviderMetadata = metadata
		}
		buffer.Reset()
		metadata = nil
		return []provider.StreamChunk{out}
	}

	return func(ctx context.Context, chunk provider.StreamChunk) []provider.StreamChunk {
		// When called from StreamText's transform pipeline, an emitter is
		// installed in ctx: send forwards each chunk to it immediately
		// (mirroring TS, which enqueues each match and awaits the delay
		// before the next one). Without an emitter, send falls back to
		// accumulating into the returned batch, preserving the previous
		// behavior for direct callers (e.g. tests).
		emit, hasEmitter := StreamTransformEmitterFromContext(ctx)
		var out []provider.StreamChunk
		send := func(c provider.StreamChunk) {
			if hasEmitter {
				emit(c)
				return
			}
			out = append(out, c)
		}

		if streamEnded {
			return []provider.StreamChunk{chunk}
		}

		// A ping passes through without flushing a partial word (TS
		// smooth-stream.ts 143-146).
		if chunk.Type == provider.ChunkTypePing {
			return append(out, chunk)
		}

		// Handle non-smoothable chunks: flush the buffer and pass through.
		if chunk.Type != provider.ChunkTypeText && chunk.Type != provider.ChunkTypeReasoning {
			for _, c := range flush() {
				send(c)
			}
			return append(out, chunk)
		}

		text := chunk.Text
		if chunk.Type == provider.ChunkTypeReasoning {
			text = chunk.Reasoning
		}

		// An empty-text delta that only carries metadata (e.g. an
		// Anthropic-style signature-only delta) cannot be merged into the
		// buffer: flush whatever is pending and pass it through unchanged.
		if text == "" && chunk.ProviderMetadata != nil {
			for _, c := range flush() {
				send(c)
			}
			return append(out, chunk)
		}

		// Flush at metadata boundaries: one output part cannot preserve
		// metadata from multiple input deltas, so a type/ID change, or
		// either the pending or incoming delta carrying metadata, forces a
		// flush before merging the new delta's text into the buffer.
		if buffer.Len() > 0 && (chunk.Type != chunkType || chunk.ID != id || metadata != nil || chunk.ProviderMetadata != nil) {
			for _, c := range flush() {
				send(c)
			}
		}

		buffer.WriteString(text)
		id = chunk.ID
		chunkType = chunk.Type
		metadata = chunk.ProviderMetadata

		for {
			match, derr := detect(buffer.String())
			if derr != nil {
				streamEnded = true
				// TS detectChunk throws inside the transform, which errors
				// the stream; StreamText recognizes the failure and ends the
				// run with it (a direct caller sees the error part).
				out = append(out, provider.StreamChunk{Type: provider.ChunkTypeError, Text: derr.Error(), Err: &streamTransformFailure{err: derr}})
				buffer.Reset()
				metadata = nil
				return out
			}
			if match == "" {
				break
			}
			matchChunk := makeDeltaChunk(chunkType, id, match)
			if metadata != nil {
				matchChunk.ProviderMetadata = metadata
			}
			send(matchChunk)
			remaining := buffer.String()[len(match):]
			buffer.Reset()
			buffer.WriteString(remaining)

			sleep(ctx, delayInMs)
		}

		// The buffer is fully drained: the current delta's metadata has been
		// attached to every chunk split from it, so it must not leak onto a
		// later, unrelated delta that happens to keep the same type/ID.
		if buffer.Len() == 0 {
			metadata = nil
		}

		return out
	}, nil
}
