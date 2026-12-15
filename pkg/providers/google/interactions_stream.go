package google

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsdate"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

type interactionsStream struct {
	currentEventData string // raw JSON of the event being processed (error data)
	ctx              context.Context
	client           *internalhttp.Client
	reader           io.ReadCloser
	parser           *streaming.SSEParser
	interactionID    string
	// transformID is the TS stream transform's interactionId (metadata and
	// block ids): an interaction.created with an empty id resets it, while
	// interactionID keeps the id the stream reconnects to and cancels.
	transformID     string
	headers         map[string]string
	responseHeaders map[string]string
	warnings        []types.Warning
	timeoutMs       int
	err             error
	buffer          []*provider.StreamChunk
	open            map[int]*interactionOpenBlock
	startEmitted    bool
	completed       bool
	// hasCompletionEvent is set only by interaction.completed (TS
	// hasCompletionEvent); a stream that ends without it and without a
	// terminal status is reported as interrupted (TS #23814).
	hasCompletionEvent bool
	finishStatus       string
	// finishStatusSet is TS `finishStatus != null`: a present "" status
	// is set.
	finishStatusSet bool
	usage           *interactionsUsage
	serviceTier     *string
	hasFunction     bool
	lastEventID     string
	resumable       bool
	finished        bool

	// attempt and receivedEvent mirror streamGoogleInteractionEvents'
	// consecutive-failure accounting (stream-google-interactions.ts):
	// attempt counts failed (re)connects, receivedEvent whether the current
	// connection produced any event.
	attempt       int
	receivedEvent bool

	// cancelSent records the best-effort POST /interactions/{id}/cancel, so
	// an abort seen in Next and the Close after it send one request.
	cancelSent bool

	// Close may run on another goroutine while Next is consuming the stream
	// (StreamTextResult.Close). closed is set by Close and checked by Next;
	// stateMu guards the fields Close reads or writes while Next may be
	// running: err, completed and reader (written only by Next's goroutine,
	// so Next reads them without the lock) and cancelSent (written by both).
	closed  atomic.Bool
	stateMu sync.Mutex

	// includeRawChunks emits a ChunkTypeRaw chunk with the parsed SSE payload
	// ahead of the chunks each event produces (TS includeRawChunks).
	includeRawChunks bool

	// emittedSources de-duplicates sources across the whole stream (TS
	// emittedSourceKeys): a citation that reappears in later annotation
	// deltas or tool results is surfaced once.
	emittedSources map[string]bool

	// generateID creates source ids (TS config.generateId()); nil falls back
	// to a random id.
	generateID func() string

	// pendingOpen defers the first GET of a background interaction to the
	// first Next after stream-start (TS opens the reader inside
	// ReadableStream.start), so a GET failure is a stream error and never
	// fails DoStream (which core would retry with a second POST).
	pendingOpen bool

	// mapError maps a failed GET (connect or HTTP status) to the model's
	// error (TS getFromApi with googleFailedResponseHandler).
	mapError func(error) error

	// requestBody is the raw request body this stream was opened with,
	// exposed via RequestBody() (provider.StreamRequestBody, hand-off:
	// "stream request body field").
	requestBody interface{}
}

