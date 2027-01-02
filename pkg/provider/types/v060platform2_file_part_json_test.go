package types

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Ruling 45/54: a FileContent is written as the TS ModelMessage FilePart
// (packages/ai/src/prompt/content-part.ts filePartSchema: `data` is a base64
// string, a URL string, or a tagged {type:"data"|"url"|"reference"|"text"}
// object; `mediaType`; optional `filename` and `providerOptions`), as TS
// toResponseMessages writes a generated file ({type:"file", data:
// file.base64, mediaType}). It reads that shape and the v0.5 Go shape
// ({"fileData":{...}, "data":<base64 bytes>, ...}).

func v060p2MarshalMap(t *testing.T, v interface{}) map[string]interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestV060platform2FileContentWritesTSShape(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   FileContent
		want map[string]interface{}
	}{
		{"data bytes", FileContent{FileData: FileData{Type: FileDataTypeData, Data: []byte("hello")}, MediaType: "text/plain"},
			map[string]interface{}{"type": "file", "data": "aGVsbG8=", "mediaType": "text/plain"}},
		{"data string", FileContent{FileData: FileData{Type: FileDataTypeData, DataString: "aGVsbG8="}, MediaType: "text/plain", Filename: "a.txt"},
			map[string]interface{}{"type": "file", "data": "aGVsbG8=", "mediaType": "text/plain", "filename": "a.txt"}},
		{"legacy data", FileContent{Data: []byte("hello"), MimeType: "text/plain"},
			map[string]interface{}{"type": "file", "data": "aGVsbG8=", "mediaType": "text/plain"}},
		{"url", FileContent{FileData: FileData{Type: FileDataTypeURL, URL: "https://example.com/a.png"}, MediaType: "image/png"},
			map[string]interface{}{"type": "file", "data": "https://example.com/a.png", "mediaType": "image/png"}},
		{"url with original", FileContent{FileData: FileData{Type: FileDataTypeURL, URL: "gs://b/My%20File.pdf", OriginalURL: "gs://b/My File.pdf"}, MediaType: "application/pdf"},
			map[string]interface{}{"type": "file", "data": "gs://b/My File.pdf", "mediaType": "application/pdf"}},
		{"legacy url", FileContent{URL: "https://example.com/a.pdf", MediaType: "application/pdf"},
			map[string]interface{}{"type": "file", "data": "https://example.com/a.pdf", "mediaType": "application/pdf"}},
		{"reference", FileContent{FileData: FileData{Type: FileDataTypeReference, Reference: ProviderReference{"openai": "file-1"}}, MediaType: "application/pdf"},
			map[string]interface{}{"type": "file", "data": map[string]interface{}{"type": "reference", "reference": map[string]interface{}{"openai": "file-1"}}, "mediaType": "application/pdf"}},
		{"legacy reference", FileContent{Reference: "file-1", MediaType: "application/pdf"},
			map[string]interface{}{"type": "file", "data": map[string]interface{}{"type": "reference", "reference": map[string]interface{}{"": "file-1"}}, "mediaType": "application/pdf"}},
		{"text", FileContent{FileData: FileData{Type: FileDataTypeText, Text: "notes"}, MediaType: "text/plain"},
			map[string]interface{}{"type": "file", "data": map[string]interface{}{"type": "text", "text": "notes"}, "mediaType": "text/plain"}},
		{"legacy text", FileContent{Text: "notes", MediaType: "text/plain"},
			map[string]interface{}{"type": "file", "data": map[string]interface{}{"type": "text", "text": "notes"}, "mediaType": "text/plain"}},
		{"options and metadata", FileContent{FileData: FileData{Type: FileDataTypeData, Data: []byte("x")}, MediaType: "text/plain",
			ProviderOptions: map[string]interface{}{"p": map[string]interface{}{"k": "v"}}, ProviderMetadata: json.RawMessage(`{"p":{"m":1}}`)},
			map[string]interface{}{"type": "file", "data": "eA==", "mediaType": "text/plain",
				"providerOptions": map[string]interface{}{"p": map[string]interface{}{"k": "v"}}, "providerMetadata": map[string]interface{}{"p": map[string]interface{}{"m": float64(1)}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := v060p2MarshalMap(t, tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("JSON = %v, want %v", got, tc.want)
			}
			if got := v060p2MarshalMap(t, &tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("pointer JSON = %v, want %v", got, tc.want)
			}
		})
	}
}

