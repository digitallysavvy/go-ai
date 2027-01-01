package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/workflow-chat-transport.test.ts and
// workflow-chat-transport.stream-repair.test.ts. TS injects a mock fetch and
// asserts the arguments of each call; Go sends real requests to a loopback
// httptest server, so the same facts are read from the requests the server
// received. The TS abort signal is the call's context.

type wf2ctReq struct {
	Method string
	URI    string
	Header http.Header
	Body   string
}

type wf2ctServer struct {
	mu   sync.Mutex
	reqs []wf2ctReq
	srv  *httptest.Server
}

// wf2ctNew starts a server whose handler h gets the 1-based request number.
func wf2ctNew(t *testing.T, h func(n int, w http.ResponseWriter, r *http.Request)) *wf2ctServer {
	t.Helper()
	s := &wf2ctServer{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, wf2ctReq{r.Method, r.URL.RequestURI(), r.Header.Clone(), string(body)})
		n := len(s.reqs)
		s.mu.Unlock()
		h(n, w, r)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *wf2ctServer) requests() []wf2ctReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]wf2ctReq(nil), s.reqs...)
}

func wf2ctSSE(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, f := range frames {
		_, _ = fmt.Fprintf(w, "data: %s\n\n", f)
	}
}

func wf2ctSend(t *testing.T, tr *WorkflowChatTransport, ctx context.Context, req ai.ChatTransportSendMessagesRequest) ([]ai.UIMessageChunk, error) {
	t.Helper()
	out, errs := tr.SendMessages(ctx, req)
	return collectChunks(out, errs, 5*time.Second)
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > constructor > should use default fetch when not provided
//
// TS only checks that the transport exists. Go's defaults are the /api/chat
// endpoint and http.DefaultClient.
func TestTSPortWf2ChatTransportDefaultClient(t *testing.T) {
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{})
	if tr == nil || tr.httpClient != http.DefaultClient || tr.api != "/api/chat" {
		t.Fatalf("transport = %+v, want the default client and /api/chat", tr)
	}
}

type wf2ctRoundTripper struct {
	mu    sync.Mutex
	calls int
	next  http.RoundTripper
}

