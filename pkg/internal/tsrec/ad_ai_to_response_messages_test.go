package tsrec

import (
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// generatedContentToGo renders one TS generated content part (the `content`
// argument of toResponseMessages) in the Go part shape. Naming only:
//   - a generated file is {file: {base64Data|uint8ArrayData, mediaType}} and
//     becomes {data (base64), mediaType};
//   - a tool-result part's `output` is the tool's raw result (Go: `result`);
//   - a tool-error's error value is kept as it is (text or error record).
func generatedContentToGo(p interface{}) (interface{}, error) {
	m, ok := p.(map[string]interface{})
	if !ok {
		return nil, untranslatable("content part is not an object")
	}
	out := map[string]interface{}{}
	for k, v := range m {
		if _, u := v.(Undefined); u {
			continue
		}
		out[k] = v
	}
	switch m["type"] {
	case "file", "reasoning-file":
		f, ok := m["file"].(map[string]interface{})
		if !ok {
			return nil, untranslatable("file part without a file object")
		}
		delete(out, "file")
		for k, v := range f {
			if _, u := v.(Undefined); u {
				continue
			}
			switch k {
			case "uint8ArrayData", "base64Data":
				// bytes and base64 text are the same payload (Go FileData
				// holds base64 text).
				out["fileData"] = map[string]interface{}{"type": "data", "data": v}
			default:
				out[k] = v
			}
		}
	case "tool-result", "tool-error":
		if _, ok := out["input"].(map[string]interface{}); !ok && out["input"] != nil {
			return nil, untranslatable("a %s part with a non-object input has no Go form (Input is an object)", m["type"])
		}
		if o, ok := out["output"]; ok && m["type"] == "tool-result" {
			delete(out, "output")
			out["result"] = o
		}
	case "tool-approval-request", "tool-approval-response":
		if tc, ok := out["toolCall"].(map[string]interface{}); ok {
			n := map[string]interface{}{}
			for k, v := range tc {
				if _, u := v.(Undefined); u {
					continue
				}
				n[k] = v
			}
			if id, ok := n["toolCallId"]; ok {
				n["id"] = id
				delete(n, "toolCallId")
			}
			if in, ok := n["input"]; ok {
				delete(n, "input")
				n["arguments"] = in
			}
			out["toolCall"] = n
		}
	}
	return out, nil
}

func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "ai", TestFile: "src/generate-text/to-response-messages.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
		"toResponseMessages": func(args []interface{}) (interface{}, error) {
			o, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("toResponseMessages", arg(args, 0))
			}
			if err := onlyKeys(o, "content", "tools"); err != nil {
				return nil, err
			}
			// tools only matter through toModelOutput; a tool with any key
			// besides description and inputSchema has no Go form.
			if tools, ok := o["tools"].(map[string]interface{}); ok {
				for _, t := range tools {
					tm, _ := t.(map[string]interface{})
					if err := onlyKeys(tm, "description", "inputSchema"); err != nil {
						return nil, err
					}
				}
			}
			list, _ := o["content"].([]interface{})
			parts := make([]interface{}, 0, len(list))
			for _, p := range list {
				g, err := generatedContentToGo(p)
				if err != nil {
					return nil, err
				}
				parts = append(parts, g)
			}
			var msg types.Message
			if err := into(map[string]interface{}{"role": "assistant", "content": parts}, &msg); err != nil {
				return nil, untranslatable("content does not decode as Go parts: %v", err)
			}
			return flattenInlineFileData(goModelMessagesToTS(providerutils.ConvertToResponseMessages(nil, msg.Content, nil))), nil
		},
		"convertDataContentToUint8Array": func(args []interface{}) (interface{}, error) {
			return nil, untranslatable("helper call of the test setup, not asserted")
		},
	}}})
}

// flattenInlineFileData renders Go's tagged inline payload {type:"data",data}
// of a file part as the TS DataContent it stands for (the base64 text).
func flattenInlineFileData(v interface{}) interface{} {
	switch x := v.(type) {
	case []interface{}:
		for _, e := range x {
			flattenInlineFileData(e)
		}
	case map[string]interface{}:
		if x["type"] == "file" || x["type"] == "reasoning-file" {
			if d, ok := x["data"].(map[string]interface{}); ok && d["type"] == "data" {
				if s, ok := d["data"].(string); ok {
					x["data"] = s
				}
			}
		}
		for _, e := range x {
			flattenInlineFileData(e)
		}
	}
	return v
}
