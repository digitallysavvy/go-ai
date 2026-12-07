package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"

	"strconv"
	"sync"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	"github.com/google/uuid"
)

type runEvent struct {
	Event string
	Data  string
}

type runState struct {
	mu       sync.Mutex
	events   []runEvent
	done     bool
	doneAt   time.Time
	watchers map[chan runEvent]struct{}

	// droppedEvents counts live events a watcher's buffer couldn't accept
	// (see appendEvent). TS has no equivalent server-side multiplexer to
	// match (see the type doc above), so there is no upstream drop/
	// backpressure/buffer-unbounded behavior to mirror here; this keeps
	// appendEvent's existing non-blocking fan-out (a slow watcher must never
	// stall every other watcher, or the run itself) while making a drop
	// observable instead of silent (R2-6).
	droppedEvents int
	warnedDrop    bool
}

// WorkflowRunMultiplexer serves run-scoped SSE and resume handlers, plus a
// client-side helper pair (SendMessages/ReconnectToStream) that returns raw
// []*streaming.SSEEvent rather than a <-chan pkg/ai.UIMessageChunk.
//
// This is a Go-only, earlier-stage design that predates WORKFLOW-TRANSPORT's
// port of TS's `packages/workflow/src/workflow-chat-transport.ts` (a
// client-side type that `implements ChatTransport<UIMessage>`,
// packages/ai/src/ui/chat-transport.ts). TS has no equivalent of this
// server-side multiplexer, so it is kept under this distinct name rather than
// satisfying pkg/ai.ChatTransport itself. The canonical, TS-parity
// ChatTransport implementation is the separate WorkflowChatTransport type in
// workflow_chat_transport_client.go — use that one for `runAgentTUI`/`useChat`
// style integrations. See pkg/ai/chat_transport.go for the one canonical
// interface.
type WorkflowRunMultiplexer struct {
	Runs sync.Map // map[string]*runState

	// RetainFinishedRuns is how many finished runs stay readable through
	// Resume (the oldest are dropped first); 0 means DefaultRetainFinishedRuns,
	// a negative number keeps none. RetainFinishedFor is how long a finished
	// run stays readable; 0 means DefaultRetainFinishedFor. A run that has not
	// finished is never dropped.
	RetainFinishedRuns int
	RetainFinishedFor  time.Duration
	finMu              sync.Mutex
	finished           []string // run ids in finish order

	API                             string
	HTTPClient                      *http.Client
	MaxConsecutiveErrors            int
	InitialStartIndex               int
	OnChatSendMessage               func(*http.Response, SendMessagesOptions) error
	OnChatEnd                       func(ChatEndEvent) error
	PrepareSendMessagesRequest      func(SendMessagesOptions) (PreparedChatRequest, error)
	PrepareReconnectToStreamRequest func(ReconnectToStreamOptions) (PreparedChatRequest, error)
}

// WorkflowRunMultiplexerOptions configures both server and client transport use.
type WorkflowRunMultiplexerOptions struct {
	API                  string
	HTTPClient           *http.Client
	MaxConsecutiveErrors int
	// RetainFinishedRuns is how many finished runs stay readable through Resume
	// (the oldest are dropped first); 0 means DefaultRetainFinishedRuns (256), a
	// negative number keeps none. A run that has not finished is never dropped.
	RetainFinishedRuns int
	// RetainFinishedFor is how long a finished run stays readable through
	// Resume; 0 means DefaultRetainFinishedFor (10 minutes).
	RetainFinishedFor               time.Duration
	InitialStartIndex               int
	OnChatSendMessage               func(*http.Response, SendMessagesOptions) error
	OnChatEnd                       func(ChatEndEvent) error
	PrepareSendMessagesRequest      func(SendMessagesOptions) (PreparedChatRequest, error)
	PrepareReconnectToStreamRequest func(ReconnectToStreamOptions) (PreparedChatRequest, error)
}

// SendMessagesOptions mirrors the TypeScript transport sendMessages call shape.
type SendMessagesOptions struct {
	ChatID    string
	MessageID string
	Trigger   string
	Messages  interface{}
	Body      map[string]interface{}
	Headers   map[string]string
}

// ReconnectToStreamOptions configures reconnect/resume requests.
type ReconnectToStreamOptions struct {
	RunID      string
	ChatID     string
	StartIndex int
	Headers    map[string]string
}

// ChatEndEvent is emitted after a client-side SSE stream finishes.
type ChatEndEvent struct {
	ChatID     string
	ChunkIndex int
	RunID      string
	Events     []*streaming.SSEEvent
}

// PreparedChatRequest customizes a WorkflowRunMultiplexer client request.
type PreparedChatRequest struct {
	API     string
	Body    map[string]interface{}
	Headers map[string]string
}

