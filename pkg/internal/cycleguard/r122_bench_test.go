package cycleguard_test

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Cost of the door for values with and without SDK marshalers (round 122).
// Compare with the same file on the base commit: go test -bench R122Door
// -benchmem ./pkg/internal/cycleguard/.

func r122Conversation(n int) []types.Message {
	var msgs []types.Message
	for i := 0; i < n; i++ {
		msgs = append(msgs,
			types.Message{Role: types.RoleUser, Content: []types.ContentPart{
				types.TextContent{Text: fmt.Sprintf("question %d", i), ProviderOptions: map[string]any{"k": map[string]any{"a": 1, "b": []any{"x", "y"}}}},
			}},
			types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: fmt.Sprintf("c%d", i), ToolName: "search", Arguments: map[string]any{"q": "go", "n": i}},
			}},
			types.Message{Role: types.RoleTool, Content: []types.ContentPart{
				types.ToolResultContent{ToolCallID: fmt.Sprintf("c%d", i), ToolName: "search", Output: &types.ToolResultOutput{
					Type: types.ToolResultOutputContent,
					Content: []types.ToolResultContentBlock{
						types.TextContentBlock{Text: "result"},
						types.CustomContentBlock{ProviderOptions: map[string]any{"anthropic": map[string]any{"type": "tool-reference", "toolName": "calc"}}},
					},
				}},
			}},
		)
	}
	return msgs
}

func BenchmarkR122DoorMessagesWithMarshalers(b *testing.B) {
	msgs := r122Conversation(8)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := jsonstr.Marshal(msgs); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR122DoorToolResultOutput(b *testing.B) {
	out := types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
		types.TextContentBlock{Text: "result"},
		types.CustomContentBlock{ProviderOptions: map[string]any{"anthropic": map[string]any{"type": "tool-reference", "toolName": "calc"}}},
	}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := jsonstr.Marshal(&out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR122DoorPlainMap(b *testing.B) {
	v := map[string]any{"a": 1, "b": []any{"x", map[string]any{"c": true}}, "d": "text"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := jsonstr.Marshal(v); err != nil {
			b.Fatal(err)
		}
	}
}

type r122Record struct {
	Name  string         `json:"name"`
	Tags  []string       `json:"tags"`
	Attrs map[string]any `json:"attrs"`
	Child *r122Record    `json:"child,omitempty"`
}

func BenchmarkR122DoorPlainRecord(b *testing.B) {
	v := &r122Record{Name: "a", Tags: []string{"x", "y"}, Attrs: map[string]any{"k": 1, "l": []any{1, 2, 3}}, Child: &r122Record{Name: "b"}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := jsonstr.Marshal(v); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR122DoorScalarRecord(b *testing.B) {
	v := struct {
		A string
		B int
		C []string
	}{"a", 1, []string{"x"}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := jsonstr.Marshal(v); err != nil {
			b.Fatal(err)
		}
	}
}
