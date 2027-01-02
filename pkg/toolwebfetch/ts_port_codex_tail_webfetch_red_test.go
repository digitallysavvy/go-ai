//go:build tsportred

package toolwebfetch

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > errors > propagates caller cancellation
func TestTSPortCodexTailWebFetchCallerCancellation(t *testing.T) {
	started := make(chan struct{})
	transport := &fakeTransport{handler: func(req *http.Request) (*http.Response, error) {
		close(started)
		<-req.Context().Done()
		return nil, context.Cause(req.Context())
	}}
	tool := newTool(t, Options{Transport: transport})
	watchdog, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancelCause(watchdog)
	defer cancel(nil)
	cause := errors.New("Cancelled")
	done := make(chan error, 1)
	go func() {
		_, err := tool.Execute(ctx, map[string]any{"url": "https://example.com/"}, types.ToolExecutionOptions{ToolCallID: "test-call"})
		done <- err
	}()
	select {
	case <-started:
		cancel(cause)
	case err := <-done:
		t.Fatalf("fetch completed before cancellation: %v", err)
	case <-watchdog.Done():
		t.Fatal("transport never received the request")
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "Cancelled") {
			t.Fatalf("fetch error = %v, want %v", err, cause)
		}
	case <-watchdog.Done():
		t.Fatal("canceled fetch did not return")
	}
}
