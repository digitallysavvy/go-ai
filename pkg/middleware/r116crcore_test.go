package middleware

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// A typed provider option that expands shared values past the limit is an
// error for the call, not a member the merge leaves out.
func TestR116crcoreDefaultSettingsLadderIsAnError(t *testing.T) {
	ladder := vboracle.Ladder("ptrN2", 40, 2)
	for name, mk := range map[string]func() (*provider.GenerateOptions, *provider.GenerateOptions){
		"defaults": func() (*provider.GenerateOptions, *provider.GenerateOptions) {
			return &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"p": map[string]interface{}{"k": ladder}}}, &provider.GenerateOptions{}
		},
		"call": func() (*provider.GenerateOptions, *provider.GenerateOptions) {
			return &provider.GenerateOptions{}, &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"p": ladder}}
		},
	} {
		settings, params := mk()
		mw := DefaultSettingsMiddleware(settings)
		out, err := mw.TransformParams(context.Background(), "generate", params, nil)
		if err == nil || !strings.Contains(err.Error(), "too large") || out != nil {
			t.Errorf("%s: out=%v err=%v", name, out, err)
		}
	}
}
