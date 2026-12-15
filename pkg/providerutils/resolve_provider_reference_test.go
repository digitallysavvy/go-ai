package providerutils

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestResolveProviderReference(t *testing.T) {
	ref := types.ProviderReference{"openai": "file-abc", "anthropic": "file-xyz"}

	got, err := ResolveProviderReference(ref, "anthropic")
	if err != nil {
		t.Fatalf("ResolveProviderReference() err = %v", err)
	}
	if got != "file-xyz" {
		t.Fatalf("ResolveProviderReference() = %q", got)
	}
}

func TestResolveProviderReferenceMissingProvider(t *testing.T) {
	ref := types.ProviderReference{"anthropic": "file-xyz", "google": "file-123"}

	_, err := ResolveProviderReference(ref, "openai")
	if err == nil {
		t.Fatal("expected error")
	}
	var refErr *providererrors.NoSuchProviderReferenceError
	if !errors.As(err, &refErr) {
		t.Fatalf("error type = %T, want NoSuchProviderReferenceError", err)
	}
	if refErr.Provider != "openai" || refErr.Reference["google"] != "file-123" {
		t.Fatalf("unexpected error fields: %#v", refErr)
	}
}

func TestResolveProviderReferenceLegacySingleProviderFallback(t *testing.T) {
	ref := types.ProviderReference{"": "file-legacy"}

	got, err := ResolveProviderReference(ref, "openai")
	if err != nil {
		t.Fatalf("ResolveProviderReference() err = %v", err)
	}
	if got != "file-legacy" {
		t.Fatalf("ResolveProviderReference() = %q", got)
	}
}

func TestResolveProviderReferenceLegacyFallbackRequiresProvider(t *testing.T) {
	ref := types.ProviderReference{"": "file-legacy"}

	_, err := ResolveProviderReference(ref, "")
	if err == nil {
		t.Fatal("expected error")
	}
	var refErr *providererrors.NoSuchProviderReferenceError
	if !errors.As(err, &refErr) {
		t.Fatalf("error type = %T, want NoSuchProviderReferenceError", err)
	}
	if refErr.Provider != "" || refErr.Reference[""] != "file-legacy" {
		t.Fatalf("unexpected error fields: %#v", refErr)
	}
}

// TestCoverage3SharedResolver pins the four inputs every provider shares: a nil
// map, an empty map, a map without the provider's key and the provider's key
// with an empty value all fail with NoSuchProviderReferenceError; none
// resolves to an empty file ID.
func TestCoverage3SharedResolver(t *testing.T) {
	shapes := map[string]types.ProviderReference{
		"nil":            nil,
		"empty":          {},
		"otherKey":       {"zz-other": "file-1"},
		"emptyValue":     {"openai": ""},
		"legacyAndOther": {"": "file-legacy", "zz-other": "file-1"},
	}
	for name, ref := range shapes {
		t.Run(name, func(t *testing.T) {
			var refErr *providererrors.NoSuchProviderReferenceError
			if id, err := ResolveProviderReference(ref, "openai"); !errors.As(err, &refErr) || id != "" {
				t.Fatalf("ResolveProviderReference = %q, %v", id, err)
			}
			if id, err := ResolveFileReference(ref, "", "openai"); !errors.As(err, &refErr) || id != "" {
				t.Fatalf("ResolveFileReference = %q, %v", id, err)
			}
		})
	}
	// The plain file ID of the older single-ID form is used only when the map is empty.
	if id, err := ResolveFileReference(nil, "file-plain", "openai"); err != nil || id != "file-plain" {
		t.Fatalf("plain ID: %q, %v", id, err)
	}
	if _, err := ResolveFileReference(types.ProviderReference{"zz-other": "x"}, "file-plain", "openai"); err == nil {
		t.Fatal("a plain ID must not hide a reference that names other providers")
	}
}
