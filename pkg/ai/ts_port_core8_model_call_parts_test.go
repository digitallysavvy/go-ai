package ai

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tsp8Of(parts []provider.StreamChunk, ct provider.ChunkType) []provider.StreamChunk {
	var out []provider.StreamChunk
	for _, p := range parts {
		if p.Type == ct {
			out = append(out, p)
		}
	}
	return out
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > stream-start parts > should convert stream-start to init-model-call
func TestTSPortCore8_StreamStartWarnings(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{}, 0, tsp8Chunks(
		provider.StreamChunk{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{
			{Type: "compatibility", Feature: "tool-approval", Details: "approval fallback is being used"},
			{Type: "other", Message: "custom warning"},
		}},
		tsp8Finish(types.FinishReasonStop, "stop"),
	))
	want := []types.Warning{
		{Type: "compatibility", Feature: "tool-approval", Details: "approval fallback is being used"},
		{Type: "other", Message: "custom warning"},
	}
	if got := run.Result.Warnings(); !reflect.DeepEqual(got, want) {
		t.Fatalf("warnings = %+v, want %+v", got, want)
	}
	if len(run.Ends) != 1 || run.Ends[0].FinishReason != types.FinishReasonStop || run.Result.RawFinishReason() != "stop" {
		t.Fatalf("ends = %+v raw = %q", run.Ends, run.Result.RawFinishReason())
	}
	tsp8CheckEmptyEnd(t, run.Ends[0], run.Ends[0].ResponseID)
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > text parts > should convert text to delta
func TestTSPortCore8_TextToDelta(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{}, 0, tsp8Chunks(
		provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "1"},
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: "text"},
		provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "1"},
		tsp8Finish(types.FinishReasonStop, "stop"),
	))
	want := []string{"start", "start-step", "text-start:1", "text-delta:1:text", "text-end:1", "finish-step:stop", "finish:stop"}
	if got := tsp8Names(run.Parts); !reflect.DeepEqual(got, want) {
		t.Fatalf("parts = %v, want %v", got, want)
	}
	d := tsp8Of(run.Parts, provider.ChunkTypeText)
	if len(d) != 1 || d[0].ID != "1" || d[0].Text != "text" || len(d[0].ProviderMetadata) != 0 {
		t.Fatalf("delta = %+v", d)
	}
	p := run.Ends[0].Performance
	if p.ResponseTimeMs != 0 || p.EffectiveOutputTokensPerSecond != 0 || p.EffectiveTotalTokensPerSecond != 0 || p.TimeBetweenOutputChunksMs != nil ||
		p.InputTokensPerSecond == nil || *p.InputTokensPerSecond != 0 || p.OutputTokensPerSecond == nil || *p.OutputTokensPerSecond != 0 || p.TimeToFirstOutputMs == nil || *p.TimeToFirstOutputMs != 0 {
		t.Fatalf("performance = %+v", p)
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > reasoning parts > should convert text to delta
func TestTSPortCore8_ReasoningToDelta(t *testing.T) {
	// The TS stream has no finish part; Go ends such a step with an
	// incomplete-stream error after the reasoning parts were forwarded.
	run := tsp8Go(t, StreamTextOptions{}, 0, tsp8Chunks(
		provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "1"},
		provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: "1", Reasoning: "text"},
		provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "1"},
	))
	rs := tsp8Of(run.Parts, provider.ChunkTypeReasoningStart)
	rd := tsp8Of(run.Parts, provider.ChunkTypeReasoning)
	re := tsp8Of(run.Parts, provider.ChunkTypeReasoningEnd)
	if len(rs) != 1 || rs[0].ID != "1" || len(rd) != 1 || rd[0].ID != "1" || rd[0].Reasoning != "text" || len(rd[0].ProviderMetadata) != 0 || len(re) != 1 || re[0].ID != "1" {
		t.Fatalf("reasoning parts: %+v %+v %+v", rs, rd, re)
	}
}

