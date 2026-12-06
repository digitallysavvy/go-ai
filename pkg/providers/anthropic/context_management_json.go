package anthropic

import (
	"encoding/json"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
)

// MarshalJSON implements custom JSON marshaling for ContextManagement
func (cm *ContextManagement) MarshalJSON() ([]byte, error) {
	// Convert edits to JSON-serializable format
	var editsJSON []map[string]interface{}
	for _, edit := range cm.Edits {
		editMap, err := marshalEdit(edit)
		if err != nil {
			return nil, err
		}
		editsJSON = append(editsJSON, editMap)
	}

	return jsonstr.StdMarshalRecovering(map[string]interface{}{
		"edits": editsJSON,
	})
}

// MarshalJSON implements custom JSON marshaling for ClearThinkingEdit
func (e *ClearThinkingEdit) MarshalJSON() ([]byte, error) {
	result := map[string]interface{}{
		"type": e.Type,
	}

	if e.Keep != nil {
		switch k := e.Keep.(type) {
		case *KeepAllThinking:
			result["keep"] = "all"
		case *KeepRecentThinkingTurns:
			result["keep"] = map[string]interface{}{
				"type":  k.Type,
				"value": k.Value,
			}
		}
	}

	return jsonstr.StdMarshalRecovering(result)
}

// marshalEdit converts a ContextManagementEdit to a map for JSON serialization
func marshalEdit(edit ContextManagementEdit) (map[string]interface{}, error) {
	switch e := edit.(type) {
	case *ClearToolUsesEdit:
		return marshalClearToolUsesEdit(e)
	case *ClearThinkingEdit:
		return marshalClearThinkingEdit(e)
	case *CompactEdit:
		return marshalCompactEdit(e)
	default:
		return nil, cycleguard.Errorf("unknown edit type: %T", edit)
	}
}

// marshalClearToolUsesEdit converts ClearToolUsesEdit to map
func marshalClearToolUsesEdit(e *ClearToolUsesEdit) (map[string]interface{}, error) {
	result := map[string]interface{}{
		"type": e.Type,
	}

	if e.Trigger != nil {
		result["trigger"] = map[string]interface{}{
			"type":  e.Trigger.Type,
			"value": e.Trigger.Value,
		}
	}

	if e.Keep != nil {
		result["keep"] = map[string]interface{}{
			"type":  e.Keep.Type,
			"value": e.Keep.Value,
		}
	}

	if e.ClearAtLeast != nil {
		result["clearAtLeast"] = map[string]interface{}{
			"type":  e.ClearAtLeast.Type,
			"value": e.ClearAtLeast.Value,
		}
	}

	if e.ClearToolInputs != nil {
		result["clearToolInputs"] = *e.ClearToolInputs
	}

	if e.ExcludeTools != nil {
		result["excludeTools"] = e.ExcludeTools
	}

	return result, nil
}

// marshalClearThinkingEdit converts ClearThinkingEdit to map
func marshalClearThinkingEdit(e *ClearThinkingEdit) (map[string]interface{}, error) {
	result := map[string]interface{}{
		"type": e.Type,
	}

	// Handle the Keep field based on its concrete type
	if e.Keep != nil {
		switch k := e.Keep.(type) {
		case *KeepAllThinking:
			result["keep"] = "all"
		case *KeepRecentThinkingTurns:
			result["keep"] = map[string]interface{}{
				"type":  k.Type,
				"value": k.Value,
			}
		default:
			return nil, cycleguard.Errorf("unknown keep type: %T", k)
		}
	}

	return result, nil
}

// marshalCompactEdit converts CompactEdit to map
func marshalCompactEdit(e *CompactEdit) (map[string]interface{}, error) {
	result := map[string]interface{}{
		"type": e.Type,
	}

	if e.Trigger != nil {
		result["trigger"] = map[string]interface{}{
			"type":  e.Trigger.Type,
			"value": e.Trigger.Value,
		}
	}

	if e.PauseAfterCompaction != nil {
		result["pauseAfterCompaction"] = *e.PauseAfterCompaction
	}

	if e.Instructions != nil {
		result["instructions"] = *e.Instructions
	}

	return result, nil
}

