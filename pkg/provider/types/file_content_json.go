package types

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// MarshalJSON writes the TypeScript ModelMessage FilePart shape
// (packages/ai/src/prompt/content-part.ts filePartSchema), as TS
// toResponseMessages writes a generated file: `type`, `data`, `mediaType`,
// and `filename`, `providerOptions`, `providerMetadata` when set. `data` is
//   - inline data: the base64 string (FileData.DataString, else base64 of
//     FileData.Data or of the legacy Data field);
//   - a URL: the URL string as the caller wrote it (FileData.OriginalURL,
//     else FileData.URL or the legacy URL field), the form JSON.stringify
//     gives a TS URL and filePartSchema accepts;
//   - a provider reference: {"type":"reference","reference":{...}} (the
//     legacy Reference string under the "" key, as prompt normalization
//     reads it);
//   - text: {"type":"text","text":...}.
//
// `mediaType` is MediaType, else MimeType, else FileData.MediaType. No
// `fileData` or `mimeType` key is written; UnmarshalJSON reads this shape
// and the v0.5 Go shape.
func (f FileContent) MarshalJSON() ([]byte, error) {
	type filePartJSON struct {
		Type             string                 `json:"type"`
		Data             interface{}            `json:"data"`
		MediaType        string                 `json:"mediaType"`
		Filename         string                 `json:"filename,omitempty"`
		ProviderOptions  map[string]interface{} `json:"providerOptions,omitempty"`
		ProviderMetadata json.RawMessage        `json:"providerMetadata,omitempty"`
	}
	mediaType := f.MediaType
	if mediaType == "" {
		mediaType = f.MimeType
	}
	if mediaType == "" {
		mediaType = f.FileData.MediaType
	}
	return jsonstr.Marshal(filePartJSON{
		Type:             f.ContentType(),
		Data:             f.tsFilePartData(),
		MediaType:        mediaType,
		Filename:         f.Filename,
		ProviderOptions:  f.ProviderOptions,
		ProviderMetadata: f.ProviderMetadata,
	})
}

// tsFilePartData is the value of the TS FilePart `data` member.
func (f FileContent) tsFilePartData() interface{} {
	data := f.FileData
	if data.Type == "" {
		switch {
		case len(f.Data) > 0:
			data = FileData{Type: FileDataTypeData, Data: f.Data}
		case f.URL != "":
			data = FileData{Type: FileDataTypeURL, URL: f.URL}
		case f.Reference != "":
			data = FileData{Type: FileDataTypeReference, Reference: ProviderReference{"": f.Reference}}
		case f.Text != "":
			data = FileData{Type: FileDataTypeText, Text: f.Text}
		default:
			return ""
		}
	}
	switch data.Type {
	case FileDataTypeData:
		if data.DataString != "" {
			return data.DataString
		}
		return base64.StdEncoding.EncodeToString(data.Data)
	case FileDataTypeURL:
		if data.OriginalURL != "" {
			return data.OriginalURL
		}
		return data.URL
	case FileDataTypeReference:
		return FileData{Type: FileDataTypeReference, Reference: data.Reference}
	case FileDataTypeText:
		return FileData{Type: FileDataTypeText, Text: data.Text}
	default:
		// A stream (or an unknown type) has no TS form; FileData writes its
		// tagged type as before.
		return data
	}
}

// UnmarshalJSON reads the TS FilePart shape MarshalJSON writes and every
// `data` form filePartSchema accepts, plus the v0.5 Go shape:
//   - a JSON object with a `fileData` member, or without a `data` member, is
//     the v0.5 shape and decodes exactly as v0.5 decoded it (FileData with
//     base64 bytes; the flat Data, MimeType, URL, Reference, Text fields);
//   - otherwise `data` is the TS value: a string that parses as a URL (TS
//     convertToLanguageModelV4FilePart, `new URL(content)`) becomes a URL
//     FileData (OriginalURL set when the serialization differs, as TS
//     convertUrlStringToFilePartData); any other string is base64 inline
//     data (FileData.Data when it is canonical standard base64, the form
//     MarshalJSON writes, else FileData.DataString as given); a tagged {type:"data"|"url"|"reference"|
//     "text"} object its FileData; any other object a bare provider
//     reference (TS providerReferenceSchema, string values).
func (f *FileContent) UnmarshalJSON(b []byte) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return nil
	}
	type fileContentAlias FileContent
	var probe struct {
		Data     json.RawMessage `json:"data"`
		FileData json.RawMessage `json:"fileData"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return err
	}
	if jsonHasValue(probe.FileData) || !jsonHasValue(probe.Data) {
		var v fileContentAlias
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = FileContent(v)
		return nil
	}
	var rest struct {
		fileContentAlias
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(b, &rest); err != nil {
		return err
	}
	out := FileContent(rest.fileContentAlias)
	data, err := decodeTSFilePartData(rest.Data)
	if err != nil {
		return err
	}
	out.FileData, out.Data = data, nil
	*f = out
	return nil
}

func jsonHasValue(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

var errFilePartData = errors.New("file part data must be a string or an object")

// decodeTSFilePartData decodes a TS FilePart `data` value.
func decodeTSFilePartData(raw json.RawMessage) (FileData, error) {
	raw = bytes.TrimSpace(raw)
	switch raw[0] {
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return FileData{}, err
		}
		if parsed, err := urlnorm.Parse(s); err == nil {
			data := FileData{Type: FileDataTypeURL, URL: parsed.String()}
			if data.URL != s {
				data.OriginalURL = s
			}
			return data, nil
		}
		return inlineTSFileData(s)
	case '{':
		var tagged struct {
			Type        FileDataType      `json:"type"`
			Data        *string           `json:"data"`
			URL         string            `json:"url"`
			OriginalURL string            `json:"originalUrl"`
			Reference   ProviderReference `json:"reference"`
			Text        string            `json:"text"`
		}
		if err := json.Unmarshal(raw, &tagged); err == nil {
			switch tagged.Type {
			case FileDataTypeData:
				s := ""
				if tagged.Data != nil {
					s = *tagged.Data
				}
				return inlineTSFileData(s)
			case FileDataTypeURL:
				return FileData{Type: FileDataTypeURL, URL: tagged.URL, OriginalURL: tagged.OriginalURL}, nil
			case FileDataTypeReference:
				return FileData{Type: FileDataTypeReference, Reference: tagged.Reference}, nil
			case FileDataTypeText:
				return FileData{Type: FileDataTypeText, Text: tagged.Text}, nil
			}
		}
		var reference ProviderReference
		if err := json.Unmarshal(raw, &reference); err != nil {
			return FileData{}, err
		}
		return FileData{Type: FileDataTypeReference, Reference: reference}, nil
	default:
		return FileData{}, errFilePartData
	}
}

func inlineTSFileData(s string) (FileData, error) {
	// The canonical base64 form MarshalJSON writes for bytes reads back as
	// the bytes, so a written value decodes to itself; any other string is
	// kept as given (TS passes the string to the provider).
	if decoded, err := base64.StdEncoding.DecodeString(s); err == nil && len(decoded) > 0 && base64.StdEncoding.EncodeToString(decoded) == s {
		return FileData{Type: FileDataTypeData, Data: decoded}, nil
	}
	return FileData{Type: FileDataTypeData, DataString: s}, nil
}
