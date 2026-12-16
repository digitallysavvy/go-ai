package google

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// Ports of interactions/poll-google-interactions.test.ts over
// InteractionsLanguageModel.pollUntilTerminal (TS pollGoogleInteractionUntilTerminal).
// The TS createTestServer is an in-memory RoundTripper; the default base URL
// is used so the recorded URLs are the TS GET_URL / CANCEL_URL. TS
// initialDelayMs / maxDelayMs are the model's pollInitialDelay / pollMaxDelay
// and timeoutMs the pollUntilTerminal argument.

const (
	tsPortPollBase      = "https://generativelanguage.googleapis.com/v1beta"
	tsPortPollID        = "v1_test-poll-id"
	tsPortPollGetURL    = tsPortPollBase + "/interactions/" + tsPortPollID
	tsPortPollCancelURL = tsPortPollGetURL + "/cancel"
)

type tsPortPollServer struct {
	mu     sync.Mutex
	calls  []gbCall
	getSeq []string // the GET responses in order; the last one repeats
	gets   int
}

func (s *tsPortPollServer) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	s.mu.Lock()
	s.calls = append(s.calls, gbCall{r.Method, r.URL.String(), r.Header.Clone(), body, r.Context()})
	resp := `{"id":"` + tsPortPollID + `","status":"cancelled"}`
	if r.URL.String() == tsPortPollGetURL {
		i := s.gets
		if i >= len(s.getSeq) {
			i = len(s.getSeq) - 1
		}
		s.gets++
		resp = s.getSeq[i]
	}
	s.mu.Unlock()
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(resp)), Request: r}, nil
}

func (s *tsPortPollServer) urlsOf(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c.method == method {
			n++
		}
	}
	return n
}

func tsPortPollModel(t *testing.T, getSeq ...string) (*InteractionsLanguageModel, *tsPortPollServer) {
	t.Helper()
	srv := &tsPortPollServer{getSeq: getSeq}
	p := New(Config{APIKey: "test-api-key", HTTPClient: &http.Client{Transport: srv}})
	m := NewInteractionsLanguageModel(p, "gemini-2.5-flash")
	m.pollInitialDelay, m.pollMaxDelay = time.Millisecond, time.Millisecond
	return m, srv
}

// TS: packages/google/src/interactions/poll-google-interactions.test.ts :: pollGoogleInteractionUntilTerminal > polls until terminal status and returns the final response
//
// TS reads `response.outputs`, a loose-schema passthrough member the Go typed
// response does not carry; it is read from the raw response body instead.
func TestTSPortPollUntilTerminalReturnsFinalResponse(t *testing.T) {
	m, srv := tsPortPollModel(t,
		`{"id":"`+tsPortPollID+`","status":"in_progress"}`,
		`{"id":"`+tsPortPollID+`","status":"in_progress"}`,
		`{"id":"`+tsPortPollID+`","status":"completed","outputs":[{"type":"text","text":"final answer"}],"usage":{"total_input_tokens":5,"total_output_tokens":7}}`)
	response, raw, err := m.pollUntilTerminal(context.Background(), tsPortPollID, nil, 5000)
	if err != nil {
		t.Fatalf("pollUntilTerminal: %v", err)
	}
	if response.Status != "completed" {
		t.Fatalf("status = %q", response.Status)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(raw.Body, &body); err != nil {
		t.Fatal(err)
	}
	rtWantEqual(t, body["outputs"], `[{"type":"text","text":"final answer"}]`)
	if len(srv.calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(srv.calls))
	}
	for _, c := range srv.calls {
		if c.method != http.MethodGet {
			t.Fatalf("call %s %s, want GET", c.method, c.url)
		}
	}
}

// TS: packages/google/src/interactions/poll-google-interactions.test.ts :: pollGoogleInteractionUntilTerminal > returns immediately on the first call if status is already terminal
func TestTSPortPollReturnsImmediatelyWhenAlreadyTerminal(t *testing.T) {
	m, srv := tsPortPollModel(t, `{"id":"`+tsPortPollID+`","status":"completed","outputs":[]}`)
	response, _, err := m.pollUntilTerminal(context.Background(), tsPortPollID, nil, 5000)
	if err != nil {
		t.Fatalf("pollUntilTerminal: %v", err)
	}
	if response.Status != "completed" || len(srv.calls) != 1 {
		t.Fatalf("status = %q calls = %d", response.Status, len(srv.calls))
	}
}

// TS: packages/google/src/interactions/poll-google-interactions.test.ts :: pollGoogleInteractionUntilTerminal > aborts polling when abortSignal fires
//
// Go idiom: the AbortSignal is the context; the error is the context's own
// (context.Canceled), not TS's DOMException "Polling was aborted", so the TS
// /abort/i message match becomes errors.Is(err, context.Canceled).
func TestTSPortPollAbortsWhenContextCancelled(t *testing.T) {
	m, srv := tsPortPollModel(t, `{"id":"`+tsPortPollID+`","status":"in_progress"}`)
	m.pollInitialDelay, m.pollMaxDelay = 50*time.Millisecond, 50*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(10*time.Millisecond, cancel)
	_, _, err := m.pollUntilTerminal(ctx, tsPortPollID, nil, 5000)
	if err == nil || err.Error() != context.Canceled.Error() {
		t.Fatalf("err = %v, want context canceled", err)
	}
	cancels := 0
	for _, c := range srv.calls {
		if c.url == tsPortPollCancelURL {
			cancels++
			if c.method != http.MethodPost {
				t.Fatalf("cancel method = %s", c.method)
			}
		}
	}
	if cancels != 1 {
		t.Fatalf("cancel calls = %d, want 1", cancels)
	}
}

// TS: packages/google/src/interactions/poll-google-interactions.test.ts :: pollGoogleInteractionUntilTerminal > throws when no interaction id is provided
func TestTSPortPollThrowsWithoutInteractionID(t *testing.T) {
	m, _ := tsPortPollModel(t, `{}`)
	_, _, err := m.pollUntilTerminal(context.Background(), "", nil, 0)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "cannot poll") {
		t.Fatalf("err = %v, want /cannot poll/i", err)
	}
}

// TS: packages/google/src/interactions/poll-google-interactions.test.ts :: pollGoogleInteractionUntilTerminal > throws when timeout is exceeded
func TestTSPortPollThrowsWhenTimeoutExceeded(t *testing.T) {
	m, _ := tsPortPollModel(t, `{"id":"`+tsPortPollID+`","status":"in_progress"}`)
	m.pollInitialDelay, m.pollMaxDelay = 5*time.Millisecond, 5*time.Millisecond
	_, _, err := m.pollUntilTerminal(context.Background(), tsPortPollID, nil, 50)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "timed out") {
		t.Fatalf("err = %v, want /timed out/i", err)
	}
}
