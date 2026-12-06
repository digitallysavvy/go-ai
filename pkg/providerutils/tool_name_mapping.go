package providerutils

import "github.com/digitallysavvy/go-ai/pkg/provider/types"

// ProviderToolID is the TS tool id of a Go tool: ProviderID for a provider tool
// (Type "provider"), otherwise the tool Name, since the Go constructors name a
// provider tool after its id ("anthropic.bash_20250124").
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
// provider's tool name and true, or false when the id is not in the table. A
// tool whose id is not in the table, or that has no name, adds nothing; for a
// repeated name or provider name the last tool wins (TS assigns in order).
func NewToolNameMapping(tools []types.Tool, providerToolName func(id string) (string, bool)) *ToolNameMapping {
	m := &ToolNameMapping{toProvider: map[string]string{}, toCustom: map[string]string{}}
	for _, t := range tools {
		if t.Name == "" {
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
