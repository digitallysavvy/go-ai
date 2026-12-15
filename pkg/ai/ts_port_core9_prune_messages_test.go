package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// prune-messages.test.ts. The TS fixtures and expected snapshots are rebuilt
// with the Go part types; where TS compares with an inline snapshot the Go
// test compares the full message list. Go idiom: toolCalls is a rule list
// (TS accepts a bare string for a single rule without tools).

func pmText(s string) types.ContentPart { return types.TextContent{Text: s} }
func pmReasoning(s string) types.ContentPart {
	return types.ReasoningContent{Text: s}
}
func pmCall(id, name, input string) types.ContentPart {
	return types.ToolCallContent{ToolCallID: id, ToolName: name, Input: input}
}
func pmResult(id, name string, typ types.ToolResultOutputType, value string) types.ContentPart {
	return types.ToolResultContent{ToolCallID: id, ToolName: name, Output: &types.ToolResultOutput{Type: typ, Value: value}}
}

var (
	pmUser      = types.Message{Role: types.RoleUser, Content: []types.ContentPart{pmText("Weather in Tokyo and Busan?")}}
	pmTokyo     = pmCall("call-1", "get-weather-tool-1", `{"city": "Tokyo"}`)
	pmBusan     = pmCall("call-2", "get-weather-tool-2", `{"city": "Busan"}`)
	pmApprovalR = types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-2"}
	pmApprovalA = types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true}
	pmSunny     = pmResult("call-1", "get-weather-tool-1", types.ToolResultOutputText, "sunny")
	pmFailed    = pmResult("call-2", "get-weather-tool-2", types.ToolResultOutputErrorText, "Error: Fetching weather data failed")
	pmFinalText = pmText("The weather in Tokyo is sunny. I could not get the weather in Busan.")
)

func pmFixture1() []types.Message {
	return []types.Message{
		pmUser,
		assistantMsg(pmReasoning("I need to get the weather in Tokyo and Busan."), pmTokyo, pmBusan, pmApprovalR),
		toolMsg(pmApprovalA, pmSunny, pmFailed),
		assistantMsg(pmReasoning("I have got the weather in Tokyo and Busan."), pmFinalText),
	}
}

func pmPrune(t *testing.T, messages []types.Message, o PruneModelMessagesOptions) []types.Message {
	t.Helper()
	out, err := PruneModelMessages(messages, o)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func pmEqual(t *testing.T, got, want []types.Message) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("messages = %#v\nwant      %#v", got, want)
	}
}

// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > reasoning > all > should prune all reasoning parts
func TestTSPortCore9_PruneReasoningAll(t *testing.T) {
	got := pmPrune(t, pmFixture1(), PruneModelMessagesOptions{Reasoning: "all"})
	pmEqual(t, got, []types.Message{
		pmUser,
		assistantMsg(pmTokyo, pmBusan, pmApprovalR),
		toolMsg(pmApprovalA, pmSunny, pmFailed),
		assistantMsg(pmFinalText),
	})
}

// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > reasoning > all > should prune reasoning files while preserving regular files and text
func TestTSPortCore9_PruneReasoningFilesKeepsFilesAndText(t *testing.T) {
	file := types.FileContent{MediaType: "image/png", Data: []byte("output-image")}
	messages := []types.Message{assistantMsg(
		pmReasoning("Intermediate reasoning."),
		types.ReasoningFileContent{MediaType: "image/png", Data: []byte("reasoning-image")},
		file, pmText("Final answer."))}
	original := []types.Message{assistantMsg(
		pmReasoning("Intermediate reasoning."),
		types.ReasoningFileContent{MediaType: "image/png", Data: []byte("reasoning-image")},
		file, pmText("Final answer."))}
	got := pmPrune(t, messages, PruneModelMessagesOptions{Reasoning: "all"})
	pmEqual(t, got, []types.Message{assistantMsg(file, pmText("Final answer."))})
	pmEqual(t, messages, original)
}

// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > reasoning > before-trailing-message > should prune the trailing message
func TestTSPortCore9_PruneReasoningBeforeLastMessage(t *testing.T) {
	got := pmPrune(t, pmFixture1(), PruneModelMessagesOptions{Reasoning: "before-last-message"})
	pmEqual(t, got, []types.Message{
		pmUser,
		assistantMsg(pmTokyo, pmBusan, pmApprovalR),
		toolMsg(pmApprovalA, pmSunny, pmFailed),
		assistantMsg(pmReasoning("I have got the weather in Tokyo and Busan."), pmFinalText),
	})
}

// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > consecutive reasoning parts > %s > should prune all %i reasoning summaries
func TestTSPortCore9_PruneConsecutiveReasoningSummaries(t *testing.T) {
	for _, rule := range []string{"all", "before-last-message", "before-last-2-messages"} {
		for _, count := range []int{2, 3} {
			t.Run(rule+"/"+string(rune('0'+count)), func(t *testing.T) {
				var parts []types.ContentPart
				for i := 0; i < count; i++ {
					parts = append(parts, types.ReasoningContent{Text: "summary " + string(rune('0'+i)), ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"itemId": "rs_1"}}})
				}
				parts = append(parts, pmCall("call-1", "remove-me", "{}"))
				messages := []types.Message{
					assistantMsg(parts...),
					toolMsg(pmResult("call-1", "remove-me", types.ToolResultOutputText, "Tool result.")),
					userMsg("Continue."),
					assistantMsg(pmText("Final answer.")),
				}
				got := pmPrune(t, messages, PruneModelMessagesOptions{ToolCalls: []PruneToolCallsRule{{Type: rule}}})
				pmEqual(t, got, messages[2:])
			})
		}
	}
}

// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > consecutive reasoning parts > should prune consecutive reasoning text and files with emptyMessages: %s
func TestTSPortCore9_PruneConsecutiveReasoningTextAndFiles(t *testing.T) {
	for _, empty := range []string{"remove", "keep"} {
		t.Run(empty, func(t *testing.T) {
			messages := []types.Message{assistantMsg(
				pmReasoning("Call the tool."),
				types.ReasoningFileContent{MediaType: "image/png", Data: []byte("reasoning-image")},
				pmCall("call-1", "remove-me", "{}"))}
			got := pmPrune(t, messages, PruneModelMessagesOptions{ToolCalls: []PruneToolCallsRule{{Type: "all"}}, EmptyMessages: empty})
			if empty == "keep" {
				if len(got) != 1 || got[0].Role != types.RoleAssistant || len(got[0].Content) != 0 {
					t.Fatalf("got %#v, want one assistant message with empty content", got)
				}
			} else if len(got) != 0 {
				t.Fatalf("got %#v, want no messages", got)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > before-last-message > should prune tool calls before last message
func TestTSPortCore9_PruneToolCallsBeforeLastMessage(t *testing.T) {
	messages := []types.Message{
		pmUser,
		assistantMsg(pmReasoning("I need to get the weather in Tokyo and Busan."), pmTokyo, pmBusan,
			types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1"}),
	}
	got := pmPrune(t, messages, PruneModelMessagesOptions{ToolCalls: []PruneToolCallsRule{{Type: "before-last-message"}}})
	pmEqual(t, got, messages)
}

// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > before-last-message > should retain the originating tool call for a pending approval response
func TestTSPortCore9_PruneRetainsOriginatingCallForPendingApproval(t *testing.T) {
	messages := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{pmText("Echo hello.")}},
		assistantMsg(pmCall("call-1", "echo", `{"value":"hello"}`), types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1"}),
		toolMsg(types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true}),
	}
	for name, rules := range map[string][]PruneToolCallsRule{
		"bare":       {{Type: "before-last-message"}},
		"with tools": {{Type: "before-last-message", Tools: []string{"echo"}}},
	} {
		t.Run(name, func(t *testing.T) {
			pmEqual(t, pmPrune(t, messages, PruneModelMessagesOptions{ToolCalls: rules}), messages)
		})
	}
}

// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > before-last-2-messages > should prune all tool calls, results, errors, and approvals
func TestTSPortCore9_PruneToolCallsBeforeLast2Messages(t *testing.T) {
	got := pmPrune(t, pmFixture1(), PruneModelMessagesOptions{ToolCalls: []PruneToolCallsRule{{Type: "before-last-2-messages"}}})
	pmEqual(t, got, pmFixture1())
}

// TS: packages/ai/src/generate-text/prune-messages.test.ts :: pruneMessages > toolCalls > two tool settings > should prune all tool calls, results, errors, and approvals
func TestTSPortCore9_PruneTwoToolSettings(t *testing.T) {
	got := pmPrune(t, pmFixture1(), PruneModelMessagesOptions{ToolCalls: []PruneToolCallsRule{
		{Type: "all", Tools: []string{"get-weather-tool-1"}},
		{Type: "before-last-2-messages", Tools: []string{"get-weather-tool-2"}},
	}})
	pmEqual(t, got, []types.Message{
		pmUser,
		assistantMsg(pmReasoning("I need to get the weather in Tokyo and Busan."), pmBusan, pmApprovalR),
		toolMsg(pmApprovalA, pmFailed),
		assistantMsg(pmReasoning("I have got the weather in Tokyo and Busan."), pmFinalText),
	})
}
