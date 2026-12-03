package acp

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func r116cbCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

// Not reached by this minimal turn: AskUserQuestionsSettings.ToNativeResponse
// (needs a submitted result; covered by TestBufferedQuestionResultToNativeResponsePanicSettlesTurn),
// MatchesNativeRequest (needs a buffered result), Settings.MintBridgeToken and
// CredentialForwarding (ignored by design), CredentialBrokering(Err) (needs a
// sandbox that supports request transformations).

// r116cbRun creates the harness from settings, starts a session, runs one
// turn that finishes at once, and destroys the session.
func r116cbRun(t *testing.T, s Settings) string {
	return r116cbCatch(func() string {
		srv := newServer(t, "tok", func(turn *bridgetest.Turn, _ map[string]any) {
			// reach the classifiers and the question mapping before the finish
			turn.Emit(map[string]any{"type": "acp-tool-call-candidate", "requestId": "req-1", "toolCall": map[string]any{"toolCallId": "tc-1", "title": "Run"}})
			turn.Emit(map[string]any{"type": "tool-call", "toolCallId": "tc-1", "toolName": "run", "input": "{}"})
			turn.Emit(map[string]any{"type": "acp-question-request", "requestId": "request-1", "nativeRequest": map[string]any{}})
			turn.Emit(finishFrame())
		})
		h, err := CreateACP(s)
		if err != nil {
			return fmt.Sprint("error: ", err)
		}
		var sandbox providerutils.SandboxSession = newFakeSandbox(srv)
		sess, err := h.DoStart(context.Background(), harness.StartOptions{SessionID: "s1", SessionWorkDir: "/w", SandboxSession: sandbox})
		if err != nil {
			return fmt.Sprint("error: ", err)
		}
		defer func() { _ = sess.DoDestroy(context.Background()) }()
		c, err := sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
		if err != nil {
			return fmt.Sprint("error: ", err)
		}
		select {
		case <-c.Done():
			return fmt.Sprint("completed, err=", c.Err())
		case <-time.After(10 * time.Second):
			return "turn never settled"
		}
	})
}

var r116cbTable = cbcell.Table{
	"Settings": {Zero: Settings{}, Run: func(t *testing.T, plug func(interface{})) string {
		s := testSettings()
		plug(&s)
		return r116cbRun(t, s)
	}},
	"AskUserQuestionsSettings": {Zero: AskUserQuestionsSettings{}, Run: func(t *testing.T, plug func(interface{})) string {
		a := AskUserQuestionsSettings{RequestMethod: "ask",
			IsNativeToolCall:     func(ToolCall) bool { return false },
			FromNativeRequest:    func(any, *ToolCall) *harness.ToolCallPart { return nil },
			MatchesNativeRequest: func(any, any) bool { return false },
		}
		plug(&a)
		s := testSettings()
		s.AskUserQuestions = &a
		return r116cbRun(t, s)
	}},
}

func TestR116crharnessACPCallbackCellChild(t *testing.T) { cbcell.Child(t, r116cbTable) }

func TestR116crharnessACPCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116cbTable, "TestR116crharnessACPCallbackCellChild")
}

func TestR116crharnessACPCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116cbTable, map[string]string{})
}
