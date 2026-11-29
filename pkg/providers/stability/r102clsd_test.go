package stability

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r102clsdOptions struct {
	Steps *int `json:"steps,omitempty"`
}

// The image model reads no provider options (there is no TS twin and the v1
// text-to-image endpoint takes none), so every option value shape, nil forms
// and mis-cased keys included, leaves the request body unchanged and cannot
// panic.
func TestR102clsdStabilityProviderOptionsAreNotRead(t *testing.T) {
	m := NewImageModel(New(Config{APIKey: "k"}), "stable-diffusion-xl-1024-v1-0")
	base := m.buildRequestBody(&provider.ImageGenerateOptions{Prompt: "p"})
	for name, v := range map[string]interface{}{
		"typed nil":      (*r102clsdOptions)(nil),
		"nil map":        map[string]interface{}(nil),
		"nil slice":      []string(nil),
		"zero struct":    &r102clsdOptions{},
		"mis-cased keys": map[string]interface{}{"Steps": 3, "SEED": 1},
	} {
		got := m.buildRequestBody(&provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: map[string]interface{}{"stability": v}})
		if !reflect.DeepEqual(got, base) {
			t.Errorf("%s: body %v, want %v", name, got, base)
		}
	}
}
