package providerutils

import "github.com/digitallysavvy/go-ai/pkg/provider/types"

// IsProviderToolType is the one predicate of "this tool may be a provider
// tool", used by every request builder and by NewToolNameMapping: a tool of
// Type "provider" or a hand-built tool with no Type (whose Name is then its id,
// like the Go constructors name it); never a tool that says it is a function.
// Whether it IS one is then its id being in the provider's table.
func IsProviderToolType(t types.Tool) bool {
	return t.Type != types.ToolTypeFunction
}

// ProviderToolID is the TS tool id of a Go tool: ProviderID for a provider
// tool (Type "provider"), otherwise the tool Name, since the Go constructors
// name a provider tool after its id ("anthropic.bash_20250124").
func ProviderToolID(t types.Tool) string {
	if t.Type == types.ToolTypeProviderDefined && t.ProviderID != "" {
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
// Only tools IsProviderToolType accepts count (TS tool.type === 'provider': a
// Go tool that says it is a function never does; a typeless tool counts when
// its Name is a table id); a tool whose id is not in the table adds nothing; for a repeated name or provider
// name the last tool wins (TS assigns in order). With no tools nothing maps.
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
