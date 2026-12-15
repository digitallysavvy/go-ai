package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/generate-text/approved-tool-call-concurrency.test.ts :: approved tool call concurrency > %s should execute approved calls in model order with reversed approval responses
func TestTSPortCore10_ApprovedToolCallConcurrency_ModelOrderWithReversedResponses(t *testing.T) {
	for _, api := range []string{"generateText", "streamText"} {
		t.Run(api, func(t *testing.T) {
			release := make(chan struct{})
			var mu sync.Mutex
			var events []string
			document, readDocument := "original", ""
			record := func(e string) { mu.Lock(); events = append(events, e); mu.Unlock() }
			snapshot := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), events...) }
			model := &testutil.MockLanguageModel{
				DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
					return &types.GenerateResult{Text: "Done", FinishReason: types.FinishReasonStop}, nil
				},
				DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					return testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeTextStart, ID: "text-1"},
						{Type: provider.ChunkTypeText, ID: "text-1", Text: "Done"},
						{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
					}), nil
				},
			}
			messages := []types.Message{
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Update the document and read it."}}},
				{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.ToolCallContent{ToolCallID: "call-1", ToolName: "first", Arguments: map[string]interface{}{}},
					types.ToolCallContent{ToolCallID: "call-2", ToolName: "second", Arguments: map[string]interface{}{}},
					types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1"},
					types.ToolApprovalRequestContent{ApprovalID: "approval-2", ToolCallID: "call-2"},
				}},
				{Role: types.RoleTool, Content: []types.ContentPart{
					types.ToolApprovalResponseContent{ApprovalID: "approval-2", Approved: true},
					types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true},
				}},
			}
			params := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
			tools := []types.Tool{
				{Name: "first", Parameters: params, ToolApproval: types.ToolApprovalStatusUserApproval,
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						record("first:start")
						<-release
						mu.Lock()
						document = "updated"
						mu.Unlock()
						record("first:end")
						return "updated", nil
					}},
				{Name: "second", Parameters: params, ToolApproval: types.ToolApprovalStatusUserApproval,
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						record("second:start")
						mu.Lock()
						readDocument = document
						out := readDocument
						mu.Unlock()
						record("second:end")
						return out, nil
					}},
			}
			one := 1
			textCh := make(chan string, 1)
			go func() {
				if api == "generateText" {
					res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Messages: messages, Tools: tools, ToolCallConcurrency: &one})
					if err != nil {
						textCh <- "error: " + err.Error()
						return
					}
					textCh <- res.Text
					return
				}
				res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Messages: messages, Tools: tools, ToolCallConcurrency: &one})
				if err != nil {
					textCh <- "error: " + err.Error()
					return
				}
				_ = res.ConsumeStream()
				textCh <- res.Text()
			}()
			// Only the first call may have started while it is held.
			deadline := time.Now().Add(5 * time.Second)
			for !reflect.DeepEqual(snapshot(), []string{"first:start"}) {
				if time.Now().After(deadline) {
					close(release)
					t.Fatalf("events = %v, want [first:start]", snapshot())
				}
				time.Sleep(5 * time.Millisecond)
			}
			close(release)
			text := <-textCh
			want := []string{"first:start", "first:end", "second:start", "second:end"}
			if got := snapshot(); !reflect.DeepEqual(got, want) {
				t.Fatalf("events = %v, want %v", got, want)
			}
			mu.Lock()
			rd := readDocument
			mu.Unlock()
			if rd != "updated" || text != "Done" {
				t.Fatalf("readDocument = %q, text = %q", rd, text)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/empty-text-provider-metadata.test.ts :: public empty text response metadata preservation > ${api}: $name
func TestTSPortCore10_EmptyTextProviderMetadataPreserved(t *testing.T) {
	// TS undefined and a JavaScript provider's runtime null are both "no
	// metadata" in Go (a nil json.RawMessage, or the JSON literal null).
	cases := []struct {
		name     string
		metadata json.RawMessage
		options  map[string]interface{}
		retain   bool
	}{
		{"undefined metadata", nil, nil, false},
		{"null metadata from a JavaScript provider", json.RawMessage(`null`), nil, false},
		// TS expects providerOptions: {}. Go's response message text part holds
		// ProviderOptions as a map that is omitted when empty, and
		// providerutils maps an empty metadata object to a nil map, so the part
		// is asserted as retained with no options; the {} versus undefined
		// distinction of the TS assertion is not made.
		{"an empty metadata object", json.RawMessage(`{}`), nil, true},
		{"opaque generic provider metadata", json.RawMessage(`{"custom":{"opaque":"preserve-exactly/+="}}`),
			map[string]interface{}{"custom": map[string]interface{}{"opaque": "preserve-exactly/+="}}, true},
	}
	for _, api := range []string{"streamText", "generateText"} {
		for _, c := range cases {
			t.Run(api+": "+c.name, func(t *testing.T) {
				model := &testutil.MockLanguageModel{
					DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
						return &types.GenerateResult{FinishReason: types.FinishReasonStop, RawFinishReason: "STOP", Content: []types.ContentPart{
							types.TextContent{Text: "A"},
							types.TextContent{Text: "", ProviderMetadata: c.metadata},
							types.TextContent{Text: "B"},
						}}, nil
					},
					DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
						return testutil.NewMockTextStream([]provider.StreamChunk{
							{Type: provider.ChunkTypeTextStart, ID: "a"},
							{Type: provider.ChunkTypeText, ID: "a", Text: "A"},
							{Type: provider.ChunkTypeTextEnd, ID: "a"},
							{Type: provider.ChunkTypeTextStart, ID: "empty", ProviderMetadata: c.metadata},
							{Type: provider.ChunkTypeText, ID: "empty", Text: "", ProviderMetadata: c.metadata},
							{Type: provider.ChunkTypeTextEnd, ID: "empty"},
							{Type: provider.ChunkTypeTextStart, ID: "b"},
							{Type: provider.ChunkTypeText, ID: "b", Text: "B"},
							{Type: provider.ChunkTypeTextEnd, ID: "b"},
							{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "STOP"},
						}), nil
					},
				}
				var step types.StepResult
				if api == "streamText" {
					res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "Metadata preservation"})
					if err != nil {
						t.Fatal(err)
					}
					chunks, _ := r58FullStreamParts(t, res)
					_ = chunks
					step = res.FinalStep()
				} else {
					res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "Metadata preservation"})
					if err != nil {
						t.Fatal(err)
					}
					step = res.FinalStep
				}
				expected := []types.ContentPart{types.TextContent{Text: "A"}}
				if c.retain {
					expected = append(expected, types.TextContent{Text: "", ProviderOptions: c.options})
				}
				expected = append(expected, types.TextContent{Text: "B"})
				want := []types.Message{{Role: types.RoleAssistant, Content: expected}}
				if !reflect.DeepEqual(step.Response.Messages, want) {
					t.Fatalf("response messages = %#v\nwant %#v", step.Response.Messages, want)
				}
				if c.retain {
					found := false
					for _, p := range step.Content {
						if tc, ok := p.(types.TextContent); ok && tc.Text == "" && string(tc.ProviderMetadata) == string(c.metadata) {
							found = true
						}
					}
					if !found {
						t.Fatalf("step content has no empty text part with metadata %s: %#v", c.metadata, step.Content)
					}
				}
			})
		}
	}
}