func (s *interactionsStream) newID() string {
	if s.generateID != nil {
		return s.generateID()
	}
	return streaming.GenerateID()
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that was sent to open this stream.
func (s *interactionsStream) RequestBody() interface{} { return s.requestBody }

type interactionOpenBlock struct {
	kind         string
	id           string
	blockType    string
	toolCallID   string
	toolName     string
	args         map[string]interface{}
	argsRaw      json.RawMessage
	argsString   string
	signature    *string
	data         string
	mimeType     string
	mimeTypeSet  bool
	uri          string
	result       interface{}
	callID       string
	isError      bool
	startEmitted bool
	// processingID / processingCallID are the processing step's TS
	// google.processingId / google.processingCallId.
	processingID     string
	processingCallID string
}

func newInteractionsStream(ctx context.Context, client *internalhttp.Client, interactionID string, headers map[string]string, warnings []types.Warning, responseHeaders map[string]string, timeoutMs int) (provider.TextStream, error) {
	s := &interactionsStream{
		ctx:             ctx,
		client:          client,
		interactionID:   interactionID,
		transformID:     interactionID,
		headers:         headers,
		responseHeaders: responseHeaders,
		warnings:        warnings,
		timeoutMs:       timeoutMs,
		open:            map[int]*interactionOpenBlock{},
		resumable:       true,
		serviceTier:     interactionsServiceTier(nil, headerServiceTier(responseHeaders)),
		pendingOpen:     true,
	}
	return s, nil
}

func newInteractionsEventStream(ctx context.Context, client *internalhttp.Client, reader io.ReadCloser, interactionID string, headers map[string]string, warnings []types.Warning, responseHeaders map[string]string, timeoutMs int) provider.TextStream {
	return &interactionsStream{
		ctx:             ctx,
		client:          client,
		reader:          reader,
		parser:          streaming.NewSSEParser(reader),
		interactionID:   interactionID,
		transformID:     interactionID,
		headers:         headers,
		responseHeaders: responseHeaders,
		warnings:        warnings,
		timeoutMs:       timeoutMs,
		open:            map[int]*interactionOpenBlock{},
		serviceTier:     interactionsServiceTier(nil, headerServiceTier(responseHeaders)),
	}
}

// headerServiceTier reads the applied service tier from the
// x-gemini-service-tier response header (TS headerServiceTier). The lookup is
// case-insensitive because header maps carry canonical keys.
// headerServiceTier is TS responseHeaders?.['x-gemini-service-tier']: nil
// when the header is absent, a present "" kept.
func headerServiceTier(headers map[string]string) *string {
	for k, v := range headers {
		if strings.EqualFold(k, "x-gemini-service-tier") {
			return &v
		}
	}
	return nil
}

// parseInteractionsCreated parses an Interactions `created` timestamp like
// TS `new Date(created)` (Date.parse, millisecond precision); the zero time
// means absent or invalid (TS drops an unparsable date).
func parseInteractionsCreated(created string) time.Time {
	ms, ok := jsdate.Parse(created)
	if !ok {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

func newSynthesizedInteractionsStream(model *InteractionsLanguageModel, response interactionsResponse, warnings []types.Warning, headers http.Header, includeRawChunks bool) provider.TextStream {
	if err := interactionsOutputsURLError(response.Steps); err != nil {
		// TS start() throws from new URL(uri): the stream errors and its
		// queued parts are dropped.
		return &sliceTextStream{err: err, failed: true}
	}
	content, _, hasFunctionCall := model.parseOutputs(response.Steps, normalizedInteractionID(response.ID))
	chunks := make([]*provider.StreamChunk, 0, len(content)+4)
	// TS always enqueues stream-start first, even without warnings.
	if warnings == nil {
		warnings = []types.Warning{}
	}
	chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeStreamStart, Warnings: warnings})
	// TS replays response-metadata and (optionally) the raw response before
	// the content parts.
	chunks = append(chunks, &provider.StreamChunk{
		Type: provider.ChunkTypeResponseMetadata,
		ResponseMetadata: &provider.ResponseMetadata{
			ID:        normalizedInteractionID(response.ID),
			Timestamp: parseInteractionsCreated(response.Created),
			ModelID:   response.Model,
			Headers:   providerutils.ExtractHeaders(headers),
		},
	})
	if includeRawChunks {
		chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: response})
	}
	// TS nextBlockId: `${interactionId ?? 'agent'}:${counter++}`, counting
	// only the text and reasoning blocks.
	blockCounter := 0
	nextBlockID := func() string {
		id := fmt.Sprintf("%s:%d", firstNonEmpty(response.ID, "agent"), blockCounter)
		blockCounter++
		return id
	}
	for _, part := range content {
		switch p := part.(type) {
		case types.TextContent:
			id := nextBlockID()
			chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: id})
			if p.Text != "" {
				chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeText, ID: id, Text: p.Text})
			}
			chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: id, ProviderMetadata: p.ProviderMetadata})
		case types.ReasoningContent:
			id := nextBlockID()
			chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: id})
			if p.Text != "" {
				chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: id, Reasoning: p.Text})
			}
			chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: id, ProviderMetadata: p.ProviderMetadata})
		case types.GeneratedFileContent:
			chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeFile, GeneratedFileContent: &p, ProviderMetadata: p.ProviderMetadata})
		case types.SourceContent:
			chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeSource, SourceContent: &p, ProviderMetadata: p.ProviderMetadata})
		case types.ToolResultContent:
			chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: p.ToolCallID, ToolName: p.ToolName, Result: p.Result}})
		case types.ToolCallContent:
			// TS streams the tool input (start, one delta with the whole
			// input, end) before the tool call itself. The tool call carries
			// the part's own providerMetadata (an empty signature included),
			// and a built-in tool call has none.
			var toolCallMeta map[string]interface{}
			if len(p.ProviderMetadata) > 0 {
				var partMeta map[string]interface{}
				if jsonexact.UnmarshalPlain(p.ProviderMetadata, &partMeta) == nil && partMeta != nil {
					toolCallMeta = partMeta
				}
			}
			chunks = append(chunks,
				&provider.StreamChunk{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: p.ToolCallID, ToolName: p.ToolName, ProviderExecuted: p.ProviderExecuted}},
				&provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ToolCall: &types.ToolCall{ID: p.ToolCallID, ToolName: p.ToolName}, Text: p.Input},
				&provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ToolCall: &types.ToolCall{ID: p.ToolCallID}},
				&provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: p.ToolCallID, ToolName: p.ToolName, Arguments: p.Arguments, RawArguments: p.Input, ProviderExecuted: p.ProviderExecuted, ProviderMetadata: toolCallMeta, ThoughtSignature: p.ThoughtSignature}, ProviderMetadata: p.ProviderMetadata},
			)
		}
	}
	// The synthesized finish carries no outputTokensByModality (TS only reads
	// it from the streamed interaction.completed usage).
	chunks = append(chunks, &provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: mapInteractionsFinishReason(response.Status, hasFunctionCall), RawFinishReason: response.Status, Usage: usagePtr(convertInteractionsUsage(response.Usage)), ProviderMetadata: finishMetadata(response.ID, interactionsServiceTier(response.ServiceTier, headerServiceTier(providerutils.ExtractHeaders(headers))), nil)})
	return &sliceTextStream{chunks: chunks}
}

