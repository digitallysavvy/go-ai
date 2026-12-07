package google

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: an agent request carries no generation_config, so the tool choice
// (which lives there) cannot reach the wire: it is named in the "not supported
// when an agent is set" warning instead of vanishing. A model without an agent
// keeps sending it.
func TestR118providersInteractionsAgentToolChoiceWarns(t *testing.T) {
	tools := []types.Tool{{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
	for _, c := range []struct {
		name  string
		tc    types.ToolChoice
		warns bool
	}{
		{"required", types.ToolChoice{Type: types.ToolChoiceRequired}, true},
		{"named", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "t1"}, true},
		{"auto", types.ToolChoice{Type: types.ToolChoiceAuto}, false},
		{"none", types.ToolChoice{Type: types.ToolChoiceNone}, false},
		{"unset", types.ToolChoice{}, false},
	} {
		for _, agent := range []bool{true, false} {
			m := &InteractionsLanguageModel{modelID: "gemini-2.5-flash"}
			if agent {
				m.agent = "deep-research-pro-preview-12-2025"
				m.modelID = m.agent
			}
			_, warnings, _, err := m.buildArgs(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools, ToolChoice: c.tc}, false)
			if err != nil {
				t.Fatalf("%s agent=%v: %v", c.name, agent, err)
			}
			got := false
			for _, w := range warnings {
				if strings.Contains(w.Message, "toolChoice") {
					got = true
				}
			}
			if want := c.warns && agent; got != want {
				t.Errorf("%s agent=%v: toolChoice warning=%v, want %v (%v)", c.name, agent, got, want, warnings)
			}
		}
	}
}