func (r *wf2ctRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	return r.next.RoundTrip(req)
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > constructor > should use custom fetch when provided
func TestTSPortWf2ChatTransportCustomClient(t *testing.T) {
	s := wf2ctNew(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("x-workflow-run-id", "run-1")
		wf2ctSSE(w, `{"type":"finish"}`)
	})
	rt := &wf2ctRoundTripper{next: http.DefaultTransport}
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: s.srv.URL, HTTPClient: &http.Client{Transport: rt}})
	if tr.httpClient == http.DefaultClient {
		t.Fatal("custom client was not stored")
	}
	if _, err := wf2ctSend(t, tr, context.Background(), ai.ChatTransportSendMessagesRequest{ChatID: "c", Trigger: "submit-message"}); err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.calls != 1 {
		t.Fatalf("custom client round trips = %d, want 1", rt.calls)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > constructor > should accept and store callback functions
func TestTSPortWf2ChatTransportStoresCallbacks(t *testing.T) {
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{
		OnChatSendMessage: func(*http.Response, ai.ChatTransportSendMessagesRequest) error { return nil },
		OnChatEnd:         func(WorkflowChatTransportEndEvent) error { return nil },
		PrepareSendMessagesRequest: func(ai.ChatTransportSendMessagesRequest) (PreparedChatRequest, error) {
			return PreparedChatRequest{}, nil
		},
		PrepareReconnectToStreamRequest: func(WorkflowChatTransportReconnectContext) (PreparedChatRequest, error) {
			return PreparedChatRequest{}, nil
		},
	})
	if tr.onChatSendMessage == nil || tr.onChatEnd == nil || tr.prepareSendMessagesRequest == nil || tr.prepareReconnectToStreamRequest == nil {
		t.Fatalf("callbacks stored = %v %v %v %v, want all four", tr.onChatSendMessage != nil, tr.onChatEnd != nil, tr.prepareSendMessagesRequest != nil, tr.prepareReconnectToStreamRequest != nil)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > constructor > should use default maxConsecutiveErrors of 3
func TestTSPortWf2ChatTransportDefaultMaxConsecutiveErrors(t *testing.T) {
	if got := NewWorkflowChatTransport(WorkflowChatTransportOptions{}).maxConsecutiveErrors; got != 3 {
		t.Fatalf("maxConsecutiveErrors = %d, want 3", got)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > constructor > should accept custom maxConsecutiveErrors
func TestTSPortWf2ChatTransportCustomMaxConsecutiveErrors(t *testing.T) {
	if got := NewWorkflowChatTransport(WorkflowChatTransportOptions{MaxConsecutiveErrors: 5}).maxConsecutiveErrors; got != 5 {
		t.Fatalf("maxConsecutiveErrors = %d, want 5", got)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > prepareSendMessagesRequest > should use custom API endpoint when provided
func TestTSPortWf2ChatTransportPrepareSendMessagesRequest(t *testing.T) {
	s := wf2ctNew(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("x-workflow-run-id", "test-workflow-123")
		wf2ctSSE(w, `{"type":"finish"}`)
	})
	var mu sync.Mutex
	var seen []ai.ChatTransportSendMessagesRequest
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{
		API: s.srv.URL + "/api/chat",
		PrepareSendMessagesRequest: func(r ai.ChatTransportSendMessagesRequest) (PreparedChatRequest, error) {
			mu.Lock()
			seen = append(seen, r)
			mu.Unlock()
			return PreparedChatRequest{API: s.srv.URL + "/custom/chat", Body: map[string]interface{}{"custom": "body"}}, nil
		},
	})
	req := ai.ChatTransportSendMessagesRequest{Trigger: "submit-message", ChatID: "test-chat", Messages: []types.Message{}}
	if _, err := wf2ctSend(t, tr, context.Background(), req); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(seen) != 1 || !reflect.DeepEqual(seen[0], req) {
		mu.Unlock()
		t.Fatalf("prepare calls = %+v, want one with %+v", seen, req)
	}
	mu.Unlock()
	got := s.requests()
	if len(got) != 1 || got[0].Method != http.MethodPost || got[0].URI != "/custom/chat" || got[0].Body != `{"custom":"body"}` {
		t.Fatalf("requests = %+v, want one POST /custom/chat with body {\"custom\":\"body\"}", got)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > error handling > should handle response errors
func TestTSPortWf2ChatTransportResponseError(t *testing.T) {
	s := wf2ctNew(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	})
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: s.srv.URL})
	_, err := wf2ctSend(t, tr, context.Background(), ai.ChatTransportSendMessagesRequest{Trigger: "submit-message", ChatID: "test-chat", Messages: []types.Message{}})
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to fetch chat: 500 Internal Server Error") {
		t.Fatalf("error = %v, want Failed to fetch chat: 500 Internal Server Error", err)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > prepareReconnectToStreamRequest > should use custom reconnect endpoint
func TestTSPortWf2ChatTransportPrepareReconnectRequest(t *testing.T) {
	s := wf2ctNew(t, func(_ int, w http.ResponseWriter, _ *http.Request) { wf2ctSSE(w, `{"type":"finish"}`) })
	var mu sync.Mutex
	var seen []WorkflowChatTransportReconnectContext
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{
		API: s.srv.URL + "/api/chat",
		PrepareReconnectToStreamRequest: func(c WorkflowChatTransportReconnectContext) (PreparedChatRequest, error) {
			mu.Lock()
			seen = append(seen, c)
			mu.Unlock()
			return PreparedChatRequest{API: s.srv.URL + "/custom/reconnect", Headers: map[string]string{"X-Custom": "header"}}, nil
		},
	})
	if got := reconnect(t, tr, ai.ChatTransportReconnectToStreamRequest{ChatID: "test-chat"}); len(got) != 1 {
		t.Fatalf("chunks = %v, want the finish chunk", got)
	}
	mu.Lock()
	want := []WorkflowChatTransportReconnectContext{{ChatID: "test-chat", API: s.srv.URL + "/api/chat/test-chat/stream"}}
	if !reflect.DeepEqual(seen, want) {
		mu.Unlock()
		t.Fatalf("prepare calls = %+v, want %+v", seen, want)
	}
	mu.Unlock()
	got := s.requests()
	if len(got) != 1 || got[0].Method != http.MethodGet || got[0].URI != "/custom/reconnect?startIndex=0" || got[0].Header.Get("X-Custom") != "header" {
		t.Fatalf("requests = %+v, want one GET /custom/reconnect?startIndex=0 with X-Custom", got)
	}
}

// wf2ctWaitCancelled is the handler of the abort tests: it answers with
// nothing until the request's context ends, and signals the test.
func wf2ctWaitCancelled(arrived, ended chan<- struct{}) func(int, http.ResponseWriter, *http.Request) {
	return func(_ int, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		arrived <- struct{}{}
		<-r.Context().Done()
		ended <- struct{}{}
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > abort signal propagation > should pass abortSignal to reconnect fetch calls
//
// TS asserts the signal handed to fetch; Go's equivalent is the call context:
// cancelling it ends the reconnect request.
func TestTSPortWf2ChatTransportAbortReachesReconnect(t *testing.T) {
	arrived, ended := make(chan struct{}, 1), make(chan struct{}, 1)
	s := wf2ctNew(t, wf2ctWaitCancelled(arrived, ended))
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: s.srv.URL + "/api/chat"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, errs := tr.ReconnectToStream(ctx, ai.ChatTransportReconnectToStreamRequest{ChatID: "test-chat"})
	select {
	case <-arrived:
	case <-time.After(wf2ConcWatchdog):
		t.Fatal("watchdog: the reconnect request did not arrive")
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(wf2ConcWatchdog):
		t.Fatal("watchdog: the reconnect request was not cancelled")
	}
	if _, err := collectChunks(out, errs, 5*time.Second); err == nil {
		t.Log("stream ended without an error after the cancel")
	}
	if got := s.requests(); len(got) != 1 || got[0].URI != "/api/chat/test-chat/stream?startIndex=0" {
		t.Fatalf("requests = %+v, want one GET /api/chat/test-chat/stream?startIndex=0", got)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > abort signal propagation > should reuse abortSignal for reconnect fetch after sendMessages interruption
func TestTSPortWf2ChatTransportAbortReusedForReconnectAfterInterruption(t *testing.T) {
	arrived, ended := make(chan struct{}, 1), make(chan struct{}, 1)
	wait := wf2ctWaitCancelled(arrived, ended)
	s := wf2ctNew(t, func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 1 {
			w.Header().Set("x-workflow-run-id", "test-workflow-reconnect")
			w.Header().Set("Content-Type", "text/event-stream")
			return
		}
		wait(n, w, r)
	})
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: s.srv.URL + "/api/chat"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, errs := tr.SendMessages(ctx, ai.ChatTransportSendMessagesRequest{Trigger: "submit-message", ChatID: "test-chat", Messages: []types.Message{}})
	select {
	case <-arrived:
	case <-time.After(wf2ConcWatchdog):
		t.Fatal("watchdog: the reconnect request did not arrive")
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(wf2ConcWatchdog):
		t.Fatal("watchdog: the reconnect request did not see the same cancel")
	}
	_, _ = collectChunks(out, errs, 5*time.Second)
	got := s.requests()
	if len(got) != 2 || got[0].Method != http.MethodPost || got[0].URI != "/api/chat" || got[0].Body != `{"messages":[]}` ||
		got[1].Method != http.MethodGet || got[1].URI != "/api/chat/test-workflow-reconnect/stream?startIndex=0" {
		t.Fatalf("requests = %+v, want POST /api/chat then GET /api/chat/test-workflow-reconnect/stream?startIndex=0", got)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > transformed WorkflowAgent stream resumption > reconstructs an interrupted tool stream in UI chunk index space
func TestTSPortWf2ChatTransportResumesInUIChunkIndexSpace(t *testing.T) {
	rawToolTurn := []ModelCallStreamPart{
		{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		{Type: provider.ChunkTypeText, ID: "text-1", Text: "Checking"},
		{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
		{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: "weather"}},
		{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: `{"city":"London"}`},
		{Type: provider.ChunkTypeToolInputEnd, ID: "call-1"},
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{"city": "London"}}},
	}
	transformed := func(uiStartIndex int) []ai.UIMessageChunk {
		tf, err := CreateModelCallToUIChunkTransform(ModelCallToUIChunkTransformOptions{UIStartIndex: uiStartIndex})
		if err != nil {
			t.Fatal(err)
		}
		in := make(chan ModelCallStreamPart, len(rawToolTurn))
		for _, p := range rawToolTurn {
			in <- p
		}
		close(in)
		var out []ai.UIMessageChunk
		for c := range tf.Pipe(context.Background(), in) {
			out = append(out, c)
		}
		return out
	}
	canonical := transformed(0)
	const interruptedAt = 4
	if len(canonical) <= interruptedAt {
		t.Fatalf("canonical chunks = %d, want more than %d", len(canonical), interruptedAt)
	}
	frames := func(chunks []ai.UIMessageChunk) []string {
		var out []string
		for _, c := range chunks {
			raw, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(raw))
		}
		return out
	}
	s := wf2ctNew(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("x-workflow-run-id", "run-1")
			wf2ctSSE(w, frames(canonical[:interruptedAt])...)
			return
		}
		var idx int
		_, _ = fmt.Sscanf(r.URL.Query().Get("startIndex"), "%d", &idx)
		wf2ctSSE(w, frames(transformed(idx))...)
	})
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: s.srv.URL + "/api/chat"})
	got, err := wf2ctSend(t, tr, context.Background(), ai.ChatTransportSendMessagesRequest{Trigger: "submit-message", ChatID: "chat-1", Messages: []types.Message{}})
	if err != nil {
		t.Fatal(err)
	}
	// The transport repairs framing, so compare the JSON forms of the types
	// and the payloads of the canonical chunks.
	if !reflect.DeepEqual(wf2ctJSONList(t, got), wf2ctJSONList(t, canonical)) {
		t.Fatalf("chunks = %v, want %v", chunkTypes(got), chunkTypes(canonical))
	}
	reqs := s.requests()
	if len(reqs) != 2 || reqs[1].URI != fmt.Sprintf("/api/chat/run-1/stream?startIndex=%d", interruptedAt) {
		t.Fatalf("requests = %+v, want the second to be /api/chat/run-1/stream?startIndex=%d", reqs, interruptedAt)
	}
}

func wf2ctJSONList(t *testing.T, chunks []ai.UIMessageChunk) []string {
	t.Helper()
	var out []string
	for _, c := range chunks {
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(raw))
	}
	return out
}

// wf2ctResume runs a reconnect against scripted responses and returns the
// request URIs, the chunk types and the log output.
func wf2ctResume(t *testing.T, initial int, responses ...scriptedResponse) ([]string, []ai.UIMessageChunk, string) {
	t.Helper()
	logs := captureLog(t)
	srv := newScriptedServer(t, responses...)
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: srv.srv.URL + "/api/chat", InitialStartIndex: initial})
	chunks := reconnect(t, tr, ai.ChatTransportReconnectToStreamRequest{ChatID: "test-chat"})
	return srv.requested(), chunks, logs.String()
}