// Next returns the next chunk in the stream.
//
// The two "buffer now has entries" exits below used to `return s.Next()`
// to re-enter the function and drain the buffer from the top. Go does not
// eliminate that tail call, so a long run of SSE events that each add to
// the buffer without the caller draining it in between (e.g. a resumed
// stream replaying many events before the next real chunk) could grow the
// goroutine stack without bound and crash the process with an
// unrecoverable stack overflow. `goto restart` replaces the recursive
// call: it re-enters at the same point (the buffer/err/startEmitted
// checks) without adding a stack frame. startEmitted is already true and
// err is nil at both call sites, so this is exactly equivalent to the
// prior recursive call.
func (s *interactionsStream) Next() (*provider.StreamChunk, error) {
restart:
	if len(s.buffer) > 0 {
		chunk := s.buffer[0]
		s.buffer = s.buffer[1:]
		return chunk, nil
	}
	if s.err != nil {
		return nil, s.err
	}
	if !s.startEmitted {
		s.startEmitted = true
		// TS always enqueues stream-start first, even without warnings.
		warnings := s.warnings
		if warnings == nil {
			warnings = []types.Warning{}
		}
		return &provider.StreamChunk{Type: provider.ChunkTypeStreamStart, Warnings: warnings}, nil
	}
	if s.pendingOpen {
		s.pendingOpen = false
		if err := s.openWithRetry(); err != nil {
			s.setErr(err)
			return nil, err
		}
	}
	for {
		var event *streaming.SSEEvent
		var err error
		if s.completed && s.resumable {
			// TS streamGoogleInteractionEvents ends the stream after the
			// terminal interaction.completed / error event.
			err = io.EOF
		} else {
			event, err = s.parser.Next()
		}
		if err != nil && s.closed.Load() {
			// Close ran (possibly on another goroutine) and closed the
			// reader: the stream ended; never reconnect after it.
			s.setErr(io.EOF)
			return nil, io.EOF
		}
		if err == io.EOF {
			if s.resumable && !s.completed && s.interactionID != "" {
				if err := s.reconnectAfterEOF(); err != nil {
					s.setErr(err)
					return nil, err
				}
				continue
			}
			if !s.finished {
				// TS flush: the finish part only; blocks that never saw a
				// step.stop stay open.
				s.appendFinish()
				if len(s.buffer) > 0 {
					goto restart
				}
			}
			if s.completed || !s.resumable || s.interactionID == "" {
				s.setErr(io.EOF)
				return nil, io.EOF
			}
		}
		if err != nil {
			// TS reconnects with last_event_id after a mid-stream read
			// failure, up to maxRetries consecutive failures; an abort is
			// surfaced as is.
			// TS: an abort errors the stream and its finally block sends
			// the cancel request when the interaction is not complete.
			if s.resumable && !s.completed && s.interactionID != "" && s.ctx.Err() != nil {
				s.cancelOnAbort()
			}
			if s.resumable && !s.completed && s.interactionID != "" && s.ctx.Err() == nil {
				s.attempt++
				if s.attempt < interactionsStreamMaxRetries {
					if rerr := s.sleepBeforeRetry(); rerr != nil {
						s.setErr(rerr)
						return nil, rerr
					}
					if rerr := s.reopenWithRetry(); rerr != nil {
						s.setErr(rerr)
						return nil, rerr
					}
					continue
				}
			}
			s.setErr(err)
			return nil, err
		}
		// TS parseJsonEventStream drops [DONE] before the reconnect loop sees
		// it, so the frame does not count as an event of this attempt.
		if streaming.IsStreamDone(event) {
			continue
		}
		s.receivedEvent = true
		if s.includeRawChunks {
			raw := streaming.RawChunkValue(event.Data)
			s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: raw})
		}
		var payload interactionsEvent
		// TS secureJsonParse: a __proto__ key or a constructor.prototype is a
		// JSON parse failure, never the loose unknownEvent dispatch.
		forbidden := securejson.Check([]byte(event.Data))
		err = jsonexact.Unmarshal([]byte(event.Data), &payload)
		if forbidden != nil {
			err = forbidden
		} else if err == nil && !hasStringEventType(event.Data) {
			// Every member of TS googleInteractionsEventSchema (including the
			// unknownEvent fallback) requires a string event_type, so null,
			// non-object JSON and objects without it fail validation.
			err = errors.New("event_type: expected string")
		} else if err != nil && hasStringEventType(event.Data) {
			// TS: a known event_type whose payload fails its member schema
			// matches the loose unknownEvent member and is still dispatched
			// by event_type with the raw object.
			payload = interactionsEvent{}
			looseDecode([]byte(event.Data), &payload)
			err = nil
		}
		if err != nil {
			// TS: an unparsable chunk marks the interaction failed, is
			// surfaced as an error part and reading continues.
			var chunkErr error
			if forbidden != nil {
				chunkErr = providererrors.NewJSONParseError(event.Data, forbidden)
			} else if !json.Valid([]byte(event.Data)) {
				var probe interface{}
				chunkErr = providererrors.NewJSONParseError(event.Data, json.Unmarshal([]byte(event.Data), &probe))
			} else {
				chunkErr = providererrors.NewValidationErrorWithContext(event.Data, fmt.Sprintf("failed to parse interactions stream event: %v", err), err, &providererrors.ValidationContext{})
			}
			s.setFinishStatus(InteractionStatusFailed)
			s.buffer = append(s.buffer, &provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: chunkErr.Error(),
				Err:  chunkErr,
			})
			goto restart
		}
		// TS tracks the JSON event_id (not the SSE id) for last_event_id.
		if payload.EventID != "" {
			s.lastEventID = payload.EventID
		}
		s.currentEventData = event.Data
		s.processEvent(payload)
		if s.err != nil {
			// A transform throw (new URL TypeError) errors the stream and
			// drops what the event queued.
			s.buffer = nil
			return nil, s.err
		}
		if len(s.buffer) > 0 {
			goto restart
		}
	}
}

