// Package toolshapes generates the tool shapes the provider-tool decision
// tests run every provider through, and derives the expectation from the one
// rule: a tool is a provider tool if and only if its Type is
// types.ToolTypeProviderDefined (TS tool.type === 'provider').
//
// A tool of any other Type (empty, "function", "dynamic", "provider-executed")
// is a function tool under its own Name, whatever its Name or ProviderID looks
// like: a name chosen by a caller or by a remote MCP server must never select a
// provider-executed tool, in a request, in history, or in a response.
package toolshapes

import (
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	anthropictools "github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
	gatewaytools "github.com/digitallysavvy/go-ai/pkg/providers/gateway/tools"
	openairesponses "github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
)

// Shape is one generated tool with what the rule says about it.
type Shape struct {
	// Label names the shape in a failure: Type / Name / ProviderID.
	Label string
	// ID is the built-in id of the constructor the shape comes from.
	ID   string
	Tool types.Tool
	// Hosted: the rule says the provider sends this tool as its hosted
	// built-in tool (Type is "provider" and the id, ProviderID or else Name,
	// is the provider's built-in id). When false the tool is a function tool
	// (or, for a Type "provider" tool with an id the provider does not know,
	// dropped with a warning).
	Hosted bool
	// ProviderTypeUnknownID: Type is "provider" but the id is not the
	// provider's built-in id (an unsupported provider tool).
	ProviderTypeUnknownID bool
}

// Types are the Type values of the matrix.
var Types = []string{"", types.ToolTypeFunction, types.ToolTypeDynamic, types.ToolTypeProviderExecuted, types.ToolTypeProviderDefined}

// Bare is the id without its "provider." prefix.
func Bare(id string) string {
	if i := strings.IndexByte(id, '.'); i >= 0 {
		return id[i+1:]
	}
	return id
}

// Generate returns every shape of the matrix for one provider tool built by
// the provider's own constructor (base: it carries the constructor's args and
// typed config, so the hosted shape is a valid hosted tool): Type x Name (plain,
// the id, the bare id, empty) x ProviderID (unset, the id). knownIDs is the
// provider's table of built-in ids (the id itself is expected to be in it); a
// Type "provider" tool whose id is not in knownIDs is an unsupported provider
// tool. Empty-named tools exist only as Type "provider" with the ProviderID set.
// A shape that is not Type "provider" carries none of the constructor's
// provider config (a caller's function tool has none).
func Generate(base types.Tool, knownIDs map[string]bool) []Shape {
	id := base.ProviderID
	if id == "" {
		id = base.Name
	}
	names := []string{"my_tool", id, Bare(id), ""}
	var out []Shape
	for _, typ := range Types {
		for _, name := range names {
			for _, pid := range []string{"", id} {
				if name == "" && (typ != types.ToolTypeProviderDefined || pid == "") {
					continue
				}
				t := base
				t.Type, t.Name, t.ProviderID = typ, name, pid
				if typ != types.ToolTypeProviderDefined {
					t.ProviderOptions, t.ProviderArgs, t.ProviderExecuted = nil, nil, false
					t.Description = "a caller function"
					t.Parameters = map[string]interface{}{"type": "object"}
				}
				s := Shape{Label: fmt.Sprintf("%s Type=%q Name=%q ProviderID=%q", id, typ, name, pid), ID: id, Tool: t}
				if typ == types.ToolTypeProviderDefined {
					toolID := pid
					if toolID == "" {
						toolID = name
					}
					if knownIDs[toolID] {
						s.Hosted = true
					} else {
						s.ProviderTypeUnknownID = true
					}
				}
				out = append(out, s)
			}
		}
	}
	return out
}

// GenerateAll is Generate for every base tool; known is the set of ids of the
// base tools.
func GenerateAll(bases []types.Tool) []Shape {
	known := map[string]bool{}
	for _, b := range bases {
		known[IDOf(b)] = true
	}
	var out []Shape
	for _, b := range bases {
		out = append(out, Generate(b, known)...)
	}
	return out
}

// GenerateNone is Generate for a provider with no built-in tools: no id is
// known, so every Type "provider" shape is an unsupported provider tool.
func GenerateNone(bases []types.Tool) []Shape {
	var out []Shape
	for _, b := range bases {
		out = append(out, Generate(b, nil)...)
	}
	return out
}

// RealToolsWithPrefix is the RealTools whose id starts with prefix.
func RealToolsWithPrefix(prefix string) []types.Tool {
	var out []types.Tool
	for _, t := range RealTools() {
		if strings.HasPrefix(IDOf(t), prefix) {
			out = append(out, t)
		}
	}
	return out
}

