package google

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of interactions/stream-google-interactions.test.ts. TS calls
// streamGoogleInteractionEvents directly and reads the parsed events; Go has
// the stream only behind a background-interaction DoStream, so the parsed
// events are observed as raw chunks (includeRawChunks) and the reconnect
// settings go through interactionsStreamMaxRetries / interactionsStreamRetryDelay
// (TS maxRetries / retryDelayMs).

const tsPortStreamID = "v1_test-stream-id"

func tsPortSSE(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		b.WriteString("data: " + e + "\n\n")
	}
	return b.String()
}

type tsPortStreamServer struct {
	mu      sync.Mutex
	streams []url.Values // query of each GET stream request
	cancels []string     // method of each cancel request
	handler func(n int, w http.ResponseWriter, r *http.Request)
}

func (s *tsPortStreamServer) start(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/interactions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":%q,"status":"in_progress"}`, tsPortStreamID)
		case r.Method == http.MethodGet && r.URL.Path == "/interactions/"+tsPortStreamID:
			s.mu.Lock()
			s.streams = append(s.streams, r.URL.Query())
			n := len(s.streams)
			s.mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			s.handler(n, w, r)
		case r.URL.Path == "/interactions/"+tsPortStreamID+"/cancel":
			s.mu.Lock()
			s.cancels = append(s.cancels, r.Method)
			s.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":%q,"status":"cancelled"}`, tsPortStreamID)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func (s *tsPortStreamServer) cancelCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cancels)
}

func tsPortStream(t *testing.T, ctx context.Context, base string) provider.TextStream {
	t.Helper()
	model, err := New(Config{APIKey: "k", BaseURL: base}).Interactions(ModelGemini25Flash)
	if err != nil {
		t.Fatal(err)
	}
	st, err := model.DoStream(ctx, &provider.GenerateOptions{
		Prompt:           types.Prompt{Text: "x"},
		IncludeRawChunks: true,
		ProviderOptions:  map[string]interface{}{"google": map[string]interface{}{"background": true}},
	})
	if err != nil {
		t.Fatalf("DoStream: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// tsPortEventTypes drains the stream and returns the event_type of every raw chunk.
func tsPortEventTypes(st provider.TextStream) ([]string, error) {
	var types []string
	for {
		c, err := st.Next()
		if errors.Is(err, io.EOF) {
			return types, nil
		}
		if err != nil {
			return types, err
		}
		if c.Type == provider.ChunkTypeRaw {
			if m, ok := c.Raw.(map[string]interface{}); ok {
				if et, ok := m["event_type"].(string); ok {
					types = append(types, et)
				}
			}
		}
	}
}

func tsPortWantStrings(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

// TS: packages/google/src/interactions/stream-google-interactions.test.ts :: streamGoogleInteractionEvents > reads the SSE feed and exits when interaction.complete arrives
func TestTSPortStreamReadsSSEFeedUntilComplete(t *testing.T) {
	shortRetryDelay(t)
	srv := &tsPortStreamServer{handler: func(_ int, w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, tsPortSSE(
			`{"event_type":"interaction.created","event_id":"evt-1","interaction":{"id":"`+tsPortStreamID+`","status":"in_progress"}}`,
			`{"event_type":"step.start","event_id":"evt-2","index":0,"content":{"type":"text"}}`,
			`{"event_type":"step.delta","event_id":"evt-3","index":0,"delta":{"type":"text","text":"hello"}}`,
			`{"event_type":"step.stop","event_id":"evt-4","index":0}`,
			`{"event_type":"interaction.completed","event_id":"evt-5","interaction":{"id":"`+tsPortStreamID+`","status":"completed"}}`))
	}}
	ts := srv.start(t)
	types, err := tsPortEventTypes(tsPortStream(t, context.Background(), ts.URL))
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}
	tsPortWantStrings(t, types, []string{"interaction.created", "step.start", "step.delta", "step.stop", "interaction.completed"})
	if len(srv.streams) != 1 {
		t.Fatalf("GET stream calls = %d, want 1", len(srv.streams))
	}
	q := srv.streams[0]
	if q.Get("stream") != "true" || q.Has("last_event_id") {
		t.Fatalf("query = %v, want stream=true and no last_event_id", q)
	}
}

// TS: packages/google/src/interactions/stream-google-interactions.test.ts :: streamGoogleInteractionEvents > reconnects with last_event_id when the stream ends without completion
func TestTSPortStreamReconnectsWithLastEventID(t *testing.T) {
	shortRetryDelay(t)
	srv := &tsPortStreamServer{handler: func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == 1 {
			_, _ = io.WriteString(w, tsPortSSE(
				`{"event_type":"interaction.created","event_id":"evt-1","interaction":{"id":"`+tsPortStreamID+`","status":"in_progress"}}`,
				`{"event_type":"step.start","event_id":"evt-2","index":0,"content":{"type":"text"}}`,
				`{"event_type":"step.delta","event_id":"evt-3","index":0,"delta":{"type":"text","text":"first"}}`))
			return
		}
		_, _ = io.WriteString(w, tsPortSSE(
			`{"event_type":"step.delta","event_id":"evt-4","index":0,"delta":{"type":"text","text":"second"}}`,
			`{"event_type":"step.stop","event_id":"evt-5","index":0}`,
			`{"event_type":"interaction.completed","event_id":"evt-6","interaction":{"id":"`+tsPortStreamID+`","status":"completed"}}`))
	}}
	ts := srv.start(t)
	types, err := tsPortEventTypes(tsPortStream(t, context.Background(), ts.URL))
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}
	tsPortWantStrings(t, types, []string{"interaction.created", "step.start", "step.delta", "step.delta", "step.stop", "interaction.completed"})
	if len(srv.streams) != 2 {
		t.Fatalf("GET stream calls = %d, want 2", len(srv.streams))
	}
	if got := srv.streams[1].Get("last_event_id"); got != "evt-3" {
		t.Fatalf("second call last_event_id = %q, want evt-3", got)
	}
}

