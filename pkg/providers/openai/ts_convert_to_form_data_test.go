package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// editFileFields posts an image edit with n input files and returns the
// multipart field names of the file parts.
func editFileFields(t *testing.T, n int) []string {
	t.Helper()
	var files []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reader, err := r.MultipartReader()
		if err != nil {
			t.Errorf("MultipartReader error = %v", err)
			return
		}
		for {
			part, err := reader.NextPart()
			if err != nil {
				break
			}
			if part.FileName() != "" {
				files = append(files, part.FormName())
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"created":1,"data":[{"b64_json":"aGVsbG8="}]}`))
	}))
	defer server.Close()
	model := NewImageModel(New(Config{APIKey: "test-key", BaseURL: server.URL + "/v1"}), "gpt-image-1")
	var in []provider.ImageFile
	for i := 0; i < n; i++ {
		in = append(in, provider.ImageFile{Type: "file", MediaType: "image/png", Data: []byte{137, 80, 78, 71}})
	}
	if _, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "edit", Files: in}); err != nil {
		t.Fatal(err)
	}
	return files
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > basic values > should add Blob values to form data
func TestTSConvertToFormDataBlobValuesFileField(t *testing.T) {
	if got := editFileFields(t, 1); !reflect.DeepEqual(got, []string{"image"}) {
		t.Fatalf("file fields = %v, want [image]", got)
	}
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should add single-element arrays as single value without [] suffix
func TestTSConvertToFormDataSingleElementFileArray(t *testing.T) {
	if got := editFileFields(t, 1); !reflect.DeepEqual(got, []string{"image"}) {
		t.Fatalf("file fields = %v, want [image] and no image[]", got)
	}
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should add multi-element arrays with [] suffix
func TestTSConvertToFormDataMultiElementFileArrayBrackets(t *testing.T) {
	if got := editFileFields(t, 2); !reflect.DeepEqual(got, []string{"image[]", "image[]"}) {
		t.Fatalf("file fields = %v, want two image[] and no image", got)
	}
}
