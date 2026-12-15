package acp

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
)

// The TS withGitHubCopilotGatewayModel wrapper is folded into the ACP adapter
// in Go: Settings.StreamStartFallbackModelID (the github-copilot adapter sets
// openai/gpt-5.5) fills in stream-start parts that report no model, for
// prompt and continued turns. These tests drive a github-copilot styled ACP
// harness over a bridgetest server.
//
// Go input difference: the TS fake emits exactly the given parts and returns;
// Go delivers them over a socket and the test ends the turn with a finish
// frame, which is stripped from the collected parts before comparing.
func tsGatewayHarness(t *testing.T) (harness.Harness, harness.Session, chan *bridgetest.Turn) {
	t.Helper()
	turnCh := make(chan *bridgetest.Turn, 1)
	srv := bridgetest.NewServer(bridgetest.Options{PublicKey: bridgeauthkeys.Testing().PublicKey, OnStart: func(tr *bridgetest.Turn, _ map[string]any) { turnCh <- tr }})
	t.Cleanup(srv.Close)
	h, err := CreateACP(testSettings(func(s *Settings) {
		s.HarnessID = "github-copilot"
		s.StreamStartFallbackModelID = "openai/gpt-5.5"
	}))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "session-1", SessionWorkDir: "/workspace/user-project", SandboxSession: newFakeSandbox(srv)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.DoDestroy(context.Background()) })
	return h, sess, turnCh
}

func tsGatewayParts(t *testing.T, kind string, frames ...map[string]any) []harness.StreamPart {
	t.Helper()
	_, sess, turnCh := tsGatewayHarness(t)
	var mu sync.Mutex
	var parts []harness.StreamPart
	collect := func(p harness.StreamPart) {
		mu.Lock()
		parts = append(parts, p)
		mu.Unlock()
	}
	var control harness.PromptControl
	var err error
	if kind == "prompt" {
		control, err = sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Hello"), Emit: collect})
	} else {
		if _, err = sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Hello"), Emit: func(harness.StreamPart) {}}); err != nil {
			t.Fatal(err)
		}
		control, err = sess.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{Emit: collect})
	}
	if err != nil {
		t.Fatal(err)
	}
	var live *bridgetest.Turn
	select {
	case live = <-turnCh:
	case <-time.After(5 * time.Second):
		t.Fatal("no start frame")
	}
	for _, f := range frames {
		live.Emit(f)
	}
	live.Emit(map[string]any{"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "stop"}, "totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}})
	select {
	case <-control.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not finish")
	}
	mu.Lock()
	defer mu.Unlock()
	var out []harness.StreamPart
	for _, p := range parts {
		if _, ok := p.(*harness.FinishPart); !ok {
			out = append(out, p)
		}
	}
	return out
}

func TestTSGatewayModel(t *testing.T) {
	// TS: packages/harness-github-copilot/src/github-copilot-gateway-model.test.ts :: withGitHubCopilotGatewayModel > fills in the gateway model when stream-start reports no model
	t.Run("fills in the gateway model when stream-start reports no model", func(t *testing.T) {
		got := tsGatewayParts(t, "prompt", map[string]any{"type": "stream-start"})
		if want := []harness.StreamPart{&harness.StreamStartPart{ModelID: "openai/gpt-5.5"}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("parts = %#v, want %#v", got, want)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-gateway-model.test.ts :: withGitHubCopilotGatewayModel > keeps a model reported by the ACP bridge
	t.Run("keeps a model reported by the ACP bridge", func(t *testing.T) {
		got := tsGatewayParts(t, "prompt", map[string]any{"type": "stream-start", "modelId": "claude-sonnet-5"})
		if want := []harness.StreamPart{&harness.StreamStartPart{ModelID: "claude-sonnet-5"}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("parts = %#v, want %#v", got, want)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-gateway-model.test.ts :: withGitHubCopilotGatewayModel > fills in the gateway model for continued turns
	t.Run("fills in the gateway model for continued turns", func(t *testing.T) {
		got := tsGatewayParts(t, "continue", map[string]any{"type": "stream-start"})
		if want := []harness.StreamPart{&harness.StreamStartPart{ModelID: "openai/gpt-5.5"}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("parts = %#v, want %#v", got, want)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-gateway-model.test.ts :: withGitHubCopilotGatewayModel > forwards other parts unchanged
	t.Run("forwards other parts unchanged", func(t *testing.T) {
		got := tsGatewayParts(t, "prompt", map[string]any{"type": "text-start", "id": "text-1"})
		// The finish that ends the Go turn also closes the open text block with a
		// synthesized text-end (block boundary); the TS fake has no finish.
		if want := []harness.StreamPart{&harness.TextStartPart{ID: "text-1"}, &harness.TextEndPart{ID: "text-1"}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("parts = %#v, want %#v", got, want)
		}
	})
	// TS: packages/harness-github-copilot/src/github-copilot-gateway-model.test.ts :: withGitHubCopilotGatewayModel > preserves the wrapped harness and session properties
	t.Run("preserves the wrapped harness and session properties", func(t *testing.T) {
		h, sess, _ := tsGatewayHarness(t)
		if h.HarnessID() != "github-copilot" || sess.SessionID() != "session-1" || sess.IsResume() {
			t.Fatalf("harnessId %q, sessionId %q, isResume %v", h.HarnessID(), sess.SessionID(), sess.IsResume())
		}
	})
}