// NewWorkflowRunMultiplexer creates a transport with optional client settings.
func NewWorkflowRunMultiplexer(opts ...WorkflowRunMultiplexerOptions) *WorkflowRunMultiplexer {
	t := &WorkflowRunMultiplexer{}
	if len(opts) > 0 {
		o := opts[0]
		t.API = o.API
		t.HTTPClient = o.HTTPClient
		t.MaxConsecutiveErrors = o.MaxConsecutiveErrors
		t.RetainFinishedRuns = o.RetainFinishedRuns
		t.RetainFinishedFor = o.RetainFinishedFor
		t.InitialStartIndex = o.InitialStartIndex
		t.OnChatSendMessage = o.OnChatSendMessage
		t.OnChatEnd = o.OnChatEnd
		t.PrepareSendMessagesRequest = o.PrepareSendMessagesRequest
		t.PrepareReconnectToStreamRequest = o.PrepareReconnectToStreamRequest
	}
	if t.HTTPClient == nil {
		t.HTTPClient = http.DefaultClient
	}
	return t
}

func (t *WorkflowRunMultiplexer) getOrCreate(runID string) *runState {
	if v, ok := t.Runs.Load(runID); ok {
		return v.(*runState)
	}
	rs := &runState{watchers: map[chan runEvent]struct{}{}}
	actual, _ := t.Runs.LoadOrStore(runID, rs)
	return actual.(*runState)
}

func (t *WorkflowRunMultiplexer) appendEvent(runID, event, data string) {
	rs := t.getOrCreate(runID)
	rs.mu.Lock()
	defer rs.mu.Unlock()
	re := runEvent{Event: event, Data: data}
	rs.events = append(rs.events, re)
	for ch := range rs.watchers {
		select {
		case ch <- re:
		default:
			// The watcher's fixed-size buffer (see serveRun's `watch`
			// channel) is full. appendEvent must stay non-blocking here — a
			// single slow SSE client must never stall every other watcher,
			// or the run goroutine itself — so the event is dropped for
			// this watcher's live tail. It is never lost for good: rs.events
			// above still has it, so a client that reconnects (even this
			// same one, after its SSE connection drops) replays it via
			// Resume's startIndex-based snapshot. What must never happen is
			// a *silent* drop (R2-6): count it, and log once per run so an
			// operator can see a watcher is falling behind instead of
			// losing events with no trace.
			rs.droppedEvents++
			if !rs.warnedDrop {
				rs.warnedDrop = true
				log.Printf("[WorkflowRunMultiplexer] run %s: a watcher's live event buffer is full; dropping event %q for that watcher (the full run history is still recorded and replayable via Resume's startIndex)", runID, event)
			}
		}
	}
}

// Defaults of WorkflowRunMultiplexer.RetainFinishedRuns / RetainFinishedFor.
const (
	DefaultRetainFinishedRuns = 256
	DefaultRetainFinishedFor  = 10 * time.Minute
)

// prune drops finished runs older than RetainFinishedFor and, beyond
// RetainFinishedRuns, the oldest finished ones.
func (t *WorkflowRunMultiplexer) prune(now time.Time) {
	maxRuns, maxAge := t.RetainFinishedRuns, t.RetainFinishedFor
	if maxRuns == 0 {
		maxRuns = DefaultRetainFinishedRuns
	}
	if maxRuns < 0 {
		maxRuns = 0
	}
	if maxAge == 0 {
		maxAge = DefaultRetainFinishedFor
	}
	t.finMu.Lock()
	defer t.finMu.Unlock()
	keep := t.finished[:0]
	for i, id := range t.finished {
		drop := len(t.finished)-i > maxRuns
		if !drop {
			if v, ok := t.Runs.Load(id); ok {
				rs := v.(*runState)
				rs.mu.Lock()
				drop = now.Sub(rs.doneAt) > maxAge
				rs.mu.Unlock()
			}
		}
		if drop {
			t.Runs.Delete(id)
		} else {
			keep = append(keep, id)
		}
	}
	t.finished = keep
}

func (t *WorkflowRunMultiplexer) finish(runID string) {
	rs := t.getOrCreate(runID)
	rs.mu.Lock()
	first := !rs.done
	rs.done = true
	rs.doneAt = time.Now()
	for ch := range rs.watchers {
		close(ch)
	}
	rs.watchers = map[chan runEvent]struct{}{}
	rs.mu.Unlock()
	if first {
		t.finMu.Lock()
		t.finished = append(t.finished, runID)
		t.finMu.Unlock()
	}
	t.prune(time.Now())
}