func v060p2DecodeFile(t *testing.T, raw string) FileContent {
	t.Helper()
	var m Message
	if err := json.Unmarshal([]byte(`{"role":"user","content":[`+raw+`]}`), &m); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	f, ok := m.Content[0].(FileContent)
	if !ok {
		t.Fatalf("decoded %T, want FileContent", m.Content[0])
	}
	return f
}

func TestV060platform2FileContentReadsTSShape(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want FileContent
	}{
		{"base64 string", `{"type":"file","data":"aGVsbG8=","mediaType":"text/plain","filename":"a.txt"}`,
			FileContent{FileData: FileData{Type: FileDataTypeData, Data: []byte("hello")}, MediaType: "text/plain", Filename: "a.txt"}},
		{"string that is not base64", `{"type":"file","data":"not base64!","mediaType":"text/plain"}`,
			FileContent{FileData: FileData{Type: FileDataTypeData, DataString: "not base64!"}, MediaType: "text/plain"}},
		{"url string", `{"type":"file","data":"https://example.com/a.png","mediaType":"image/png"}`,
			FileContent{FileData: FileData{Type: FileDataTypeURL, URL: "https://example.com/a.png"}, MediaType: "image/png"}},
		{"tagged url", `{"type":"file","data":{"type":"url","url":"https://example.com/a.png"},"mediaType":"image/png"}`,
			FileContent{FileData: FileData{Type: FileDataTypeURL, URL: "https://example.com/a.png"}, MediaType: "image/png"}},
		{"tagged url with original", `{"type":"file","data":{"type":"url","url":"gs://b/My%20File.pdf","originalUrl":"gs://b/My File.pdf"},"mediaType":"application/pdf"}`,
			FileContent{FileData: FileData{Type: FileDataTypeURL, URL: "gs://b/My%20File.pdf", OriginalURL: "gs://b/My File.pdf"}, MediaType: "application/pdf"}},
		{"tagged data", `{"type":"file","data":{"type":"data","data":"aGVsbG8="},"mediaType":"text/plain"}`,
			FileContent{FileData: FileData{Type: FileDataTypeData, Data: []byte("hello")}, MediaType: "text/plain"}},
		{"base64 string that is not canonical", `{"type":"file","data":"aGVsbG8","mediaType":"text/plain"}`,
			FileContent{FileData: FileData{Type: FileDataTypeData, DataString: "aGVsbG8"}, MediaType: "text/plain"}},
		{"tagged reference", `{"type":"file","data":{"type":"reference","reference":{"openai":"file-1"}},"mediaType":"application/pdf"}`,
			FileContent{FileData: FileData{Type: FileDataTypeReference, Reference: ProviderReference{"openai": "file-1"}}, MediaType: "application/pdf"}},
		{"bare provider reference", `{"type":"file","data":{"openai":"file-1"},"mediaType":"application/pdf"}`,
			FileContent{FileData: FileData{Type: FileDataTypeReference, Reference: ProviderReference{"openai": "file-1"}}, MediaType: "application/pdf"}},
		{"tagged text", `{"type":"file","data":{"type":"text","text":"notes"},"mediaType":"text/plain","providerOptions":{"p":{"k":"v"}}}`,
			FileContent{FileData: FileData{Type: FileDataTypeText, Text: "notes"}, MediaType: "text/plain", ProviderOptions: map[string]interface{}{"p": map[string]interface{}{"k": "v"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := v060p2DecodeFile(t, tc.raw); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("decoded = %#v\nwant      %#v", got, tc.want)
			}
		})
	}
}

