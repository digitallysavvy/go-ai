package ai

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// v060c3LegacyMessages is a history whose tool result holds two legacy items,
// decoded from TS JSON.
func v060c3LegacyMessages(t *testing.T) []types.Message {
	t.Helper()
	var output types.ToolResultOutput
	if err := json.Unmarshal([]byte(`{"type":"content","value":[{"type":"image-url","url":"https://example.com/image.png"},{"type":"file-data","data":"aGVsbG8=","mediaType":"text/plain","filename":"a.txt"}]}`), &output); err != nil {
		t.Fatal(err)
	}
	return []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: "{}"}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: &output}}},
	}
}

const (
	v060c3LegacyJSON   = `{"type":"content","value":[{"type":"image-url","url":"https://example.com/image.png"},{"type":"file-data","data":"aGVsbG8=","mediaType":"text/plain","filename":"a.txt"}]}`
	v060c3ProviderJSON = `{"type":"content","value":[{"type":"file","data":{"type":"url","url":"https://example.com/image.png"},"mediaType":"image"},{"type":"file","data":{"type":"data","data":"aGVsbG8="},"mediaType":"text/plain","filename":"a.txt"}]}`
)

// v060c3ToolOutputJSON returns the JSON of the tool-result output a model
// received.
func v060c3ToolOutputJSON(t *testing.T, opts *provider.GenerateOptions) string {
	t.Helper()
	for _, m := range opts.Prompt.Messages {
		for _, p := range m.Content {
			if tr, ok := p.(types.ToolResultContent); ok && tr.Output != nil {
				b, err := json.Marshal(tr.Output)
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
		}
	}
	t.Fatal("the model got no tool result")
	return ""
}

func v060c3JSONEqual(t *testing.T, got, want string) bool {
	t.Helper()
	var g, w interface{}
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("not JSON: %s", got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("not JSON: %s", want)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	return string(gb) == string(wb)
}

// TestV060Core3LegacyToolResultProviderBoundary: the model gets legacy
// tool-result items in the modern "file" form TS mapToolResultOutput produces,
// while the caller's messages keep them as given (TS keeps the ModelMessage
// item and converts only the LanguageModelV4 prompt), for GenerateText and
// StreamText.
func TestV060Core3LegacyToolResultProviderBoundary(t *testing.T) {
	for _, method := range []string{"generate", "stream"} {
		t.Run(method, func(t *testing.T) {
			var mu sync.Mutex
			var got []string
			record := func(opts *provider.GenerateOptions) {
				s := v060c3ToolOutputJSON(t, opts)
				mu.Lock()
				got = append(got, s)
				mu.Unlock()
			}
			model := &testutil.MockLanguageModel{
				DoGenerateFunc: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
					record(opts)
					return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
				},
				DoStreamFunc: func(_ context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
					record(opts)
					return testutil.NewMockTextStream(append(tstoTextAll("1", "done"), tstoFinish(types.FinishReasonStop))), nil
				},
			}
			messages := v060c3LegacyMessages(t)
			// No network: every planned download passes the URL through.
			noDownload := func(_ context.Context, requests []promptutils.DownloadRequest) ([]*promptutils.DownloadResult, error) {
				return make([]*promptutils.DownloadResult, len(requests)), nil
			}
			if method == "generate" {
				if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Messages: messages, ExperimentalDownload: noDownload}); err != nil {
					t.Fatal(err)
				}
			} else {
				r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Messages: messages, ExperimentalDownload: noDownload})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := r.ReadAll(); err != nil {
					t.Fatal(err)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if len(got) != 1 || !v060c3JSONEqual(t, got[0], v060c3ProviderJSON) {
				t.Fatalf("model got %q, want %s", got, v060c3ProviderJSON)
			}
			kept, err := json.Marshal(messages[2].Content[0].(types.ToolResultContent).Output)
			if err != nil || string(kept) != v060c3LegacyJSON {
				t.Fatalf("caller output = %s (%v), want %s", kept, err, v060c3LegacyJSON)
			}
		})
	}
}
