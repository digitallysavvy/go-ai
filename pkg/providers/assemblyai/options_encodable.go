package assemblyai

import (
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// checkOptionsEncodable fails a call whose providerOptions.assemblyai cannot be
// encoded as JSON (a reference cycle, a value such as a func or NaN, or a
// MarshalJSON that returns an error or panics). The option readers go through
// the JSON form and would otherwise treat the whole object as absent, so the
// request would go out without the caller's options.
func checkOptionsEncodable(providerOptions map[string]interface{}) error {
	raw, ok := providerOptions["assemblyai"]
	if !ok || raw == nil {
		return nil
	}
	if err := providerutils.CheckOptionCycle("assemblyai", raw); err != nil {
		return err
	}
	if _, err := jsonstr.StdMarshalOmittingUnsupported(raw); err != nil {
		return providererrors.NewArgumentError("providerOptions.assemblyai", "providerOptions.assemblyai cannot be encoded as JSON: "+err.Error(), err)
	}
	return nil
}
