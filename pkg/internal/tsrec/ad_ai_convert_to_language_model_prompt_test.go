package tsrec

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// convertToLanguageModelPrompt({prompt:{instructions, messages}, supportedUrls,
// download}) is the Go pipeline prompt.NormalizePromptWithDownloadSupport
// (normalise, download unsupported URLs, sniff image media types, drop empty
// text parts, merge consecutive tool messages). The TS `instructions` is the
// leading system message of the result. convertToLanguageModelMessage({message,
// downloadedAssets}) is prompt.NormalizeMessages on one message.
var convertLMPromptSpec = PureSpec{
	Adapters: map[string]PureFn{
		"convertToLanguageModelPrompt": func(args []interface{}) (interface{}, error) {
			o, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("convertToLanguageModelPrompt", arg(args, 0))
			}
			if err := onlyKeys(o, "prompt", "supportedUrls", "download"); err != nil {
				return nil, err
			}
			if s, ok := o["supportedUrls"].(map[string]interface{}); ok && len(s) > 0 {
				return nil, untranslatable("supportedUrls patterns are not wired through this adapter")
			}
			p, ok := o["prompt"].(map[string]interface{})
			if !ok {
				return nil, argErr("convertToLanguageModelPrompt prompt", o["prompt"])
			}
			if err := onlyKeys(p, "instructions", "messages"); err != nil {
				return nil, err
			}
			var msgs []types.Message
			if instr, ok := p["instructions"].(string); ok {
				msgs = append(msgs, types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: instr}}})
			} else if _, u := p["instructions"].(Undefined); !u && p["instructions"] != nil {
				return nil, untranslatable("instructions is not a string")
			}
			var rest []types.Message
			if err := into(p["messages"], &rest); err != nil {
				return nil, untranslatable("messages do not decode: %v", err)
			}
			msgs = append(msgs, rest...)
			if hasBytes(p["messages"]) {
				return nil, bytesUntranslatable()
			}
			out, err := prompt.NormalizePromptWithDownloadSupport(context.Background(), types.Prompt{Messages: msgs}, true, nil, nil)
			if err != nil {
				return nil, tsNamedErr(err)
			}
			return languageModelMessagesToTS(out.Messages), nil
		},
		"convertToLanguageModelMessage": func(args []interface{}) (interface{}, error) {
			o, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("convertToLanguageModelMessage", arg(args, 0))
			}
			if err := onlyKeys(o, "message", "downloadedAssets", "warnings"); err != nil {
				return nil, err
			}
			if d, ok := o["downloadedAssets"].(map[string]interface{}); ok && len(d) > 0 {
				return nil, untranslatable("downloaded assets are an input of the TS two-step flow")
			}
			var m types.Message
			if err := into(o["message"], &m); err != nil {
				return nil, untranslatable("message does not decode: %v", err)
			}
			if hasBytes(o["message"]) {
				return nil, bytesUntranslatable()
			}
			out, err := prompt.NormalizePromptWithDownloadSupport(context.Background(), types.Prompt{Messages: []types.Message{m}}, true, nil, nil)
			if err != nil {
				return nil, tsNamedErr(err)
			}
			l, _ := languageModelMessagesToTS(out.Messages).([]interface{})
			if len(l) != 1 {
				return nil, untranslatable("normalising one message gave %d messages", len(l))
			}
			return l[0], nil
		},
		"resetLogWarningsState": func(args []interface{}) (interface{}, error) {
			return nil, untranslatable("test-setup call")
		},
	},
	NoGo: map[string]string{
		"createDefaultDownloadFunction": "TS wrapper around a fetch; Go: prompt.AdaptURLDownload (pkg/providerutils/prompt/file_data.go:141) takes the download as given",
		"downloadAssets":                "TS step that fills downloadedAssets; Go folds it into prompt.DownloadUnsupportedFileURLs (file_data.go:519), no separate step",
		"mapToolResultOutput":           "TS maps one tool-result output with downloadedAssets; Go: prompt.NormalizeToolResultContent (file_data.go:1031) normalises a whole part, no output-only function",
	},
}

func init() {
	pureFiles = append(pureFiles,
		pureFile{Pkg: "ai", TestFile: "src/prompt/convert-to-language-model-prompt.test.ts", Spec: convertLMPromptSpec},
		pureFile{Pkg: "ai", TestFile: "src/prompt/convert-to-language-model-prompt.validation.test.ts", Spec: convertLMPromptSpec})
}

func bytesUntranslatable() error {
	return untranslatable("Uint8Array input: Go's FileData holds base64 text, so bytes and a base64 string cannot be told apart")
}

// hasBytes reports whether a decoded argument holds a Uint8Array.
func hasBytes(v interface{}) bool {
	switch x := v.(type) {
	case []byte:
		return true
	case []interface{}:
		for _, e := range x {
			if hasBytes(e) {
				return true
			}
		}
	case map[string]interface{}:
		for _, e := range x {
			if hasBytes(e) {
				return true
			}
		}
	}
	return false
}

// languageModelMessagesToTS renders Go prompt messages as the TS
// LanguageModelV4 prompt. Naming only, on top of goModelMessagesToTS: the Go
// `mimeType` mirror of `mediaType` on a file part is dropped, and a
// reasoning-file part is written with its tagged payload {type, data} (Go
// marshals that part's payload as flat base64).
func languageModelMessagesToTS(msgs []types.Message) interface{} {
	j := goModelMessagesToTS(msgs)
	l, _ := j.([]interface{})
	for i, m := range l {
		mm, _ := m.(map[string]interface{})
		parts, _ := mm["content"].([]interface{})
		for k, p := range parts {
			pm, _ := p.(map[string]interface{})
			if pm == nil {
				continue
			}
			if pm["type"] == "file" {
				if pm["mimeType"] == pm["mediaType"] {
					delete(pm, "mimeType")
				}
			}
			if pm["type"] == "reasoning-file" && i < len(msgs) && k < len(msgs[i].Content) {
				if rf, ok := msgs[i].Content[k].(types.ReasoningFileContent); ok {
					pm["data"] = renamedFileData(FromGo(rf.FileData))
				}
			}
		}
	}
	return j
}

func renamedFileData(v interface{}) interface{} {
	if d, ok := v.(map[string]interface{}); ok && d["type"] == "url" {
		if u, ok := d["url"].(string); ok {
			d["url"] = URLVal(u)
		}
	}
	return v
}
