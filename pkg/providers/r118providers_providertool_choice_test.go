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
	geminitools "github.com/digitallysavvy/go-ai/pkg/providers/gemini"
	groqpkg "github.com/digitallysavvy/go-ai/pkg/providers/groq"
	mistralpkg "github.com/digitallysavvy/go-ai/pkg/providers/mistral"
	openairesponses "github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
	xaitools "github.com/digitallysavvy/go-ai/pkg/providers/xai"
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
		"TextEditor20250728":    anthropictools.TextEditor20250728(anthropictools.TextEditor20250728Args{}),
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
		"WebSearch":       openaitool.WebSearch(openaitool.WebSearchConfig{}),
		"CodeInterpreter": openaitool.CodeInterpreter(openaitool.CodeInterpreterConfig{}),
		"FileSearch":      openaitool.FileSearch(openaitool.FileSearchConfig{VectorStoreIDs: []string{"vs_1"}}),
		"ImageGeneration": openaitool.ImageGeneration(openaitool.ImageGenerationConfig{}),
		"ApplyPatch":      responsesTool(),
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

// xAI: a spelling the tool choice check accepts for a provider-defined tool must
// not make the choice vanish: either the choice reaches the wire or the
// "toolChoice for server-side tool" warning says why it did not.
func TestR118providersXAIProviderToolChoiceSpellings(t *testing.T) {
	rig, err := r116newRig("xai")
	if err != nil {
		t.Fatal(err)
	}
	defer rig.stop()
	m, err := rig.p.LanguageModel("grok-4")
	if err != nil {
		t.Fatal(err)
	}
	cons := map[string]types.Tool{
		"WebSearch":     xaitools.WebSearch(xaitools.WebSearchConfig{}),
		"CodeExecution": xaitools.CodeExecution(),
		"ViewImage":     xaitools.ViewImage(),
		"XSearch":       xaitools.XSearch(xaitools.XSearchConfig{}),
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
			rig.srv.mu.Lock()
			rig.srv.reqs = nil
			rig.srv.mu.Unlock()
			st, e := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{tool}, ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: name}})
			warned := false
			if e == nil {
				for i := 0; i < 50; i++ {
					ch, nerr := st.Next()
					if nerr != nil || ch == nil {
						break
					}
					for _, w := range ch.Warnings {
						if strings.Contains(w.Feature+w.Message, "toolChoice") {
							warned = true
						}
					}
				}
				_ = st.Close()
			}
			reqs := rig.srv.Requests()
			if len(reqs) == 0 {
				t.Errorf("%s spelled %s (%q): REJECTED: %v", cn, sn, name, e)
				continue
			}
			if !warned && !strings.Contains(string(reqs[0].Body), `"tool_choice"`) {
				t.Errorf("%s spelled %s (%q): the choice vanished (no tool_choice, no warning)", cn, sn, name)
			}
		}
	}
}

// The JSON response tool filter ("a named tool choice keeps only that tool next
// to the JSON tool") selects the tool by the same rule as the tool choice check:
// a provider tool chosen by its wire name or unprefixed id stays in the request.
func TestR118providersAnthropicJSONToolModeKeepsChosenProviderTool(t *testing.T) {
	srv := newConfServer(confOK)
	defer srv.Stop()
	p := anthropicpkg.New(anthropicpkg.Config{APIKey: "r118-" + "key", BaseURL: srv.URL})
	lm, err := p.LanguageModel("claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	tool := anthropictools.Bash20250124()
	for _, name := range []string{tool.Name, "bash_20250124", "bash"} {
		srv.mu.Lock()
		srv.reqs = nil
		srv.mu.Unlock()
		_, _ = lm.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{tool}, ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: name},
			ResponseFormat:  &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}},
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"structuredOutputMode": "jsonTool"}},
		})
		reqs := srv.Requests()
		if len(reqs) == 0 {
			t.Errorf("%q: no request", name)
			continue
		}
		if !strings.Contains(string(reqs[0].Body), `bash_20250124`) {
			t.Errorf("%q: the chosen provider tool was filtered out of the request: %s", name, reqs[0].Body)
		}
	}
}

// Generic spelling sweep: for the provider-defined tools of the providers whose own
// wire code resolves a tool choice (google / vertex gemini tools, groq, mistral
// conversation), every spelling the tool choice check accepts (Name, ProviderID,
// either without the provider prefix) must give the same request as the Name
// spelling (the choice reaches the wire, or is dropped / warned the same way).
func TestR118providersProviderToolSpellingsAgreeWithName(t *testing.T) {
	type tc struct {
		dir   string
		model func(p provider.Provider) (provider.LanguageModel, error)
		tools map[string]types.Tool
	}
	cases := []tc{
		{"google", func(p provider.Provider) (provider.LanguageModel, error) { return p.LanguageModel("gemini-2.5-flash") },
			map[string]types.Tool{"GoogleSearch": geminitools.GoogleSearchTool(), "UrlContext": geminitools.UrlContextTool(), "CodeExecution": geminitools.CodeExecutionTool()}},
		{"groq", func(p provider.Provider) (provider.LanguageModel, error) {
			return p.LanguageModel("openai/gpt-oss-20b")
		},
			map[string]types.Tool{"BrowserSearch": groqpkg.BrowserSearchTool()}},
		{"mistral", func(p provider.Provider) (provider.LanguageModel, error) {
			return p.(*mistralpkg.Provider).ConversationModel("mistral-medium-latest"), nil
		}, map[string]types.Tool{"WebSearch": mistralpkg.WebSearch(), "WebSearchPremium": mistralpkg.WebSearchPremium()}},
	}
	for _, c := range cases {
		rig, err := r116newRig(c.dir)
		if err != nil {
			t.Fatal(err)
		}
		lm, err := c.model(rig.p)
		if err != nil {
			rig.stop()
			t.Fatalf("%s: %v", c.dir, err)
		}
		run := func(tool types.Tool, name string) (string, bool, error) {
			rig.srv.mu.Lock()
			rig.srv.reqs = nil
			rig.srv.mu.Unlock()
			st, e := lm.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{tool}, ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: name}})
			warned := false
			if e == nil {
				for i := 0; i < 50; i++ {
					ch, nerr := st.Next()
					if nerr != nil || ch == nil {
						break
					}
					warned = warned || len(ch.Warnings) > 0
				}
				_ = st.Close()
			}
			return r116normBodies(confBodies(rig.srv.Requests())), warned, e
		}
		for cn, tool := range c.tools {
			id := tool.ProviderID
			if id == "" {
				id = tool.Name
			}
			unprefixed := id
			if i := strings.IndexByte(id, '.'); i >= 0 {
				unprefixed = id[i+1:]
			}
			wantBody, wantWarn, wantErr := run(tool, tool.Name)
			for sn, name := range map[string]string{"ProviderID": tool.ProviderID, "unprefixed": unprefixed} {
				if name == "" || name == tool.Name {
					continue
				}
				body, warned, e := run(tool, name)
				if (e == nil) != (wantErr == nil) || body != wantBody || warned != wantWarn {
					t.Errorf("%s %s spelled %s (%q) differs from the Name spelling %q: err=%v warned=%v same body=%v", c.dir, cn, sn, name, tool.Name, e, warned, body == wantBody)
				}
			}
		}
		rig.stop()
	}
}