func (t *WorkflowRunMultiplexer) client() *http.Client {
	if t != nil && t.HTTPClient != nil {
		return t.HTTPClient
	}
	return http.DefaultClient
}

func (t *WorkflowRunMultiplexer) endpoint() string {
	if t != nil && t.API != "" {
		return t.API
	}
	return "/api/chat"
}

func mergeHeaders(base, extra map[string]string) map[string]string {
	if len(base) == 0 && len(extra) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// errorBodyLimit caps how much of a failed response's body goes into the
// error, as WorkflowChatTransport does.
const errorBodyLimit = 4096

// SendMessages POSTs chat messages to the configured API and returns parsed SSE events.
func (t *WorkflowRunMultiplexer) SendMessages(ctx context.Context, opts SendMessagesOptions) ([]*streaming.SSEEvent, error) {
	body := map[string]interface{}{}
	for k, v := range opts.Body {
		body[k] = v
	}
	if opts.Messages != nil {
		body["messages"] = opts.Messages
	}
	if opts.ChatID != "" {
		body["chatId"] = opts.ChatID
	}
	if opts.MessageID != "" {
		body["messageId"] = opts.MessageID
	}
	if opts.Trigger != "" {
		body["trigger"] = opts.Trigger
	}
	api := t.endpoint()
	headers := opts.Headers
	if t != nil && t.PrepareSendMessagesRequest != nil {
		prepared, err := t.PrepareSendMessagesRequest(opts)
		if err != nil {
			return nil, err
		}
		if prepared.API != "" {
			api = prepared.API
		}
		if prepared.Body != nil {
			body = prepared.Body
		}
		headers = mergeHeaders(headers, prepared.Headers)
	}
	raw, err := jsonstr.Marshal(body) // JSON.stringify: NaN/Infinity as null, no HTML escaping
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, api, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := internalhttp.WithFetchRedirects(t.client()).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	// TS WorkflowChatTransport rejects a failed POST before it calls
	// onChatSendMessage, which only sees a sent request.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, errorBodyLimit))
		return nil, fmt.Errorf("workflow chat transport: POST %s returned %d: %s", api, resp.StatusCode, string(payload))
	}
	if t.OnChatSendMessage != nil {
		if err := t.OnChatSendMessage(resp, opts); err != nil {
			// Closed by the deferred Close without reading the rest of the
			// run's stream.
			return nil, err
		}
	}
	events, err := streaming.ParseSSEStream(resp.Body)
	if err != nil {
		return nil, err
	}
	runID := providerutils.FetchHeaderText(resp.Header, "X-Workflow-Run-ID") // TS response.headers.get
	if t.OnChatEnd != nil {
		if err := t.OnChatEnd(ChatEndEvent{ChatID: opts.ChatID, ChunkIndex: len(events), RunID: runID, Events: events}); err != nil {
			return events, err
		}
	}
	if runID != "" && !containsFinishEvent(events) {
		limit := 3
		if t != nil && t.MaxConsecutiveErrors > 0 {
			limit = t.MaxConsecutiveErrors
		}
		for attempt := 0; attempt < limit && !containsFinishEvent(events); attempt++ {
			replayed, err := t.ReconnectToStream(ctx, ReconnectToStreamOptions{
				RunID:      runID,
				ChatID:     opts.ChatID,
				StartIndex: len(events),
				Headers:    opts.Headers,
			})
			if err != nil {
				if attempt == limit-1 {
					return events, err
				}
				continue
			}
			events = append(events, replayed...)
		}
	}
	return events, nil
}

// containsFinishEvent reports whether a run's stream ended. TS
// WorkflowChatTransport ignores SSE event names and ends on a UI message
// chunk whose type is "finish"; an event named "done" is an ordinary event.
// This multiplexer's own server (ServeHTTP/Resume) also ends a run with an
// event named "finish" and a `[DONE]` data line, which count as well.
func containsFinishEvent(events []*streaming.SSEEvent) bool {
	for _, event := range events {
		if event == nil {
			continue
		}
		if event.Event == "finish" || event.Data == "[DONE]" {
			return true
		}
		var chunk struct {
			Type string `json:"type"`
		}
		if jsonexact.Unmarshal([]byte(event.Data), &chunk) == nil && chunk.Type == "finish" {
			return true
		}
	}
	return false
}

