package gemini

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r112provportToolPart(kind, id, label string) string {
	body := `{"toolType":"GOOGLE_SEARCH_WEB",`
	if kind == "toolCall" {
		body += `"args":{"query":"` + label + `"}`
	} else {
		body += `"response":{"results":[{"title":"` + label + `"}]}`
	}
	// The decoder requires the id member (TS: id is a required string); an
	// empty string is a present but empty wire id.
	body += `,"id":"` + id + `"`
	return `{"` + kind + `":` + body + `}}`
}

// r112provportGenerate decodes a wire response and runs convertResponse with a
// fixed generated id; it returns the tool-call ids and the tool-result ids and
// their serverToolCallId metadata in content order.
func r112provportGenerate(t *testing.T, parts []string) (calls, results, meta []string) {
	t.Helper()
	var resp Response
	raw := `{"candidates":[{"content":{"role":"model","parts":[` + strings.Join(parts, ",") + `]},"finishReason":"STOP"}]}`
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatal(err)
	}
	m := NewLanguageModel(Config{ProviderName: "google", MetadataKey: "google", ProviderOptionsKeys: []string{"google"},
		GenerateID: func() string { return "gen-id" }}, "gemini-3-pro-preview")
	for _, c := range m.convertResponse(resp, nil).Content {
		switch v := c.(type) {
		case types.ToolCallContent:
			calls = append(calls, v.ToolCallID)
		case types.ToolResultContent:
			results = append(results, v.ToolCallID)
			var md struct {
				Google map[string]interface{} `json:"google"`
			}
			_ = json.Unmarshal(v.ProviderMetadata, &md)
			meta = append(meta, md.Google["serverToolCallId"].(string))
		}
	}
	return calls, results, meta
}

func r112provportStream(t *testing.T, chunks ...string) (calls, results, meta []string) {
	t.Helper()
	var payloads []string
	for _, c := range chunks {
		payloads = append(payloads, `{"candidates":[{"content":{"parts":[`+c+`]}}]}`)
	}
	payloads = append(payloads, `{"candidates":[{"content":{"parts":[{"text":"Done."}]},"finishReason":"STOP"}]}`, "[DONE]")
	s := newStream(sseStream(payloads...), Config{MetadataKey: "google", GenerateID: func() string { return "gen-id" }}, nil, nil, "")
	for _, c := range drainStream(t, s) {
		switch c.Type {
		case provider.ChunkTypeToolCall:
			calls = append(calls, c.ToolCall.ID)
		case provider.ChunkTypeToolResult:
			results = append(results, c.ToolResult.ToolCallID)
			var md struct {
				Google map[string]interface{} `json:"google"`
			}
			_ = json.Unmarshal(c.ProviderMetadata, &md)
			meta = append(meta, md.Google["serverToolCallId"].(string))
		}
	}
	return calls, results, meta
}

// TS 07a3cc225c 'should preserve distinct toolResponse.id for parallel
// server-side tool calls' (doGenerate): call a1, b1, response a1, b1, call a2,
// b2, response a2, b2.
func TestR112provportGenerateParallelServerToolIDs(t *testing.T) {
	calls, results, meta := r112provportGenerate(t, []string{
		r112provportToolPart("toolCall", "call-a1", "Tokyo"), r112provportToolPart("toolCall", "call-b1", "Lisbon"),
		r112provportToolPart("toolResponse", "call-a1", "Tokyo"), r112provportToolPart("toolResponse", "call-b1", "Lisbon"),
		r112provportToolPart("toolCall", "call-a2", "Reykjavik"), r112provportToolPart("toolCall", "call-b2", "Oslo"),
		r112provportToolPart("toolResponse", "call-a2", "Reykjavik"), r112provportToolPart("toolResponse", "call-b2", "Oslo"),
	})
	want := []string{"call-a1", "call-b1", "call-a2", "call-b2"}
	if !reflect.DeepEqual(calls, want) || !reflect.DeepEqual(results, want) || !reflect.DeepEqual(meta, want) {
		t.Fatalf("calls %v results %v metadata %v, want %v", calls, results, meta, want)
	}
}

// TS 07a3cc225c 'should preserve distinct toolResponse.id when streaming
// parallel server-side tool calls'.
func TestR112provportStreamParallelServerToolIDs(t *testing.T) {
	calls, results, meta := r112provportStream(t,
		r112provportToolPart("toolCall", "sc-a1", "Tokyo")+","+r112provportToolPart("toolCall", "sc-b1", "Lisbon"),
		r112provportToolPart("toolResponse", "sc-a1", "Tokyo")+","+r112provportToolPart("toolResponse", "sc-b1", "Lisbon"))
	want := []string{"sc-a1", "sc-b1"}
	if !reflect.DeepEqual(calls, want) || !reflect.DeepEqual(results, want) || !reflect.DeepEqual(meta, want) {
		t.Fatalf("calls %v results %v metadata %v, want %v", calls, results, meta, want)
	}
}

// Interleaved order (responses arrive in the opposite order of the calls):
// each response keeps its own id; the old last-call association gave both
// responses the id of the last call.
func TestR112provportInterleavedServerToolResponseOrder(t *testing.T) {
	genParts := []string{
		r112provportToolPart("toolCall", "x1", "A"), r112provportToolPart("toolCall", "x2", "B"), r112provportToolPart("toolCall", "x3", "C"),
		r112provportToolPart("toolResponse", "x3", "C"), r112provportToolPart("toolResponse", "x1", "A"), r112provportToolPart("toolResponse", "x2", "B"),
	}
	calls, results, meta := r112provportGenerate(t, genParts)
	wantResults := []string{"x3", "x1", "x2"}
	if !reflect.DeepEqual(calls, []string{"x1", "x2", "x3"}) || !reflect.DeepEqual(results, wantResults) || !reflect.DeepEqual(meta, wantResults) {
		t.Fatalf("generate: calls %v results %v metadata %v", calls, results, meta)
	}
	calls, results, meta = r112provportStream(t,
		genParts[0]+","+genParts[1]+","+genParts[2], genParts[3]+","+genParts[4], genParts[5])
	if !reflect.DeepEqual(calls, []string{"x1", "x2", "x3"}) || !reflect.DeepEqual(results, wantResults) || !reflect.DeepEqual(meta, wantResults) {
		t.Fatalf("stream: calls %v results %v metadata %v", calls, results, meta)
	}
}

// Q5: an empty wire id on a response gets a generated id (lenient decode); it
// is not borrowed from the preceding call any more, and a response with a wire
// id is not affected by an empty-id call.
func TestR112provportEmptyServerToolResponseIDIsGenerated(t *testing.T) {
	parts := []string{r112provportToolPart("toolCall", "call-1", "A"), r112provportToolPart("toolResponse", "", "A")}
	_, results, meta := r112provportGenerate(t, parts)
	if !reflect.DeepEqual(results, []string{"gen-id"}) || !reflect.DeepEqual(meta, []string{"gen-id"}) {
		t.Fatalf("generate: results %v metadata %v", results, meta)
	}
	_, results, meta = r112provportStream(t, parts[0]+","+parts[1])
	if !reflect.DeepEqual(results, []string{"gen-id"}) || !reflect.DeepEqual(meta, []string{"gen-id"}) {
		t.Fatalf("stream: results %v metadata %v", results, meta)
	}
}