// TS: packages/google/src/interactions/stream-google-interactions.test.ts :: streamGoogleInteractionEvents > fires POST /interactions/{id}/cancel when the abort signal fires mid-stream
//
// Go idiom: the abort is the caller's context.
func TestTSPortStreamFiresCancelWhenAbortedMidStream(t *testing.T) {
	shortRetryDelay(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	srv := &tsPortStreamServer{handler: func(_ int, w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, tsPortSSE(`{"event_type":"interaction.created","event_id":"evt-1","interaction":{"id":"`+tsPortStreamID+`","status":"in_progress"}}`))
		w.(http.Flusher).Flush()
		select { // controlled-stream: held open, nothing more is written
		case <-r.Context().Done():
		case <-release:
		}
	}}
	ts := srv.start(t)
	ctx, abort := context.WithCancel(context.Background())
	st := tsPortStream(t, ctx, ts.URL)
	for { // first event arrives
		c, err := st.Next()
		if err != nil {
			t.Fatalf("Next before abort: %v", err)
		}
		if c.Type == provider.ChunkTypeRaw {
			break
		}
	}
	abort()
	done := make(chan error, 1)
	go func() {
		for {
			if _, err := st.Next(); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case err := <-done:
		if err == nil || errors.Is(err, io.EOF) {
			t.Fatalf("read after abort = %v, want an error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("read after abort did not fail")
	}
	deadline := time.Now().Add(2 * time.Second)
	for srv.cancelCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	if srv.cancelCount() != 1 || srv.cancels[0] != http.MethodPost {
		t.Fatalf("cancel calls = %v, want exactly one POST", srv.cancels)
	}
}

// TS: packages/google/src/interactions/stream-google-interactions.test.ts :: streamGoogleInteractionEvents > does not fire cancel when the stream completes normally
func TestTSPortStreamDoesNotCancelWhenCompletedNormally(t *testing.T) {
	shortRetryDelay(t)
	srv := &tsPortStreamServer{handler: func(_ int, w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, tsPortSSE(`{"event_type":"interaction.completed","event_id":"evt-1","interaction":{"id":"`+tsPortStreamID+`","status":"completed"}}`))
	}}
	ts := srv.start(t)
	st := tsPortStream(t, context.Background(), ts.URL)
	if _, err := tsPortEventTypes(st); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	_ = st.Close()
	time.Sleep(50 * time.Millisecond)
	if n := srv.cancelCount(); n != 0 {
		t.Fatalf("cancel calls = %d, want 0", n)
	}
}

// TS: packages/google/src/interactions/stream-google-interactions.test.ts :: streamGoogleInteractionEvents > errors out after maxRetries empty connections
func TestTSPortStreamErrorsAfterMaxRetriesEmptyConnections(t *testing.T) {
	shortRetryDelay(t)
	old := interactionsStreamMaxRetries
	interactionsStreamMaxRetries = 2 // TS maxRetries: 2
	t.Cleanup(func() { interactionsStreamMaxRetries = old })
	srv := &tsPortStreamServer{handler: func(int, http.ResponseWriter, *http.Request) {}}
	ts := srv.start(t)
	_, err := tsPortEventTypes(tsPortStream(t, context.Background(), ts.URL))
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "closed without producing any events") {
		t.Fatalf("err = %v, want /closed without producing any events/i", err)
	}
	if len(srv.streams) != 2 {
		t.Fatalf("GET stream calls = %d, want 2", len(srv.streams))
	}
}
