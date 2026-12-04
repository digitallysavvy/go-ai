package providers_test

// Round 118: a named tool choice on a provider-defined tool built by the SDK's
// own constructor, spelled every way a caller can spell it (the tool's Name,
// its ProviderID, either one without the provider prefix, the Anthropic wire
// name): the choice that reached the wire at v0.5.3 must still reach it.

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	anthropicpkg "github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	anthropictools "github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
	openairesponses "github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

func TestR118providersAnthropicProviderToolChoiceSpellings(t *testing.T) {
	srv := newConfServer(confOK)
	defer srv.Stop()
	p := anthropicpkg.New(anthropicpkg.Config{APIKey: "r118-" + "key", BaseURL: srv.URL})
	lm, err := p.LanguageModel("claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	cons := map[string]types.Tool{
		"Bash20250124":          anthropictools.Bash20250124(),
		"Bash20241022":          anthropictools.Bash20241022(),
		"TextEditor20250124":    anthropictools.TextEditor20250124(),
		"TextEditor20250429":    anthropictools.TextEditor20250429(),
		"CodeExecution20250522": anthropictools.CodeExecution20250522(),
		"CodeExecution20250825": anthropictools.CodeExecution20250825(),
		"CodeExecution20260120": anthropictools.CodeExecution20260120(),
		"Memory20250818":        anthropictools.Memory20250818(),
		"ToolSearchRegex":       anthropictools.ToolSearchRegex20251119(),
		"ToolSearchBm25":        anthropictools.ToolSearchBm2520251119(),
	}
	for cn, tool := range cons {
		spell := map[string]string{"Name": tool.Name, "ProviderID": tool.ProviderID}
		id := tool.ProviderID
		if id == "" {
			id = tool.Name
		}
		spell["wire"] = prompt.AnthropicProviderToolName(id)
		for i := 0; i < len(id); i++ {
			if id[i] == '.' {
				spell["id-suffix"] = id[i+1:]
			}
		}
		for sn, name := range spell {
			if name == "" {
				continue
			}
			srv.mu.Lock()
			srv.reqs = nil
			srv.mu.Unlock()
			_, e := lm.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{tool}, ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: name}})
			reqs := srv.Requests()
			n := len(reqs)
			// The name that reaches the wire must be the one the API knows the tool by.
			if n > 0 {
				wire := prompt.AnthropicProviderToolName(id)
				if !strings.Contains(string(reqs[0].Body), `"tool_choice":{"name":"`+wire+`"`) {
					t.Errorf("%s spelled %s (%q): the wire tool_choice does not carry the API name %q: %s", cn, sn, name, wire, reqs[0].Body)
				}
			}
			if e != nil && n == 0 {
				t.Errorf("%s spelled %s (%q) [Name=%q ProviderID=%q]: REJECTED: %v", cn, sn, name, tool.Name, tool.ProviderID, e)
			}
		}
	}
}

// The same for the OpenAI Responses provider tools: a spelling the tool choice
// check accepts must reach the wire as a tool choice naming that tool (the type
// of a hosted tool, the name of a function / custom tool), never be dropped.
func TestR118providersOpenAIResponsesProviderToolChoiceSpellings(t *testing.T) {
	rig, err := r116newRig("openai")
	if err != nil {
		t.Fatal(err)
	}
	defer rig.stop()
	m, err := rig.p.(interface {
		ResponsesModel(string) (provider.LanguageModel, error)
	}).ResponsesModel("gpt-5")
	if err != nil {
		t.Fatal(err)
	}
	cons := map[string]types.Tool{
		"WebSearch":        openaitool.WebSearch(openaitool.WebSearchConfig{}),
		"WebSearchPreview": openaitool.WebSearchPreview(openaitool.WebSearchPreviewConfig{}),
		"CodeInterpreter":  openaitool.CodeInterpreter(openaitool.CodeInterpreterConfig{}),
		"FileSearch":       openaitool.FileSearch(openaitool.FileSearchConfig{VectorStoreIDs: []string{"vs_1"}}),
		"ImageGeneration":  openaitool.ImageGeneration(openaitool.ImageGenerationConfig{}),
		"ApplyPatch":       responsesTool(),
	}
	for cn, tool := range cons {
		id := tool.ProviderID
		if id == "" {
			id = tool.Name
		}
		unprefixed := id
		if i := strings.IndexByte(id, '.'); i >= 0 {
			unprefixed = id[i+1:]
		}
		for sn, name := range map[string]string{"Name": tool.Name, "ProviderID": tool.ProviderID, "unprefixed": unprefixed} {
			if name == "" {
				continue
			}
			srv := rig.srv
			srv.mu.Lock()
			srv.reqs = nil
			srv.mu.Unlock()
			_, e := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{tool}, ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: name}})
			reqs := srv.Requests()
			if len(reqs) == 0 {
				t.Errorf("%s spelled %s (%q): REJECTED: %v", cn, sn, name, e)
				continue
			}
			if !strings.Contains(string(reqs[0].Body), `"tool_choice"`) {
				t.Errorf("%s spelled %s (%q): sent without a tool_choice: %s", cn, sn, name, reqs[0].Body)
			}
		}
	}
}

func responsesTool() types.Tool { return openairesponses.NewApplyPatchTool() }
