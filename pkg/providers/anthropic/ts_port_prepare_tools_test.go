package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of packages/anthropic/src/anthropic-prepare-tools.test.ts. An unset TS
// field (undefined) is an absent map key in the Go request maps.

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: prepareTools > does not add the strict-tool beta for providers that only support native final output
func TestTSPortPrepareToolsNoStrictBetaForNativeOutputOnly(t *testing.T) {
	r := prepareTools(prepareToolsOptions{
		tools:                    []types.Tool{{Name: "report", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}, Strict: types.BoolPtr(true)}},
		validator:                prompt.NewAnthropicCacheControlValidator(),
		supportsStructuredOutput: true, supportsStrictTools: false,
	})
	if len(r.betas) != 0 {
		t.Errorf("betas = %v, want none", r.betas)
	}
	if len(r.tools) == 0 {
		t.Fatal("no tools")
	}
	if _, ok := r.tools[0]["strict"]; ok {
		t.Errorf("tools[0] has strict: %v", r.tools[0])
	}
	if len(r.warnings) != 1 || r.warnings[0].Type != "unsupported" || r.warnings[0].Feature != "strict" {
		t.Errorf("warnings = %+v, want one unsupported/strict", r.warnings)
	}
}

func jsonEqual(t *testing.T, a, b interface{}) bool {
	t.Helper()
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: prepareTools > deferLoading for function tools > should not include defer_loading when not specified
func TestTSPortPrepareToolsNoDeferLoadingWhenUnset(t *testing.T) {
	r := prepareTools(prepareToolsOptions{
		tools:     []types.Tool{{Name: "testFunction", Description: "A test function", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}},
		validator: prompt.NewAnthropicCacheControlValidator(), supportsStructuredOutput: true, supportsStrictTools: true,
	})
	if len(r.tools) == 0 {
		t.Fatal("no tools")
	}
	if _, ok := r.tools[0]["defer_loading"]; ok {
		t.Errorf("tools[0] = %v has defer_loading", r.tools[0])
	}
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: prepareTools > allowedCallers for function tools (programmatic tool calling) > should not include allowed_callers when not specified
func TestTSPortPrepareToolsNoAllowedCallersWhenUnset(t *testing.T) {
	r := prepareTools(prepareToolsOptions{
		tools:     []types.Tool{{Name: "testFunction", Description: "A test function", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}},
		validator: prompt.NewAnthropicCacheControlValidator(), supportsStructuredOutput: true, supportsStrictTools: true,
	})
	if len(r.tools) == 0 {
		t.Fatal("no tools")
	}
	if _, ok := r.tools[0]["allowed_callers"]; ok {
		t.Errorf("tools[0] = %v has allowed_callers", r.tools[0])
	}
}

func tsToolOutputValid(t *testing.T, tool types.Tool, value string) {
	t.Helper()
	m, ok := tool.OutputSchema.(map[string]interface{})
	if !ok {
		t.Fatalf("tool %s has no output schema map: %T", tool.Name, tool.OutputSchema)
	}
	var v interface{}
	if err := json.Unmarshal([]byte(value), &v); err != nil {
		t.Fatal(err)
	}
	if err := schema.NewSimpleJSONSchema(m).Validator().Validate(v); err != nil {
		t.Errorf("validation failed: %v", err)
	}
}

const (
	tsFetchNullTitle   = `{"type":"web_fetch_result","url":"https://test.com","retrievedAt":"2025-12-08T20:46:31.114158","content":{"type":"document","title":null,"source":{"type":"text","mediaType":"text/plain","data":""}}}`
	tsFetchStringTitle = `{"type":"web_fetch_result","url":"https://test.com","retrievedAt":"2025-12-08T20:46:31.114158","content":{"type":"document","title":"Example Title","source":{"type":"text","mediaType":"text/plain","data":"Some content"}}}`
	tsSearchNullTitle  = `[{"url":"https://test.com","title":null,"pageAge":"April 30, 2025","encryptedContent":"EqgfCioIARgBIiQ3YTAwMjY1Mi1mZjM5LTQ1NGUtODgxNC1kNjNjNTk1ZWI3Y...","type":"web_search_result"}]`
	tsSearchStrTitle   = `[{"url":"https://test.com","title":"Test title","pageAge":"April 30, 2025","encryptedContent":"EqgfCioIARgBIiQ3YTAwMjY1Mi1mZjM5LTQ1NGUtODgxNC1kNjNjNTk1ZWI3Y...","type":"web_search_result"}]`
)

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: webFetch_20250910OutputSchema > should not fail validation when title is null
func TestTSPortWebFetch20250910OutputNullTitle(t *testing.T) {
	tsToolOutputValid(t, tools.WebFetch20250910(tools.WebFetch20260209Config{}), tsFetchNullTitle)
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: webFetch_20250910OutputSchema > should accept valid response with string title
func TestTSPortWebFetch20250910OutputStringTitle(t *testing.T) {
	tsToolOutputValid(t, tools.WebFetch20250910(tools.WebFetch20260209Config{}), tsFetchStringTitle)
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: webFetch_20260209OutputSchema > should not fail validation when title is null
func TestTSPortWebFetch20260209OutputNullTitle(t *testing.T) {
	tsToolOutputValid(t, tools.WebFetch20260209(tools.WebFetch20260209Config{}), tsFetchNullTitle)
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: webFetch_20260318OutputSchema > should not fail validation when title is null
func TestTSPortWebFetch20260318OutputNullTitle(t *testing.T) {
	// TS retrievedAt for this case is '2026-09-15T20:00:00Z'.
	v := `{"type":"web_fetch_result","url":"https://test.com","retrievedAt":"2026-09-15T20:00:00Z","content":{"type":"document","title":null,"source":{"type":"text","mediaType":"text/plain","data":""}}}`
	tsToolOutputValid(t, tools.WebFetch20260318(tools.WebFetch20260318Config{}), v)
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: webSearch_20250305OutputSchema > should not fail validation when title is null
func TestTSPortWebSearch20250305OutputNullTitle(t *testing.T) {
	tsToolOutputValid(t, tools.WebSearch20250305(tools.WebSearch20260209Config{}), tsSearchNullTitle)
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: webSearch_20250305OutputSchema > should accept valid response with string title
func TestTSPortWebSearch20250305OutputStringTitle(t *testing.T) {
	tsToolOutputValid(t, tools.WebSearch20250305(tools.WebSearch20260209Config{}), tsSearchStrTitle)
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: webSearch_20260209OutputSchema > should not fail validation when title is null
func TestTSPortWebSearch20260209OutputNullTitle(t *testing.T) {
	tsToolOutputValid(t, tools.WebSearch20260209(tools.WebSearch20260209Config{}), tsSearchNullTitle)
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: webSearch_20260318OutputSchema > should not fail validation when title is null
func TestTSPortWebSearch20260318OutputNullTitle(t *testing.T) {
	tsToolOutputValid(t, tools.WebSearch20260318(tools.WebSearch20260318Config{}), tsSearchNullTitle)
}

func tsResponseValid(t *testing.T, node zodlite.Node, frame string) {
	t.Helper()
	if msg := zodlite.ValidationMessage(node, frame); msg != "" {
		t.Errorf("validation failed: %s", msg)
	}
}

const tsFetchResponseTmpl = `{"type":"message","id":"123","model":"claude-3-5-sonnet-20241022","content":[{"type":"web_fetch_tool_result","tool_use_id":"srvtoolu_01234567890abcdef","content":{"type":"web_fetch_result","url":"https://test.com","retrieved_at":"2025-12-08T20:46:31.114158","content":{"type":"document","title":"Example Title","source":SOURCE}}}],"stop_reason":"end_turn","usage":{"input_tokens":100,"output_tokens":50}}`

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: anthropicResponseSchema - web_fetch_tool_result > should accept PDF response with base64 source
func TestTSPortResponseSchemaWebFetchPDFBase64(t *testing.T) {
	src := `{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjcNJeLjz9MNC"}`
	tsResponseValid(t, zAnthropicResponse, replaceSource(tsFetchResponseTmpl, src))
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: anthropicResponseSchema - web_fetch_tool_result > should accept text source in response
func TestTSPortResponseSchemaWebFetchTextSource(t *testing.T) {
	src := `{"type":"text","media_type":"text/plain","data":"content"}`
	tsResponseValid(t, zAnthropicResponse, replaceSource(tsFetchResponseTmpl, src))
}

func replaceSource(tmpl, src string) string {
	const marker = "SOURCE"
	for i := 0; i+len(marker) <= len(tmpl); i++ {
		if tmpl[i:i+len(marker)] == marker {
			return tmpl[:i] + src + tmpl[i+len(marker):]
		}
	}
	return tmpl
}

const tsFetchChunkTmpl = `{"type":"content_block_start","index":10,"content_block":{"type":"web_fetch_tool_result","tool_use_id":"srvtoolu_01234567890abcdef","content":{"type":"web_fetch_result","url":"https://test.com","retrieved_at":"2025-12-08T20:46:31.114158","content":{"type":"document","title":null,"source":SOURCE}}}}`

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: anthropicChunkSchema - web_fetch_tool_result > should accept base64 PDF source in streaming response
func TestTSPortChunkSchemaWebFetchPDFBase64(t *testing.T) {
	src := `{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjcNJeLjz9MNC"}`
	tsResponseValid(t, zAnthropicChunk, replaceSource(tsFetchChunkTmpl, src))
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: anthropicChunkSchema - web_fetch_tool_result > should accept text source in streaming response
func TestTSPortChunkSchemaWebFetchTextSource(t *testing.T) {
	src := `{"type":"text","media_type":"text/plain","data":"content"}`
	tsResponseValid(t, zAnthropicChunk, replaceSource(tsFetchChunkTmpl, src))
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: anthropicChunkSchema - shared batch content variants > accepts a string MCP tool result in a streaming content block
func TestTSPortChunkSchemaStringMCPToolResult(t *testing.T) {
	tsResponseValid(t, zAnthropicChunk, `{"content_block":{"content":"tool output","is_error":false,"tool_use_id":"mcp_123","type":"mcp_tool_result"},"index":0,"type":"content_block_start"}`)
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: anthropicChunkSchema - shared batch content variants > accepts opaque MCP tool result citations
func TestTSPortChunkSchemaOpaqueMCPCitations(t *testing.T) {
	tsResponseValid(t, zAnthropicChunk, `{"content_block":{"content":[{"citations":[{"reference":"opaque-reference","type":"future_citation_variant"}],"text":"tool output","type":"text"}],"is_error":false,"tool_use_id":"mcp_123","type":"mcp_tool_result"},"index":0,"type":"content_block_start"}`)
}

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: anthropicChunkSchema - shared batch content variants > accepts $type citation deltas
func TestTSPortChunkSchemaCitationDeltas(t *testing.T) {
	for _, tc := range []struct{ name, citation string }{
		{"content_block_location", `{"cited_text":"block","document_index":0,"document_title":null,"end_block_index":2,"file_id":null,"start_block_index":1,"type":"content_block_location"}`},
		{"search_result_location", `{"cited_text":"result","end_block_index":2,"search_result_index":0,"source":"https://example.com","start_block_index":1,"title":null,"type":"search_result_location"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tsResponseValid(t, zAnthropicChunk, `{"delta":{"citation":`+tc.citation+`,"type":"citations_delta"},"index":0,"type":"content_block_delta"}`)
		})
	}
}
