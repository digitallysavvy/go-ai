package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// prune-messages.test.ts, remaining cases (helpers and fixture 1 from
// ts_port_core9_prune_messages_test.go). TS `toolCalls: 'all'` is the
// single-rule list.

func pmReasoningFile(data string) types.ContentPart {
	return types.ReasoningFileContent{MediaType: "image/png", Data: []byte(data)}
}

func pmObjCall(id, name string) types.ContentPart {
	return types.ToolCallContent{ToolCallID: id, ToolName: name, Arguments: map[string]interface{}{}}
}

func pmRule(rule string) []PruneToolCallsRule { return []PruneToolCallsRule{{Type: rule}} }

func TestTSPortCore9b_PruneMessages(t *testing.T) {
	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > reasoning > all > should remove messages containing only reasoning text and files
	t.Run("reasoning-only message removed", func(t *testing.T) {
		got := pmPrune(t, []types.Message{assistantMsg(pmReasoning("Intermediate reasoning."), pmReasoningFile("reasoning-image"))}, PruneModelMessagesOptions{Reasoning: "all"})
		if len(got) != 0 {
			t.Fatalf("got %#v, want []", got)
		}
	})

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > reasoning > before-trailing-message > should prune reasoning files before the last message
	t.Run("reasoning files before last message", func(t *testing.T) {
		latest := func() types.Message {
			return assistantMsg(pmReasoning("Latest reasoning."), pmReasoningFile("latest-reasoning-image"), pmText("Latest answer."))
		}
		messages := []types.Message{
			assistantMsg(pmReasoning("Earlier reasoning."), pmReasoningFile("earlier-reasoning-image"), pmText("Earlier answer.")),
			latest(),
		}
		pmEqual(t, pmPrune(t, messages, PruneModelMessagesOptions{Reasoning: "before-last-message"}),
			[]types.Message{assistantMsg(pmText("Earlier answer.")), latest()})
	})

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > consecutive reasoning parts > should keep the reasoning group for a retained tool during selective pruning
	t.Run("reasoning group kept for retained tool", func(t *testing.T) {
		summary := func(text, item string) types.ContentPart {
			return types.ReasoningContent{Text: text, ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"itemId": item}}}
		}
		retained := func() []types.ContentPart {
			return []types.ContentPart{summary("Retained summary 0.", "rs_kept"), summary("Retained summary 1.", "rs_kept"), pmObjCall("call-kept", "keep-me")}
		}
		content := append([]types.ContentPart{summary("Removed summary 0.", "rs_removed"), summary("Removed summary 1.", "rs_removed"), pmObjCall("call-removed", "remove-me")}, retained()...)
		got := pmPrune(t, []types.Message{assistantMsg(content...)}, PruneModelMessagesOptions{ToolCalls: []PruneToolCallsRule{{Type: "all", Tools: []string{"remove-me"}}}})
		pmEqual(t, got, []types.Message{assistantMsg(retained()...)})
	})

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > consecutive reasoning parts > should retain the entire reasoning group when text follows a pruned tool call
	t.Run("reasoning group retained when text follows", func(t *testing.T) {
		got := pmPrune(t, []types.Message{assistantMsg(pmReasoning("First summary."), pmReasoningFile("reasoning-image"), pmObjCall("call-1", "remove-me"), pmText("Retained answer."))},
			PruneModelMessagesOptions{ToolCalls: pmRule("all")})
		pmEqual(t, got, []types.Message{assistantMsg(pmReasoning("First summary."), pmReasoningFile("reasoning-image"), pmText("Retained answer."))})
	})

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > consecutive reasoning parts > should retain a reasoning group without following content
	t.Run("reasoning group without following content", func(t *testing.T) {
		messages := []types.Message{assistantMsg(pmReasoning("First summary."), pmReasoning("Second summary."))}
		pmEqual(t, pmPrune(t, messages, PruneModelMessagesOptions{ToolCalls: pmRule("all")}),
			[]types.Message{assistantMsg(pmReasoning("First summary."), pmReasoning("Second summary."))})
	})

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > before-last-0-messages > should prune all tool calls, results, errors, and approvals
	t.Run("before-last-0-messages equals all", func(t *testing.T) {
		pmEqual(t, pmPrune(t, pmFixture1(), PruneModelMessagesOptions{ToolCalls: pmRule("before-last-0-messages")}),
			pmPrune(t, pmFixture1(), PruneModelMessagesOptions{ToolCalls: pmRule("all")}))
	})

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > all > should prune all tool calls, results, errors, and approvals
	t.Run("all on fixture 1", func(t *testing.T) {
		pmEqual(t, pmPrune(t, pmFixture1(), PruneModelMessagesOptions{ToolCalls: pmRule("all")}), []types.Message{
			pmUser,
			assistantMsg(pmReasoning("I have got the weather in Tokyo and Busan."), pmFinalText),
		})
	})

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > all > should prune reasoning whose following tool content was pruned
	t.Run("reasoning before pruned tool content", func(t *testing.T) {
		messages := []types.Message{assistantMsg(pmReasoning("Call the first tool."), pmObjCall("call-1", "remove-me"), pmReasoningFile("reasoning-image"), pmObjCall("call-2", "remove-me"))}
		if got := pmPrune(t, messages, PruneModelMessagesOptions{ToolCalls: pmRule("all")}); len(got) != 0 {
			t.Fatalf("got %#v, want []", got)
		}
		got := pmPrune(t, messages, PruneModelMessagesOptions{ToolCalls: pmRule("all"), EmptyMessages: "keep"})
		if len(got) != 1 || got[0].Role != types.RoleAssistant || len(got[0].Content) != 0 {
			t.Fatalf("got %#v, want one assistant message with empty content", got)
		}
	})

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > all > should retain reasoning followed by kept content
	t.Run("reasoning followed by kept content", func(t *testing.T) {
		messages := []types.Message{assistantMsg(
			pmReasoning("Only explains the removed tool."), pmObjCall("call-removed", "remove-me"),
			pmReasoning("Explains the retained tool."), pmObjCall("call-kept", "keep-me"),
			pmReasoning("Explains the retained text."), pmObjCall("call-before-text", "remove-me"),
			pmText("Retained answer."))}
		got := pmPrune(t, messages, PruneModelMessagesOptions{ToolCalls: []PruneToolCallsRule{{Type: "all", Tools: []string{"remove-me"}}}})
		pmEqual(t, got, []types.Message{assistantMsg(
			pmReasoning("Explains the retained tool."), pmObjCall("call-kept", "keep-me"),
			pmReasoning("Explains the retained text."), pmText("Retained answer."))})
	})

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > before-last-message > should prune tool calls and results from multi-turn conversation when last message has no tool calls
	t.Run("multi-turn before-last-message", func(t *testing.T) {
		ask := func(id, q string, opts ...interface{}) types.ContentPart {
			return types.ToolCallContent{ToolCallID: id, ToolName: "AskUserQuestion", Arguments: map[string]interface{}{"question": q, "options": opts}}
		}
		messages := []types.Message{
			userMsg("ask me a question"),
			assistantMsg(pmText("What can i help you with"), ask("toolu_01P9s4havAQSjDmS4eWT1N2V", "What would you like help with today?", "Tool 1 Option 1", "Tool 1 Option 2", "Tool 1 Option 3")),
			toolMsg(pmResult("toolu_01P9s4havAQSjDmS4eWT1N2V", "AskUserQuestion", types.ToolResultOutputText, "Something else")),
			assistantMsg(ask("toolu_01TMAuwWKLmBoQtx7K88dxsQ", "Ok what else?", "Tool 2 Option 1", "Tool 2 Option 2", "Tool 2 Option 3")),
			toolMsg(pmResult("toolu_01TMAuwWKLmBoQtx7K88dxsQ", "AskUserQuestion", types.ToolResultOutputText, "Other - I'll describe it")),
			assistantMsg(pmText("What would you like to discuss or work on?")),
			userMsg("never mind. lets end this conversation"),
			assistantMsg(pmText("ok, have a nice day")),
			userMsg("thank you"),
		}
		pmEqual(t, pmPrune(t, messages, PruneModelMessagesOptions{ToolCalls: pmRule("before-last-message")}), []types.Message{
			userMsg("ask me a question"),
			assistantMsg(pmText("What can i help you with")),
			assistantMsg(pmText("What would you like to discuss or work on?")),
			userMsg("never mind. lets end this conversation"),
			assistantMsg(pmText("ok, have a nice day")),
			userMsg("thank you"),
		})
	})

	tokyoCall := types.ToolCallContent{ToolCallID: "call-1", ToolName: "get-weather-tool-1", Arguments: map[string]interface{}{"city": "Tokyo"}}
	sunny := pmResult("call-1", "get-weather-tool-1", types.ToolResultOutputText, "sunny")
	selective := PruneModelMessagesOptions{ToolCalls: []PruneToolCallsRule{{Type: "all", Tools: []string{"get-weather-tool-2"}}}}

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > selective tool pruning with approvals (regression) > should prune the approval response together with its request and tool-call
	//
	// Input: the model messages TS convertToModelMessages builds from the UI
	// messages of the case (two output-available tool parts, the second with
	// an approved approval), written out as Go model messages.
	t.Run("approval response pruned with its request", func(t *testing.T) {
		messages := []types.Message{
			pmUser,
			assistantMsg(tokyoCall,
				types.ToolCallContent{ToolCallID: "call-2", ToolName: "get-weather-tool-2", Arguments: map[string]interface{}{"city": "Busan"}},
				types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-2"}),
			toolMsg(sunny,
				types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true},
				pmResult("call-2", "get-weather-tool-2", types.ToolResultOutputText, "rainy")),
		}
		got := pmPrune(t, messages, selective)
		pmEqual(t, got, []types.Message{pmUser, assistantMsg(tokyoCall), toolMsg(sunny)})
		requests := map[string]bool{}
		for _, m := range got {
			for _, p := range m.Content {
				if r, ok := p.(types.ToolApprovalRequestContent); ok {
					requests[r.ApprovalID] = true
				}
			}
		}
		for _, m := range got {
			for _, p := range m.Content {
				if r, ok := p.(types.ToolApprovalResponseContent); ok && !requests[r.ApprovalID] {
					t.Fatalf("orphaned approval response %q", r.ApprovalID)
				}
			}
		}
	})

	// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > selective tool pruning with approvals (regression) > should drop unresolved approval responses during selective pruning
	t.Run("unresolved approval response dropped", func(t *testing.T) {
		messages := []types.Message{
			pmUser,
			assistantMsg(tokyoCall),
			toolMsg(types.ToolApprovalResponseContent{ApprovalID: "unknown-approval", Approved: true}, sunny),
		}
		pmEqual(t, pmPrune(t, messages, selective), []types.Message{pmUser, assistantMsg(tokyoCall), toolMsg(sunny)})
	})
}
