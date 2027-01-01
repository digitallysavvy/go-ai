package langchain

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// Ports of the adapter.test.ts toUIMessageStream cases that feed raw
// LangGraph tuples. Messages are the plain-object (RemoteGraph) form of the TS
// class instances: the adapter treats type "ai" and type "tool" objects the
// same as the instances. TS also reads the final UI message back through
// readUIMessageStream; that reducer is browser client code (out of scope), so
// the data it reads (tool inputs and outputs, provider metadata) is asserted
// on the emitted chunks instead.

// h4Chunks runs the adapter over events and returns the chunks normalised
// through JSON.
func h4Chunks(t *testing.T, events ...interface{}) []interface{} {
	t.Helper()
	ch := make(chan interface{}, len(events))
	for _, e := range events {
		ch <- e
	}
	close(ch)
	out, errs := ToUIMessageStreamFromAnyWithCallbacks(context.Background(), ch, nil)
	return jsonNormalize(t, collectOutputChunks(t, out, errs))
}

func h4JSON(t *testing.T, s string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("bad expectation JSON: %v", err)
	}
	return v
}

// h4Project keeps the chunks of the given types and, of each, "type" and the
// listed keys that are present (the TS tests map the chunks the same way).
func h4Project(chunks []interface{}, types []string, keys ...string) []interface{} {
	out := []interface{}{}
	for _, c := range chunks {
		chunk := c.(map[string]interface{})
		keep := false
		for _, ty := range types {
			keep = keep || chunk["type"] == ty
		}
		if !keep {
			continue
		}
		p := map[string]interface{}{"type": chunk["type"]}
		for _, k := range keys {
			if v, ok := chunk[k]; ok {
				p[k] = v
			}
		}
		out = append(out, p)
	}
	return out
}

func h4Equal(t *testing.T, got interface{}, want string) {
	t.Helper()
	if w := h4JSON(t, want); !reflect.DeepEqual(got, w) {
		gj, _ := json.Marshal(got)
		t.Fatalf("got  %s\nwant %s", gj, want)
	}
}

func h4List(items ...interface{}) []interface{} { return items }

func h4Tool(id, name, content string) map[string]interface{} {
	return h3Map("type", "tool", "tool_call_id", "call-reused", "content", content, "name", name, "id", id)
}

func h4AIToolCall(msgID, callID, name, args string) map[string]interface{} {
	return h3Map("type", "ai", "id", msgID, "content", "", "tool_call_chunks", h4List(
		h3Map("id", callID, "name", name, "args", args, "index", float64(0))))
}

func h4Messages(ns interface{}, msg map[string]interface{}, step float64, node string) []interface{} {
	meta := h3Map("langgraph_step", step)
	if node != "" {
		meta["langgraph_node"] = node
	}
	if ns == nil {
		return h4List("messages", h4List(msg, meta))
	}
	return h4List(ns, "messages", h4List(msg, meta))
}

var h4ToolEventTypes = []string{"tool-input-start", "tool-output-available"}

// TS: packages/langchain/src/adapter.test.ts :: toUIMessageStream > should preserve bare tool lifecycles when tool call ids repeat across steps
func TestTSPortH4BareToolLifecyclesRepeatAcrossSteps(t *testing.T) {
	chunks := h4Chunks(t,
		h4Messages(nil, h4Tool("tool-message-1", "first_tool", "first result"), 1, "tools"),
		h4Messages(nil, h4Tool("tool-message-2", "second_tool", "second result"), 2, "tools"))
	h4Equal(t, h4Project(chunks, h4ToolEventTypes, "toolCallId", "toolName", "output"), `[
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"first_tool"},
		{"type":"tool-output-available","toolCallId":"call-reused","output":"first result"},
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"second_tool"},
		{"type":"tool-output-available","toolCallId":"call-reused","output":"second result"}]`)
}

// TS: packages/langchain/src/adapter.test.ts :: toUIMessageStream > should preserve bare tool lifecycles when tool call ids repeat across namespaces
func TestTSPortH4BareToolLifecyclesRepeatAcrossNamespaces(t *testing.T) {
	first, second := h4List("tools:first"), h4List("tools:second")
	chunks := h4Chunks(t,
		h4Messages(first, h4Tool("tool-message-1", "first_tool", "first result"), 1, "tools"),
		h4Messages(second, h4Tool("tool-message-2", "second_tool", "second result"), 1, "tools"))
	h4Equal(t, h4Project(chunks, h4ToolEventTypes, "toolCallId", "toolName", "output", "providerMetadata"), `[
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"first_tool","providerMetadata":{"langchain":{"namespace":["tools:first"]}}},
		{"type":"tool-output-available","toolCallId":"call-reused","output":"first result","providerMetadata":{"langchain":{"namespace":["tools:first"]}}},
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"second_tool","providerMetadata":{"langchain":{"namespace":["tools:second"]}}},
		{"type":"tool-output-available","toolCallId":"call-reused","output":"second result","providerMetadata":{"langchain":{"namespace":["tools:second"]}}}]`)
}

