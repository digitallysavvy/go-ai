package gemini

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r110provfix3: a cyclic option member under a key the model reads (and the
// Vertex name) ends DoGenerate / DoStream with the cycle error before any
// request. The model has no HTTP client: a call that got past the check would
// fail differently or panic.
func TestR110provfix3CyclicOption(t *testing.T) {
	cyc := func() map[string]interface{} {
		m := map[string]interface{}{"x": 1}
		m["self"] = m
		return m
	}
	for _, tc := range []struct {
		name string
		cfg  Config
		keys []string
	}{
		{"google", Config{ProviderName: "google", ProviderOptionsKeys: []string{"google"}}, []string{"google"}},
		{"vertex", Config{ProviderName: "google-vertex", IsVertex: true, ProviderOptionsKeys: []string{"googleVertex", "vertex", "google"}}, []string{"googleVertex", "vertex", "google", "googlevertex"}},
	} {
		m := NewLanguageModel(tc.cfg, "m")
		for _, key := range tc.keys {
			for _, po := range []map[string]interface{}{{key: cyc()}, {key: map[string]interface{}{"metadata": cyc()}}} {
				opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}
				_, err := m.DoGenerate(context.Background(), opts)
				if err == nil || !strings.Contains(err.Error(), "providerOptions."+key) || !strings.Contains(err.Error(), "must not contain a reference cycle.") {
					t.Fatalf("%s/%s generate: got %v", tc.name, key, err)
				}
				if _, err := m.DoStream(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "must not contain a reference cycle.") {
					t.Fatalf("%s/%s stream: got %v", tc.name, key, err)
				}
			}
		}
	}
}
