package providerutils

import (
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// CheckProviderOptionsEncodable returns an argument error when
// providerOptions[key] is a value JSON cannot hold (a cycle, NaN, a complex
// number, a marshaler that fails). A reader that decodes the options through
// their JSON form would otherwise treat them as absent and the call would go
// out without the caller's options. Func and chan members are omitted, as
// JSON.stringify omits them, and are not an error. An absent or nil value is
// fine.
func CheckProviderOptionsEncodable(providerOptions map[string]interface{}, key string) error {
	raw, ok := providerOptions[key]
	if !ok || raw == nil {
		return nil
	}
	if _, err := jsonstr.StdMarshalOmittingUnsupported(raw); err != nil {
		return providererrors.NewArgumentError("providerOptions."+key, "invalid "+key+" provider options: "+err.Error(), err)
	}
	return nil
}
