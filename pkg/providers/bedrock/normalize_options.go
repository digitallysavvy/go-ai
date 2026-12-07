package bedrock

import (
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// normalizeCallOptions returns opts with its provider options read through
// their JSON form (providerutils.NormalizeOptionsJSON), so Go-typed literals
// (map[string]string, []map[string]interface{}, typed option structs, int64)
// reach the map-based option readers and validators in the shape TS
// parseProviderOptions sees: JSON values. opts itself is not modified.
func normalizeCallOptions(opts *provider.GenerateOptions) (*provider.GenerateOptions, error) {
	if opts == nil || len(opts.ProviderOptions) == 0 {
		return opts, nil
	}
	normalized := *opts
	// Over the work budget or not encodable: an error with zero requests.
	po, err := providerutils.NormalizeOptionsJSONChecked(opts.ProviderOptions)
	if err != nil {
		return nil, err
	}
	normalized.ProviderOptions = po
	return &normalized, nil
}

// normalizedNamespace returns providerOptions[name] read through its JSON
// form (a part or message provider-options namespace given as a Go-typed
// literal); present is false when the key is absent, null, or a typed nil
// pointer, map or slice (an unset option, not an object to validate).
func normalizedNamespace(providerOptions map[string]interface{}, name string) (value interface{}, present bool) {
	raw, ok := providerOptions[name]
	if !ok || raw == nil {
		return nil, false
	}
	// NormalizeOptionsJSON drops a typed nil value from the map it encodes.
	value, present = providerutils.NormalizeOptionsJSON(map[string]interface{}{name: raw})[name]
	return value, present
}