func tsp8FileParts(t *testing.T, file provider.StreamChunk, opts StreamTextOptions) *tsp8Run {
	t.Helper()
	return tsp8Go(t, opts, 0, tsp8Chunks(file, tsp8Finish(types.FinishReasonStop, "stop")))
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > file parts > should use GeneratedFile
func TestTSPortCore8_FileToGeneratedFile(t *testing.T) {
	run := tsp8FileParts(t, provider.StreamChunk{Type: provider.ChunkTypeFile, GeneratedFileContent: &types.GeneratedFileContent{
		MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "SGVsbG8gV29ybGQ="}}}, StreamTextOptions{})
	f := tsp8Of(run.Parts, provider.ChunkTypeFile)
	if len(f) != 1 || f[0].GeneratedFileContent == nil {
		t.Fatalf("file parts = %+v", f)
	}
	g := f[0].GeneratedFileContent
	if g.MediaType != "text/plain" || g.FileData.Type != types.FileDataTypeData || g.FileData.DataString != "SGVsbG8gV29ybGQ=" || len(f[0].ProviderMetadata) != 0 {
		t.Fatalf("file = %+v", g)
	}
	if len(run.Ends) != 1 || run.Ends[0].FinishReason != types.FinishReasonStop {
		t.Fatalf("ends = %+v", run.Ends)
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > file parts > should use GeneratedFile with providerMetadata
func TestTSPortCore8_FileWithProviderMetadata(t *testing.T) {
	run := tsp8FileParts(t, provider.StreamChunk{Type: provider.ChunkTypeFile, ProviderMetadata: json.RawMessage(`{"testProvider":{"signature":"test-signature"}}`),
		GeneratedFileContent: &types.GeneratedFileContent{MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte("Hello World")}}}, StreamTextOptions{})
	f := tsp8Of(run.Parts, provider.ChunkTypeFile)
	if len(f) != 1 || f[0].GeneratedFileContent == nil {
		t.Fatalf("file parts = %+v", f)
	}
	g := f[0].GeneratedFileContent
	if g.MediaType != "text/plain" || string(g.FileData.Data) != "Hello World" || string(f[0].ProviderMetadata) != `{"testProvider":{"signature":"test-signature"}}` {
		t.Fatalf("file = %+v metadata = %s", g, f[0].ProviderMetadata)
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > file parts > should download HTTPS %s parts
func TestTSPortCore8_DownloadHTTPSFileParts(t *testing.T) {
	for _, typ := range []provider.ChunkType{provider.ChunkTypeFile, provider.ChunkTypeReasoningFile} {
		t.Run(string(typ), func(t *testing.T) {
			var mu sync.Mutex
			var reqs []DownloadRequest
			download := func(_ context.Context, r []DownloadRequest) ([]*DownloadResult, error) {
				mu.Lock()
				reqs = append(reqs, r...)
				mu.Unlock()
				out := make([]*DownloadResult, len(r))
				for i := range r {
					out[i] = &DownloadResult{Data: []byte("Hello World"), MediaType: "text/plain"}
				}
				return out, nil
			}
			fd := types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/generated.txt"}
			chunk := provider.StreamChunk{Type: typ}
			if typ == provider.ChunkTypeFile {
				chunk.GeneratedFileContent = &types.GeneratedFileContent{MediaType: "text/plain", FileData: fd}
			} else {
				chunk.ReasoningFileContent = &types.ReasoningFileContent{MediaType: "text/plain", FileData: fd}
			}
			run := tsp8FileParts(t, chunk, StreamTextOptions{ExperimentalDownload: download})
			ps := tsp8Of(run.Parts, typ)
			if len(ps) != 1 {
				t.Fatalf("parts = %+v", tsp8Names(run.Parts))
			}
			var data []byte
			if typ == provider.ChunkTypeFile {
				data = ps[0].GeneratedFileContent.Data
				if len(data) == 0 {
					data = ps[0].GeneratedFileContent.FileData.Data
				}
			} else {
				data = ps[0].ReasoningFileContent.Data
				if len(data) == 0 {
					data = ps[0].ReasoningFileContent.FileData.Data
				}
			}
			if string(data) != "Hello World" {
				t.Fatalf("data = %q", data)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(reqs) != 1 || reqs[0].URL != "https://example.com/generated.txt" {
				t.Fatalf("download requests = %+v", reqs)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > custom parts > should forward custom parts
func TestTSPortCore8_ForwardCustomParts(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{}, 0, tsp8Chunks(
		provider.StreamChunk{Type: provider.ChunkTypeCustom, CustomContent: &types.CustomContent{Kind: "openai.compaction", ProviderMetadata: json.RawMessage(`{"openai":{"itemId":"cmp_123"}}`)}},
		tsp8Finish(types.FinishReasonStop, "stop"),
	))
	c := tsp8Of(run.Parts, provider.ChunkTypeCustom)
	if len(c) != 1 || c[0].CustomContent == nil || c[0].CustomContent.Kind != "openai.compaction" || string(c[0].CustomContent.ProviderMetadata) != `{"openai":{"itemId":"cmp_123"}}` {
		t.Fatalf("custom parts = %+v", c)
	}
}

func tsp8ProviderTool(name, id, prop string) types.Tool {
	return types.Tool{Name: name, Type: types.ToolTypeProviderDefined, ProviderID: id, ProviderExecuted: true,
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{prop: map[string]interface{}{"type": "string"}}, "required": []interface{}{prop}}}
}

func tsp8ProviderCall(id, name, raw string, args map[string]interface{}) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: name, RawArguments: raw, Arguments: args, ProviderExecuted: true, ProviderExecutedSet: true}}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > tool-call parts > should not synthesize a client tool error for an invalid provider-executed tool call
func TestTSPortCore8_InvalidProviderExecutedCallNoSyntheticError(t *testing.T) {
	isErr := true
	providerErr := map[string]interface{}{"type": "web_search_tool_result_error", "errorCode": "invalid_tool_input"}
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tsp8ProviderTool("web_search", "test.web_search", "query")}}, 0, tsp8Chunks(
		tsp8ProviderCall("call-1", "web_search", "{}", nil),
		provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "web_search", ProviderExecuted: true, IsError: &isErr, Result: providerErr}},
		tsp8Finish(types.FinishReasonToolCalls, "tool_use"),
	))
	calls := tsp8Of(run.Parts, provider.ChunkTypeToolCall)
	if len(calls) != 1 {
		t.Fatalf("parts = %v", tsp8Names(run.Parts))
	}
	c := calls[0].ToolCall
	if !c.Invalid || !c.Dynamic || !c.ProviderExecuted || c.ID != "call-1" || c.ToolName != "web_search" || len(c.Arguments) != 0 || c.Title != "" {
		t.Fatalf("tool-call = %+v", c)
	}
	if c.Error == nil || !IsInvalidToolInputError(c.Error) {
		t.Fatalf("tool-call error = %#v, want InvalidToolInputError", c.Error)
	}
	// Exactly one tool-error (the provider's), no client-side synthesized one.
	var errs []types.ToolResult
	for _, p := range run.Parts {
		if p.ToolResult != nil && p.ToolResult.IsError != nil && *p.ToolResult.IsError {
			errs = append(errs, *p.ToolResult)
		}
	}
	if len(errs) != 1 {
		t.Fatalf("tool-error parts = %+v; parts = %v", errs, tsp8Names(run.Parts))
	}
	e := errs[0]
	if !e.ProviderExecuted || e.ToolCallID != "call-1" || e.ToolName != "web_search" || !reflect.DeepEqual(e.Result, providerErr) {
		t.Fatalf("tool-error = %+v", e)
	}
	if run.Ends[0].FinishReason != types.FinishReasonToolCalls {
		t.Fatalf("end = %+v", run.Ends[0])
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > tool-call parts > should try to repair tool call when the tool name is not found
func TestTSPortCore8_RepairToolCallNameNotFound(t *testing.T) {
	var repairs []ToolCallRepairOptions
	run := tsp8Go(t, StreamTextOptions{
		Tools: []types.Tool{{Name: "correctTool", Parameters: tsp8Weather().Parameters}},
		RepairToolCall: func(_ context.Context, o ToolCallRepairOptions) (*types.ToolCall, error) {
			repairs = append(repairs, o)
			c := o.ToolCall
			c.ToolName = "correctTool"
			return &c, nil
		},
	}, 0, tsp8Chunks(
		provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "unknownTool", RawArguments: `{ "value": "test" }`}},
		tsp8Finish(types.FinishReasonStop, "stop"),
	))
	if len(repairs) != 1 {
		t.Fatalf("repair calls = %d", len(repairs))
	}
	var nst *NoSuchToolError
	if !errors.As(repairs[0].Error, &nst) {
		t.Fatalf("repair error = %#v, want NoSuchToolError", repairs[0].Error)
	}
	if rc := repairs[0].ToolCall; rc.ID != "call-1" || rc.ToolName != "unknownTool" || rc.RawArguments != `{ "value": "test" }` {
		t.Fatalf("repair tool call = %+v", rc)
	}
	calls := tsp8Of(run.Parts, provider.ChunkTypeToolCall)
	if len(calls) != 1 {
		t.Fatalf("parts = %v", tsp8Names(run.Parts))
	}
	c := calls[0].ToolCall
	if c.ID != "call-1" || c.ToolName != "correctTool" || !reflect.DeepEqual(c.Arguments, map[string]interface{}{"value": "test"}) || c.Invalid || c.ProviderExecuted || c.Title != "" || len(c.ProviderMetadata) != 0 {
		t.Fatalf("tool-call = %+v", c)
	}
	if len(run.Ends) != 1 || run.Ends[0].FinishReason != types.FinishReasonStop {
		t.Fatalf("ends = %+v", run.Ends)
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > tool-approval-request parts > should emit error when tool call is not found for provider approval request
func TestTSPortCore8_ApprovalRequestToolCallNotFound(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{}, 0, tsp8Chunks(
		provider.StreamChunk{Type: provider.ChunkTypeToolApprovalRequest, ToolApprovalRequest: &types.ToolApprovalRequestContent{ApprovalID: "mcp-approval-1", ToolCallID: "non-existent-call"}},
		tsp8Finish(types.FinishReasonStop, ""),
	))
	errParts := tsp8Of(run.Parts, provider.ChunkTypeError)
	if len(errParts) != 1 || errParts[0].Err == nil {
		t.Fatalf("parts = %v", tsp8Names(run.Parts))
	}
	var nf *ToolCallNotFoundForApprovalError
	if !errors.As(errParts[0].Err, &nf) || nf.ToolCallID != "non-existent-call" || nf.ApprovalID != "mcp-approval-1" ||
		errParts[0].Err.Error() != `Tool call "non-existent-call" not found for approval request "mcp-approval-1".` {
		t.Fatalf("error = %#v", errParts[0].Err)
	}
	if n := len(tsp8Of(run.Parts, provider.ChunkTypeToolApprovalRequest)); n != 0 {
		t.Fatalf("approval request parts = %d, want 0", n)
	}
	if len(run.Ends) != 1 || run.Ends[0].FinishReason != types.FinishReasonStop {
		t.Fatalf("ends = %+v", run.Ends)
	}
}

func tsp8CheckApproval(t *testing.T, p provider.StreamChunk, approvalID, callID, name string, args map[string]interface{}) {
	t.Helper()
	r := p.ToolApprovalRequest
	if r == nil || r.ApprovalID != approvalID || r.ToolCallID != callID {
		t.Fatalf("approval request = %+v", r)
	}
	c := r.ToolCall
	if c.ID != callID || c.ToolName != name || !reflect.DeepEqual(c.Arguments, args) || !c.ProviderExecuted || c.Title != "" || len(c.ProviderMetadata) != 0 {
		t.Fatalf("approval request toolCall = %+v", c)
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > tool-approval-request parts > should forward provider-emitted tool-approval-request with the correct tool call
func TestTSPortCore8_ForwardProviderApprovalRequest(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tsp8ProviderTool("mcp_tool", "mcp.mcp_tool", "query")}}, 0, tsp8Chunks(
		tsp8ProviderCall("mcp-call-1", "mcp_tool", `{ "query": "test" }`, nil),
		provider.StreamChunk{Type: provider.ChunkTypeToolApprovalRequest, ToolApprovalRequest: &types.ToolApprovalRequestContent{ApprovalID: "mcp-approval-1", ToolCallID: "mcp-call-1"}},
		tsp8Finish(types.FinishReasonToolCalls, ""),
	))
	calls := tsp8Of(run.Parts, provider.ChunkTypeToolCall)
	reqs := tsp8Of(run.Parts, provider.ChunkTypeToolApprovalRequest)
	if len(calls) != 1 || len(reqs) != 1 || calls[0].ToolCall.ID != "mcp-call-1" || !calls[0].ToolCall.ProviderExecuted {
		t.Fatalf("parts = %v", tsp8Names(run.Parts))
	}
	tsp8CheckApproval(t, reqs[0], "mcp-approval-1", "mcp-call-1", "mcp_tool", map[string]interface{}{"query": "test"})
	if run.Ends[0].FinishReason != types.FinishReasonToolCalls {
		t.Fatalf("end = %+v", run.Ends[0])
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > tool-approval-request parts > should handle multiple provider-executed tool calls with approval requests
func TestTSPortCore8_MultipleProviderApprovalRequests(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{
		tsp8ProviderTool("mcp_search", "mcp.mcp_search", "query"), tsp8ProviderTool("mcp_execute", "mcp.mcp_execute", "command")}}, 0, tsp8Chunks(
		tsp8ProviderCall("mcp-call-1", "mcp_search", `{ "query": "first" }`, nil),
		tsp8ProviderCall("mcp-call-2", "mcp_execute", `{ "command": "ls" }`, nil),
		provider.StreamChunk{Type: provider.ChunkTypeToolApprovalRequest, ToolApprovalRequest: &types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "mcp-call-1"}},
		provider.StreamChunk{Type: provider.ChunkTypeToolApprovalRequest, ToolApprovalRequest: &types.ToolApprovalRequestContent{ApprovalID: "approval-2", ToolCallID: "mcp-call-2"}},
		tsp8Finish(types.FinishReasonToolCalls, ""),
	))
	calls := tsp8Of(run.Parts, provider.ChunkTypeToolCall)
	reqs := tsp8Of(run.Parts, provider.ChunkTypeToolApprovalRequest)
	if len(calls) != 2 || len(reqs) != 2 || calls[0].ToolCall.ID != "mcp-call-1" || calls[1].ToolCall.ID != "mcp-call-2" {
		t.Fatalf("parts = %v", tsp8Names(run.Parts))
	}
	// Order: call, call, request, request.
	var order []provider.ChunkType
	for _, p := range run.Parts {
		if p.Type == provider.ChunkTypeToolCall || p.Type == provider.ChunkTypeToolApprovalRequest {
			order = append(order, p.Type)
		}
	}
	if !reflect.DeepEqual(order, []provider.ChunkType{provider.ChunkTypeToolCall, provider.ChunkTypeToolCall, provider.ChunkTypeToolApprovalRequest, provider.ChunkTypeToolApprovalRequest}) {
		t.Fatalf("order = %v", order)
	}
	tsp8CheckApproval(t, reqs[0], "approval-1", "mcp-call-1", "mcp_search", map[string]interface{}{"query": "first"})
	tsp8CheckApproval(t, reqs[1], "approval-2", "mcp-call-2", "mcp_execute", map[string]interface{}{"command": "ls"})
}
