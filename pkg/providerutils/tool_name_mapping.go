package providerutils

import (
	"fmt"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// IsProviderToolType is the ONE predicate of "this tool is a provider tool",
// used by every request builder, tool-choice lookup, tool-name table, history
// conversion and response-name mapping: a tool is a provider tool if and only
// if its Type is types.ToolTypeProviderDefined (TS tool.type === 'provider').
// A tool of any other Type (empty, "function", "dynamic") is a function tool
// under its own name, whatever the name looks like: a name chosen by a caller
// or by a remote MCP server must never select a provider-executed tool.
func IsProviderToolType(t types.Tool) bool {
	return t.Type == types.ToolTypeProviderDefined
}

// ProviderToolID is the TS tool id of a provider tool: its ProviderID, or its
// Name when the (Type "provider") tool has no ProviderID, since the Go
// constructors name a provider tool after its id ("anthropic.bash_20250124").
// A tool that is not a provider tool (IsProviderToolType) has no id: "".
func ProviderToolID(t types.Tool) string {
	if !IsProviderToolType(t) {
		return ""
	}
	if t.ProviderID != "" {
		return t.ProviderID
	}
	return t.Name
}

// ToolNameMapping is TS ToolNameMapping (a nil *ToolNameMapping maps nothing): the custom name a caller gave a
// provider tool and the name the provider API knows it by.
type ToolNameMapping struct {
	toProvider map[string]string
	toCustom   map[string]string
}

// NewToolNameMapping is TS createToolNameMapping({tools, providerToolNames}).
// providerToolName is the providerToolNames table: for a tool id it returns the
// provider's tool name and true, or false when the id is not in the table.
// Only tools IsProviderToolType accepts count (TS tool.type === 'provider');
// a tool whose id is not in the table adds nothing; for a repeated name or
// provider name the last tool wins (TS assigns in order). With no tools
// nothing maps.
func NewToolNameMapping(tools []types.Tool, providerToolName func(id string) (string, bool)) *ToolNameMapping {
	m := &ToolNameMapping{toProvider: map[string]string{}, toCustom: map[string]string{}}
	for _, t := range tools {
		if !IsProviderToolType(t) {
			continue
		}
		if wire, ok := providerToolName(ProviderToolID(t)); ok {
			m.toProvider[t.Name] = wire
			m.toCustom[wire] = t.Name
		}
	}
	return m
}

// ToProviderToolName maps a custom tool name to the provider's name; a name
// with no mapping is returned as it is.
func (m *ToolNameMapping) ToProviderToolName(customToolName string) string {
	if m == nil {
		return customToolName
	}
	if wire, ok := m.toProvider[customToolName]; ok {
		return wire
	}
	return customToolName
}

// ToCustomToolName maps a provider tool name to the caller's custom name; a
// name with no mapping is returned as it is.
func (m *ToolNameMapping) ToCustomToolName(providerToolName string) string {
	if m == nil {
		return providerToolName
	}
	if name, ok := m.toCustom[providerToolName]; ok {
		return name
	}
	return providerToolName
}

// CustomToolNames is the provider name -> custom name table, nil when no tool is
// mapped (for response parsers that take the table itself).
func (m *ToolNameMapping) CustomToolNames() map[string]string {
	if m == nil {
		return nil
	}
	if len(m.toCustom) == 0 {
		return nil
	}
	return m.toCustom
}

// ValidateUniqueToolNames refuses a request in which a tool name is shared by
// tools that a call could be dispatched to ambiguously. TS cannot express it
// (the tools are a record keyed by name); in Go a function tool and another
// tool of the same name is ambiguous: the model's call maps to that name and
// the SDK would run whichever tool comes first in the list.
//
// The rule: a name shared by two or more tools is an error only when at least
// one of them is NOT a typed provider tool (Type other than
// types.ToolTypeProviderDefined: empty, "function", "dynamic"). Two or more
// typed provider tools may share a name (two MCP tools of different servers
// keep the default name "openai.mcp"; the provider sends each of them), as
// before this check existed. The comparison is case-sensitive and exact
// ("Bash" and "bash" are different names). The error is an
// InvalidArgumentError on "tools" with the text
//
//	two tools of the request are named "<name>": tool names must be unique
//
// returned before any request is sent. Tools with an empty name are skipped.
// Providers that send only function tools do not call it (the vendor API
// rejects a duplicate itself).
func ValidateUniqueToolNames(tools []types.Tool) error {
	type group struct {
		count int
		typed int
	}
	seen := make(map[string]*group, len(tools))
	for _, t := range tools {
		if t.Name == "" {
			continue
		}
		g := seen[t.Name]
		if g == nil {
			g = &group{}
			seen[t.Name] = g
		}
		g.count++
		if IsProviderToolType(t) {
			g.typed++
		}
		if g.count > 1 && g.typed < g.count {
			return providererrors.NewArgumentError("tools", fmt.Sprintf("two tools of the request are named %q: tool names must be unique", t.Name), nil)
		}
	}
	return nil
}
