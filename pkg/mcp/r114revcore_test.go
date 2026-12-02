package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// An answer to a modern input-required round whose content holds a value whose
// MarshalJSON panics is an error from CallTool, not a panic in the caller.
func TestR114revcoreInputRequiredAnswerMarshalPanic(t *testing.T) {
	server := r98toolsModernJSONServer(t, map[string]func(json.RawMessage) string{
		"tools/call": func(params json.RawMessage) string {
			if strings.Contains(string(params), `"inputResponses"`) {
				return `{"resultType":"complete","content":[{"type":"text","text":"done"}]}`
			}
			return `{"resultType":"input_required","inputRequests":{"a":{"method":"elicitation/create","params":{"message":"m","requestedSchema":{"type":"object"}}}}}`
		},
	})
	defer server.Close()
	client := NewMCPClient(NewHTTPTransport(HTTPTransportConfig{URL: server.URL}), MCPClientConfig{})
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	client.OnElicitationRequest(func(context.Context, ElicitationRequest) (ElicitResult, error) {
		return ElicitResult{Action: "accept", Content: map[string]interface{}{"k": r113revcorePanicker{}}}, nil
	})
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped CallTool: %v", r)
		}
	}()
	if _, err := client.CallTool(context.Background(), "search", nil); err == nil {
		t.Fatal("expected an error")
	}
}