// summaryTextItem is a thought summary item, decoded loosely so one bad item
// does not hide the others (TS checks each `typeof item.text === 'string'`).
type summaryTextItem struct {
	Type interface{} `json:"type"`
	Text interface{} `json:"text"`
}

// text returns the item's text when it is a text item with a string text.
func (i summaryTextItem) text() (string, bool) {
	if i.Type != "text" {
		return "", false
	}
	t, ok := i.Text.(string)
	return t, ok
}

// hasStringEventType reports whether data is a JSON object whose event_type
// is a string.
func hasStringEventType(data string) bool {
	var probe struct {
		EventType *json.RawMessage `json:"event_type"`
	}
	if jsonexact.Unmarshal([]byte(data), &probe) != nil || probe.EventType == nil {
		return false
	}
	var eventType string
	return json.Unmarshal(*probe.EventType, &eventType) == nil
}

func (s *interactionsStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

// cancelCtx is the context of a best-effort cancel request: the call's
// values (an APIKeyFunc reads them, TS resolves config.headers() in the
// call) without its cancellation, which already fired.
func (s *interactionsStream) cancelCtx() context.Context {
	if s.ctx == nil {
		return context.Background()
	}
	return context.WithoutCancel(s.ctx)
}

func (s *interactionsStream) Close() error {
	s.closed.Store(true)
	// TS cancels the run on Google's side only when the stream ends through
	// an abort (the caller's signal or the consumer's cancel) before the
	// interaction completed: a stream that already failed on its own (retries
	// exhausted, an HTTP error) leaves the run going so it can still be
	// retrieved by id. io.EOF is not a failure: Next records it when it sees
	// Close (closed is set above), and a Close racing that must still cancel.
	s.stateMu.Lock()
	cancel := s.resumable && !s.completed && s.interactionID != "" && (s.err == nil || s.err == io.EOF || s.ctx == nil || s.ctx.Err() != nil)
	reader := s.reader
	s.stateMu.Unlock()
	// The body closes first so a Next blocked on it is released at once, then
	// the best-effort cancel goes out (bounded: see interactionsCancelTimeout).
	var closeErr error
	if reader != nil {
		closeErr = reader.Close()
	}
	if cancel {
		s.cancelOnAbort()
	}
	return closeErr
}

// interactionsCancelTimeout bounds the best-effort cancel request a Close
// sends: a Close must not wait for as long as a stalled endpoint holds the
// request (a variable so tests can shorten it).
var interactionsCancelTimeout = 10 * time.Second

// setErr records the stream error; Close reads it from another goroutine.
func (s *interactionsStream) setErr(err error) {
	s.stateMu.Lock()
	s.err = err
	s.stateMu.Unlock()
}

// setCompleted marks the interaction complete; Close reads it from another
// goroutine.
func (s *interactionsStream) setCompleted() {
	s.stateMu.Lock()
	s.completed = true
	s.stateMu.Unlock()
}

// setReader installs the reader of a (re)opened GET stream. After Close it
// closes the new body instead and reports io.EOF (the stream ended), so a
// reconnect racing Close never leaves a body open.
func (s *interactionsStream) setReader(reader io.ReadCloser) error {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.closed.Load() {
		if reader != nil {
			_ = reader.Close()
		}
		return io.EOF
	}
	s.reader = reader
	return nil
}

func (s *interactionsStream) openGETStream() error {
	// TS new URLSearchParams({stream: 'true'}) then set('last_event_id'):
	// insertion order, not sorted.
	query := internalhttp.NewSearchParams()
	query.Set("stream", "true")
	if s.lastEventID != "" {
		query.Set("last_event_id", s.lastEventID)
	}
	resp, err := s.client.DoStream(s.ctx, internalhttp.Request{
		Method:       http.MethodGet,
		Path:         "/interactions/" + providerutils.EncodeURIComponent(s.interactionID),
		SearchParams: query,
		Headers:      internalhttp.MergeHeaders(s.headers, map[string]string{"Accept": "text/event-stream"}),
	})
	if err != nil {
		// An abort keeps its own error; other failures read like the
		// model's (TS googleFailedResponseHandler / handleFetchError).
		if s.mapError != nil && s.ctx.Err() == nil {
			return s.mapError(err)
		}
		return err
	}
	if err := s.setReader(resp.Body); err != nil {
		return err
	}
	s.parser = streaming.NewSSEParser(resp.Body)
	return nil
}

// Reconnect policy of streamGoogleInteractionEvents (stream-google-interactions.ts):
// at most interactionsStreamMaxRetries consecutive failures, retryDelay*attempt
// between them.
// (a variable so tests can lower it, TS `maxRetries`).
var interactionsStreamMaxRetries = 3

// interactionsStreamRetryDelay is the base delay between reconnect attempts
// (a variable so tests can shorten it).
var interactionsStreamRetryDelay = 500 * time.Millisecond

// cancelOnAbort fires the best-effort POST /interactions/{id}/cancel TS sends
// when the caller aborts before the interaction completed.
func (s *interactionsStream) cancelOnAbort() {
	s.stateMu.Lock()
	sent := s.cancelSent
	s.cancelSent = true
	s.stateMu.Unlock()
	if sent {
		return
	}
	ctx, cancel := context.WithTimeout(s.cancelCtx(), interactionsCancelTimeout)
	defer cancel()
	_ = (&InteractionsLanguageModel{cfg: InteractionsConfig{Client: s.client}}).cancelInteraction(ctx, s.interactionID, s.headers)
}

// sleepBeforeRetry waits retryDelay*attempt, returning ctx.Err() (after the
// cancel call) when the caller aborts meanwhile.
func (s *interactionsStream) sleepBeforeRetry() error {
	timer := time.NewTimer(interactionsStreamRetryDelay * time.Duration(s.attempt))
	defer timer.Stop()
	select {
	case <-s.ctx.Done():
		s.cancelOnAbort()
		return s.ctx.Err()
	case <-timer.C:
		return nil
	}
}

// reconnectAfterEOF handles a connection that ended before the terminal
// event: an attempt that produced no event at all counts as a failure (an
// empty/misbehaving server must not loop forever), otherwise the failure
// counter resets and the stream resumes from last_event_id.
func (s *interactionsStream) reconnectAfterEOF() error {
	if !s.receivedEvent {
		s.attempt++
		if s.attempt >= interactionsStreamMaxRetries {
			return fmt.Errorf("google.interactions: SSE stream closed without producing any events.") //nolint:staticcheck // matches TS SDK exact error text
		}
		if err := s.sleepBeforeRetry(); err != nil {
			return err
		}
	} else {
		s.attempt = 0
	}
	return s.reopenWithRetry()
}

// openWithRetry opens the GET stream, retrying failed connects like TS
// (attempt++, give up at maxRetries, retryDelay*attempt between tries).
func (s *interactionsStream) openWithRetry() error {
	for {
		if s.closed.Load() {
			return io.EOF
		}
		if s.ctx.Err() != nil {
			s.cancelOnAbort()
			return s.ctx.Err()
		}
		err := s.openGETStream()
		if err == nil {
			s.receivedEvent = false
			return nil
		}
		if s.closed.Load() {
			return io.EOF
		}
		if s.ctx.Err() != nil {
			s.cancelOnAbort()
			return err
		}
		s.attempt++
		if s.attempt >= interactionsStreamMaxRetries {
			return err
		}
		if err := s.sleepBeforeRetry(); err != nil {
			return err
		}
	}
}

// reopenWithRetry is openWithRetry for a reconnect: the previous reader is
// closed first.
func (s *interactionsStream) reopenWithRetry() error {
	if s.reader != nil {
		_ = s.reader.Close()
		_ = s.setReader(nil)
	}
	return s.openWithRetry()
}

func (s *interactionsStream) processEvent(event interactionsEvent) {
	switch event.EventType {
	case "interaction.created":
		if event.Interaction != nil {
			// The id the stream reconnects to and cancels stays the one it
			// was opened with (TS streamGoogleInteractionEvents' parameter).
			// TS: `id.length > 0 ? id : undefined` (store: false streams
			// send "").
			s.transformID = event.Interaction.ID
			// TS reads service_tier only from interaction.completed (and
			// the response header), never from interaction.created.
			s.buffer = append(s.buffer, &provider.StreamChunk{
				Type: provider.ChunkTypeResponseMetadata,
				ResponseMetadata: &provider.ResponseMetadata{
					ID:        normalizedInteractionID(event.Interaction.ID),
					Timestamp: parseInteractionsCreated(event.Interaction.Created),
					ModelID:   event.Interaction.Model,
					Headers:   s.responseHeaders,
				},
			})
		}
	case "step.start":
		if event.Index == nil || event.Step == nil {
			return
		}
		idx := *event.Index
		block := event.Step
		id := fmt.Sprintf("%s:%d", firstNonEmpty(s.transformID, "interaction"), idx)
		open := &interactionOpenBlock{kind: block.Type, id: id, blockType: block.Type, toolCallID: firstNonEmpty(block.ID, id), toolName: block.Name, signature: block.Signature, data: block.Data, mimeType: block.MimeType, mimeTypeSet: block.mimeTypeSet, uri: block.URI, callID: firstNonEmpty(block.CallID, id), result: block.Result, isError: block.IsError != nil && *block.IsError}
		switch block.Type {
		case "processing_call":
			open.processingID = firstNonEmpty(block.ID, id)
		case "processing_result":
			open.processingCallID = firstNonEmpty(block.CallID, id)
		}
		s.open[idx] = open
		switch block.Type {
		case "thought":
			s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: id})
			// TS: `item?.type === 'text' && typeof item.text === 'string'`, so
			// an empty summary text is still a (empty) reasoning delta.
			var start struct {
				Step struct {
					Summary []summaryTextItem `json:"summary"`
				} `json:"step"`
			}
			_ = jsonexact.Unmarshal([]byte(s.currentEventData), &start)
			for _, item := range start.Step.Summary {
				if text, ok := item.text(); ok {
					s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: id, Reasoning: text})
				}
			}
		case "model_output":
			// TS: step.start often carries only the type; content[0], when
			// present, promotes the block eagerly (text -> text-start plus
			// its annotation sources, image -> an image block emitted at
			// step.stop). Anything else stays pending until a delta says.
			open.kind = "pending_model_output"
			var inner []interactionsContentBlock
			if len(block.ContentRaw) > 0 {
				_ = json.Unmarshal(block.ContentRaw, &inner)
			}
			if len(inner) > 0 {
				switch initial := inner[0]; initial.Type {
				case "text":
					open.kind = "text"
					s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: id})
					s.emitSources(annotationsToSources(initial.Annotations, s.newID))
				case "image":
					open.kind = "image"
					open.data, open.mimeType, open.mimeTypeSet, open.uri = initial.Data, initial.MimeType, initial.mimeTypeSet, initial.URI
				}
			}
		case "function_call":
			// TS: the tool name defaults to 'unknown' and tool-input-start
			// is always enqueued at step.start.
			s.hasFunction = true
			open.argsString = ""
			open.toolName = block.nameOr("unknown")
			s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: open.toolCallID, ToolName: open.toolName}})
			open.startEmitted = true
		default:
			// Step types outside the TS schema (including top-level
			// text/image/video) are unknown blocks: tracked, never emitted.
			if block.Type != "processing_call" && block.Type != "processing_result" {
				open.kind = "unknown"
			}
			// Built-in tool steps never count as client function calls (TS
			// hasFunctionCall is only set by function_call steps).
			if isBuiltinInteractionsToolCall(block.Type) {
				open.toolName = builtinToolName(*block)
				if args, ok := objectArguments(block.Arguments); ok {
					open.args, open.argsRaw = args, block.Arguments
				}
			} else if isBuiltinInteractionsToolResult(block.Type) {
				open.toolName = builtinResultToolName(*block)
			}
		}
	case "step.delta":
		if event.Index == nil || event.Delta == nil {
			return
		}
		open := s.open[*event.Index]
		if open == nil {
			return
		}
		delta := event.Delta
		textShaped := delta.Type == "text" || delta.Type == "text_annotation" || delta.Type == "text_annotation_delta"
		// A pending model_output block is promoted to text on the first
		// text-shaped delta.
		if open.kind == "pending_model_output" && textShaped {
			open.kind = "text"
			s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: open.id})
		}
		// Image and video deltas carry their whole payload: TS emits the
		// file part inline, whether or not a text block is open at the same
		// index (a model_output step can interleave text and files).
		if delta.Type == "image" && (open.kind == "pending_model_output" || open.kind == "text" || open.kind == "image") {
			s.emitFile(delta.Data, delta.URI, delta.mimeTypeOr("image/png"))
			if open.kind == "image" {
				open.data, open.uri = "", ""
			}
			return
		}
		if delta.Type == "video" && (open.kind == "pending_model_output" || open.kind == "text") {
			s.emitFile(delta.Data, delta.URI, delta.mimeTypeOr("video/mp4"))
			return
		}
		switch {
		case open.kind == "processing_call" || open.kind == "processing_result":
			// TS: either processing delta type updates a processing block,
			// whatever its own kind.
			if delta.Type != "processing_call" && delta.Type != "processing_result" {
				break
			}
			if delta.Signature != nil {
				open.signature = delta.Signature
			}
			if delta.Type == "processing_call" && delta.ID != "" {
				open.processingID = delta.ID
			}
			if delta.Type == "processing_result" && delta.CallID != "" {
				open.processingCallID = delta.CallID
			}
		case open.kind == "text" && delta.Type == "text":
			if delta.Text != "" {
				s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeText, ID: open.id, Text: delta.Text})
			}
		case open.kind == "text" && (delta.Type == "text_annotation" || delta.Type == "text_annotation_delta"):
			s.emitSources(annotationsToSources(delta.Annotations, s.newID))
		case open.kind == "thought":
			if delta.Type == "thought_summary" && len(delta.ContentRaw) > 0 {
				var item summaryTextItem
				if jsonexact.Unmarshal(delta.ContentRaw, &item) == nil {
					if text, ok := item.text(); ok {
						s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: open.id, Reasoning: text})
					}
				}
			}
			if delta.Type == "thought_signature" && delta.Signature != nil {
				open.signature = delta.Signature
			}
		case open.kind == "function_call" && delta.Type == "arguments_delta":
			var fragment string
			if err := json.Unmarshal(delta.Arguments, &fragment); err == nil && fragment != "" {
				open.argsString += fragment
				s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ToolCall: &types.ToolCall{ID: open.toolCallID, ToolName: open.toolName}, Text: fragment})
			}
			if delta.ID != "" {
				open.toolCallID = delta.ID
			}
			if delta.Signature != nil {
				open.signature = delta.Signature
			}
			s.hasFunction = true
		case isBuiltinInteractionsToolCall(open.blockType) && delta.Type == open.blockType:
			if delta.ID != "" {
				open.toolCallID = delta.ID
			}
			if args, ok := objectArguments(delta.Arguments); ok {
				open.args, open.argsRaw = args, delta.Arguments
			}
			if (delta.nameSet || delta.Name != "") && open.blockType == "mcp_server_tool_call" {
				open.toolName = delta.Name
			}
		case isBuiltinInteractionsToolResult(open.blockType) && delta.Type == open.blockType:
			if delta.CallID != "" {
				open.callID = delta.CallID
			}
			// TS `result !== undefined`: a present null replaces the result.
			if delta.resultSet || delta.Result != nil {
				open.result = delta.Result
			}
			if delta.IsError != nil {
				open.isError = *delta.IsError
			}
			if (delta.nameSet || delta.Name != "") && open.blockType == "mcp_server_tool_result" {
				open.toolName = delta.Name
			}
		}
	case "step.stop":
		if event.Index == nil {
			return
		}
		open := s.open[*event.Index]
		if open == nil {
			return
		}
		s.stopBlock(open)
		delete(s.open, *event.Index)
	case "interaction.status_update", "interaction.in_progress", "interaction.requires_action":
		// TS: a status-less event keeps the interaction going, except that
		// requires_action implies its own status.
		switch status, ok := interactionsEventStatus(s.currentEventData, false, event.Status); {
		case ok:
			// TS `event.status != null`: a present "" is a status.
			s.setFinishStatus(status)
		case event.EventType == "interaction.requires_action":
			s.setFinishStatus(InteractionStatusRequiresAction)
		default:
			s.setFinishStatus(InteractionStatusInProgress)
		}
	case "interaction.completed":
		s.setCompleted()
		s.hasCompletionEvent = true
		if event.Interaction != nil {
			if status, ok := interactionsEventStatus(s.currentEventData, true, event.Interaction.Status); ok {
				s.setFinishStatus(status)
			}
			if event.Interaction.Usage != nil {
				s.usage = event.Interaction.Usage
			}
			// TS `service_tier != null`: a present "" wins over the header.
			if event.Interaction.ServiceTier != nil {
				s.serviceTier = event.Interaction.ServiceTier
			}
			if event.Interaction.ID != "" {
				s.transformID = event.Interaction.ID
			}
		}
	case "error":
		s.setFinishStatus(InteractionStatusFailed)
		// TS: createProviderStreamError({message: error?.message ?? 'Unknown
		// interaction error', type: 'error', code: error?.code, data: event}).
		message := "Unknown interaction error"
		var code interface{}
		if event.Error != nil {
			if event.Error.Message != nil {
				message = *event.Error.Message
			}
			// TS `error?.code ?? undefined`: a present "" code is kept.
			if c, ok := interactionsEventErrorCode(s.currentEventData, event.Error.Code); ok {
				code = c
			}
		}
		var data interface{}
		if jsonexact.Unmarshal([]byte(s.currentEventData), &data) != nil {
			data = nil
		}
		s.setCompleted()
		s.buffer = append(s.buffer, &provider.StreamChunk{
			Type:        provider.ChunkTypeError,
			Text:        message,
			AbortReason: message,
			Err:         providererrors.NewStreamProviderError(message, "google.interactions", "error", code, nil, nil, data),
		})
	}
}

