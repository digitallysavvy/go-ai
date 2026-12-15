package workflow

import (
	"bytes"
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"io"
	"log"
	"net/http"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// WorkflowChatTransport is the Go port of TS's
// `packages/workflow/src/workflow-chat-transport.ts`: a client-side
// ai.ChatTransport that POSTs a chat's message history to a workflow chat
// endpoint, reads the response as a stream of ai.UIMessageChunk, and
// automatically reconnects (a GET to "<api>/<runId>/stream?startIndex=N")
// when the initial response ends without a "finish" chunk — e.g. a network
// drop or a platform function timeout mid-stream.
//
// It also repairs UI message stream part framing (normalizeUIMessageStreamParts,
// 4a9f4d5) and, on a negative-startIndex resume, drops orphaned deltas/ends
// whose "*-start" fell outside the resumed window (148babc), matching the TS
// transport's defenses against a durable, possibly-replayed shared stream.
type WorkflowChatTransport struct {
	api                             string
	httpClient                      *http.Client
	onChatSendMessage               func(*http.Response, ai.ChatTransportSendMessagesRequest) error
	onChatEnd                       func(WorkflowChatTransportEndEvent) error
	maxConsecutiveErrors            int
	initialStartIndex               int
	prepareSendMessagesRequest      func(ai.ChatTransportSendMessagesRequest) (PreparedChatRequest, error)
	prepareReconnectToStreamRequest func(WorkflowChatTransportReconnectContext) (PreparedChatRequest, error)
}

// WorkflowChatTransport implements ai.ChatTransport, matching TS's
// `class WorkflowChatTransport<UI_MESSAGE> implements ChatTransport<UI_MESSAGE>`.
var _ ai.ChatTransport = (*WorkflowChatTransport)(nil)

// WorkflowChatTransportOptions configures a WorkflowChatTransport.
type WorkflowChatTransportOptions struct {
	// API is the chat endpoint. Defaults to "/api/chat".
	API string
	// HTTPClient is used for both the initial POST and any reconnect GETs.
	// Defaults to http.DefaultClient.
	HTTPClient *http.Client
	// OnChatSendMessage is invoked after the initial POST completes, useful
	// for inspecting response headers or tracking chat history.
	OnChatSendMessage func(resp *http.Response, req ai.ChatTransportSendMessagesRequest) error
	// OnChatEnd is invoked once, after a "finish" chunk is observed.
	OnChatEnd func(WorkflowChatTransportEndEvent) error
	// MaxConsecutiveErrors bounds reconnect attempts. Streams that end without
	// receiving any UI message chunks count as errors. Defaults to 3.
	MaxConsecutiveErrors int
	// MaxConsecutiveErrorsSet makes MaxConsecutiveErrors be used as given,
	// including 0 (and negative values), matching TS `maxConsecutiveErrors ?? 3`
	// where an explicit 0 fails on the first reconnect error. When false (the
	// default) a value <= 0 means "unset" and becomes 3, as in earlier releases.
	MaxConsecutiveErrorsSet bool
	// InitialStartIndex is the default startIndex used by ReconnectToStream
	// when it is called directly (not as part of a SendMessages recovery).
	// Negative values are tail-relative (e.g. -10 reads the last 10 chunks),
	// useful for resuming a chat UI after a page refresh without replaying
	// the whole conversation. Defaults to 0 (replay from the beginning).
	InitialStartIndex int
	// PrepareSendMessagesRequest customizes the API endpoint, body, and
	// headers used for the initial POST.
	PrepareSendMessagesRequest func(ai.ChatTransportSendMessagesRequest) (PreparedChatRequest, error)
	// PrepareReconnectToStreamRequest customizes the API endpoint and headers
	// used for reconnect GETs.
	PrepareReconnectToStreamRequest func(WorkflowChatTransportReconnectContext) (PreparedChatRequest, error)
}

// WorkflowChatTransportEndEvent is passed to WorkflowChatTransportOptions.OnChatEnd,
// mirroring TS's `onChatEnd?: ({chatId, chunkIndex}) => void`.
type WorkflowChatTransportEndEvent struct {
	ChatID     string
	ChunkIndex int
}

// WorkflowChatTransportReconnectContext is passed to
// PrepareReconnectToStreamRequest. API is the default reconnect URL before
// preparation ("<api>/<runId-or-chatId>/stream").
type WorkflowChatTransportReconnectContext struct {
	ChatID string
	API    string
}

// NewWorkflowChatTransport creates a client-side WorkflowChatTransport.
func NewWorkflowChatTransport(opts WorkflowChatTransportOptions) *WorkflowChatTransport {
	api := opts.API
	if api == "" {
		api = "/api/chat"
	}
	client := opts.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	maxErrs := opts.MaxConsecutiveErrors
	if maxErrs <= 0 && !opts.MaxConsecutiveErrorsSet {
		maxErrs = 3
	}
	return &WorkflowChatTransport{
		api:                             api,
		httpClient:                      client,
		onChatSendMessage:               opts.OnChatSendMessage,
		onChatEnd:                       opts.OnChatEnd,
		maxConsecutiveErrors:            maxErrs,
		initialStartIndex:               opts.InitialStartIndex,
		prepareSendMessagesRequest:      opts.PrepareSendMessagesRequest,
		prepareReconnectToStreamRequest: opts.PrepareReconnectToStreamRequest,
	}
}

// SendMessages implements ai.ChatTransport.SendMessages: it POSTs the message
// history to the configured endpoint and streams the response as UI message
// chunks, transparently reconnecting if the response ends without "finish".
func (t *WorkflowChatTransport) SendMessages(ctx context.Context, req ai.ChatTransportSendMessagesRequest) (<-chan ai.UIMessageChunk, <-chan error) {
	out := make(chan ai.UIMessageChunk)
	errs := make(chan error, 1)
	// A panic of a caller callback (OnChatSendMessage, OnChatEnd, the Prepare*
	// hooks), which runs on the transport's own goroutine, and a runtime.Goexit
	// in one (the stream must not close as if it had finished) become the
	// stream's error, recorded by done before the channels close.
	guard.Go("workflow chat transport", func() {
		t.sendMessages(ctx, req, out, errs)
	}, func(f *guard.Fault) { finishTransportStream(f, out, errs) })
	return out, errs
}

// finishTransportStream is the done of the transport goroutines: the fault, if
// any, is the stream's error (unless one is already there); then the channels
// close.
func finishTransportStream(f *guard.Fault, out chan<- ai.UIMessageChunk, errs chan error) {
	if f != nil {
		select {
		case errs <- f:
		default:
		}
	}
	close(errs)
	close(out)
}

// ReconnectToStream implements ai.ChatTransport.ReconnectToStream: it resumes
// an in-progress or previously-interrupted stream for req.ChatID, treating
// ChatID as the workflow run id (the same simplification TS's transport
// makes when reconnectToStream is called directly rather than via
// SendMessages's own recovery path).
func (t *WorkflowChatTransport) ReconnectToStream(ctx context.Context, req ai.ChatTransportReconnectToStreamRequest) (<-chan ai.UIMessageChunk, <-chan error) {
	out := make(chan ai.UIMessageChunk)
	errs := make(chan error, 1)
	guard.Go("workflow chat transport", func() {
		normalizer := newUIStreamNormalizer()
		t.reconnectLoop(ctx, req.ChatID, req.ChatID, 0, req.StartIndex, normalizer, out, errs)
	}, func(f *guard.Fault) { finishTransportStream(f, out, errs) })
	return out, errs
}

func (t *WorkflowChatTransport) sendMessages(ctx context.Context, req ai.ChatTransportSendMessagesRequest, out chan<- ai.UIMessageChunk, errs chan<- error) {
	// TS default POST body is `{ messages, ...options.body }`: chatId,
	// messageId and trigger reach the server only through
	// prepareSendMessagesRequest.
	body := map[string]interface{}{}
	for k, v := range req.Body {
		body[k] = v
	}
	if _, ok := req.Body["messages"]; !ok {
		body["messages"] = req.Messages
	}
	api := t.api
	headers := map[string]string{}
	if t.prepareSendMessagesRequest != nil {
		prepared, err := t.prepareSendMessagesRequest(req)
		if err != nil {
			errs <- err
			return
		}
		if prepared.API != "" {
			api = prepared.API
		}
		if prepared.Body != nil {
			body = prepared.Body
		}
		for k, v := range prepared.Headers {
			headers[k] = v
		}
	}
	raw, err := jsonstr.Marshal(body) // JSON.stringify: NaN/Infinity as null, no HTML escaping
	if err != nil {
		errs <- err
		return
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, api, bytes.NewReader(raw))
	if err != nil {
		errs <- err
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := internalhttp.WithFetchRedirects(t.httpClient).Do(httpReq)
	if err != nil {
		errs <- err
		return
	}
	if !fetchResponseOKWithBody(resp) {
		errs <- failedFetchChatError(resp, api)
		return
	}

	workflowRunID := providerutils.FetchHeaderText(resp.Header, "x-workflow-run-id") // TS response.headers.get
	if workflowRunID == "" {
		// TS throws at once; draining an open run stream would wait for it
		// to end.
		_ = resp.Body.Close()
		errs <- fmt.Errorf(`Workflow run ID not found in "x-workflow-run-id" response header`) //nolint:staticcheck // matches TS SDK error text
		return
	}

	if t.onChatSendMessage != nil {
		if err := t.onChatSendMessage(resp, req); err != nil {
			_ = resp.Body.Close()
			errs <- err
			return
		}
	}

	normalizer := newUIStreamNormalizer()
	chunkIndex, gotFinish, _ := t.pumpChunkStream(ctx, resp.Body, normalizer, nil, out)
	_ = resp.Body.Close()

	if gotFinish {
		t.finishChat(req.ChatID, chunkIndex, errs)
		return
	}
	// The initial POST stream ended without a finish chunk (dropped
	// connection or platform function timeout) — reconnect to resume.
	t.reconnectLoop(ctx, req.ChatID, workflowRunID, chunkIndex, nil, normalizer, out, errs)
}

// reconnectLoop mirrors TS's reconnectToStreamIterator: it GETs the run's
// stream, resuming from the running chunkIndex (or an explicit startIndex on
// the first request), retrying up to maxConsecutiveErrors times on read
// failures, until a "finish" chunk is observed.
func (t *WorkflowChatTransport) reconnectLoop(ctx context.Context, chatID, runID string, initialChunkIndex int, startIndexOverride *int, normalizer *uiStreamNormalizer, out chan<- ai.UIMessageChunk, errs chan<- error) {
	chunkIndex := initialChunkIndex
	// TS: `options.startIndex ?? this.initialStartIndex`, applied to the first
	// request whenever the loop starts at chunk 0 (also after a POST stream
	// that delivered no chunks) and the value is not 0.
	explicitStartIndex := t.initialStartIndex
	if startIndexOverride != nil {
		explicitStartIndex = *startIndexOverride
	}
	useExplicitStartIndex := initialChunkIndex == 0 && explicitStartIndex != 0

	// TS: `${this.api}/${encodeURIComponent(workflowRunId ?? chatId)}/stream`.
	base := fmt.Sprintf("%s/%s/stream", t.api, encodeURIComponent(runID))
	reconnectCtx := WorkflowChatTransportReconnectContext{ChatID: chatID, API: base}
	headers := map[string]string{}
	usedDefaultBase := true
	if t.prepareReconnectToStreamRequest != nil {
		prepared, err := t.prepareReconnectToStreamRequest(reconnectCtx)
		if err != nil {
			errs <- err
			return
		}
		if prepared.API != "" {
			base = prepared.API
			usedDefaultBase = false
		}
		for k, v := range prepared.Headers {
			headers[k] = v
		}
	}
	if usedDefaultBase && (runID == "." || runID == "..") {
		// url.PathEscape leaves dot segments unchanged, and URL parsers
		// normalize them even when their dots are percent-encoded, so a
		// literal "." or ".." run ID could change which route the request
		// hits. Mirrors TS http-chat-transport.ts's reconnectToStream guard
		// (TS #21649).
		errs <- &providererrors.InvalidArgumentError{
			Field:   "chatId",
			Message: `Chat IDs must not be "." or ".." when using the default reconnect URL.`,
		}
		return
	}

	var orphans *orphanFilter
	if useExplicitStartIndex && explicitStartIndex < 0 {
		orphans = newOrphanFilter()
	}

	gotFinish := false
	consecutiveErrors := 0
	replayFromStart := false

	for !gotFinish {
		startIndex := chunkIndex
		switch {
		case useExplicitStartIndex:
			startIndex = explicitStartIndex
		case replayFromStart:
			startIndex = 0
		}

		reqURL := base + "?startIndex=" + strconv.Itoa(startIndex)
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
		if err != nil {
			errs <- err
			return
		}
		for k, v := range headers {
			httpReq.Header.Set(k, v)
		}
		resp, err := internalhttp.WithFetchRedirects(t.httpClient).Do(httpReq)
		if err != nil {
			errs <- err
			return
		}
		if !fetchResponseOKWithBody(resp) {
			errs <- failedFetchChatError(resp, reqURL)
			return
		}

		if useExplicitStartIndex && explicitStartIndex > 0 {
			chunkIndex = explicitStartIndex
		} else if useExplicitStartIndex && explicitStartIndex < 0 {
			if tailIndex, ok := parseIntPrefix(providerutils.FetchHeaderText(resp.Header, "x-workflow-stream-tail-index")); ok {
				// Resolve: e.g. tailIndex=499, startIndex=-20 -> 500 + (-20) = 480.
				chunkIndex = tailIndex + 1 + explicitStartIndex
				if chunkIndex < 0 {
					chunkIndex = 0
				}
			} else {
				// Header missing or unparseable: replay from the beginning so
				// retries do not resume from a wrong position.
				log.Printf("[WorkflowChatTransport] Negative initialStartIndex is configured (%d) but the reconnection endpoint did not return a valid \"x-workflow-stream-tail-index\" header. Retries will replay the stream from the beginning. See: https://workflow.dev/docs/ai/resumable-streams#resuming-from-the-end-of-the-stream", explicitStartIndex)
				replayFromStart = true
			}
		}
		useExplicitStartIndex = false

		read, finished, streamErr := t.pumpChunkStream(ctx, resp.Body, normalizer, orphans, out)
		_ = resp.Body.Close()
		chunkIndex += read
		if finished && streamErr == nil {
			break
		}
		if streamErr == nil && read > 0 {
			// The stream ended without a finish chunk but made progress
			// (chunks advanced the cursor, including ones the orphan filter
			// dropped): reset the error count and resume from the new cursor.
			consecutiveErrors = 0
			continue
		}
		// A read/parse failure, or a stream that ended without receiving any
		// UI message chunks (an empty SSE response, keep-alives only, or a
		// bare [DONE]), counts as an error so an endpoint that keeps returning
		// the same empty response cannot loop forever (TS #22436).
		// The message mirrors TS getErrorMessage(error), which is
		// error.toString(): "Error: <message>".
		lastErr := "Error: Reconnect stream ended without receiving chunks."
		var parseErr *uiChunkJSONParseError
		var typeErr *uiChunkTypeError
		if errwalk.AsTarget(streamErr, &parseErr) {
			// TS throws chunk.error, an AI_JSONParseError.
			lastErr = parseErr.toString()
		} else if errwalk.AsTarget(streamErr, &typeErr) {
			// TS throws chunk.error, an AI_TypeValidationError.
			lastErr = typeErr.toString()
		} else if streamErr != nil {
			lastErr = "Error: " + streamErr.Error()
		}
		// A stream that fails after its finish chunk still counts (TS's catch
		// runs whether or not gotFinish was set), and the loop then ends.
		consecutiveErrors++
		if consecutiveErrors >= t.maxConsecutiveErrors {
			errs <- fmt.Errorf("Failed to reconnect after %d consecutive errors. Last error: %s", t.maxConsecutiveErrors, lastErr) //nolint:staticcheck // matches TS SDK error text
			return
		}
		if finished {
			break
		}
	}

	t.finishChat(chatID, chunkIndex, errs)
}

// fetchResponseOKWithBody is TS `response.ok && response.body`: a 2xx status
// whose response has a body. fetch gives a 204 or 205 response a null body
// (the fetch spec's null body statuses), so TS fails it with "Failed to fetch
// chat"; net/http hands back an empty body instead.
func fetchResponseOKWithBody(resp *http.Response) bool {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.Body == nil {
		return false
	}
	return resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusResetContent
}

// failedFetchChatError is TS `new Error(\`Failed to fetch chat: ${status}
// ${await response.text()}\`)`: the whole body (within the SDK's 2 GiB
// response limit), UTF-8 decoded as response.text() does (BOM dropped,
// invalid sequences replaced). A failed body read rejects with its own
// error, as response.text() does. The body is closed.
func failedFetchChatError(resp *http.Response, rawURL string) error {
	var payload []byte
	var err error
	// The read of the caller's body is guarded too: a Read that panics must not
	// skip the Close below (the old defer closed the body while it unwound).
	readFault := guard.Call("workflow chat transport", func() {
		payload, err = fileutil.ReadResponseWithSizeLimit(resp, rawURL, fileutil.DefaultMaxDownloadSize)
	})
	// The body belongs to the caller's http.Client: its Close is the caller's
	// code, a guarded call after the read, not a defer that would unwind with the
	// fault of the transport goroutine. A panic of it is that goroutine's fault
	// (the stream's error), as it was when it escaped the deferred call.
	closeFault := guard.Call("workflow chat transport", func() { resp.Body.Close() }) //nolint:errcheck
	if readFault != nil {
		return readFault
	}
	if closeFault != nil {
		return closeFault
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("Failed to fetch chat: %d %s", resp.StatusCode, textdecode.UTF8(payload)) //nolint:staticcheck // matches TS SDK error text
}

// parseIntPrefix is JavaScript parseInt(s, 10): leading JS whitespace, an
// optional sign and the longest run of digits; ok is false when there is none
// (NaN). Header values come through FetchHeaderText (Latin-1, as fetch's
// Headers.get), so a raw 0xA0 byte is U+00A0 whitespace while UTF-8 encoded
// Unicode spaces read as other Latin-1 characters (NaN).
func parseIntPrefix(s string) (int, bool) {
	s = providerutils.JSTrimStart(s)
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0, false
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return 0, false
	}
	return n, true
}

func (t *WorkflowChatTransport) finishChat(chatID string, chunkIndex int, errs chan<- error) {
	if t.onChatEnd == nil {
		return
	}
	if err := t.onChatEnd(WorkflowChatTransportEndEvent{ChatID: chatID, ChunkIndex: chunkIndex}); err != nil {
		errs <- err
	}
}

// pumpChunkStream reads one SSE response body as a stream of UI message
// chunks, applying framing repair (and the orphan filter, when non-nil)
// before sending each chunk downstream. It returns the number of raw chunks
// read from the wire and whether a "finish" chunk was observed. A read error
// mid-stream (rather than a clean EOF) simply stops the pump — the caller
// treats an incomplete stream the same as a dropped connection and
// reconnects, matching TS's `catch { console.error(...) }` fallthrough.
// streamErr is nil when the body ended at EOF and non-nil when it ended by a
// read error, malformed frame, or cancelled context.
//
// Every send on out also selects on ctx.Done() (R2-4): without it, a
// consumer that stops draining the channel returned by SendMessages /
// ReconnectToStream — without separately cancelling ctx — leaves this
// goroutine permanently blocked on `out <- repaired`, leaking it for the
// life of the process.
func (t *WorkflowChatTransport) pumpChunkStream(ctx context.Context, body io.Reader, normalizer *uiStreamNormalizer, orphans *orphanFilter, out chan<- ai.UIMessageChunk) (read int, gotFinish bool, streamErr error) {
	parser := streaming.NewSSEParser(body)
	for {
		event, err := parser.Next()
		if err != nil {
			if errwalk.Is(err, io.EOF) {
				return read, gotFinish, nil
			}
			return read, gotFinish, err
		}
		// TS parseJsonEventStream skips only an exact "[DONE]"; any other
		// data, an empty one included, is parsed as JSON (JSON.parse
		// whitespace is Go's JSON whitespace).
		// The body is read through TextDecoderStream: invalid UTF-8 becomes
		// U+FFFD per maximal subpart.
		data := event.Data
		if !utf8.ValidString(data) {
			data = prompt.DecodeUTF8Text(append([]byte{' '}, data...))[1:]
		}
		if data == "[DONE]" {
			continue
		}
		// safeParseJSON: secureJsonParse rejects a forbidden prototype key,
		// and a number beyond the double range reads as +-Infinity.
		var value interface{}
		if err := jsonexact.Unmarshal([]byte(data), &value); err != nil {
			// TS's parseJsonEventStream runs safeParseJSON with schema
			// validation and, on failure, `throw chunk.error` — caught by the
			// enclosing try/catch, which logs and falls through exactly as if
			// the stream had ended early (workflow-chat-transport.ts:340-353).
			// A malformed frame is therefore fatal for this attempt, not
			// silently skipped: stop the pump so the caller's reconnect path
			// runs, matching TS instead of dropping one frame and continuing
			// on the same (possibly desynced) connection.
			var parseErr *jsonexact.JSONParseError
			if errwalk.AsTarget(err, &parseErr) {
				err = parseErr.Cause
			}
			return read, gotFinish, &uiChunkJSONParseError{text: data, cause: err}
		}
		obj, isObject := value.(map[string]interface{})
		if !isObject {
			// uiMessageChunkSchema accepts only objects (null included in
			// the failure): TS throws its TypeValidationError the same way.
			return read, gotFinish, &uiChunkTypeError{text: data, value: value}
		}
		chunk := ai.UIMessageChunk(obj)
		read++
		// The orphan filter runs on the raw chunk, before framing repair —
		// matching TS, where reconnectToStreamIterator's orphan filter
		// operates inside the raw parseJsonEventStream loop and
		// normalizeUIMessageStreamParts wraps that already-filtered
		// iterator. Filtering after repair would let a synthesized "*-start"
		// mask the very orphan it was meant to catch.
		if orphans == nil || !orphans.shouldDrop(chunk) {
			for _, repaired := range normalizer.normalize(chunk) {
				select {
				case out <- repaired:
				case <-ctx.Done():
					return read, gotFinish, ctx.Err()
				}
			}
		}
		if stringField(chunk, "type") == "finish" {
			gotFinish = true
		}
	}
}

func stringField(chunk ai.UIMessageChunk, key string) string {
	if chunk == nil {
		return ""
	}
	s, _ := chunk[key].(string)
	return s
}

// ---------------------------------------------------------------------------
// UI message stream framing repair (WORKFLOW-TRANSPORT, 4a9f4d5)
// ---------------------------------------------------------------------------

// partFrameState tracks, for one part family (text or reasoning), which part
// ids are open or have ended since the latest step boundary. Mirrors TS's
// PartFrameState (normalize-ui-message-stream.ts).
type partFrameState struct {
	open  map[string]bool
	ended map[string]bool
}

func newPartFrameState() *partFrameState {
	return &partFrameState{open: map[string]bool{}, ended: map[string]bool{}}
}

// uiStreamNormalizer repairs the framing of a UI message chunk stream so it
// is always well-formed for the AI SDK's UI message stream reducer, mirroring
// TS's normalizeUIMessageStreamParts. It keeps open parts active across
// finish-step, synthesizes a missing "*-start" for an orphaned delta/end, and
// drops a re-delivered start/delta/end for a part already open or ended
// since the latest step boundary (reconnect/replay overlap). Tool parts are
// deliberately left untouched, matching the TS scope note: tool-call ids are
// unique and the consumer does not reset its tool-call map on finish-step, so
// the step-boundary id-reuse orphaning that makes text/reasoning fragile does
// not apply to them.
type uiStreamNormalizer struct {
	text      *partFrameState
	reasoning *partFrameState
}

func newUIStreamNormalizer() *uiStreamNormalizer {
	return &uiStreamNormalizer{text: newPartFrameState(), reasoning: newPartFrameState()}
}

// normalize returns the chunks the consumer should see for one incoming
// chunk: usually the chunk itself, sometimes a synthesized start followed by
// the chunk, and sometimes nothing (a dropped duplicate).
func (n *uiStreamNormalizer) normalize(chunk ai.UIMessageChunk) []ai.UIMessageChunk {
	switch stringField(chunk, "type") {
	case "reset-step":
		// A retried model-call step starts a new frame. Forget parts from
		// the invalidated attempt so reused ids are framed normally.
		n.text = newPartFrameState()
		n.reasoning = newPartFrameState()
		return []ai.UIMessageChunk{chunk}
	case "finish-step":
		// Open parts are closed only by explicit end chunks — a finish-step
		// can come from another interleaved execution while a part is still
		// open. Ended ids may be reused by the next step.
		n.text.ended = map[string]bool{}
		n.reasoning.ended = map[string]bool{}
		return []ai.UIMessageChunk{chunk}
	case "text-start":
		return repairPart("start", stringField(chunk, "id"), chunk, n.text, "text-start")
	case "text-delta":
		return repairPart("delta", stringField(chunk, "id"), chunk, n.text, "text-start")
	case "text-end":
		return repairPart("end", stringField(chunk, "id"), chunk, n.text, "text-start")
	case "reasoning-start":
		return repairPart("start", stringField(chunk, "id"), chunk, n.reasoning, "reasoning-start")
	case "reasoning-delta":
		return repairPart("delta", stringField(chunk, "id"), chunk, n.reasoning, "reasoning-start")
	case "reasoning-end":
		return repairPart("end", stringField(chunk, "id"), chunk, n.reasoning, "reasoning-start")
	default:
		return []ai.UIMessageChunk{chunk}
	}
}

func repairPart(kind, id string, chunk ai.UIMessageChunk, state *partFrameState, startType string) []ai.UIMessageChunk {
	if kind == "start" {
		// Drop a duplicate/replayed start for a part that is still open or
		// has already ended since the latest step boundary.
		if state.open[id] || state.ended[id] {
			return nil
		}
		state.open[id] = true
		return []ai.UIMessageChunk{chunk}
	}
	// delta / end: drop a re-delivered chunk for an already-ended part.
	if state.ended[id] {
		return nil
	}
	var out []ai.UIMessageChunk
	// Synthesize the missing start for an orphaned delta/end.
	if !state.open[id] {
		state.open[id] = true
		out = append(out, ai.UIMessageChunk{"type": startType, "id": id})
	}
	if kind == "end" {
		delete(state.open, id)
		state.ended[id] = true
	}
	out = append(out, chunk)
	return out
}

// ---------------------------------------------------------------------------
// Orphan chunk dropping on a mid-part resume (WORKFLOW-TRANSPORT, 148babc)
// ---------------------------------------------------------------------------

// orphanFilter tracks `*-start` chunks the client has accepted so a resume
// with a negative startIndex can drop deltas/ends and tool output/approval
// chunks that refer to a part whose start chunk was emitted before the
// resume cursor, mirroring TS's createOrphanFilter. It is a best-effort
// safety net — it preserves only the parts the resumed window includes a
// "*-start" for.
type orphanFilter struct {
	seenStartedIDs         map[string]bool
	seenStartedToolCallIDs map[string]bool
	warnedOnce             bool
}

func newOrphanFilter() *orphanFilter {
	return &orphanFilter{seenStartedIDs: map[string]bool{}, seenStartedToolCallIDs: map[string]bool{}}
}

func (f *orphanFilter) shouldDrop(chunk ai.UIMessageChunk) bool {
	switch stringField(chunk, "type") {
	case "reset-step":
		f.seenStartedIDs = map[string]bool{}
		f.seenStartedToolCallIDs = map[string]bool{}
		return false
	case "text-start", "reasoning-start":
		f.seenStartedIDs[stringField(chunk, "id")] = true
		return false
	case "tool-input-start", "tool-input-available", "tool-input-error":
		// tool-input-available/tool-input-error are self-contained: the UI
		// stream reducer creates the tool part from them directly (a
		// non-streamed tool call is emitted as a bare tool-input-available),
		// so they must never be dropped. They also carry the full input, so
		// they recover a tool call whose tool-input-start fell outside the
		// resumed window.
		f.seenStartedToolCallIDs[stringField(chunk, "toolCallId")] = true
		return false
	case "text-delta", "text-end", "reasoning-delta", "reasoning-end":
		id := stringField(chunk, "id")
		if f.seenStartedIDs[id] {
			return false
		}
		f.warn(stringField(chunk, "type"), id)
		return true
	case "tool-input-delta", "tool-approval-request", "tool-output-available", "tool-output-error", "tool-output-denied":
		id := stringField(chunk, "toolCallId")
		if f.seenStartedToolCallIDs[id] {
			return false
		}
		f.warn(stringField(chunk, "type"), id)
		return true
	default:
		return false
	}
}

func (f *orphanFilter) warn(orphanKind, orphanRef string) {
	if f.warnedOnce {
		return
	}
	f.warnedOnce = true
	log.Printf("[WorkflowChatTransport] Dropping orphan UI chunk (%s for id \"%s\") on resume — "+
		"the resume position landed mid-part. The dropped chunk(s) reference a part whose "+
		"start chunk wasn't in the resumed window. To preserve the full message, configure "+
		"your stream endpoint to rewind to a step boundary before returning the readable. "+
		"See: https://workflow.dev/docs/ai/resumable-streams#mid-part-resumes",
		orphanKind, orphanRef)
}

// encodeURIComponent mirrors JavaScript's encodeURIComponent, which
// url.PathEscape does not (it leaves ':', '@', '&', '=', '+', '$' and ','
// unescaped): everything except A-Z a-z 0-9 and -_.!~*'() is percent-encoded.
func encodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			strings.IndexByte("-_.!~*'()", c) >= 0:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

// uiChunkJSONParseError is the AI_JSONParseError TS parseJsonEventStream
// returns for a frame whose data is not JSON.
type uiChunkJSONParseError struct {
	text  string
	cause error
}

func (e *uiChunkJSONParseError) Error() string {
	return "invalid UI message chunk: " + e.cause.Error()
}

func (e *uiChunkJSONParseError) Unwrap() error { return e.cause }

// toString is TS getErrorMessage(error) for the AI_JSONParseError:
// "AI_JSONParseError: JSON parsing failed: Text: <text>.\nError message:
// SyntaxError: <parser message>". The parser message is Go's, not V8's
// (known difference, S3).
func (e *uiChunkJSONParseError) toString() string {
	return "AI_JSONParseError: JSON parsing failed: Text: " + e.text + ".\nError message: SyntaxError: " + e.cause.Error()
}

// uiChunkTypeError is the AI_TypeValidationError TS parseJsonEventStream
// returns for a frame whose JSON value is not an object (null, a number, a
// string, an array): uiMessageChunkSchema is a union of objects.
type uiChunkTypeError struct {
	text  string
	value interface{}
}

func (e *uiChunkTypeError) Error() string {
	return "invalid UI message chunk: " + e.message()
}

func (e *uiChunkTypeError) message() string {
	return "Invalid input: expected object, received " + zodlite.JSType(e.value, true)
}

// toString is TS getErrorMessage(error) for the AI_TypeValidationError:
// "AI_TypeValidationError: Type validation failed: Value: <JSON>.\nError
// message: <issues>". The issue text is Go's, not zod's issue list (known
// difference, S3).
func (e *uiChunkTypeError) toString() string {
	return "AI_TypeValidationError: Type validation failed: Value: " + zodlite.CompactJSON(e.text) + ".\nError message: " + e.message()
}
