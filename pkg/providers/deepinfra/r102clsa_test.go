package deepinfra

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r102clsaImageBody(t *testing.T, v interface{}) (map[string]interface{}, error) {
	t.Helper()
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{"images":["data:image/png;base64,aGk="]}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	m := NewImageModel(p, "black-forest-labs/FLUX-1-schnell", srv.URL, srv.URL)
	opts := &provider.ImageGenerateOptions{Prompt: "p"}
	if v != nil {
		opts.ProviderOptions = map[string]interface{}{"deepinfra": v}
	}
	_, err := m.DoGenerate(context.Background(), opts)
	return body, err
}

// Class A: a typed nil pointer or nil map is absent.
func TestR102clsaNilImageOptionsAreAbsent(t *testing.T) {
	want, err := r102clsaImageBody(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*struct{ Style string })(nil),
		"nil map":       map[string]interface{}(nil),
		"nil str map":   map[string]string(nil),
	} {
		got, err := r102clsaImageBody(t, v)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: body %v, want %v", name, got, want)
		}
	}
}

// Class B: the image options are a z.looseObject, so a key with another case
// is just another passthrough key; the declared keys are checked exactly.
func TestR102clsaImageOptionKeysAreExact(t *testing.T) {
	got, err := r102clsaImageBody(t, map[string]interface{}{"Style": 5, "style": "anime"})
	if err != nil {
		t.Fatalf("a differently cased key was validated as the schema key: %v", err)
	}
	if got["style"] != "anime" || got["Style"] != float64(5) {
		t.Fatalf("body = %v", got)
	}
}
