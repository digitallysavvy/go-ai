package tsrec

import (
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// convertToLanguageModelV4FilePart(data): the Go counterpart for tagged file
// data is prompt.NormalizeFileData. The untagged inputs (a bare string, bytes,
// URL or provider-reference record) are normalised by Go code that is not
// exported (the nearest, pkg/ai normalizeUploadFileData, is a different unit),
// so those calls are partial.
func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "ai", TestFile: "src/prompt/file-part-data.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
		"convertToLanguageModelV4FilePart": func(args []interface{}) (interface{}, error) {
			o, ok := arg(args, 0).(map[string]interface{})
			if !ok || o["type"] == nil {
				return nil, untranslatable("untagged data content: no exported Go normaliser (needs-area-hook)")
			}
			var fd types.FileData
			typ, _ := o["type"].(string)
			fd.Type = types.FileDataType(typ)
			switch typ {
			case "data":
				switch d := o["data"].(type) {
				case []byte:
					fd.Data = d
				case string:
					fd.DataString = d
				default:
					return nil, untranslatable("data payload %T", o["data"])
				}
			case "url":
				u, _ := o["url"].(URLVal)
				fd.URL = string(u)
				if s, ok := o["originalUrl"].(string); ok {
					fd.OriginalURL = s
				}
			case "reference":
				if err := into(o["reference"], &fd.Reference); err != nil {
					return nil, untranslatable("reference: %v", err)
				}
			case "text":
				fd.Text, _ = o["text"].(string)
			}
			n, err := prompt.NormalizeFileData(fd)
			if err != nil {
				return nil, err
			}
			data := map[string]interface{}{"type": string(n.Type)}
			switch n.Type {
			case types.FileDataTypeData:
				if n.DataString != "" {
					data["data"] = n.DataString
				} else {
					data["data"] = n.Data
				}
			case types.FileDataTypeURL:
				data["url"] = URLVal(n.URL)
				if n.OriginalURL != "" {
					data["originalUrl"] = n.OriginalURL
				}
			case types.FileDataTypeReference:
				data["reference"] = FromGo(n.Reference)
			case types.FileDataTypeText:
				data["text"] = n.Text
			}
			var mt interface{} = Undefined{}
			if n.MediaType != "" {
				mt = n.MediaType
			}
			return map[string]interface{}{"data": data, "mediaType": mt}, nil
		},
	}}})
}