func wf2ctURIs(startIndexes ...int) []string {
	var out []string
	for _, i := range startIndexes {
		out = append(out, fmt.Sprintf("/api/chat/test-chat/stream?startIndex=%d", i))
	}
	return out
}

const wf2ctFinish = `{"type":"finish"}`

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > positive initialStartIndex > should adjust chunkIndex so retries resume from the correct position
func TestTSPortWf2ChatTransportPositiveInitialStartIndex(t *testing.T) {
	got, _, _ := wf2ctResume(t, 100, scriptedResponse{}, scriptedResponse{frames: []string{wf2ctFinish}})
	if want := wf2ctURIs(100, 100); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > negative initialStartIndex > should resolve absolute chunkIndex from x-workflow-stream-tail-index header
func TestTSPortWf2ChatTransportNegativeStartIndexUsesTailHeader(t *testing.T) {
	got, _, _ := wf2ctResume(t, -20,
		scriptedResponse{header: map[string]string{"x-workflow-stream-tail-index": "499"}},
		scriptedResponse{frames: []string{wf2ctFinish}})
	if want := wf2ctURIs(-20, 480); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > negative initialStartIndex > should fall back to startIndex=0 when header is missing
func TestTSPortWf2ChatTransportNegativeStartIndexMissingHeader(t *testing.T) {
	got, _, logs := wf2ctResume(t, -10, scriptedResponse{}, scriptedResponse{frames: []string{wf2ctFinish}})
	if want := wf2ctURIs(-10, 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
	if !strings.Contains(logs, "Negative initialStartIndex is configured") {
		t.Fatalf("log %q lacks the negative initialStartIndex warning", logs)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > negative initialStartIndex > should fall back to startIndex=0 when header value is not a number
func TestTSPortWf2ChatTransportNegativeStartIndexBadHeader(t *testing.T) {
	got, _, logs := wf2ctResume(t, -5,
		scriptedResponse{header: map[string]string{"x-workflow-stream-tail-index": "not-a-number"}},
		scriptedResponse{frames: []string{wf2ctFinish}})
	if got[len(got)-1] != wf2ctURIs(0)[0] {
		t.Fatalf("requests = %v, want the retry at startIndex=0", got)
	}
	if !strings.Contains(logs, `valid "x-workflow-stream-tail-index"`) {
		t.Fatalf("log %q lacks the tail-index warning", logs)
	}
}

// wf2ctOrphan runs a negative-index resume with one response and checks the
// chunk types and the number of warnings (log lines).
func wf2ctOrphan(t *testing.T, initial int, header map[string]string, frames []string, wantTypes []string, wantWarns int) {
	t.Helper()
	_, chunks, logs := wf2ctResume(t, initial, scriptedResponse{header: header, frames: frames})
	if got := chunkTypes(chunks); !reflect.DeepEqual(got, wantTypes) {
		t.Fatalf("types = %v, want %v", got, wantTypes)
	}
	if strings.Count(logs, "Dropping orphan UI chunk") != wantWarns || strings.Count(logs, "\n") != wantWarns {
		t.Fatalf("warnings = %d lines in %q, want %d", strings.Count(logs, "\n"), logs, wantWarns)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > orphan UI chunk filter on negative startIndex resume > drops orphan reasoning-delta / reasoning-end when no prior reasoning-start
func TestTSPortWf2ChatTransportOrphanReasoning(t *testing.T) {
	wf2ctOrphan(t, -50, map[string]string{"x-workflow-stream-tail-index": "99"}, []string{
		`{"type":"reasoning-delta","id":"reasoning-0","delta":" space"}`,
		`{"type":"reasoning-delta","id":"reasoning-0","delta":"."}`,
		`{"type":"reasoning-end","id":"reasoning-0"}`,
		`{"type":"finish-step"}`, `{"type":"start-step"}`,
		`{"type":"reasoning-start","id":"reasoning-1"}`,
		`{"type":"reasoning-delta","id":"reasoning-1","delta":"hello"}`,
		`{"type":"reasoning-end","id":"reasoning-1"}`,
		wf2ctFinish,
	}, []string{"finish-step", "start-step", "reasoning-start", "reasoning-delta", "reasoning-end", "finish"}, 1)
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > orphan UI chunk filter on negative startIndex resume > drops orphan text-delta and text-end without a prior text-start
func TestTSPortWf2ChatTransportOrphanText(t *testing.T) {
	wf2ctOrphan(t, -10, map[string]string{"x-workflow-stream-tail-index": "50"}, []string{
		`{"type":"text-delta","id":"text-0","delta":"orphan"}`, `{"type":"text-end","id":"text-0"}`, wf2ctFinish,
	}, []string{"finish"}, 1)
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > orphan UI chunk filter on negative startIndex resume > drops orphan tool-input-delta / tool-output-available without a prior tool-input-start
func TestTSPortWf2ChatTransportOrphanToolChunks(t *testing.T) {
	wf2ctOrphan(t, -10, map[string]string{"x-workflow-stream-tail-index": "50"}, []string{
		`{"type":"tool-input-delta","toolCallId":"call_1","inputTextDelta":"x"}`,
		`{"type":"tool-output-available","toolCallId":"call_1","output":{}}`,
		wf2ctFinish,
	}, []string{"finish"}, 1)
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > orphan UI chunk filter on negative startIndex resume > passes through chunks whose *-start was emitted in the resumed window
func TestTSPortWf2ChatTransportPassesChunksStartedInWindow(t *testing.T) {
	wf2ctOrphan(t, -10, map[string]string{"x-workflow-stream-tail-index": "50"}, []string{
		`{"type":"tool-input-start","toolCallId":"call_1","toolName":"grep"}`,
		`{"type":"tool-input-available","toolCallId":"call_1","toolName":"grep","input":{}}`,
		`{"type":"tool-output-available","toolCallId":"call_1","output":{"ok":true}}`,
		wf2ctFinish,
	}, []string{"tool-input-start", "tool-input-available", "tool-output-available", "finish"}, 0)
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > orphan UI chunk filter on negative startIndex resume > forgets started parts after a reset-step chunk
func TestTSPortWf2ChatTransportForgetsStartedPartsAfterResetStep(t *testing.T) {
	wf2ctOrphan(t, -10, map[string]string{"x-workflow-stream-tail-index": "50"}, []string{
		`{"type":"tool-input-start","toolCallId":"stale","toolName":"deleteFile"}`,
		`{"type":"reset-step"}`,
		`{"type":"tool-output-available","toolCallId":"stale","output":{}}`,
		`{"type":"tool-input-start","toolCallId":"retried","toolName":"deleteFile"}`,
		`{"type":"tool-input-available","toolCallId":"retried","toolName":"deleteFile","input":{}}`,
		wf2ctFinish,
	}, []string{"tool-input-start", "reset-step", "tool-input-start", "tool-input-available", "finish"}, 1)
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > orphan UI chunk filter on negative startIndex resume > recovers a tool call via a bare tool-input-available (no tool-input-start in the window)
func TestTSPortWf2ChatTransportRecoversBareToolInputAvailable(t *testing.T) {
	wf2ctOrphan(t, -10, map[string]string{"x-workflow-stream-tail-index": "50"}, []string{
		`{"type":"tool-input-available","toolCallId":"call_1","toolName":"grep","input":{}}`,
		`{"type":"tool-output-available","toolCallId":"call_1","output":{"ok":true}}`,
		wf2ctFinish,
	}, []string{"tool-input-available", "tool-output-available", "finish"}, 0)
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > orphan UI chunk filter on negative startIndex resume > does not activate on positive initialStartIndex (explicit caller choice)
func TestTSPortWf2ChatTransportOrphanFilterOffForPositiveIndex(t *testing.T) {
	wf2ctOrphan(t, 100, nil, []string{`{"type":"reasoning-delta","id":"reasoning-0","delta":"x"}`, wf2ctFinish},
		[]string{"reasoning-start", "reasoning-delta", "finish"}, 0)
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > orphan UI chunk filter on negative startIndex resume > does not activate the filter when startIndex is 0 (the default)
func TestTSPortWf2ChatTransportOrphanFilterOffForDefaultIndex(t *testing.T) {
	wf2ctOrphan(t, 0, nil, []string{`{"type":"reasoning-delta","id":"reasoning-0","delta":"x"}`, wf2ctFinish},
		[]string{"reasoning-start", "reasoning-delta", "finish"}, 0)
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > empty reconnect streams > stops at the consecutive error limit (%s)
func TestTSPortWf2ChatTransportStopsAtConsecutiveErrorLimit(t *testing.T) {
	for _, c := range []struct {
		name  string
		set   int
		limit int
	}{{"undefined", 0, 3}, {"2", 2, 2}} {
		t.Run(c.name, func(t *testing.T) {
			ended := 0
			s := wf2ctNew(t, func(n int, w http.ResponseWriter, _ *http.Request) {
				if n > c.limit {
					http.Error(w, "Exceeded reconnect request limit", http.StatusInternalServerError)
					return
				}
				w.Header().Set("x-workflow-run-id", "test-run")
			})
			tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{
				API: s.srv.URL + "/api/chat", MaxConsecutiveErrors: c.set,
				OnChatEnd: func(WorkflowChatTransportEndEvent) error { ended++; return nil },
			})
			out, errs := tr.ReconnectToStream(context.Background(), ai.ChatTransportReconnectToStreamRequest{ChatID: "test-chat"})
			_, err := collectChunks(out, errs, 5*time.Second)
			want := fmt.Sprintf("Failed to reconnect after %d consecutive errors. Last error: Error: Reconnect stream ended without receiving chunks.", c.limit)
			if err == nil || err.Error() != want {
				t.Fatalf("error = %v, want %q", err, want)
			}
			if n := len(s.requests()); n != c.limit {
				t.Fatalf("requests = %d, want %d", n, c.limit)
			}
			if ended != 0 {
				t.Fatalf("OnChatEnd calls = %d, want 0", ended)
			}
		})
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > empty reconnect streams > counts SSE without UI chunks as an empty reconnect (%s)
func TestTSPortWf2ChatTransportCountsSSEWithoutChunksAsEmpty(t *testing.T) {
	for _, body := range []string{": keep-alive\n\n", "data: [DONE]\n\n"} {
		t.Run(strings.TrimSpace(body), func(t *testing.T) {
			s := wf2ctNew(t, func(n int, w http.ResponseWriter, _ *http.Request) {
				if n > 1 {
					http.Error(w, "Exceeded reconnect request limit", http.StatusInternalServerError)
					return
				}
				_, _ = w.Write([]byte(body))
			})
			tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: s.srv.URL + "/api/chat", MaxConsecutiveErrors: 1})
			out, errs := tr.ReconnectToStream(context.Background(), ai.ChatTransportReconnectToStreamRequest{ChatID: "test-chat"})
			_, err := collectChunks(out, errs, 5*time.Second)
			if err == nil || !strings.Contains(err.Error(), "Failed to reconnect after 1 consecutive errors") {
				t.Fatalf("error = %v, want Failed to reconnect after 1 consecutive errors", err)
			}
			if n := len(s.requests()); n != 1 {
				t.Fatalf("requests = %d, want 1", n)
			}
		})
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > empty reconnect streams > applies the limit when reconnecting after an interrupted POST
func TestTSPortWf2ChatTransportLimitAfterInterruptedPost(t *testing.T) {
	s := wf2ctNew(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n > 4 {
			http.Error(w, "Exceeded reconnect request limit", http.StatusInternalServerError)
			return
		}
		w.Header().Set("x-workflow-run-id", "test-run")
	})
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: s.srv.URL + "/api/chat"})
	_, err := wf2ctSend(t, tr, context.Background(), ai.ChatTransportSendMessagesRequest{Trigger: "submit-message", ChatID: "test-chat", Messages: []types.Message{}})
	if err == nil || !strings.Contains(err.Error(), "Failed to reconnect after 3 consecutive errors") {
		t.Fatalf("error = %v, want Failed to reconnect after 3 consecutive errors", err)
	}
	reqs := s.requests()
	if len(reqs) != 4 || reqs[3].URI != "/api/chat/test-run/stream?startIndex=0" {
		t.Fatalf("requests = %+v, want 4 with the last GET /api/chat/test-run/stream?startIndex=0", reqs)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > empty reconnect streams > counts filtered orphan chunks as progress when resuming from a negative index
func TestTSPortWf2ChatTransportFilteredOrphansCountAsProgress(t *testing.T) {
	got, chunks, _ := wf2ctResumeLimit(t, 1, -2,
		scriptedResponse{header: map[string]string{"x-workflow-stream-tail-index": "4"}, frames: []string{`{"type":"text-delta","id":"orphan","delta":"hello"}`}},
		scriptedResponse{frames: []string{wf2ctFinish}})
	if want := wf2ctURIs(-2, 4); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
	if types := chunkTypes(chunks); !reflect.DeepEqual(types, []string{"finish"}) {
		t.Fatalf("types = %v, want [finish]", types)
	}
}

func wf2ctResumeLimit(t *testing.T, limit, initial int, responses ...scriptedResponse) ([]string, []ai.UIMessageChunk, string) {
	t.Helper()
	logs := captureLog(t)
	srv := newScriptedServer(t, responses...)
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: srv.srv.URL + "/api/chat", InitialStartIndex: initial, MaxConsecutiveErrors: limit})
	chunks := reconnect(t, tr, ai.ChatTransportReconnectToStreamRequest{ChatID: "test-chat"})
	return srv.requested(), chunks, logs.String()
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > empty reconnect streams > resets consecutive errors after receiving chunks and resumes at the updated cursor
func TestTSPortWf2ChatTransportProgressResetsErrorsAndMovesCursor(t *testing.T) {
	var ends []WorkflowChatTransportEndEvent
	srv := newScriptedServer(t,
		scriptedResponse{}, scriptedResponse{frames: []string{`{"type":"start-step"}`}},
		scriptedResponse{}, scriptedResponse{frames: []string{wf2ctFinish}})
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{
		API: srv.srv.URL + "/api/chat", MaxConsecutiveErrors: 2,
		OnChatEnd: func(e WorkflowChatTransportEndEvent) error { ends = append(ends, e); return nil },
	})
	chunks := reconnect(t, tr, ai.ChatTransportReconnectToStreamRequest{ChatID: "test-chat"})
	if got := chunkTypes(chunks); !reflect.DeepEqual(got, []string{"start-step", "finish"}) {
		t.Fatalf("types = %v, want [start-step finish]", got)
	}
	if want := wf2ctURIs(0, 0, 1, 1); !reflect.DeepEqual(srv.requested(), want) {
		t.Fatalf("requests = %v, want %v", srv.requested(), want)
	}
	if want := []WorkflowChatTransportEndEvent{{ChatID: "test-chat", ChunkIndex: 2}}; !reflect.DeepEqual(ends, want) {
		t.Fatalf("OnChatEnd events = %+v, want %+v", ends, want)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > reconnection error formatting > should format object errors with JSON instead of [object Object]
func TestTSPortWf2ChatTransportErrorMessageHasNoObjectPlaceholder(t *testing.T) {
	logs := captureLog(t)
	s := wf2ctNew(t, func(_ int, w http.ResponseWriter, _ *http.Request) { wf2ctSSE(w, "INVALID_JSON") })
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: s.srv.URL + "/api/chat", MaxConsecutiveErrors: 1})
	out, errs := tr.ReconnectToStream(context.Background(), ai.ChatTransportReconnectToStreamRequest{ChatID: "test-chat"})
	_, err := collectChunks(out, errs, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "Failed to reconnect after 1 consecutive errors") {
		t.Fatalf("error = %v, want Failed to reconnect after 1 consecutive errors", err)
	}
	if strings.Contains(err.Error(), "[object Object]") || strings.Contains(logs.String(), "[object Object]") {
		t.Fatalf("error %q or log %q contains [object Object]", err, logs.String())
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > callbacks > should call onChatSendMessage callback
func TestTSPortWf2ChatTransportOnChatSendMessage(t *testing.T) {
	s := wf2ctNew(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("x-request-id", "123")
		w.Header().Set("x-workflow-run-id", "test-workflow-456")
		wf2ctSSE(w, wf2ctFinish)
	})
	var mu sync.Mutex
	var gotResp []*http.Response
	var gotReq []ai.ChatTransportSendMessagesRequest
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{
		API: s.srv.URL + "/api/chat",
		OnChatSendMessage: func(resp *http.Response, req ai.ChatTransportSendMessagesRequest) error {
			mu.Lock()
			gotResp, gotReq = append(gotResp, resp), append(gotReq, req)
			mu.Unlock()
			return nil
		},
	})
	req := ai.ChatTransportSendMessagesRequest{Trigger: "submit-message", ChatID: "test-chat", Messages: []types.Message{}}
	if _, err := wf2ctSend(t, tr, context.Background(), req); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(gotResp) != 1 || gotResp[0].Header.Get("x-request-id") != "123" || gotResp[0].Header.Get("x-workflow-run-id") != "test-workflow-456" || !reflect.DeepEqual(gotReq[0], req) {
		t.Fatalf("OnChatSendMessage calls = %d (%+v), want one with the response headers and %+v", len(gotResp), gotReq, req)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.test.ts :: WorkflowChatTransport > callbacks > should call onChatEnd callback when stream ends
func TestTSPortWf2ChatTransportOnChatEnd(t *testing.T) {
	s := wf2ctNew(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("x-workflow-run-id", "test-workflow-789")
		wf2ctSSE(w, wf2ctFinish)
	})
	var mu sync.Mutex
	var ends []WorkflowChatTransportEndEvent
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{
		API: s.srv.URL + "/api/chat",
		OnChatEnd: func(e WorkflowChatTransportEndEvent) error {
			mu.Lock()
			ends = append(ends, e)
			mu.Unlock()
			return nil
		},
	})
	if _, err := wf2ctSend(t, tr, context.Background(), ai.ChatTransportSendMessagesRequest{Trigger: "submit-message", ChatID: "test-chat", Messages: []types.Message{}}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []WorkflowChatTransportEndEvent{{ChatID: "test-chat", ChunkIndex: 1}}; !reflect.DeepEqual(ends, want) {
		t.Fatalf("OnChatEnd events = %+v, want %+v", ends, want)
	}
}

// Stream repair (workflow-chat-transport.stream-repair.test.ts). TS drives
// readUIMessageStream; Go drives ai.ReadUIMessages over the same chunks.

type wf2ctConsumed struct {
	err   error
	parts []ai.UIMessagePart
}

func wf2ctConsume(t *testing.T, chunks []ai.UIMessageChunk) wf2ctConsumed {
	t.Helper()
	in := make(chan ai.UIMessageChunk, len(chunks))
	for _, c := range chunks {
		in <- c
	}
	close(in)
	var res wf2ctConsumed
	msgs, errs := ai.ReadUIMessages(context.Background(), ai.ReadUIMessagesOptions{
		Stream:  in,
		OnError: func(err error) { res.err = err },
	})
	var last ai.UIMessage
	deadline := time.After(5 * time.Second)
	for msgs != nil || errs != nil {
		select {
		case m, ok := <-msgs:
			if !ok {
				msgs = nil
				continue
			}
			last = m
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if res.err == nil {
				res.err = err
			}
		case <-deadline:
			t.Fatal("watchdog: ReadUIMessages did not finish")
		}
	}
	res.parts = last.Parts
	return res
}

// wf2ctPartsString renders parts as "type[:id]:text:state" for comparison.
func wf2ctPartsString(parts []ai.UIMessagePart) []string {
	var out []string
	for _, p := range parts {
		switch v := p.(type) {
		case *ai.TextUIPart:
			out = append(out, fmt.Sprintf("text:%s:%s", v.Text, v.State))
		case ai.TextUIPart:
			out = append(out, fmt.Sprintf("text:%s:%s", v.Text, v.State))
		case *ai.ReasoningUIPart:
			out = append(out, fmt.Sprintf("reasoning:%s:%s:%s", v.ID, v.Text, v.State))
		case ai.ReasoningUIPart:
			out = append(out, fmt.Sprintf("reasoning:%s:%s:%s", v.ID, v.Text, v.State))
		default:
			out = append(out, p.UIPartType())
		}
	}
	return out
}

func wf2ctChunks(t *testing.T, frames []string) []ai.UIMessageChunk {
	t.Helper()
	var out []ai.UIMessageChunk
	for _, f := range frames {
		var c ai.UIMessageChunk
		if err := json.Unmarshal([]byte(f), &c); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

// wf2ctSendAndConsume sends frames through the transport and consumes the
// result (TS sendAndConsume).
func wf2ctSendAndConsume(t *testing.T, frames []string) wf2ctConsumed {
	t.Helper()
	s := wf2ctNew(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("x-workflow-run-id", "wrun_test")
		wf2ctSSE(w, frames...)
	})
	tr := NewWorkflowChatTransport(WorkflowChatTransportOptions{API: s.srv.URL})
	got, err := wf2ctSend(t, tr, context.Background(), ai.ChatTransportSendMessagesRequest{ChatID: "chat_test", Trigger: "submit-message"})
	if err != nil {
		t.Fatal(err)
	}
	return wf2ctConsume(t, got)
}

var wf2ctInterleaved = []string{
	`{"type":"start","messageId":"m1"}`, `{"type":"start-step"}`,
	`{"type":"text-start","id":"0"}`, `{"type":"text-delta","id":"0","delta":"Hello"}`,
	`{"type":"finish-step"}`,
	`{"type":"text-delta","id":"0","delta":" world"}`, `{"type":"text-end","id":"0"}`, `{"type":"finish"}`,
}

var wf2ctInterleavedReasoning = []string{
	`{"type":"start","messageId":"m1"}`, `{"type":"start-step"}`,
	`{"type":"reasoning-start","id":"0"}`, `{"type":"reasoning-delta","id":"0","delta":"Think"}`,
	`{"type":"finish-step"}`,
	`{"type":"reasoning-delta","id":"0","delta":"ing..."}`, `{"type":"reasoning-end","id":"0"}`, `{"type":"finish"}`,
}

func wf2ctWantParts(t *testing.T, c wf2ctConsumed, want ...string) {
	t.Helper()
	if c.err != nil {
		t.Fatalf("consumer error = %v, want none", c.err)
	}
	if got := wf2ctPartsString(c.parts); !reflect.DeepEqual(got, want) {
		t.Fatalf("parts = %v, want %v", got, want)
	}
}

// TS: packages/workflow/src/workflow-chat-transport.stream-repair.test.ts :: WorkflowChatTransport UI message stream repair (issue #2422) > consumes a raw interleaved text stream as one completed part
func TestTSPortWf2StreamRepairRawInterleavedText(t *testing.T) {
	wf2ctWantParts(t, wf2ctConsume(t, wf2ctChunks(t, wf2ctInterleaved)), "step-start", "text:Hello world:done")
}

// TS: packages/workflow/src/workflow-chat-transport.stream-repair.test.ts :: WorkflowChatTransport UI message stream repair (issue #2422) > preserves an interleaved text part through workflow normalization
func TestTSPortWf2StreamRepairInterleavedTextThroughTransport(t *testing.T) {
	wf2ctWantParts(t, wf2ctSendAndConsume(t, wf2ctInterleaved), "step-start", "text:Hello world:done")
}

// TS: packages/workflow/src/workflow-chat-transport.stream-repair.test.ts :: WorkflowChatTransport UI message stream repair (issue #2422) > drops a re-delivered (reconnect/replay) duplicate tail without erroring
func TestTSPortWf2StreamRepairDropsDuplicateTail(t *testing.T) {
	wf2ctWantParts(t, wf2ctSendAndConsume(t, []string{
		`{"type":"start","messageId":"m1"}`, `{"type":"start-step"}`,
		`{"type":"text-start","id":"0"}`, `{"type":"text-delta","id":"0","delta":"Hello world"}`, `{"type":"text-end","id":"0"}`,
		`{"type":"text-start","id":"0"}`, `{"type":"text-delta","id":"0","delta":"Hello world"}`, `{"type":"text-end","id":"0"}`,
		`{"type":"finish"}`,
	}), "step-start", "text:Hello world:done")
}

// TS: packages/workflow/src/workflow-chat-transport.stream-repair.test.ts :: WorkflowChatTransport UI message stream repair (issue #2422) > consumes a raw interleaved reasoning stream as one completed part
func TestTSPortWf2StreamRepairRawInterleavedReasoning(t *testing.T) {
	wf2ctWantParts(t, wf2ctConsume(t, wf2ctChunks(t, wf2ctInterleavedReasoning)), "step-start", "reasoning:0:Thinking...:done")
}

// TS: packages/workflow/src/workflow-chat-transport.stream-repair.test.ts :: WorkflowChatTransport UI message stream repair (issue #2422) > preserves an interleaved reasoning part through workflow normalization
func TestTSPortWf2StreamRepairInterleavedReasoningThroughTransport(t *testing.T) {
	wf2ctWantParts(t, wf2ctSendAndConsume(t, wf2ctInterleavedReasoning), "step-start", "reasoning:0:Thinking...:done")
}
