package providerutils

import (
	"fmt"
	"testing"
)

// r112a2miscXAIItem wraps one data item body into a response.
func r112a2miscXAIItem(item string) string { return `{"data":[` + item + `]}` }

// TS xaiImageResponseSchema (cb13b44329): file_output needs file_id and
// filename (strings); the other members are nullish; unknown keys are
// stripped (z.object default), so they validate.
func TestR112a2miscXAIImageFileOutputSchema(t *testing.T) {
	fo := func(inner string) string { return r112a2miscXAIItem(`{"b64_json":"x","file_output":` + inner + `}`) }
	ok := []string{
		fo(`{"file_id":"f","filename":"a.jpg"}`),
		fo(`{"file_id":"f","filename":"a.jpg","expires_at":1,"public_url":"u","public_url_error":null,"public_url_expires_at":2.5}`),
		fo(`null`),
		r112a2miscXAIItem(`{"b64_json":"x","file_output":null,"storage_error":null}`),
		r112a2miscXAIItem(`{"b64_json":"x","storage_error":"quota"}`),
		fo(`{"file_id":"f","filename":"a","unknown":{"x":[1]}}`),
		r112a2miscXAIItem(`{"url":"u","unknown_member":1}`),
	}
	bad := []string{
		fo(`{"filename":"a.jpg"}`),
		fo(`{"file_id":"f"}`),
		fo(`{"file_id":null,"filename":"a"}`),
		fo(`{"file_id":"f","filename":null}`),
		fo(`{"file_id":1,"filename":"a"}`),
		fo(`{"file_id":"f","filename":"a","expires_at":"1"}`),
		fo(`{"file_id":"f","filename":"a","public_url":1}`),
		fo(`{"file_id":"f","filename":"a","public_url_error":false}`),
		fo(`{"file_id":"f","filename":"a","public_url_expires_at":"x"}`),
		fo(`"str"`), fo(`[]`), fo(`1`), fo(`true`), fo(`{}`),
		r112a2miscXAIItem(`{"storage_error":1}`),
		r112a2miscXAIItem(`{"storage_error":{}}`),
		r112a2miscXAIItem(`{"storage_error":[]}`),
		r112a2miscXAIItem(`{"storage_error":true}`),
	}
	v := MediaSchemaParser(SchemaXAIImage)
	for _, b := range ok {
		if err := v(200, nil, []byte(b)); err != nil {
			t.Errorf("%s: want valid, got %v", b, err)
		}
	}
	for _, b := range bad {
		if err := v(200, nil, []byte(b)); err == nil {
			t.Errorf("%s: want validation error", b)
		} else if testing.Verbose() {
			t.Log(fmt.Sprint(err))
		}
	}
}
