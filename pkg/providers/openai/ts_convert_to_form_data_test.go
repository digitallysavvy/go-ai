package openai

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// formParts writes the given values with writeFormValue (the Go form of TS
// convertToFormData for provider options) and reads the multipart body back
// as name -> values in order.
func formParts(t *testing.T, write func(w *multipart.Writer) error) map[string][]string {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := write(w); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := multipart.NewReader(&buf, w.Boundary())
	out := map[string][]string{}
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		out[p.FormName()] = append(out[p.FormName()], string(b))
	}
}

// writeFormValues takes values as compatImageArgs delivers them: provider
// options are JSON-normalised first, so a number is a float64.
func writeFormValues(t *testing.T, pairs ...interface{}) map[string][]string {
	t.Helper()
	return formParts(t, func(w *multipart.Writer) error {
		for i := 0; i < len(pairs); i += 2 {
			if err := writeFormValue(w, pairs[i].(string), pairs[i+1]); err != nil {
				return err
			}
		}
		return nil
	})
}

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

func wantForm(t *testing.T, got, want map[string][]string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("form = %#v, want %#v", got, want)
	}
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > basic values > should add string values to form data
func TestTSConvertToFormDataStringValues(t *testing.T) {
	wantForm(t, writeFormValues(t, "model", "gpt-image-1", "prompt", "A cute cat"),
		map[string][]string{"model": {"gpt-image-1"}, "prompt": {"A cute cat"}})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > basic values > should add number values as strings
func TestTSConvertToFormDataNumberValues(t *testing.T) {
	wantForm(t, writeFormValues(t, "n", 2.0, "seed", 42.0),
		map[string][]string{"n": {"2"}, "seed": {"42"}})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > basic values > should add Blob values to form data
func TestTSConvertToFormDataBlobValues(t *testing.T) {
	if got := editFileFields(t, 1); !reflect.DeepEqual(got, []string{"image"}) {
		t.Fatalf("file fields = %v, want [image]", got)
	}
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > null and undefined values > should skip null values
func TestTSConvertToFormDataSkipsNull(t *testing.T) {
	wantForm(t, writeFormValues(t, "model", "gpt-image-1", "mask", nil),
		map[string][]string{"model": {"gpt-image-1"}})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > null and undefined values > should skip undefined values
func TestTSConvertToFormDataSkipsUndefined(t *testing.T) {
	// Go has no undefined: an absent key and a nil value are both skipped,
	// and the nil value is the closest spelling of a present-but-undefined key.
	var unset interface{}
	wantForm(t, writeFormValues(t, "model", "gpt-image-1", "size", unset),
		map[string][]string{"model": {"gpt-image-1"}})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should add single-element arrays as single value without [] suffix
func TestTSConvertToFormDataSingleElementArray(t *testing.T) {
	if got := editFileFields(t, 1); !reflect.DeepEqual(got, []string{"image"}) {
		t.Fatalf("file fields = %v, want [image] and no image[]", got)
	}
	wantForm(t, writeFormValues(t, "tags", []interface{}{"cat"}), map[string][]string{"tags": {"cat"}})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should add multi-element arrays with [] suffix
func TestTSConvertToFormDataMultiElementArrayBrackets(t *testing.T) {
	if got := editFileFields(t, 2); !reflect.DeepEqual(got, []string{"image[]", "image[]"}) {
		t.Fatalf("file fields = %v, want two image[] and no image", got)
	}
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should handle empty arrays by not adding any values
func TestTSConvertToFormDataEmptyArray(t *testing.T) {
	wantForm(t, writeFormValues(t, "model", "test", "images", []interface{}{}),
		map[string][]string{"model": {"test"}})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should add string arrays with [] suffix
func TestTSConvertToFormDataStringArrayBrackets(t *testing.T) {
	wantForm(t, writeFormValues(t, "tags", []interface{}{"cat", "cute", "animal"}),
		map[string][]string{"tags[]": {"cat", "cute", "animal"}})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > type validation > should accept typed input objects
func TestTSConvertToFormDataTypedInput(t *testing.T) {
	// TS checks the generic type argument at compile time; the Go runtime
	// counterpart is the string and number values reaching the form.
	wantForm(t, writeFormValues(t, "model", "dall-e-3", "prompt", "A sunset", "n", 1.0, "size", "1024x1024"),
		map[string][]string{"model": {"dall-e-3"}, "prompt": {"A sunset"}, "n": {"1"}, "size": {"1024x1024"}})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > mixed values > should handle a complex input with various types
func TestTSConvertToFormDataComplexInput(t *testing.T) {
	wantForm(t, writeFormValues(t, "model", "gpt-image-1", "prompt", "Edit this image",
		"mask", nil, "n", 1.0, "size", "1024x1024", "quality", "high"),
		map[string][]string{"model": {"gpt-image-1"}, "prompt": {"Edit this image"}, "n": {"1"}, "size": {"1024x1024"}, "quality": {"high"}})
	if got := editFileFields(t, 1); !reflect.DeepEqual(got, []string{"image"}) {
		t.Fatalf("file fields = %v, want [image]", got)
	}
}