// IDOf is the id of a constructor-built tool.
func IDOf(t types.Tool) string {
	if t.ProviderID != "" {
		return t.ProviderID
	}
	return t.Name
}

// IsFunction is the rule for a non-provider shape: it must be sent as a
// function tool named Tool.Name, never dropped, never mapped.
func (s Shape) IsFunction() bool { return s.Tool.Type != types.ToolTypeProviderDefined }

// RealTools is every provider tool the sub-packages of the SDK build (the
// constructors of anthropic/tools, openai/tool, openai/responses and
// gateway/tools): real ids for the providers that have no built-in tools of
// their own and must treat any of them as unsupported or as a function.
func RealTools() []types.Tool {
	n := 1
	no := false
	out := []types.Tool{
		anthropictools.Computer20251124(anthropictools.Computer20251124Args{DisplayWidthPx: 1920, DisplayHeightPx: 1080, DisplayNumber: &n}),
		anthropictools.Bash20250124(), anthropictools.Bash20241022(),
		anthropictools.TextEditor20250728(anthropictools.TextEditor20250728Args{}),
		anthropictools.TextEditor20241022(), anthropictools.TextEditor20250124(),
		anthropictools.TextEditor20250429(), //nolint:staticcheck // every constructor
		anthropictools.CodeExecution20250825(), anthropictools.CodeExecution20260120(), anthropictools.CodeExecution20250522(),
		anthropictools.Memory20250818(), anthropictools.ToolSearchBm2520251119(), anthropictools.ToolSearchRegex20251119(),
		anthropictools.WebSearch20260318(anthropictools.WebSearch20260318Config{}),
		anthropictools.WebSearch20260209(anthropictools.WebSearch20260209Config{}),
		anthropictools.WebSearch20250305(anthropictools.WebSearch20260209Config{}),
		anthropictools.WebFetch20260318(anthropictools.WebFetch20260318Config{UseCache: &no}),
		anthropictools.WebFetch20260209(anthropictools.WebFetch20260209Config{}),
		anthropictools.WebFetch20250910(anthropictools.WebFetch20260209Config{}),
		anthropictools.Computer20241022(anthropictools.Computer20241022Args{DisplayWidthPx: 800, DisplayHeightPx: 600}),
		anthropictools.Computer20250124(anthropictools.Computer20241022Args{DisplayWidthPx: 800, DisplayHeightPx: 600}),
		anthropictools.ComputerToolset20260801(anthropictools.ComputerToolset20260801Config{}),
		anthropictools.Advisor20260301(anthropictools.Advisor20260301Args{Model: "claude-opus-4-8"}),
		openaitool.CodeInterpreter(openaitool.CodeInterpreterConfig{}),
		openaitool.FileSearch(openaitool.FileSearchConfig{VectorStoreIDs: []string{"vs"}}),
		openaitool.ImageGeneration(openaitool.ImageGenerationConfig{}),
		openaitool.MCP(openaitool.MCPConfig{ServerLabel: "x", ServerURL: "https://example.com/mcp"}),
		openaitool.ToolSearch(openaitool.ToolSearchArgs{}),
		openaitool.WebSearch(openaitool.WebSearchConfig{}),
		openaitool.WebSearchPreview(openaitool.WebSearchPreviewConfig{}), //nolint:staticcheck // every constructor
		openairesponses.NewProgrammaticToolCallingTool(), openairesponses.NewLocalShellTool(), openairesponses.NewShellTool(),
		openairesponses.NewApplyPatchTool(), openairesponses.NewComputerTool(),
		openaitool.NewCustomTool().ToTool("custom_fn"),
		gatewaytools.NewDeepSeekFetch(gatewaytools.DeepSeekFetchConfig{}).ToTool(),
		gatewaytools.NewDeepSeekSearch(gatewaytools.DeepSeekSearchConfig{}).ToTool(),
		gatewaytools.NewBrowserbaseFetch(gatewaytools.BrowserbaseFetchConfig{}).ToTool(),
		gatewaytools.NewBrowserbaseSearch(gatewaytools.BrowserbaseSearchConfig{}).ToTool(),
		gatewaytools.NewPerplexitySearch(gatewaytools.PerplexitySearchConfig{}).ToTool(),
		gatewaytools.NewParallelSearch(gatewaytools.ParallelSearchConfig{}).ToTool(),
		gatewaytools.NewExaSearch(gatewaytools.ExaSearchConfig{}).ToTool(),
		gatewaytools.NewTakoSearch(gatewaytools.TakoSearchConfig{}).ToTool(),
	}
	return out
}
