package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The request messages an agent step hands out (Include.RequestMessages) share
// no map or byte slice with the caller's messages (TS cloneModelMessages).
func TestAgentRequestMessagesAreIndependentOfTheCallers(t *testing.T) {
	in := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "hello", ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"a": "x"}}},
		types.FileContent{Data: []byte{1, 2, 3}, MediaType: "application/octet-stream"},
	}}}
	snapshot := func() string {
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before := snapshot()
	a := NewToolLoopAgent(AgentConfig{Model: r72agentTextModel("reply"), Include: &ai.IncludeOptions{RequestMessages: true}})
	res, err := a.Generate(context.Background(), AgentGenerateOptions{Messages: in})
	if err != nil {
		t.Fatal(err)
	}
	changed := 0
	for _, m := range res.FinalStep.Request.Messages {
		for _, part := range m.Content {
			switch p := part.(type) {
			case types.TextContent:
				p.ProviderOptions["openai"].(map[string]interface{})["a"] = "changed"
				changed++
			case types.FileContent:
				p.Data[0] = 99
				changed++
			}
		}
	}
	if changed != 2 {
		t.Fatalf("changed %d parts, want 2", changed)
	}
	if after := snapshot(); after != before {
		t.Errorf("changing the request messages changed the caller's messages:\n got %s\nwant %s", after, before)
	}
}