func (s *interactionsStream) stopBlock(open *interactionOpenBlock) {
	switch open.kind {
	case "text":
		s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: open.id, ProviderMetadata: providerMetaRaw(nil, s.transformID)})
	case "thought":
		s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: open.id, ProviderMetadata: providerMetaRaw(open.signature, s.transformID)})
	case "image":
		s.emitFile(open.data, open.uri, mediaTypeOr(open.mimeType, open.mimeTypeSet, "image/png"))
	case "processing_call":
		meta := processingMeta(open.signature, s.transformID, open.processingID, open.processingCallID)
		s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeCustom, CustomContent: &types.CustomContent{Kind: "google.processing_call", ProviderMetadata: meta}, ProviderMetadata: meta})
	case "processing_result":
		meta := processingMeta(open.signature, s.transformID, open.processingID, open.processingCallID)
		s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeCustom, CustomContent: &types.CustomContent{Kind: "google.processing_result", ProviderMetadata: meta}, ProviderMetadata: meta})
	case "function_call":
		var args map[string]interface{}
		if open.argsString != "" {
			_ = jsonexact.Unmarshal([]byte(open.argsString), &args)
		}
		if args == nil {
			args = map[string]interface{}{}
		}
		argsJSON := open.argsString
		if argsJSON == "" {
			argsJSON = jsonStringify(args)
		}
		s.buffer = append(s.buffer,
			&provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ToolCall: &types.ToolCall{ID: open.toolCallID}},
			&provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: open.toolCallID, ToolName: open.toolName, Arguments: args, RawArguments: argsJSON, ThoughtSignature: signatureText(open.signature), ProviderMetadata: providerMetaMap(open.signature, s.transformID)}, ProviderMetadata: providerMetaRaw(open.signature, s.transformID)},
		)
	case "pending_model_output":
		// step ended before any delta revealed the content type — no output to emit
	default:
		if isBuiltinInteractionsToolCall(open.blockType) {
			argsJSON := jsonorder.Text(open.argsRaw, open.args)
			s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: open.toolCallID, ToolName: open.toolName, Arguments: defaultMap(open.args), RawArguments: argsJSON, ProviderExecuted: true}})
		} else if isBuiltinInteractionsToolResult(open.blockType) {
			block := interactionsContentBlock{Type: open.blockType, CallID: open.callID, Name: open.toolName, Result: open.result}
			s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: open.callID, ToolName: open.toolName, Result: open.result, ProviderExecuted: true}})
			s.emitSources(builtinToolResultSources(block, s.newID))
		}
	}
}

