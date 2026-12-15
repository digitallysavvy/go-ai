package vercel

// Port of "rejects when the current session policy cannot be inspected" of
// vercel-network-policy-response-rules.test.ts. TS mocks sandbox.listSessions;
// Go lists the sessions through the real Sandbox (an in-memory HTTP server),
// so the lookup of the current session in the listing is product code under
// test as well as the manager.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TS: packages/sandbox-vercel/src/vercel-network-policy-response-rules.test.ts :: Vercel network policy response rules > rejects when the current session policy cannot be inspected: $sessions
func TestTSVercelResponseRulesRejectsUninspectableSessionPolicy(t *testing.T) {
	const meta = `"memory":2048,"vcpus":1,"region":"iad1","timeout":120000,"status":"running","requestedAt":1,"createdAt":1,"updatedAt":1,"cwd":"/vercel/sandbox"`
	for _, tc := range []struct{ name, sessions string }{
		{"no sessions", ``},
		{"only another session with a policy", `{"id":"other-session",` + meta + `,"networkPolicy":{"mode":"custom"}}`},
		{"the current session without a policy", `{"id":"session",` + meta + `}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var writes []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					mu.Lock()
					writes = append(writes, r.Method+" "+r.URL.Path)
					mu.Unlock()
					w.WriteHeader(500)
					return
				}
				_, _ = w.Write([]byte(`{"sessions":[` + tc.sessions + `],"pagination":{"count":0,"next":null}}`))
			}))
			defer srv.Close()
			body := `{"sandbox":{"name":"sb","persistent":false,"currentSessionId":"session","status":"running"},` +
				`"session":{"id":"session","cwd":"/vercel/sandbox","status":"running","timeout":120000,"networkPolicy":{"mode":"custom","allowedDomains":["registry.npmjs.org","example.com"]}},"routes":[]}`
			var resp sandboxAndSessionResponse
			if err := json.Unmarshal([]byte(body), &resp); err != nil {
				t.Fatal(err)
			}
			sbx := newSandboxFromResponse(NewAPIClient(srv.URL, Credentials{Token: "t", TeamID: "team", ProjectID: "p"}), &resp)
			err := NewNetworkSession(sbx, false).AddRequestTransformations(context.Background(), r85toolsTransformations)
			if err == nil || !strings.Contains(err.Error(), "could not be inspected") {
				t.Fatalf("err = %v, want it to say the policy could not be inspected", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(writes) != 0 {
				t.Fatalf("update requests sent: %v", writes)
			}
		})
	}
}
