package mcp

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// r120integAbortText is a value that is not http.ErrAbortHandler but prints
// exactly like it (the text comparison of the migration took it for the
// sentinel).
type r120integAbortText struct{}

func (r120integAbortText) String() string { return http.ErrAbortHandler.Error() }

// r120integServe runs the webhook with a Store whose Get panics with v and
// returns what ServeHTTP itself panicked with (nil: it returned), the status
// and the OnError calls.
func r120integServe(v interface{}) (raised interface{}, status int, onError []string) {
	h := &mcpEventWebhook{opts: MCPEventWebhookOptions{Store: r119Store{v: v}, OnError: func(err error) { onError = append(onError, err.Error()) }}}
	req := httptest.NewRequest(http.MethodPost, "/?"+MCPEventCallbackKey+"=k", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-MCP-Subscription-Id", "id")
	rec := httptest.NewRecorder()
	func() {
		defer func() { raised = recover() }()
		h.ServeHTTP(rec, req)
	}()
	return raised, rec.Code, onError
}

// Round 120 integration: the event webhook re-panics net/http's own abort
// sentinel http.ErrAbortHandler (identity, guard.Fault.ValueIs), so net/http
// aborts the connection as before; every other panic value of a caller
// callback is a failed delivery (503 + OnError), never re-raised, even one
// whose text is the sentinel's text or that wraps the sentinel.
func TestR120integWebhookReraisesOnlyAbortHandler(t *testing.T) {
	raised, _, onErr := r120integServe(http.ErrAbortHandler)
	if raised != http.ErrAbortHandler {
		t.Fatalf("http.ErrAbortHandler: ServeHTTP raised %v, want the sentinel itself", raised)
	}
	if len(onErr) != 0 {
		t.Errorf("http.ErrAbortHandler: OnError called %v (an abort is not a failed delivery)", onErr)
	}

	others := []struct {
		name string
		v    interface{}
	}{
		{"same-text-error", errors.New(http.ErrAbortHandler.Error())},
		{"same-text-string", http.ErrAbortHandler.Error()},
		{"same-text-stringer", r120integAbortText{}},
		{"wrapped-sentinel", fmt.Errorf("wrapped: %w", http.ErrAbortHandler)},
		{"other-error", errors.New("boom")},
	}
	for _, pv := range panicvals.All() {
		others = append(others, struct {
			name string
			v    interface{}
		}{"panicvals/" + pv.Name, pv.V})
	}
	for _, c := range others {
		raised, status, onErr := r120integServe(c.v)
		if raised != nil {
			t.Errorf("%s: ServeHTTP re-raised %v; only http.ErrAbortHandler may be", c.name, raised)
			continue
		}
		if status != http.StatusServiceUnavailable {
			t.Errorf("%s: status %d, want 503 (a failed delivery)", c.name, status)
		}
		if len(onErr) != 1 {
			t.Errorf("%s: OnError called %d times, want 1", c.name, len(onErr))
		}
	}
}
