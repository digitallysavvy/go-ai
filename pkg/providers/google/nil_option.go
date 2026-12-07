package google

import "github.com/digitallysavvy/go-ai/pkg/providerutils"

// isNilOption reports whether a provider option value is absent for TS
// (undefined): nil, a typed nil pointer such as (*GoogleSpeechModelOptions)(nil),
// or a nil map or slice. Such a value is treated like a missing key.
func isNilOption(v interface{}) bool { return providerutils.IsNilOption(v) }
