package langchain

import "testing"

// TS key 881f5f1d3756
// TS: packages/langchain/src/utils.test.ts :: getMessageText > should extract text from AIMessageChunk
func TestTSPortCodexNaportLangChainMessageChunkText(t *testing.T) {
	chunk := map[string]interface{}{
		"lc":     1,
		"type":   "constructor",
		"id":     []interface{}{"langchain_core", "messages", "AIMessageChunk"},
		"kwargs": map[string]interface{}{"content": "Hello World"},
	}
	if got := messageText(chunk); got != "Hello World" {
		t.Fatalf("text = %q, want Hello World", got)
	}
}
