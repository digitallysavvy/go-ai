package openai

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Port of the uploadFile cases of packages/openai/src/files/openai-files.test.ts
// that the existing files_api tests do not assert. The response is the TS
// prepareFileResponse body.
const tsFilesResponseBody = `{"id":"%ID%","object":"file","bytes":1024,"created_at":1700000000,"filename":"test.csv","purpose":"assistants","status":"processed","expires_at":null}`

func TestTSPortFilesUpload(t *testing.T) {
	data := types.FileData{Type: types.FileDataTypeData, Data: []byte{1, 2, 3}}
	assistants := map[string]interface{}{"openai": map[string]interface{}{"purpose": "assistants"}}
	cases := []struct {
		name string
		id   string
		cfg  Config
		opts types.UploadFileOptions
		// check receives the multipart fields, the file part name and content, the request headers and the result.
		check func(t *testing.T, form map[string]string, fileName, fileContent string, h http.Header, res *types.UploadFileResult)
	}{
		// TS: packages/openai/src/files/openai-files.test.ts :: OpenAI Files - uploadFile > should send correct multipart request with purpose
		{name: "multipart with purpose", id: "file-abc123", opts: types.UploadFileOptions{Data: data, MediaType: "application/octet-stream", ProviderOptions: assistants},
			check: func(t *testing.T, form map[string]string, fileName, fileContent string, h http.Header, res *types.UploadFileResult) {
				if form["purpose"] != "assistants" {
					t.Fatalf("purpose = %q", form["purpose"])
				}
				if fileContent != "\x01\x02\x03" {
					t.Fatalf("file part content = %q", fileContent)
				}
			}},
		// TS: packages/openai/src/files/openai-files.test.ts :: OpenAI Files - uploadFile > should return providerReference with openai key
		{name: "providerReference", id: "file-xyz789", opts: types.UploadFileOptions{Data: data, MediaType: "application/octet-stream", ProviderOptions: assistants},
			check: func(t *testing.T, form map[string]string, fileName, fileContent string, h http.Header, res *types.UploadFileResult) {
				if !reflect.DeepEqual(res.ProviderReference, types.ProviderReference{"openai": "file-xyz789"}) {
					t.Fatalf("ProviderReference = %+v", res.ProviderReference)
				}
			}},
		// TS: packages/openai/src/files/openai-files.test.ts :: OpenAI Files - uploadFile > should return providerMetadata from response
		{name: "providerMetadata", id: "file-abc123", opts: types.UploadFileOptions{Data: data, MediaType: "application/octet-stream", ProviderOptions: assistants},
			check: func(t *testing.T, form map[string]string, fileName, fileContent string, h http.Header, res *types.UploadFileResult) {
				want := map[string]interface{}{"openai": map[string]interface{}{"filename": "test.csv", "purpose": "assistants", "bytes": 1024, "createdAt": 1700000000, "status": "processed"}}
				if !reflect.DeepEqual(normalizeNumbers(res.ProviderMetadata), normalizeNumbers(want)) {
					t.Fatalf("ProviderMetadata = %#v, want %#v", res.ProviderMetadata, want)
				}
			}},
		// TS: packages/openai/src/files/openai-files.test.ts :: OpenAI Files - uploadFile > should default purpose to assistants when not provided
		{name: "default purpose", id: "file-abc123", opts: types.UploadFileOptions{Data: data, MediaType: "application/octet-stream"},
			check: func(t *testing.T, form map[string]string, fileName, fileContent string, h http.Header, res *types.UploadFileResult) {
				if form["purpose"] != "assistants" {
					t.Fatalf("purpose = %q", form["purpose"])
				}
			}},
		// TS: packages/openai/src/files/openai-files.test.ts :: OpenAI Files - uploadFile > should pass auth headers
		{name: "auth headers", id: "file-abc123",
			cfg:  Config{APIKey: "test-api-key", Organization: "test-org", Project: "test-project", Headers: map[string]string{"Custom-Header": "custom-value"}},
			opts: types.UploadFileOptions{Data: data, MediaType: "application/octet-stream", ProviderOptions: assistants},
			check: func(t *testing.T, form map[string]string, fileName, fileContent string, h http.Header, res *types.UploadFileResult) {
				for k, want := range map[string]string{"Authorization": "Bearer test-api-key", "OpenAI-Organization": "test-org", "OpenAI-Project": "test-project", "Custom-Header": "custom-value"} {
					if got := h.Get(k); got != want {
						t.Fatalf("header %s = %q, want %q", k, got, want)
					}
				}
			}},
		// TS: packages/openai/src/files/openai-files.test.ts :: OpenAI Files - uploadFile > should handle base64 string data
		{name: "base64 string data", id: "file-abc123",
			opts: types.UploadFileOptions{Data: types.FileData{Type: types.FileDataTypeData, DataString: base64.StdEncoding.EncodeToString([]byte("hello world"))}, MediaType: "application/octet-stream", ProviderOptions: assistants},
			check: func(t *testing.T, form map[string]string, fileName, fileContent string, h http.Header, res *types.UploadFileResult) {
				if !reflect.DeepEqual(res.ProviderReference, types.ProviderReference{"openai": "file-abc123"}) {
					t.Fatalf("ProviderReference = %+v", res.ProviderReference)
				}
				if fileContent != "hello world" {
					t.Fatalf("file part content = %q, want the decoded base64", fileContent)
				}
			}},
		// TS: packages/openai/src/files/openai-files.test.ts :: OpenAI Files - uploadFile (stream data) > should omit expiry fields on stream uploads without expiresAfter
		{name: "stream without expiresAfter", id: "file-abc123",
			opts: types.UploadFileOptions{Data: types.FileData{Type: types.FileDataTypeStream, Stream: strings.NewReader("x")}, MediaType: "application/jsonl", Filename: "batch.jsonl",
				ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"purpose": "batch"}}},
			check: func(t *testing.T, form map[string]string, fileName, fileContent string, h http.Header, res *types.UploadFileResult) {
				if form["purpose"] != "batch" {
					t.Fatalf("form = %+v", form)
				}
				for _, k := range []string{"expires_after[anchor]", "expires_after[seconds]"} {
					if _, ok := form[k]; ok {
						t.Fatalf("%s should be omitted: %+v", k, form)
					}
				}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var form map[string]string
			var fileName, fileContent string
			var hdr http.Header
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hdr = r.Header.Clone()
				form, fileName, fileContent = decodeMultipartFieldsAndFile(t, r)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(strings.Replace(tsFilesResponseBody, "%ID%", tc.id, 1)))
			}))
			defer srv.Close()
			cfg := tc.cfg
			if cfg.APIKey == "" {
				cfg.APIKey = "test-api-key"
			}
			cfg.BaseURL = srv.URL
			res, err := New(cfg).Files().UploadFile(t.Context(), tc.opts)
			if err != nil {
				t.Fatalf("UploadFile: %v", err)
			}
			tc.check(t, form, fileName, fileContent, hdr, res)
		})
	}
}

func TestTSPortFilesGetFileMetadataOtherKey(t *testing.T) {
	getter := New(Config{APIKey: "test-api-key"}).Files().(provider.FileMetadataGetter)
	// TS: packages/openai/src/files/openai-files.test.ts :: OpenAI Files - getFileMetadata > should reject a reference without an openai file id
	_, err := getter.GetFileMetadata(t.Context(), provider.FileMetadataOptions{File: types.ProviderReference{"other": "file-abc123"}})
	if err == nil || !strings.Contains(err.Error(), "file reference is missing an 'openai' file id.") {
		t.Fatalf("err = %v", err)
	}
}

// normalizeNumbers round-trips a metadata value through JSON so that integer
// kinds compare equal to the TS number.
func normalizeNumbers(v interface{}) interface{} {
	b, _ := json.Marshal(v)
	var out interface{}
	_ = json.Unmarshal(b, &out)
	return out
}