func (s *interactionsStream) setFinishStatus(status string) {
	s.finishStatus, s.finishStatusSet = status, true
}

func (s *interactionsStream) appendFinish() {
	if s.finished {
		return
	}
	s.finished = true
	finishReason, rawFinishReason := mapInteractionsFinishReason(s.finishStatus, s.hasFunction), s.finishStatus
	if !s.hasCompletionEvent && (!s.finishStatusSet || s.finishStatus == InteractionStatusInProgress) {
		finishReason, rawFinishReason = types.FinishReasonInterrupted, ""
	}
	s.buffer = append(s.buffer, &provider.StreamChunk{
		Type:             provider.ChunkTypeFinish,
		FinishReason:     finishReason,
		RawFinishReason:  rawFinishReason,
		Usage:            usagePtr(convertInteractionsUsage(s.usage)),
		ProviderMetadata: finishMetadata(s.transformID, s.serviceTier, s.usage),
	})
}

func usagePtr(u types.Usage) *types.Usage {
	return &u
}

func finishMetadata(interactionID string, serviceTier *string, usage *interactionsUsage) json.RawMessage {
	google := pruneMap(map[string]interface{}{
		"interactionId":          emptyToNil(interactionID),
		"outputTokensByModality": outputTokensByModalityMap(usage),
	})
	if google == nil {
		google = map[string]interface{}{}
	}
	if serviceTier != nil {
		google["serviceTier"] = *serviceTier
	}
	raw, _ := jsonstr.StdMarshal(map[string]interface{}{"google": google})
	return raw
}

