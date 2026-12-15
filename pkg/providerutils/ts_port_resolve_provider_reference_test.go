package providerutils

import (
	"errors"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports packages/provider-utils/src/resolve-provider-reference.test.ts.
func TestTSPortResolveProviderReference(t *testing.T) {
	cases := []struct {
		name      string
		reference types.ProviderReference
		provider  string
		want      string
		wantErr   bool
	}{
		// TS: packages/provider-utils/src/resolve-provider-reference.test.ts :: resolveProviderReference > should return the provider-specific identifier when the provider key exists
		{"returns the provider-specific identifier when the provider key exists", types.ProviderReference{"openai": "file-abc", "anthropic": "file-xyz"}, "openai", "file-abc", false},
		// TS: packages/provider-utils/src/resolve-provider-reference.test.ts :: resolveProviderReference > should return the correct identifier for a different provider
		{"returns the correct identifier for a different provider", types.ProviderReference{"openai": "file-abc", "anthropic": "file-xyz"}, "anthropic", "file-xyz", false},
		// TS: packages/provider-utils/src/resolve-provider-reference.test.ts :: resolveProviderReference > should throw NoSuchProviderReferenceError when no entry exists for the given provider
		{"throws NoSuchProviderReferenceError when no entry exists for the given provider", types.ProviderReference{"anthropic": "file-xyz", "google": "file-123"}, "openai", "", true},
		// TS: packages/provider-utils/src/resolve-provider-reference.test.ts :: resolveProviderReference > should throw NoSuchProviderReferenceError when reference is empty
		{"throws NoSuchProviderReferenceError when reference is empty", types.ProviderReference{}, "openai", "", true},
		// TS: packages/provider-utils/src/resolve-provider-reference.test.ts :: resolveProviderReference > should work with a single-provider reference
		{"works with a single-provider reference", types.ProviderReference{"openai": "file-only"}, "openai", "file-only", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveProviderReference(tc.reference, tc.provider)
			if !tc.wantErr {
				if err != nil || got != tc.want {
					t.Fatalf("got %q, %v; want %q", got, err, tc.want)
				}
				return
			}
			var target *providererrors.NoSuchProviderReferenceError
			if !errors.As(err, &target) {
				t.Fatalf("err = %v; want NoSuchProviderReferenceError", err)
			}
			if target.Provider != tc.provider || !reflect.DeepEqual(target.Reference, tc.reference) {
				t.Fatalf("error fields = %q, %#v; want %q, %#v", target.Provider, target.Reference, tc.provider, tc.reference)
			}
		})
	}
}