// ReconnectToStream GETs the configured API to resume a run-scoped SSE stream.
func (t *WorkflowRunMultiplexer) ReconnectToStream(ctx context.Context, opts ReconnectToStreamOptions) ([]*streaming.SSEEvent, error) {
	if opts.RunID == "" {
		return nil, fmt.Errorf("workflow chat transport: run id is required")
	}
	startIndex := opts.StartIndex
	if startIndex == 0 && t != nil {
		startIndex = t.InitialStartIndex
	}
	api := t.endpoint()
	headers := opts.Headers
	if t != nil && t.PrepareReconnectToStreamRequest != nil {
		prepared, err := t.PrepareReconnectToStreamRequest(opts)
		if err != nil {
			return nil, err
		}
		if prepared.API != "" {
			api = prepared.API
		}
		headers = mergeHeaders(headers, prepared.Headers)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return nil, err
	}
	q := req.URL.Query()
	q.Set("runId", opts.RunID)
	if opts.ChatID != "" {
		q.Set("chatId", opts.ChatID)
	}
	q.Set("startIndex", strconv.Itoa(startIndex))
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Accept", "text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := internalhttp.WithFetchRedirects(t.client()).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, errorBodyLimit))
		return nil, fmt.Errorf("workflow chat transport: GET %s returned %d: %s", api, resp.StatusCode, string(payload))
	}
	events, err := streaming.ParseSSEStream(resp.Body)
	if err != nil {
		return nil, err
	}
	if t.OnChatEnd != nil {
		if err := t.OnChatEnd(ChatEndEvent{ChatID: opts.ChatID, ChunkIndex: len(events), RunID: opts.RunID, Events: events}); err != nil {
			return events, err
		}
	}
	return events, nil
}

// Resume attaches an SSE reader to an in-progress run.
func (t *WorkflowRunMultiplexer) Resume(runID string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, ok := t.Runs.Load(runID)
		if !ok {
			http.Error(w, "run not found", http.StatusNotFound)
			return
		}
		t.serveRun(w, r, runID, v.(*runState))
	})
}

func (t *WorkflowRunMultiplexer) serveRun(w http.ResponseWriter, r *http.Request, runID string, rs *runState) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Workflow-Run-ID", runID)
	sse := streaming.NewSSEWriter(w)

	rs.mu.Lock()
	snapshot := append([]runEvent(nil), rs.events...)
	done := rs.done
	watch := make(chan runEvent, 16)
	if !done {
		rs.watchers[watch] = struct{}{}
	}
	rs.mu.Unlock()
	startIndex := parseStartIndex(r, len(snapshot))
	// sent is the index in rs.events of the next event this reader has not
	// been written. The watch channel only wakes the loop: its buffer can
	// overflow (appendEvent never blocks), so what to write next is always
	// read from the recorded history and a slow reader sees every event.
	//
	// A start index past the end of the history so far is kept as it is: the
	// reader gets the events from that index on as they are recorded (it
	// never receives an event below the index it asked for).
	sent := max(startIndex, 0)
	if sent < len(snapshot) {
		for _, e := range snapshot[sent:] {
			_ = sse.WriteNamedEvent(e.Event, e.Data)
			flusher.Flush()
		}
		sent = len(snapshot)
	}
	if done {
		_ = sse.WriteDone()
		flusher.Flush()
		return
	}
	catchUp := func() {
		rs.mu.Lock()
		var pending []runEvent
		if sent < len(rs.events) {
			pending = append(pending, rs.events[sent:]...)
		}
		rs.mu.Unlock()
		sent += len(pending)
		for _, e := range pending {
			_ = sse.WriteNamedEvent(e.Event, e.Data)
			flusher.Flush()
		}
	}
	for {
		select {
		case <-r.Context().Done():
			rs.mu.Lock()
			delete(rs.watchers, watch)
			rs.mu.Unlock()
			return
		case _, ok := <-watch:
			catchUp()
			if !ok {
				_ = sse.WriteDone()
				flusher.Flush()
				return
			}
		}
	}
}

func parseStartIndex(r *http.Request, total int) int {
	raw := r.URL.Query().Get("startIndex")
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	// Negative values are tail-relative (TS transport behavior).
	if n < 0 {
		n = total + n
		if n < 0 {
			n = 0
		}
	}
	return n
}

// ServeHTTP starts a new run stream and emits simple lifecycle events.
func (t *WorkflowRunMultiplexer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		runID := r.URL.Query().Get("runId")
		if runID != "" {
			t.Resume(runID).ServeHTTP(w, r)
			return
		}
	}
	runID := uuid.NewString()
	rs := t.getOrCreate(runID)
	go func() {
		t.appendEvent(runID, "start", fmt.Sprintf(`{"runId":%q}`, runID))
		time.Sleep(5 * time.Millisecond)
		payload, _ := json.Marshal(map[string]interface{}{"status": "running"})
		t.appendEvent(runID, "progress", string(payload))
		time.Sleep(5 * time.Millisecond)
		t.appendEvent(runID, "finish", `{"status":"done"}`)
		t.finish(runID)
	}()
	t.serveRun(w, r, runID, rs)
}
