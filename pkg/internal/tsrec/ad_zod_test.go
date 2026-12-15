package tsrec

import (
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// zodToJSONSchema renders a recorded zod v4 schema ({def, type}) as the JSON
// Schema Go tools carry (representation only). Only the kinds whose JSON
// Schema is exact are translated: object (all keys required), string, number
// (finite, no checks), boolean. Anything else (optional, pipe, transform,
// refinements, checks) is Untranslatable: the replay never guesses.
func zodToJSONSchema(v interface{}) (map[string]interface{}, error) {
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, untranslatable("schema is not a recorded zod schema")
	}
	def, _ := m["def"].(map[string]interface{})
	if def == nil {
		return nil, untranslatable("schema has no zod definition")
	}
	if chk, ok := def["checks"].([]interface{}); ok && len(chk) > 0 {
		return nil, untranslatable("zod checks have no exact JSON Schema form here")
	}
	for k := range def {
		switch k {
		case "type", "shape", "checks":
		default:
			return nil, untranslatable("zod definition key %q has no JSON Schema form here", k)
		}
	}
	switch def["type"] {
	case "string", "boolean":
		return map[string]interface{}{"type": def["type"]}, nil
	case "number":
		if m["isFinite"] == false {
			return nil, untranslatable("non-finite zod number")
		}
		return map[string]interface{}{"type": "number"}, nil
	case "object":
		shape, _ := def["shape"].(map[string]interface{})
		props := map[string]interface{}{}
		req := []interface{}{}
		keys := make([]string, 0, len(shape))
		for k := range shape {
			keys = append(keys, k)
		}
		sortStrings(keys)
		for _, k := range keys {
			p, err := zodToJSONSchema(shape[k])
			if err != nil {
				return nil, err
			}
			props[k] = p
			req = append(req, k)
		}
		out := map[string]interface{}{"type": "object", "properties": props, "additionalProperties": false}
		if len(req) > 0 {
			out["required"] = req
		}
		return out, nil
	}
	return nil, untranslatable("zod type %v has no JSON Schema form here", def["type"])
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// recordedToolsToGo renders the recorded `tools` record (name -> tool) as Go
// tools. A tool with a key outside the ones listed (an execute, a
// toModelOutput, a provider tool's args ...) is Untranslatable.
func recordedToolsToGo(v interface{}) ([]types.Tool, error) {
	switch x := v.(type) {
	case Undefined, nil:
		return nil, nil
	case map[string]interface{}:
		names := make([]string, 0, len(x))
		for k := range x {
			names = append(names, k)
		}
		sortStrings(names)
		var out []types.Tool
		for _, name := range names {
			tm, ok := x[name].(map[string]interface{})
			if !ok {
				return nil, untranslatable("tool %q is not an object", name)
			}
			if err := onlyKeys(tm, "description", "title", "inputSchema", "metadata", "type"); err != nil {
				return nil, err
			}
			t := types.Tool{Name: name}
			t.Description, _ = tm["description"].(string)
			t.Title, _ = tm["title"].(string)
			if s, ok := tm["type"].(string); ok {
				t.Type = s
			}
			if md, ok := tm["metadata"].(map[string]interface{}); ok {
				t.Metadata = md
			}
			if sch, ok := tm["inputSchema"].(map[string]interface{}); ok {
				if js, ok := sch["jsonSchema"]; ok { // jsonSchema(...) result
					t.Parameters = js
				} else {
					g, err := zodToJSONSchema(sch)
					if err != nil {
						return nil, err
					}
					t.Parameters = g
				}
			}
			out = append(out, t)
		}
		return out, nil
	}
	return nil, untranslatable("tools is a %T", v)
}

var _ = fmt.Sprint
