package providerutils

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"reflect"
	"testing"
)

type formPair struct {
	name, value string
}

// writeValues writes the pairs with WriteFormValue and reads the multipart body
// back as (name, value) in order. Numbers are float64 as JSON-normalised
// provider options deliver them.
func writeValues(t *testing.T, useArrayBrackets bool, pairs ...interface{}) []formPair {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for i := 0; i < len(pairs); i += 2 {
		if err := WriteFormValue(w, pairs[i].(string), pairs[i+1], useArrayBrackets); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := multipart.NewReader(&buf, w.Boundary())
	var out []formPair
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		out = append(out, formPair{p.FormName(), string(b)})
	}
}

func wantPairs(t *testing.T, got []formPair, want ...formPair) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("form = %#v, want %#v", got, want)
	}
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > basic values > should add string values to form data
func TestTSConvertToFormDataStringValues(t *testing.T) {
	wantPairs(t, writeValues(t, true, "model", "gpt-image-1", "prompt", "A cute cat"),
		formPair{"model", "gpt-image-1"}, formPair{"prompt", "A cute cat"})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > basic values > should add number values as strings
func TestTSConvertToFormDataNumberValues(t *testing.T) {
	wantPairs(t, writeValues(t, true, "n", 2.0, "seed", 42.0), formPair{"n", "2"}, formPair{"seed", "42"})
	// A Go int is the number it holds.
	wantPairs(t, writeValues(t, true, "n", 2, "seed", int64(42)), formPair{"n", "2"}, formPair{"seed", "42"})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > null and undefined values > should skip null values
func TestTSConvertToFormDataSkipsNull(t *testing.T) {
	wantPairs(t, writeValues(t, true, "model", "gpt-image-1", "mask", nil), formPair{"model", "gpt-image-1"})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > null and undefined values > should skip undefined values
func TestTSConvertToFormDataSkipsUndefined(t *testing.T) {
	// Go has no undefined: a nil interface is both TS null and undefined.
	var unset interface{}
	wantPairs(t, writeValues(t, true, "model", "gpt-image-1", "size", unset), formPair{"model", "gpt-image-1"})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should add single-element arrays as single value without [] suffix
func TestTSConvertToFormDataSingleElementArray(t *testing.T) {
	wantPairs(t, writeValues(t, true, "tags", []interface{}{"cat"}), formPair{"tags", "cat"})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should add multi-element arrays without [] suffix when useArrayBrackets is false
func TestTSConvertToFormDataNoBracketsForMultiElementArray(t *testing.T) {
	wantPairs(t, writeValues(t, false, "image", []interface{}{"one", "two"}), formPair{"image", "one"}, formPair{"image", "two"})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should handle empty arrays by not adding any values
func TestTSConvertToFormDataEmptyArray(t *testing.T) {
	wantPairs(t, writeValues(t, true, "model", "test", "images", []interface{}{}), formPair{"model", "test"})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > array values > should add string arrays with [] suffix
func TestTSConvertToFormDataStringArrayBrackets(t *testing.T) {
	want := []formPair{{"tags[]", "cat"}, {"tags[]", "cute"}, {"tags[]", "animal"}}
	wantPairs(t, writeValues(t, true, "tags", []interface{}{"cat", "cute", "animal"}), want...)
	wantPairs(t, writeValues(t, true, "tags", []string{"cat", "cute", "animal"}), want...)
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > type validation > should accept typed input objects
func TestTSConvertToFormDataTypedInput(t *testing.T) {
	// TS checks the generic type argument at compile time; the Go counterpart is
	// the string and number values reaching the form.
	wantPairs(t, writeValues(t, true, "model", "dall-e-3", "prompt", "A sunset", "n", 1.0, "size", "1024x1024"),
		formPair{"model", "dall-e-3"}, formPair{"prompt", "A sunset"}, formPair{"n", "1"}, formPair{"size", "1024x1024"})
}

// TS: packages/provider-utils/src/convert-to-form-data.test.ts :: convertToFormData() > mixed values > should handle a complex input with various types
func TestTSConvertToFormDataComplexInput(t *testing.T) {
	wantPairs(t, writeValues(t, true, "model", "gpt-image-1", "prompt", "Edit this image", "mask", nil, "n", 1.0, "size", "1024x1024", "quality", "high"),
		formPair{"model", "gpt-image-1"}, formPair{"prompt", "Edit this image"}, formPair{"n", "1"}, formPair{"size", "1024x1024"}, formPair{"quality", "high"})
}

// Every Go number type is the number it holds (TS String(2) is "2"), and any Go
// slice is a list: never "[object Object]" for a number or a string list.
func TestWriteFormValueGoNumberAndSliceTypes(t *testing.T) {
	wantPairs(t, writeValues(t, true, "i", int8(-3), "u", uint(7), "u8", uint8(8), "f", float32(1.5), "i64", int64(9)),
		formPair{"i", "-3"}, formPair{"u", "7"}, formPair{"u8", "8"}, formPair{"f", "1.5"}, formPair{"i64", "9"})
	wantPairs(t, writeValues(t, true, "n", []int{1, 2}), formPair{"n[]", "1"}, formPair{"n[]", "2"})
	wantPairs(t, writeValues(t, false, "s", []string{"a", "b"}), formPair{"s", "a"}, formPair{"s", "b"})
	wantPairs(t, writeValues(t, true, "s", []string{"a"}), formPair{"s", "a"})
	wantPairs(t, writeValues(t, true, "o", map[string]interface{}{"a": 1.0}), formPair{"o", "[object Object]"})
	wantPairs(t, writeValues(t, true, "x", []interface{}{[]interface{}{1.0, 2.0}}), formPair{"x", "1,2"})
}

// A byte slice of any named type (json.RawMessage, []byte) is one value: its
// text, never a list split per byte.
func TestWriteFormValueByteSlicesAreOneValue(t *testing.T) {
	wantPairs(t, writeValues(t, true, "raw", json.RawMessage(`{"a":1}`), "b", []byte("hi")),
		formPair{"raw", `{"a":1}`}, formPair{"b", "hi"})
	type myBytes []byte
	wantPairs(t, writeValues(t, true, "m", myBytes("xy")), formPair{"m", "xy"})
}
