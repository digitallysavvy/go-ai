// Package toolshapes generates the tool shapes the provider-tool decision
// tests run every provider through, and derives the expectation from the one
// rule: a tool is a provider tool if and only if its Type is
// types.ToolTypeProviderDefined (TS tool.type === 'provider').
//
// A tool of any other Type (empty, "function", "dynamic", "provider-executed")
// is a function tool under its own Name, whatever its Name or ProviderID looks
// like: a name chosen by a caller or by a remote MCP server must never select a
// provider-executed tool.
package toolshapes

import (
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Shape is one generated tool with what the rule says about it.
type Shape struct {
	// Label names the shape in a failure: Type / Name / ProviderID.
	Label string
	Tool  types.Tool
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

// Generate returns every shape of the matrix for one provider tool id:
// Type x Name (plain, the id, the id without its "provider." prefix, empty) x
// ProviderID (unset, the id). knownIDs is the provider's table of built-in ids
// (the id itself is expected to be in it); a Type "provider" tool whose id is
// not in knownIDs is an unsupported provider tool. Empty-named tools exist only
// as Type "provider" with the ProviderID set (a function tool needs a name).
func Generate(id string, knownIDs map[string]bool) []Shape {
	bare := id
	for i := 0; i < len(id); i++ {
		if id[i] == '.' {
			bare = id[i+1:]
			break
		}
	}
	names := []string{"my_tool", id, bare, ""}
	var out []Shape
	for _, typ := range Types {
		for _, name := range names {
			for _, pid := range []string{"", id} {
				if name == "" && !(typ == types.ToolTypeProviderDefined && pid != "") {
					continue
				}
				t := types.Tool{Type: typ, Name: name, ProviderID: pid, Description: "d", Parameters: map[string]interface{}{"type": "object"}}
				s := Shape{Label: fmt.Sprintf("Type=%q Name=%q ProviderID=%q", typ, name, pid), Tool: t}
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

// IsFunction is the rule for a non-provider shape: it must be sent as a
// function tool named Tool.Name, never dropped, never mapped.
func (s Shape) IsFunction() bool { return s.Tool.Type != types.ToolTypeProviderDefined }