// TS: packages/langchain/src/adapter.test.ts :: toUIMessageStream > should keep an unfinished tool call separate from a bare same-id lifecycle in another namespace
func TestTSPortH4UnfinishedToolCallSeparateFromBareLifecycleInOtherNamespace(t *testing.T) {
	first, second := h4List("tools:first"), h4List("tools:second")
	chunks := h4Chunks(t,
		h4Messages(first, h4AIToolCall("message-1", "call-reused", "first_tool", `{"query":"first"}`), 1, "model"),
		h4Messages(second, h4Tool("tool-message-2", "second_tool", "second result"), 1, "tools"))
	h4Equal(t, h4Project(chunks, h4ToolEventTypes, "toolCallId", "toolName", "output", "providerMetadata"), `[
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"first_tool","providerMetadata":{"langchain":{"namespace":["tools:first"]}}},
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"second_tool","providerMetadata":{"langchain":{"namespace":["tools:second"]}}},
		{"type":"tool-output-available","toolCallId":"call-reused","output":"second result","providerMetadata":{"langchain":{"namespace":["tools:second"]}}}]`)
}

// TS: packages/langchain/src/adapter.test.ts :: toUIMessageStream > should preserve repeated root tool lifecycles while child reasoning remains active
func TestTSPortH4RepeatedRootToolLifecyclesWhileChildReasoningActive(t *testing.T) {
	child := h4List("tools:child-call")
	reasoning := func(text string) map[string]interface{} {
		return h3Map("type", "ai", "id", "child-message", "content", h4List(h3Map("type", "reasoning", "reasoning", text)))
	}
	chunks := h4Chunks(t,
		h4Messages(h4List(), h4AIToolCall("root-message-1", "call-reused", "write_column", `{"column":"first"}`), 1, ""),
		h4Messages(child, reasoning("child before"), 1, ""),
		h4Messages(h4List(), h4AIToolCall("root-message-2", "call-reused", "deploy_creatives", `{"column":"second"}`), 2, ""),
		h4Messages(child, reasoning(" child after"), 1, ""))
	h4Equal(t, h4Project(chunks, []string{"tool-input-start"}, "toolCallId", "toolName"), `[
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"write_column"},
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"deploy_creatives"}]`)
	// What TS reads back from the final message parts.
	h4Equal(t, h4Project(chunks, []string{"tool-input-delta"}, "toolCallId", "inputTextDelta"), `[
		{"type":"tool-input-delta","toolCallId":"call-reused","inputTextDelta":"{\"column\":\"first\"}"},
		{"type":"tool-input-delta","toolCallId":"call-reused","inputTextDelta":"{\"column\":\"second\"}"}]`)
	var childReasoning []interface{}
	for _, c := range chunks {
		chunk := c.(map[string]interface{})
		switch chunk["type"] {
		case "reasoning-start", "reasoning-delta", "reasoning-end":
			if chunk["id"] == "child-message" {
				childReasoning = append(childReasoning, chunk)
			}
		}
	}
	meta := `"providerMetadata":{"langchain":{"namespace":["tools:child-call"]}}`
	h4Equal(t, childReasoning, `[
		{"type":"reasoning-start","id":"child-message",`+meta+`},
		{"type":"reasoning-delta","id":"child-message","delta":"child before",`+meta+`},
		{"type":"reasoning-delta","id":"child-message","delta":" child after",`+meta+`},
		{"type":"reasoning-end","id":"child-message",`+meta+`}]`)
}

