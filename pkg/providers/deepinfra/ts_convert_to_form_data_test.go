package deepinfra

import (
	"bytes"
	"io"
	"mime/multipart"
	"reflect"
	"testing"
)

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should add multi-element arrays without [] suffix when useArrayBrackets is false
func TestTSConvertToFormDataNoBracketsForMultiElementArray(t *testing.T) {
	// DeepInfra is the provider that passes useArrayBrackets: false.
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := writeDeepInfraFormValue(w, "image", []interface{}{"one", "two"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := multipart.NewReader(&buf, w.Boundary())
	var names, values []string
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		names = append(names, p.FormName())
		values = append(values, string(b))
	}
	if !reflect.DeepEqual(names, []string{"image", "image"}) || !reflect.DeepEqual(values, []string{"one", "two"}) {
		t.Fatalf("names = %v values = %v, want two repeated image fields", names, values)
	}
}
