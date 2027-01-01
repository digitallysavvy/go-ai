package quiverai

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Go has no exported prepareQuiverAIImageReference: references reach the wire
// through providerOptions.quiverai.referenceImages ({url} or {base64}) of an
// edit call and through ImageFile entries of a generate call. These tests
// drive the same conversions through DoGenerate and read the request body.

const tsprSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"></svg>`

type tsprCall struct {
	body  map[string]interface{}
	calls int32
}

func tsprModel(t *testing.T) (*ImageModel, *tsprCall) {
	t.Helper()
	c := &tsprCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&c.calls, 1)
		_ = json.NewDecoder(r.Body).Decode(&c.body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"svg-1","created":1700000000,"data":[{"svg":"<svg/>","mime_type":"image/svg+xml"}]}`))
	}))
	t.Cleanup(srv.Close)
	return NewImageModel(New(Config{APIKey: "k", BaseURL: srv.URL}), "arrow-2"), c
}

// tsprEdit sends an edit call with the given referenceImages entries.
func tsprEdit(t *testing.T, refs ...interface{}) (map[string]interface{}, int32, error) {
	t.Helper()
	m, c := tsprModel(t)
	_, err := m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{
		Prompt: "Make the icon blue.",
		Files:  []provider.ImageFile{{Type: "url", URL: "https://example.com/source.svg"}},
		ProviderOptions: map[string]interface{}{"quiverai": map[string]interface{}{
			"operation": "edit", "referenceImages": refs,
		}},
	})
	return c.body, atomic.LoadInt32(&c.calls), err
}

func tsprRefs(t *testing.T, body map[string]interface{}) []interface{} {
	t.Helper()
	refs, _ := body["reference_images"].([]interface{})
	return refs
}

// TS: packages/quiverai/src/prepare-quiverai-image-reference.test.ts :: prepareQuiverAIImageReference > prepares URL references
func TestTSPortPrepareReferenceURLs(t *testing.T) {
	body, _, err := tsprEdit(t, map[string]interface{}{"url": "https://example.com/reference.svg"}, map[string]interface{}{"url": "http://example.com/reference.png"})
	if err != nil {
		t.Fatal(err)
	}
	want := []interface{}{map[string]interface{}{"url": "https://example.com/reference.svg"}, map[string]interface{}{"url": "http://example.com/reference.png"}}
	if got := tsprRefs(t, body); !reflect.DeepEqual(got, want) {
		t.Fatalf("reference_images = %v", got)
	}
}

// TS: packages/quiverai/src/prepare-quiverai-image-reference.test.ts :: prepareQuiverAIImageReference > prepares binary references
func TestTSPortPrepareReferenceBinary(t *testing.T) {
	m, c := tsprModel(t)
	_, err := m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{
		Prompt: "logo",
		Files:  []provider.ImageFile{{Data: []byte(tsprSVG), MediaType: "image/svg+xml"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []interface{}{map[string]interface{}{"base64": base64.StdEncoding.EncodeToString([]byte(tsprSVG))}}
	if got, _ := c.body["references"].([]interface{}); !reflect.DeepEqual(got, want) {
		t.Fatalf("references = %v", got)
	}
}

// The base64 half of "prepares base64 and data URL references". The data URL
// half has no Go entry point (see the TSV row, withheld).
func TestTSPortPrepareReferenceRawBase64(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte(tsprSVG))
	body, _, err := tsprEdit(t, map[string]interface{}{"base64": b64})
	if err != nil {
		t.Fatal(err)
	}
	if got := tsprRefs(t, body); !reflect.DeepEqual(got, []interface{}{map[string]interface{}{"base64": b64}}) {
		t.Fatalf("reference_images = %v", got)
	}
}

// TS: packages/quiverai/src/prepare-quiverai-image-reference.test.ts :: prepareQuiverAIImageReference > rejects invalid string reference input: %s
func TestTSPortPrepareReferenceRejectsInvalidStrings(t *testing.T) {
	// Go adaptation: the data:image/bmp row is the bmp payload ("Qk0=") as a
	// base64 reference, because Go has no data URL input form.
	for name, ref := range map[string]map[string]interface{}{
		"ftp://example.com/reference.png": {"url": "ftp://example.com/reference.png"},
		"not base64!":                     {"base64": "not base64!"},
		"data:image/bmp;base64,Qk0=":      {"base64": "Qk0="},
	} {
		t.Run(name, func(t *testing.T) {
			_, calls, err := tsprEdit(t, ref)
			var ia *providererrors.InvalidArgumentError
			if !errors.As(err, &ia) || calls != 0 {
				t.Fatalf("err = %v, calls = %d", err, calls)
			}
		})
	}
}

// TS: packages/quiverai/src/prepare-quiverai-image-reference.test.ts :: prepareQuiverAIImageReference > rejects unsupported binary reference input
func TestTSPortPrepareReferenceRejectsUnsupportedBinary(t *testing.T) {
	_, calls, err := tsprEdit(t, map[string]interface{}{"base64": base64.StdEncoding.EncodeToString([]byte{1, 2, 3})})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || calls != 0 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}
