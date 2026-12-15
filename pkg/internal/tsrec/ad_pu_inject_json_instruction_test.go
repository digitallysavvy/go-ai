package tsrec

import (
	"encoding/json"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// injectArgs is the options object of injectJsonInstruction*. The schema
// stays raw JSON: Go serialises a raw schema in its own key order, as
// JSON.stringify does for the parsed TS object.
type injectArgs struct {
	Prompt       jsStr           `json:"prompt"`
	Messages     []tsTextMessage `json:"messages"`
	Schema       json.RawMessage `json:"schema"`
	SchemaPrefix jsStr           `json:"schemaPrefix"`
	SchemaSuffix jsStr           `json:"schemaSuffix"`
}

// jsStr is an optional string: null and the recorder's undefined marker both
// become "" (Go options have no separate null).
type jsStr string

func (s *jsStr) UnmarshalJSON(b []byte) error {
	if string(b) == "null" || strings.HasPrefix(string(b), `{"$undefined"`) {
		return nil
	}
	var v string
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*s = jsStr(v)
	return nil
}

// tsTextMessage is a TS ModelMessage with text content: a string (system) or
// a list of text parts.
type tsTextMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func (a injectArgs) opts() (json.RawMessage, providerutils.InjectJSONInstructionOptions) {
	var schema json.RawMessage
	if len(a.Schema) > 0 && string(a.Schema) != "null" && !strings.HasPrefix(string(a.Schema), `{"$undefined"`) {
		schema = a.Schema
	}
	return schema, providerutils.InjectJSONInstructionOptions{SchemaPrefix: string(a.SchemaPrefix), SchemaSuffix: string(a.SchemaSuffix)}
}

func parseInjectArgs(raw json.RawMessage) (injectArgs, error) {
	var l []injectArgs
	if err := json.Unmarshal(raw, &l); err != nil || len(l) == 0 {
		return injectArgs{}, argErr("injectJsonInstruction", raw)
	}
	return l[0], nil
}

func tsMessagesToGo(in []tsTextMessage) []types.Message {
	out := make([]types.Message, 0, len(in))
	for _, m := range in {
		var parts []types.ContentPart
		var s string
		if json.Unmarshal(m.Content, &s) == nil {
			parts = []types.ContentPart{types.TextContent{Text: s}}
		} else {
			var l []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			_ = json.Unmarshal(m.Content, &l)
			for _, p := range l {
				parts = append(parts, types.TextContent{Text: p.Text})
			}
		}
		out = append(out, types.Message{Role: types.MessageRole(m.Role), Content: parts})
	}
	return out
}

// goMessagesToTS renders text messages in the TS ModelMessage shape: system
// content is a string, other roles a list of text parts.
func goMessagesToTS(in []types.Message) []interface{} {
	out := make([]interface{}, 0, len(in))
	for _, m := range in {
		var parts []interface{}
		text := ""
		for _, p := range m.Content {
			if t, ok := p.(types.TextContent); ok {
				text += t.Text
				parts = append(parts, map[string]interface{}{"type": "text", "text": t.Text})
			}
		}
		if m.Role == types.RoleSystem {
			out = append(out, map[string]interface{}{"role": "system", "content": text})
		} else {
			out = append(out, map[string]interface{}{"role": string(m.Role), "content": parts})
		}
	}
	return out
}

var injectJSONSpec = PureSpec{Raw: map[string]PureFnRaw{
	"injectJsonInstruction": func(_ []interface{}, raw json.RawMessage) (interface{}, error) {
		a, err := parseInjectArgs(raw)
		if err != nil {
			return nil, err
		}
		schema, o := a.opts()
		if schema == nil {
			return providerutils.InjectJSONInstructionSchema(string(a.Prompt), nil, o), nil
		}
		return providerutils.InjectJSONInstructionSchema(string(a.Prompt), schema, o), nil
	},
	"injectJsonInstructionIntoMessages": func(_ []interface{}, raw json.RawMessage) (interface{}, error) {
		a, err := parseInjectArgs(raw)
		if err != nil {
			return nil, err
		}
		schema, o := a.opts()
		msgs := tsMessagesToGo(a.Messages)
		if schema == nil {
			return goMessagesToTS(providerutils.InjectJSONInstructionIntoMessagesSchema(msgs, nil, o)), nil
		}
		return goMessagesToTS(providerutils.InjectJSONInstructionIntoMessagesSchema(msgs, schema, o)), nil
	},
}}

func init() {
	pureFiles = append(pureFiles,
		pureFile{Pkg: "provider-utils", TestFile: "src/inject-json-instruction.test.ts", Spec: injectJSONSpec},
		pureFile{Pkg: "ai", TestFile: "src/generate-object/inject-json-instruction.test.ts", Spec: injectJSONSpec})
}
