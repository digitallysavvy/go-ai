package anthropic

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	at "github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
)

func batchClientToolCallNames(t *testing.T, tools []types.Tool) []string {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ended := `{"id":"b1","type":"message_batch","processing_status":"ended","request_counts":{"processing":0,"succeeded":1,"errored":0,"canceled":0,"expired":0},"created_at":"2024-01-01T00:00:00Z","expires_at":"2024-01-02T00:00:00Z","results_url":"` + srv.URL + `/results"}`
	mux.HandleFunc("/messages/batches", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(ended))
	})
	mux.HandleFunc("/messages/batches/b1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(ended))
	})
	mux.HandleFunc("/results", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"custom_id":"req-1","result":{"type":"succeeded","message":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"tool_use","id":"t1","name":"bash","input":{"command":"x"}}],"model":"claude-sonnet-4-5","stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1}}}}`))
	})
	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	b := p.ExperimentalBatch()
	req := provider.BatchV4Request{Type: provider.BatchRequestTypeText, Text: &provider.TextBatchV4Request{ID: "req-1", ModelID: "claude-sonnet-4-5",
		Options: provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools}}}
	res, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{Requests: []provider.BatchV4Request{req}})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	id := "b1"
	if res != nil && res.BatchID != "" {
		id = res.BatchID
	}
	stream, err := b.DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: id})
	if err != nil {
		t.Fatalf("results: %v", err)
	}
	defer stream.Close() //nolint:errcheck
	var names []string
	for {
		item, err := stream.Next()
		if err != nil {
			break
		}
		if item.TextResult != nil {
			for _, c := range item.TextResult.ToolCalls {
				names = append(names, c.ToolName)
			}
		}
	}
	return names
}

// A batch result's client tool_use block keeps the name of a function tool of
// that exact name (an MCP tool "bash" next to a typed bash tool), as generate and
// stream do (one shared exclusion); with no such function tool the typed tool
// still receives its call by the wire name.
func TestAnthropicBatchClientToolUseNames(t *testing.T) {
	fn := types.Tool{Type: types.ToolTypeDynamic, Name: "bash", Description: "fn", Parameters: map[string]interface{}{"type": "object"}}
	typed := at.Bash20250124()
	with := batchClientToolCallNames(t, []types.Tool{fn, typed})
	if len(with) != 1 || with[0] != "bash" {
		t.Errorf("function tool bash + typed bash: surfaced as %v, want [bash]", with)
	}
	without := batchClientToolCallNames(t, []types.Tool{typed})
	if len(without) != 1 || without[0] != typed.Name {
		t.Errorf("typed bash only: surfaced as %v, want [%s]", without, typed.Name)
	}
}
