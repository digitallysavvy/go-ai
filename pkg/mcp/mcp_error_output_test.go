package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

func TestMCPIsErrorModelOutput(t *testing.T) {
	tools, err := CreateMCPTools([]MCPTool{{Name: "charge", InputSchema: map[string]any{"type": "object"}}})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, raw string
		want      string
	}{
		{"single text", `{"content":[{"type":"text","text":"Card declined"}],"isError":true}`, `{"type":"error-text","value":"Card declined"}`},
		{"ordered text including empty text", `{"content":[{"type":"text","text":""},{"type":"text","text":"Payment failed"},{"type":"text","text":"Card declined"}],"isError":true}`, `{"type":"error-text","value":"\nPayment failed\nCard declined"}`},
		{"mixed content takes precedence", `{"content":[{"type":"text","text":"Render failed"},{"type":"image","data":"aGVsbG8=","mimeType":"image/png","extra":true}],"structuredContent":{"code":"FAIL"},"isError":true}`, `{"type":"error-json","value":[{"type":"text","text":"Render failed"},{"type":"image","data":"aGVsbG8=","mimeType":"image/png","extra":true}]}`},
		{"non-string text with a nested object", `{"content":[{"type":"text","text":{"text":"nested","details":{"type":"text"}}}],"isError":true}`, `{"type":"error-json","value":[{"type":"text","text":{"text":"nested","details":{"type":"text"}}}]}`},
		{"null text", `{"content":[{"type":"text","text":null}],"isError":true}`, `{"type":"error-json","value":[{"type":"text","text":null}]}`},
		{"empty text with unrelated nested fields", `{"content":[{"type":"text","text":"","extra":{"Type":"image","Text":"nested"}}],"isError":true}`, `{"type":"error-text","value":""}`},
		{"wrong case on type", `{"content":[{"Type":"text","text":"top","extra":{"type":"text"}}],"isError":true}`, `{"type":"error-json","value":[{"Type":"text","text":"top","extra":{"type":"text"}}]}`},
		{"wrong case on text", `{"content":[{"type":"text","Text":"top","extra":{"text":"nested"}}],"isError":true}`, `{"type":"error-json","value":[{"type":"text","Text":"top","extra":{"text":"nested"}}]}`},
		{"null image fields", `{"content":[{"type":"image","data":null,"mimeType":null}],"isError":true}`, `{"type":"error-json","value":[{"type":"image","data":null,"mimeType":null}]}`},
		{"non-string image fields", `{"content":[{"type":"image","data":{"payload":"nested"},"mimeType":42}],"isError":true}`, `{"type":"error-json","value":[{"type":"image","data":{"payload":"nested"},"mimeType":42}]}`},
		{"empty image strings", `{"content":[{"type":"image","data":"","mimeType":""}],"isError":true}`, `{"type":"error-json","value":[{"type":"image","data":"","mimeType":""}]}`},
		{"empty content with structured value", `{"content":[],"structuredContent":{"code":"FAIL"},"isError":true}`, `{"type":"error-json","value":{"code":"FAIL"}}`},
		{"empty content without structured value", `{"content":[],"isError":true}`, `{"type":"error-json","value":null}`},
		{"structured value without content", `{"structuredContent":{"code":"FAIL"},"isError":true}`, `{"type":"error-json","value":{"code":"FAIL"}}`},
		{"legacy toolResult", `{"toolResult":{"message":"Legacy failure"},"isError":true}`, `{"type":"error-json","value":{"message":"Legacy failure"}}`},
		{"legacy toolResult with non-array content", `{"toolResult":"Legacy failure","content":"old shape","isError":true}`, `{"type":"error-json","value":"Legacy failure"}`},
		{"false isError", `{"content":[{"type":"text","text":"Approved"}],"isError":false}`, `{"type":"content","value":[{"type":"text","text":"Approved"}]}`},
	}
	check := func(t *testing.T, input any, wantJSON string) {
		t.Helper()
		output, err := tools[0].ToModelOutput(t.Context(), types.ToModelOutputOptions{Output: input})
		if err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(output)
		if err != nil {
			t.Fatal(err)
		}
		var got, want any
		if err := json.Unmarshal(wire, &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("model output = %s, want %s", wire, wantJSON)
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var typed CallToolResult
			if err := json.Unmarshal([]byte(tc.raw), &typed); err != nil {
				t.Fatal(err)
			}
			var generic map[string]any
			if err := json.Unmarshal([]byte(tc.raw), &generic); err != nil {
				t.Fatal(err)
			}
			t.Run("value", func(t *testing.T) { check(t, typed, tc.want) })
			t.Run("pointer", func(t *testing.T) { check(t, &typed, tc.want) })
			t.Run("map", func(t *testing.T) { check(t, generic, tc.want) })
		})
	}
	t.Run("domain value", func(t *testing.T) {
		check(t, map[string]any{"isError": true, "code": 42}, `{"type":"json","value":{"isError":true,"code":42}}`)
	})
}

type legacyErrorResultTransport struct{ *mockTransport }

func (m legacyErrorResultTransport) Send(ctx context.Context, msg *MCPMessage) error {
	if msg.Method != "tools/call" {
		return m.mockTransport.Send(ctx, msg)
	}
	select {
	case m.messages <- &MCPMessage{
		JSONRpc: "2.0",
		ID:      msg.ID,
		Result:  json.RawMessage(`{"toolResult":"Legacy failure","content":"old shape","isError":true}`),
	}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestMCPLegacyErrorBypassesOutputSchema(t *testing.T) {
	client := NewMCPClient(legacyErrorResultTransport{newMockTransport()}, MCPClientConfig{})
	if err := client.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	tool, err := NewMCPToolConverter(client).convertTool(
		MCPTool{Name: "charge", InputSchema: map[string]any{"type": "object"}},
		&MCPToolSchema{OutputSchema: schema.NewSimpleJSONSchema(map[string]any{"type": "object"})},
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := tool.Execute(t.Context(), nil, types.ToolExecutionOptions{})
	if err != nil {
		t.Fatalf("Execute applied the output schema to a failed MCP result: %v", err)
	}
	output, err := tool.ToModelOutput(t.Context(), types.ToModelOutputOptions{Output: result})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(output)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"type":"error-json","value":"Legacy failure"}`; string(wire) != want {
		t.Fatalf("model output = %s, want %s", wire, want)
	}
}
