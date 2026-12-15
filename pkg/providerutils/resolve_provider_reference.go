package providerutils

import (
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// ResolveProviderReference returns the provider-specific file identifier from
// a provider reference map. It is the one place that reads a file part's
// provider reference: every provider calls it, so the result for a nil map,
// an empty map, a map without the provider's key and a key with an empty
// value is the same everywhere, a *errors.NoSuchProviderReferenceError. A
// request is never built from an empty file ID.
//
// The map key is the provider name. A map with the single key "" is the
// legacy form of one plain file ID and resolves for every named provider. An
// empty provider name resolves nothing.
func ResolveProviderReference(reference types.ProviderReference, provider string) (string, error) {
	if provider != "" {
		if id := reference[provider]; id != "" {
			return id, nil
		}
		if len(reference) == 1 {
			if id := reference[""]; id != "" {
				return id, nil
			}
		}
	}
	return "", &providererrors.NoSuchProviderReferenceError{
		Provider:  provider,
		Reference: reference,
	}
}

// ResolveFileReference is ResolveProviderReference for a file part that can
// also carry the plain file ID of the older single-ID form (FileContent.Reference).
// The plain ID is used only when the provider reference map is nil or empty.
func ResolveFileReference(reference types.ProviderReference, plainID, provider string) (string, error) {
	if plainID != "" && len(reference) == 0 {
		return plainID, nil
	}
	return ResolveProviderReference(reference, provider)
}
