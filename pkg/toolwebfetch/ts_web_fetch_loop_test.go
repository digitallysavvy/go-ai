package toolwebfetch

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > executes as a function tool in the standard AI SDK loop
func TestTSExecutesAsAFunctionToolInTheStandardLoop(t *testing.T) {
	ft := fixed(200, "# Docs\n\nHello.", "Content-Type", "text/markdown")
	tool := newTool(t, Options{Transport: ft})
	calls := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls == 1 {
				return &types.GenerateResult{
					FinishReason: types.FinishReasonToolCalls,
					ToolCalls:    []types.ToolCall{{ID: "fetch-docs", ToolName: "webFetch", Arguments: map[string]interface{}{"url": "https://example.com/docs"}}},
				}, nil
			}
			return &types.GenerateResult{Text: "The docs say hello.", FinishReason: types.FinishReasonStop}, nil
		},
	}
	result, err := ai.GenerateText(t.Context(), ai.GenerateTextOptions{
		Model: model, Tools: []types.Tool{tool}, Prompt: "Read https://example.com/docs",
		StopWhen: []ai.StopCondition{ai.IsStepCount(2)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "The docs say hello." || len(result.Steps) != 2 {
		t.Fatalf("text = %q, steps = %d", result.Text, len(result.Steps))
	}
	var gotDoc *DocumentOutput
	for _, part := range result.Steps[0].Content {
		if tr, ok := part.(types.ToolResultContent); ok {
			if d, ok := tr.Result.(DocumentOutput); ok {
				gotDoc = &d
			} else if tr.Output != nil {
				t.Logf("tool result output: %+v", tr.Output)
			}
		}
	}
	if gotDoc == nil || gotDoc.Content != "# Docs\n\nHello." {
		t.Fatalf("step 0 content = %#v, want a document with the markdown", result.Steps[0].Content)
	}
	if len(model.GenerateCalls) != 2 {
		t.Fatalf("model calls = %d", len(model.GenerateCalls))
	}
	first := model.GenerateCalls[0].Tools
	if len(first) != 1 || first[0].Name != "webFetch" {
		t.Fatalf("tools sent to the model = %#v", first)
	}
	// The second call carries the tool message with the model-facing text.
	const want = "URL: https://example.com/docs\nContent-Type: text/markdown\n\n# Docs\n\nHello."
	found := false
	for _, m := range model.GenerateCalls[1].Prompt.Messages {
		if m.Role != types.RoleTool {
			continue
		}
		for _, part := range m.Content {
			if tr, ok := part.(types.ToolResultContent); ok && tr.ToolCallID == "fetch-docs" && tr.ToolName == "webFetch" &&
				tr.Output != nil && tr.Output.Type == types.ToolResultOutputText && tr.Output.Value == want {
				found = true
			}
		}
	}
	if !found {
		var dump []string
		for _, m := range model.GenerateCalls[1].Prompt.Messages {
			dump = append(dump, string(m.Role))
		}
		t.Fatalf("second prompt lacks the tool result text %q (roles %s)", want, strings.Join(dump, ","))
	}
}
