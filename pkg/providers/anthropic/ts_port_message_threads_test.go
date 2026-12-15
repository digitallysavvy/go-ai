package anthropic

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of packages/anthropic/src/anthropic-message-threads.test.ts, reusing
// the r88prova helpers (the TS options, call() and test server). Each TS
// describe.each(['generate','stream']) is a subtest per method here.

func tsThreadRequests(s *r88provaServer) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

// TS: packages/anthropic/src/anthropic-message-threads.test.ts :: unsupported thread platform %s > rejects %s before making a request
func TestTSPortMessageThreadsRejectsUnsupportedPlatform(t *testing.T) {
	for _, name := range []string{"bedrock.anthropic.messages", "googleVertex.anthropic.messages"} {
		for _, method := range []string{"generate", "stream"} {
			t.Run(name+" "+method, func(t *testing.T) {
				no := false
				s := r88provaNewServer(t, r88provaTextResponse, r88provaTextEvents)
				// The TS test builds the model with only the provider string; Go carries
				// the platform's thread support in Config.SupportsMessageThreads, which
				// the bedrock and googlevertex Anthropic providers set to false.
				m, _ := New(Config{APIKey: "k", BaseURL: s.srv.URL, Name: name, SupportsMessageThreads: &no}).LanguageModel("claude-sonnet-4-6")
				_, _, _, err := r88provaThreadCall(t, method, m, s, r88provaThreadOptions(map[string]interface{}{"thread": map[string]interface{}{"type": "create"}}))
				var uf *providererrors.UnsupportedFunctionalityError
				if !errors.As(err, &uf) || uf.Error() != name+" does not support Anthropic message threads." {
					t.Fatalf("err = %v", err)
				}
				if n := tsThreadRequests(s); n != 0 {
					t.Fatalf("requests = %d, want 0", n)
				}
			})
		}
	}
}

// TS: packages/anthropic/src/anthropic-message-threads.test.ts :: message threads (%s) > rejects unsupported context management: %j
func TestTSPortMessageThreadsRejectsUnsupportedContextManagement(t *testing.T) {
	edit := func(typ string) map[string]interface{} {
		return map[string]interface{}{"contextManagement": map[string]interface{}{"edits": []interface{}{map[string]interface{}{"type": typ}}}}
	}
	cases := []map[string]interface{}{
		{"compaction": map[string]interface{}{"type": "summarize"}},
		edit("clear_tool_uses_20250919"), edit("clear_thinking_20251015"), edit("compact_20260112"),
	}
	for _, incompatible := range cases {
		for _, method := range []string{"generate", "stream"} {
			t.Run(fmt.Sprintf("%s %v", method, incompatible), func(t *testing.T) {
				s := r88provaNewServer(t, r88provaTextResponse, r88provaTextEvents)
				po := map[string]interface{}{"thread": map[string]interface{}{"type": "create"}}
				for k, v := range incompatible {
					po[k] = v
				}
				_, _, _, err := r88provaThreadCall(t, method, r88provaModel(t, s, "claude-sonnet-4-6"), s, r88provaThreadOptions(po))
				if err == nil || !strings.Contains(err.Error(), "message threads do not support") {
					t.Fatalf("err = %v, want it to contain 'message threads do not support'", err)
				}
				if n := tsThreadRequests(s); n != 0 {
					t.Fatalf("requests = %d, want 0", n)
				}
			})
		}
	}
}

// TS: packages/anthropic/src/anthropic-message-threads.test.ts :: message threads (%s) > rejects invalid thread options: %j
func TestTSPortMessageThreadsRejectsInvalidThreadOptions(t *testing.T) {
	cases := []map[string]interface{}{
		{"type": "continue"},
		{"type": "continue", "previousMessageId": ""},
		{"type": "invalid"},
	}
	for _, thread := range cases {
		for _, method := range []string{"generate", "stream"} {
			t.Run(fmt.Sprintf("%s %v", method, thread), func(t *testing.T) {
				s := r88provaNewServer(t, r88provaTextResponse, r88provaTextEvents)
				var m provider.LanguageModel = r88provaModel(t, s, "claude-sonnet-4-6")
				_, _, _, err := r88provaThreadCall(t, method, m, s, r88provaThreadOptions(map[string]interface{}{"thread": thread}))
				if err == nil {
					t.Fatal("invalid thread options accepted")
				}
				if n := tsThreadRequests(s); n != 0 {
					t.Fatalf("requests = %d, want 0", n)
				}
			})
		}
	}
}