// The v0.5 Go shape still decodes as v0.5 decoded it (the default struct
// decoder: fileData with base64 bytes, the flat legacy fields).
func TestV060platform2FileContentReadsV05Shape(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want FileContent
	}{
		{"fileData data and legacy data", `{"type":"file","fileData":{"type":"data","data":"aGVsbG8="},"data":"aGVsbG8=","mimeType":"text/plain","mediaType":"text/plain","filename":"a.txt"}`,
			FileContent{FileData: FileData{Type: FileDataTypeData, Data: []byte("hello")}, Data: []byte("hello"), MimeType: "text/plain", MediaType: "text/plain", Filename: "a.txt"}},
		{"fileData url", `{"type":"file","fileData":{"type":"url","url":"https://example.com/a.pdf","originalUrl":"https://example.com/a.pdf?"},"url":"https://example.com/a.pdf","mediaType":"application/pdf"}`,
			FileContent{FileData: FileData{Type: FileDataTypeURL, URL: "https://example.com/a.pdf", OriginalURL: "https://example.com/a.pdf?"}, URL: "https://example.com/a.pdf", MediaType: "application/pdf"}},
		{"fileData reference", `{"type":"file","fileData":{"type":"reference","reference":{"openai":"file-1"}},"mediaType":"application/pdf"}`,
			FileContent{FileData: FileData{Type: FileDataTypeReference, Reference: ProviderReference{"openai": "file-1"}}, MediaType: "application/pdf"}},
		{"fileData text", `{"type":"file","fileData":{"type":"text","text":"notes"},"text":"notes","mediaType":"text/plain"}`,
			FileContent{FileData: FileData{Type: FileDataTypeText, Text: "notes"}, Text: "notes", MediaType: "text/plain"}},
		{"legacy url only", `{"type":"file","url":"https://example.com/a.pdf","mediaType":"application/pdf","providerMetadata":{"p":1}}`,
			FileContent{URL: "https://example.com/a.pdf", MediaType: "application/pdf", ProviderMetadata: json.RawMessage(`{"p":1}`)}},
		{"legacy reference only", `{"type":"file","reference":"file-1","mediaType":"application/pdf"}`,
			FileContent{Reference: "file-1", MediaType: "application/pdf"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := v060p2DecodeFile(t, tc.raw); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("decoded = %#v\nwant      %#v", got, tc.want)
			}
		})
	}
}

// Writing, reading and writing again gives the same JSON, for every data
// form; the read value names the same file as the written one.
func TestV060platform2FileContentRoundTrip(t *testing.T) {
	for _, in := range []FileContent{
		{FileData: FileData{Type: FileDataTypeData, Data: []byte("hello")}, MediaType: "text/plain", Filename: "a.txt"},
		{FileData: FileData{Type: FileDataTypeData, DataString: "aGVsbG8="}, MediaType: "text/plain"},
		{Data: []byte{0, 1, 2, 250}, MimeType: "application/octet-stream"},
		{FileData: FileData{Type: FileDataTypeURL, URL: "https://example.com/a.png"}, MediaType: "image/png"},
		{FileData: FileData{Type: FileDataTypeURL, URL: "gs://b/My%20File.pdf", OriginalURL: "gs://b/My File.pdf"}, MediaType: "application/pdf"},
		{URL: "data:text/plain;base64,aGVsbG8=", MediaType: "text/plain"},
		{FileData: FileData{Type: FileDataTypeReference, Reference: ProviderReference{"openai": "file-1", "anthropic": "f-2"}}, MediaType: "application/pdf"},
		{FileData: FileData{Type: FileDataTypeText, Text: "notes"}, MediaType: "text/plain", ProviderOptions: map[string]interface{}{"p": map[string]interface{}{"k": "v"}}},
		{FileData: FileData{Type: FileDataTypeData, Data: []byte("x")}, MediaType: "text/plain", ProviderMetadata: json.RawMessage(`{"p":{"m":1}}`)},
	} {
		first, err := json.Marshal(Message{Role: RoleAssistant, Content: []ContentPart{in}})
		if err != nil {
			t.Fatal(err)
		}
		var back Message
		if err := json.Unmarshal(first, &back); err != nil {
			t.Fatalf("decode %s: %v", first, err)
		}
		second, err := json.Marshal(back)
		if err != nil {
			t.Fatal(err)
		}
		if string(first) != string(second) {
			t.Errorf("round trip changed the JSON:\n first %s\nsecond %s", first, second)
		}
		got := back.Content[0].(FileContent)
		if v060p2MediaType(got) != v060p2MediaType(in) || got.Filename != in.Filename || !reflect.DeepEqual(got.ProviderOptions, in.ProviderOptions) {
			t.Errorf("round trip of %#v gave %#v", in, got)
		}
	}
}

func v060p2MediaType(f FileContent) string {
	for _, m := range []string{f.MediaType, f.MimeType, f.FileData.MediaType} {
		if m != "" {
			return m
		}
	}
	return ""
}