// TS: packages/langchain/src/adapter.test.ts :: toUIMessageStream > should preserve repeated child tool lifecycles across child steps
func TestTSPortH4RepeatedChildToolLifecyclesAcrossChildSteps(t *testing.T) {
	child := h4List("tools:child-call")
	rootReasoning := func(text string) map[string]interface{} {
		return h3Map("type", "ai", "id", "root-message", "content", h4List(h3Map("type", "reasoning", "reasoning", text)))
	}
	chunks := h4Chunks(t,
		h4Messages(h4List(), rootReasoning("root before"), 1, ""),
		h4Messages(child, h4AIToolCall("child-message-1", "call-reused", "write_column", `{"column":"first"}`), 1, ""),
		h4Messages(child, h4AIToolCall("child-message-2", "call-reused", "deploy_creatives", `{"column":"second"}`), 2, ""),
		h4Messages(h4List(), rootReasoning(" root after"), 1, ""))
	meta := `"providerMetadata":{"langchain":{"namespace":["tools:child-call"]}}`
	h4Equal(t, h4Project(chunks, []string{"tool-input-start"}, "toolCallId", "toolName", "providerMetadata"), `[
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"write_column",`+meta+`},
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"deploy_creatives",`+meta+`}]`)
	h4Equal(t, h4Project(chunks, []string{"tool-input-delta"}, "toolCallId", "inputTextDelta"), `[
		{"type":"tool-input-delta","toolCallId":"call-reused","inputTextDelta":"{\"column\":\"first\"}"},
		{"type":"tool-input-delta","toolCallId":"call-reused","inputTextDelta":"{\"column\":\"second\"}"}]`)
	var rootReasoningChunks []interface{}
	for _, c := range chunks {
		chunk := c.(map[string]interface{})
		switch chunk["type"] {
		case "reasoning-start", "reasoning-delta", "reasoning-end":
			if chunk["id"] == "root-message" {
				rootReasoningChunks = append(rootReasoningChunks, chunk)
			}
		}
	}
	rootMeta := `"providerMetadata":{"langchain":{"namespace":[]}}`
	h4Equal(t, rootReasoningChunks, `[
		{"type":"reasoning-start","id":"root-message",`+rootMeta+`},
		{"type":"reasoning-delta","id":"root-message","delta":"root before",`+rootMeta+`},
		{"type":"reasoning-delta","id":"root-message","delta":" root after",`+rootMeta+`},
		{"type":"reasoning-end","id":"root-message",`+rootMeta+`}]`)
}

// TS: packages/langchain/src/adapter.test.ts :: toUIMessageStream > should preserve tool lifecycles when tool call ids repeat across steps
func TestTSPortH4ToolLifecyclesRepeatAcrossSteps(t *testing.T) {
	chunks := h4Chunks(t,
		h4Messages(nil, h4AIToolCall("message-1", "call-reused", "write_column", `{"column":"first"}`), 1, ""),
		h4Messages(nil, h4AIToolCall("message-2", "call-reused", "deploy_creatives", `{"column":"second"}`), 2, ""))
	h4Equal(t, h4Project(chunks, []string{"tool-input-start"}, "toolCallId", "toolName"), `[
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"write_column"},
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"deploy_creatives"}]`)
	h4Equal(t, h4Project(chunks, []string{"tool-input-delta"}, "toolCallId", "inputTextDelta"), `[
		{"type":"tool-input-delta","toolCallId":"call-reused","inputTextDelta":"{\"column\":\"first\"}"},
		{"type":"tool-input-delta","toolCallId":"call-reused","inputTextDelta":"{\"column\":\"second\"}"}]`)
}

// TS: packages/langchain/src/adapter.test.ts :: toUIMessageStream > should preserve values-recovered tool lifecycles when tool call ids repeat across steps
func TestTSPortH4ValuesRecoveredToolLifecyclesRepeatAcrossSteps(t *testing.T) {
	call := func(name, column string) map[string]interface{} {
		return h3Map("id", "call-reused", "name", name, "args", h3Map("column", column))
	}
	first, second := call("write_column", "first"), call("deploy_creatives", "second")
	streamed := func(id, name, args string) []interface{} {
		return h4List("messages", h4List(
			h3Map("id", id, "type", "ai", "content", "", "tool_call_chunks", h4List(h3Map("name", name, "args", args, "index", float64(0)))),
			h3Map("langgraph_step", float64(map[string]int{"message-1": 1, "message-2": 2}[id]))))
	}
	ai := func(id string, c map[string]interface{}) map[string]interface{} {
		return h3Map("id", id, "type", "ai", "content", "", "tool_calls", h4List(c))
	}
	chunks := h4Chunks(t,
		streamed("message-1", "write_column", `{"column":"first"}`),
		h4List("values", h3Map("messages", h4List(ai("message-1", first)))),
		streamed("message-2", "deploy_creatives", `{"column":"second"}`),
		h4List("values", h3Map("messages", h4List(
			ai("message-1", first),
			h3Map("id", "tool-message-1", "type", "tool", "content", "done", "tool_call_id", "call-reused"),
			ai("message-2", second)))))
	h4Equal(t, h4Project(chunks, []string{"tool-input-start", "tool-input-available"}, "toolCallId", "toolName"), `[
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"write_column"},
		{"type":"tool-input-available","toolCallId":"call-reused","toolName":"write_column"},
		{"type":"tool-input-start","toolCallId":"call-reused","toolName":"deploy_creatives"},
		{"type":"tool-input-available","toolCallId":"call-reused","toolName":"deploy_creatives"}]`)
	h4Equal(t, h4Project(chunks, []string{"tool-input-available"}, "toolCallId", "toolName", "input"), `[
		{"type":"tool-input-available","toolCallId":"call-reused","toolName":"write_column","input":{"column":"first"}},
		{"type":"tool-input-available","toolCallId":"call-reused","toolName":"deploy_creatives","input":{"column":"second"}}]`)
}
