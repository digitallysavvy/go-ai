package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// TestV060Core3AgentLegacyToolResultProviderBoundary: the agent's model gets
// legacy tool-result items in the modern "file" form (TS mapToolResultOutput),
// and the caller's messages keep them as given.
func TestV060Core3AgentLegacyToolResultProviderBoundary(t *testing.T) {
	const legacy = `{"type":"content","value":[{"type":"image-url","url":"https://example.com/image.png"}]}`
	const modern = `{"type":"content","value":[{"type":"file","data":{"type":"url","url":"https://example.com/image.png"},"mediaType":"image"}]}`
	var output types.ToolResultOutput
	if err := json.Unmarshal([]byte(legacy), &output); err != nil {
		t.Fatal(err)
	}
	messages := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: "{}"}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: &output}}},
	}
	mock := &mockLanguageModel{responses: []types.GenerateResult{{Text: "done", FinishReason: types.FinishReasonStop}}}
	agent := NewToolLoopAgent(AgentConfig{Model: mock, MaxSteps: 1,
		// No network: every planned download passes the URL through.
		ExperimentalDownload: func(_ context.Context, requests []promptutils.DownloadRequest) ([]*promptutils.DownloadResult, error) {
			return make([]*promptutils.DownloadResult, len(requests)), nil
		}})
	if _, err := agent.ExecuteWithMessages(context.Background(), messages); err != nil {
		t.Fatal(err)
	}
	if len(mock.options) != 1 {
		t.Fatalf("model calls = %d, want 1", len(mock.options))
	}
	var got []byte
	for _, m := range mock.options[0].Prompt.Messages {
		for _, p := range m.Content {
			if tr, ok := p.(types.ToolResultContent); ok {
				got, _ = json.Marshal(tr.Output)
			}
		}
	}
	var g, w interface{}
	_ = json.Unmarshal(got, &g)
	_ = json.Unmarshal([]byte(modern), &w)
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Fatalf("model got %s, want %s", got, modern)
	}
	if kept, _ := json.Marshal(output); string(kept) != legacy {
		t.Fatalf("caller output = %s, want %s", kept, legacy)
	}
}
