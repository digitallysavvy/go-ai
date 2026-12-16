package ai

import (
	"context"
	"errors"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// ReadUIMessagesOptions configures ReadUIMessages.
type ReadUIMessagesOptions struct {
	// Message is the last assistant message to continue when a conversation
	// is resumed. Optional.
	Message *UIMessage
	// Stream is the UI message chunk stream to read.
	Stream <-chan UIMessageChunk
	// OnError is called for processing errors (e.g. a delta for a missing
	// part). Optional.
	OnError func(error)
	// TerminateOnError stops reading and reports the first error on the
	// error channel.
	TerminateOnError bool
	// DataSchemas validate each data chunk (`data-<name>`, including transient
	// ones) as it is read, by name without the `data-` prefix. A chunk whose
	// name has no schema is not validated (unlike ValidateUIMessagesOptions,
	// where a missing schema is an error). A failing chunk is reported like any
	// other processing error: to OnError, on the error channel when
	// TerminateOnError is set, and it ends the stream; the part is not added.
	// The error is a type validation error for `message.parts[i].data`
	// naming the chunk type and id. The same schema type and validation
	// routine as ValidateUIMessagesOptions.DataSchemas. Mirrors TS
	// processUIMessageStream's dataPartSchemas; the chunk data is kept as
	// received (schema defaults are not applied to the stream, as in TS).
	DataSchemas map[string]schema.Schema
	// MessageMetadataSchema validates the message metadata as it is read: on
	// each start, finish and message-metadata chunk that carries metadata, the
	// metadata merged with the existing metadata is validated before it is set.
	// A failure is a type validation error for `message.metadata` with the
	// message ID as entity ID, reported like any processing error (OnError,
	// the error channel with TerminateOnError, the stream ends, the metadata
	// is not set). Same validation routine as
	// ValidateUIMessagesOptions.MetadataSchema; the chunk metadata is kept as
	// received (schema defaults are not applied to the stream, as in TS).
	// Mirrors TS processUIMessageStream's messageMetadataSchema.
	MessageMetadataSchema schema.Schema
	// OnToolCall is called with each tool-input-available chunk of a tool
	// that is not provider-executed, after the message was updated and
	// before its snapshot is sent (TS processUIMessageStream onToolCall).
	// Reading waits for it. Panic-safe.
	OnToolCall func(toolCall UIMessageChunk)
	// OnData is called with each data chunk (`data-<name>`), transient ones
	// included, after it was applied (TS processUIMessageStream onData).
	// Panic-safe.
	OnData func(dataPart UIMessageChunk)
	// ResetStateOnFirstMessageStart rebuilds the message from empty state at
	// the first start chunk (keeping the message ID when the chunk has none),
	// for a stream that replays a response from the beginning; later start
	// chunks do not reset (TS resetStateOnFirstMessageStart).
	ResetStateOnFirstMessageStart bool
}

// ReadUIMessages transforms a stream of UI message chunks into a stream of
// UIMessage snapshots: each value is a new state of the same assistant
// message as it is being completed. Mirrors TS readUIMessageStream (the
// SSE-level ReadUIMessageStream reads raw chunks from an io.Reader).
//
// The error channel receives at most one error (TerminateOnError, or a
// snapshot conversion failure) and is closed with the message channel.
func ReadUIMessages(ctx context.Context, opts ReadUIMessagesOptions) (<-chan UIMessage, <-chan error) {
	out := make(chan UIMessage)
	errCh := make(chan error, 1)

	// The channels close in done, after the fault (a runtime.Goexit in OnError
	// must not end the stream as if it had finished: the reader gets an
	// error) is sent; errCh closes before out, as it always did.
	guard.Go("ui message stream callback", func() {
		func() {
			if ctx == nil {
				ctx = context.Background()
			}
			if opts.Stream == nil {
				errCh <- errors.New("stream is required")
				return
			}

			var original []UIMessageChunk
			messageID := ""
			if opts.Message != nil {
				messageID = opts.Message.ID
				chunk, err := opts.Message.ToChunk()
				if err != nil {
					errCh <- err
					return
				}
				original = []UIMessageChunk{chunk}
			}
			// Only an assistant message is continued; otherwise a new message
			// with the given ID is started.
			state := newUIMessageCallbackState(original, messageID)
			// A start chunk with a different message ID begins a separate
			// response: discard the seeded message instead of adopting it (TS #22194).
			state.resetOnMessageIDChange = true
			state.dataSchemas = opts.DataSchemas
			state.metadataSchema = opts.MessageMetadataSchema
			state.onToolCall = opts.OnToolCall
			state.onData = opts.OnData
			state.resetOnFirstStart = opts.ResetStateOnFirstMessageStart

			for {
				// A cancelled ctx wins over a ready chunk (non-blocking check
				// first, as ToUIMessageStream and the CreateUIMessageStream merge
				// do), instead of Go's select picking between the two ready cases
				// at random. TS: a cancelled reader receives no further value.
				if ctx.Err() != nil {
					return
				}
				select {
				case <-ctx.Done():
					return
				case chunk, ok := <-opts.Stream:
					if !ok {
						return
					}
					write, processingErr := state.applyForSnapshot(chunk, opts.OnError)
					if processingErr != nil {
						if opts.TerminateOnError {
							errCh <- processingErr
							return
						}
						// An `error` chunk is reported and reading continues; any
						// other processing failure ends the stream (TS errors the
						// transform stream, which closes the output).
						if stringValue(chunk["type"]) != "error" {
							return
						}
						continue
					}
					if !write {
						continue
					}
					snapshot, err := UIMessageFromChunk(state.responseMessage())
					if err != nil {
						errCh <- err
						return
					}
					if ctx.Err() != nil {
						return
					}
					select {
					case out <- snapshot:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}, func(f *guard.Fault) {
		if f != nil {
			sendUIStreamErr(errCh, f)
		}
		close(errCh)
		close(out)
	})
	return out, errCh
}

// applyForSnapshot applies one chunk to the state and reports whether TS
// processUIMessageStream would write() a new message snapshot for it, and
// the first processing error (also passed to onError, when set).
func (s *uiMessageCallbackState) applyForSnapshot(chunk UIMessageChunk, onError func(error)) (bool, error) {
	// TS reset-step writes a snapshot only when it removed parts.
	emptyReset := stringValue(chunk["type"]) == "reset-step" &&
		currentStepStartIndex(uiParts(s.message)) >= len(uiParts(s.message))
	var processingErr error
	s.apply(chunk, func(err error) string {
		if processingErr == nil {
			processingErr = err
		}
		if onError != nil {
			// A panic in the caller's error callback must not end the process
			// (ReadUIMessages runs it on its own goroutine); like the callback's
			// own failure it is dropped.
			_ = guard.Call("callback", func() { onError(err) })
		}
		return ""
	})
	if processingErr != nil {
		return false, processingErr
	}
	if stringValue(chunk["type"]) == "start" && s.startReset {
		// TS writes a snapshot of the reset message.
		return true, nil
	}
	return !emptyReset && uiChunkWritesMessage(chunk), nil
}

// uiChunkWritesMessage reports whether TS processUIMessageStream calls
// write() (emits a new message snapshot) for the chunk.
func uiChunkWritesMessage(chunk UIMessageChunk) bool {
	chunkType := stringValue(chunk["type"])
	switch chunkType {
	case "start":
		return chunk["messageId"] != nil || chunk["messageMetadata"] != nil
	case "finish", "message-metadata":
		return chunk["messageMetadata"] != nil
	case "text-start", "text-delta", "text-end", "custom",
		"reasoning-start", "reasoning-delta", "reasoning-end",
		"file", "reasoning-file", "source-url", "source-document",
		"tool-input-start", "tool-input-delta", "tool-input-available", "tool-input-error",
		"tool-approval-request", "tool-approval-response",
		"tool-output-denied", "tool-output-available", "tool-output-error",
		"steering-message", "reset-step":
		return true
	}
	// start-step, finish-step, error, abort and any type TS does not know
	// (its default branch) write nothing, except a data part that is not
	// transient.
	if strings.HasPrefix(chunkType, "data-") {
		transient, _ := chunk["transient"].(bool)
		return !transient
	}
	return false
}