func defaultMap(v map[string]interface{}) map[string]interface{} {
	if v == nil {
		return map[string]interface{}{}
	}
	return v
}

type sliceTextStream struct {
	chunks []*provider.StreamChunk
	err    error
	// failed reports err as the stream's first result (TS start() threw).
	failed bool

	// requestBody is the raw request body this stream was opened with,
	// exposed via RequestBody() (provider.StreamRequestBody, hand-off:
	// "stream request body field").
	requestBody interface{}

	// closed is set by Close, which may run on another goroutine while Next
	// is consuming the stream; chunks and err are only touched by Next.
	closed atomic.Bool
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that was sent to open this stream.
func (s *sliceTextStream) RequestBody() interface{} { return s.requestBody }

func (s *sliceTextStream) Next() (*provider.StreamChunk, error) {
	if s.closed.Load() {
		return nil, io.EOF
	}
	if s.failed {
		return nil, s.err
	}
	if len(s.chunks) == 0 {
		s.err = io.EOF
		return nil, io.EOF
	}
	chunk := s.chunks[0]
	s.chunks = s.chunks[1:]
	return chunk, nil
}

func (s *sliceTextStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

func (s *sliceTextStream) Close() error {
	s.closed.Store(true)
	return nil
}

// objectArguments reports whether raw is a JSON object (TS: arguments != null
// && typeof arguments === 'object') and decodes it.
func objectArguments(raw json.RawMessage) (map[string]interface{}, bool) {
	var args map[string]interface{}
	if len(raw) == 0 || jsonexact.Unmarshal(raw, &args) != nil || args == nil {
		return nil, false
	}
	return args, true
}

// emitSources queues source parts, skipping any already surfaced on this
// stream (TS sourceKey: url, else filename ?? title of a document).
func (s *interactionsStream) emitSources(parts []types.ContentPart) {
	for _, part := range parts {
		source, ok := part.(types.SourceContent)
		if !ok {
			continue
		}
		key := "url:" + source.URL
		if source.SourceType != "url" {
			key = "doc:" + firstNonEmpty(source.Filename, source.Title)
		}
		if s.emittedSources[key] {
			continue
		}
		if s.emittedSources == nil {
			s.emittedSources = map[string]bool{}
		}
		s.emittedSources[key] = true
		s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeSource, SourceContent: &source})
	}
}

