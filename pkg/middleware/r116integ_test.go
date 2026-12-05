package middleware_test

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/middleware"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r116integUnencodable struct {
	Ratio complex128 `json:"ratio"`
}

type r116integOrdinary struct {
	Mode string `json:"mode"`
}

// A typed default or call provider option that cannot be encoded as JSON
// fails the call instead of being merged as no options; ordinary typed and
// map options still merge (differential).
func TestR116integDefaultSettingsUnencodableTypedOptionIsAnError(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings interface{}
		params   interface{}
		wantErr  bool
	}{
		{"unencodable default", r116integUnencodable{Ratio: 1i}, nil, true},
		{"unencodable call option", nil, &r116integUnencodable{Ratio: 1i}, true},
		{"ordinary typed", r116integOrdinary{Mode: "a"}, r116integOrdinary{Mode: "b"}, false},
		{"maps", map[string]interface{}{"mode": "a"}, map[string]interface{}{"mode": "b"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := &provider.GenerateOptions{}
			params := &provider.GenerateOptions{}
			if tc.settings != nil {
				settings.ProviderOptions = map[string]interface{}{"openai": tc.settings}
			}
			if tc.params != nil {
				params.ProviderOptions = map[string]interface{}{"openai": tc.params}
			}
			mw := middleware.DefaultSettingsMiddleware(settings)
			_, err := mw.TransformParams(context.Background(), "generate", params, nil)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "cannot be encoded") {
					t.Fatalf("err = %v, want a cannot-be-encoded error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
