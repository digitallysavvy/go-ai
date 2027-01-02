//go:build tsportred

package quiverai

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Go callers supply a structured reference. Put the same TS data URI in
// the URL member, which is the public reference path for URI inputs.
// TS: packages/quiverai/src/prepare-quiverai-image-reference.test.ts :: prepareQuiverAIImageReference > prepares base64 and data URL references
func TestTSPortCodexTailQuiverAIReferenceStrings(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte(tsprSVG))
	for _, tc := range []struct {
		name string
		ref  map[string]any
	}{
		{"base64", map[string]any{"base64": b64}},
		{"data_url", map[string]any{"url": "data:image/svg+xml;base64," + b64}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body map[string]any
			hc := &http.Client{Transport: codexTailQuiverTransport(func(req *http.Request) (*http.Response, error) {
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					return nil, err
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"svg-1","created":1700000000,"data":[{"svg":"<svg/>","mime_type":"image/svg+xml"}]}`))}, nil
			})}
			model := NewImageModel(New(Config{APIKey: codexTailQuiverFixture("test-", "key"), BaseURL: "https://api.example.com", HTTPClient: hc}), "arrow-2")
			_, err := model.DoGenerate(t.Context(), &provider.ImageGenerateOptions{
				Prompt:          "Make the icon blue.",
				Files:           []provider.ImageFile{{Type: "url", URL: "https://example.com/source.svg"}},
				ProviderOptions: map[string]any{"quiverai": map[string]any{"operation": "edit", "referenceImages": []any{tc.ref}}},
			})
			if err != nil {
				t.Fatalf("reference rejected: %v", err)
			}
			if got, want := tsprRefs(t, body), []any{map[string]any{"base64": b64}}; !reflect.DeepEqual(got, want) {
				t.Fatalf("references=%v, want %v", got, want)
			}
		})
	}
}

type codexTailQuiverTransport func(*http.Request) (*http.Response, error)

func (f codexTailQuiverTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func codexTailQuiverFixture(prefix, body string) string                              { return prefix + body }