// emitFile queues a generated file from inline data or a URI (TS: data wins
// over uri, neither emits nothing).
func (s *interactionsStream) emitFile(data, uri, mediaType string) {
	meta := providerMetaRaw(nil, s.transformID)
	switch {
	case data != "":
		decoded, _ := fileutil.ConvertBase64ToBytes(data)
		s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeFile, GeneratedFileContent: &types.GeneratedFileContent{MediaType: mediaType, Data: decoded, ProviderMetadata: meta}, ProviderMetadata: meta})
	case uri != "":
		// TS new URL(uri): the WHATWG serialization; a URI that does not
		// parse throws in the transform, which errors the stream and drops
		// the parts queued by the same event.
		href, err := urlnorm.Href(uri)
		if err != nil {
			s.buffer = nil
			s.setErr(err)
			return
		}
		uri = href
		fileData := types.FileData{Type: types.FileDataTypeURL, URL: uri, MediaType: mediaType}
		s.buffer = append(s.buffer, &provider.StreamChunk{Type: provider.ChunkTypeFile, GeneratedFileContent: &types.GeneratedFileContent{MediaType: mediaType, FileData: fileData, URL: uri, ProviderMetadata: meta}, ProviderMetadata: meta})
	}
}

// interactionsEventStatus is TS `event.status` (nested: the event's
// `interaction.status`) != null: a present string, "" included. fallback is
// the decoded value, used when the raw event is not available.
func interactionsEventStatus(data string, nested bool, fallback string) (string, bool) {
	var probe struct {
		Status      *string `json:"status"`
		Interaction *struct {
			Status *string `json:"status"`
		} `json:"interaction"`
	}
	if data == "" || jsonexact.Unmarshal([]byte(data), &probe) != nil {
		return fallback, fallback != ""
	}
	if nested {
		if probe.Interaction != nil && probe.Interaction.Status != nil {
			return *probe.Interaction.Status, true
		}
		return "", false
	}
	if probe.Status != nil {
		return *probe.Status, true
	}
	return "", false
}

// interactionsEventErrorCode is TS `event.error?.code ?? undefined` for an
// error event: a present string code, "" included.
func interactionsEventErrorCode(data string, fallback string) (string, bool) {
	var probe struct {
		Error *struct {
			Code *string `json:"code"`
		} `json:"error"`
	}
	if data == "" || jsonexact.Unmarshal([]byte(data), &probe) != nil {
		return fallback, fallback != ""
	}
	if probe.Error != nil && probe.Error.Code != nil {
		return *probe.Error.Code, true
	}
	return "", false
}