// UnmarshalJSON implements custom JSON unmarshaling for ContextManagement
// (the request-side option type). It decodes each edit in "edits" based on
// its "type" discriminator, mirroring the TS zod discriminated union in
// anthropicLanguageModelOptions.contextManagement. Used to decode per-call
// providerOptions.anthropic.contextManagement (see call_options.go).
func (cm *ContextManagement) UnmarshalJSON(data []byte) error {
	var raw struct {
		Edits []json.RawMessage `json:"edits"`
	}
	if err := unmarshalOptionsExact(data, &raw); err != nil {
		return err
	}

	edits := make([]ContextManagementEdit, 0, len(raw.Edits))
	for _, rawEdit := range raw.Edits {
		var typeCheck struct {
			Type string `json:"type"`
		}
		if err := unmarshalOptionsExact(rawEdit, &typeCheck); err != nil {
			return err
		}

		switch typeCheck.Type {
		case "clear_tool_uses_20250919":
			var e ClearToolUsesEdit
			if err := unmarshalOptionsExact(rawEdit, &e); err != nil {
				return err
			}
			edits = append(edits, &e)

		case "clear_thinking_20251015":
			var raw2 struct {
				Type string          `json:"type"`
				Keep json.RawMessage `json:"keep"`
			}
			if err := unmarshalOptionsExact(rawEdit, &raw2); err != nil {
				return err
			}
			e := &ClearThinkingEdit{Type: raw2.Type}
			if len(raw2.Keep) > 0 {
				var keepStr string
				if err := json.Unmarshal(raw2.Keep, &keepStr); err == nil {
					if keepStr != "all" {
						return fmt.Errorf("contextManagement: clear_thinking_20251015 keep must be \"all\" or {type, value}, got %q", keepStr)
					}
					e.Keep = &KeepAllThinking{Value: "all"}
				} else {
					var turns KeepRecentThinkingTurns
					if err := unmarshalOptionsExact(raw2.Keep, &turns); err != nil {
						return err
					}
					e.Keep = &turns
				}
			}
			edits = append(edits, e)

		case "compact_20260112":
			var e CompactEdit
			if err := unmarshalOptionsExact(rawEdit, &e); err != nil {
				return err
			}
			edits = append(edits, &e)

		default:
			return fmt.Errorf("contextManagement: unknown edit type %q", typeCheck.Type)
		}
	}

	cm.Edits = edits
	return nil
}

// UnmarshalJSON implements custom JSON unmarshaling for ContextManagementResponse
func (cmr *ContextManagementResponse) UnmarshalJSON(data []byte) error {
	var raw struct {
		AppliedEdits []json.RawMessage `json:"applied_edits"`
	}

	if err := jsonexact.Unmarshal(data, &raw); err != nil {
		return err
	}

	// Parse each applied edit based on its type
	cmr.AppliedEdits = make([]AppliedEdit, 0, len(raw.AppliedEdits))
	for _, rawEdit := range raw.AppliedEdits {
		// First, peek at the type
		var typeCheck struct {
			Type string `json:"type"`
		}
		if err := jsonexact.Unmarshal(rawEdit, &typeCheck); err != nil {
			return err
		}

		// Parse based on type
		var edit AppliedEdit
		switch typeCheck.Type {
		case "clear_tool_uses_20250919":
			var e AppliedClearToolUsesEdit
			if err := jsonexact.Unmarshal(rawEdit, &e); err != nil {
				return err
			}
			edit = &e

		case "clear_thinking_20251015":
			var e AppliedClearThinkingEdit
			if err := jsonexact.Unmarshal(rawEdit, &e); err != nil {
				return err
			}
			edit = &e

		case "compact_20260112":
			var e AppliedCompactEdit
			if err := jsonexact.Unmarshal(rawEdit, &e); err != nil {
				return err
			}
			edit = &e

		default:
			// Skip unknown edit types for forward compatibility
			continue
		}

		cmr.AppliedEdits = append(cmr.AppliedEdits, edit)
	}

	return nil
}

// wireContextManagement is the request body form of the option: the API names
// the clear_tool_uses and compact fields in snake_case (TS maps clearAtLeast
// to clear_at_least, and so on); MarshalJSON keeps the camelCase option names
// so the type round-trips through UnmarshalJSON.
func wireContextManagement(cm *ContextManagement) (map[string]interface{}, error) {
	edits := make([]map[string]interface{}, 0, len(cm.Edits))
	for _, edit := range cm.Edits {
		m, err := marshalEdit(edit)
		if err != nil {
			return nil, err
		}
		for from, to := range map[string]string{
			"clearAtLeast":         "clear_at_least",
			"clearToolInputs":      "clear_tool_inputs",
			"excludeTools":         "exclude_tools",
			"pauseAfterCompaction": "pause_after_compaction",
		} {
			if v, ok := m[from]; ok {
				delete(m, from)
				m[to] = v
			}
		}
		edits = append(edits, m)
	}
	return map[string]interface{}{"edits": edits}, nil
}

// unmarshalOptionsExact is json.Unmarshal for user-supplied provider options
// with exact (case-sensitive) key matching: zod matches keys exactly and
// strips an unknown one, while encoding/json would also fill a field from a
// key that differs only in case.
func unmarshalOptionsExact(data []byte, v interface{}) error {
	return jsonstr.StdUnmarshal(jsonexact.Filter(data, v), v)
}
