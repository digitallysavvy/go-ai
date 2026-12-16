package baseten

import (
	"math"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// basetenErrorSchema is TS basetenErrorSchema with errorToMessage:
// {error: string | {message: string, object?: string | null, type?: string
// | null, param?: any, code?: string | number | null}}. data is the zod
// output (undeclared keys stripped).
func basetenErrorSchema(body interface{}) (string, interface{}, bool) {
	obj, ok := body.(map[string]interface{})
	if !ok {
		return "", nil, false
	}
	switch e := obj["error"].(type) {
	case string:
		return e, map[string]interface{}{"error": e}, true
	case map[string]interface{}:
		message, ok := e["message"].(string)
		if !ok {
			return "", nil, false
		}
		for _, key := range []string{"object", "type"} {
			if v, present := e[key]; present && v != nil {
				if _, isString := v.(string); !isString {
					return "", nil, false
				}
			}
		}
		if v, present := e["code"]; present && v != nil {
			switch c := v.(type) {
			case string:
			case float64:
				if math.IsInf(c, 0) || math.IsNaN(c) { // z.number() rejects Infinity
					return "", nil, false
				}
			default:
				return "", nil, false
			}
		}
		return message, map[string]interface{}{"error": providerutils.PickSchemaKeys(e, "message", "object", "type", "param", "code")}, true
	}
	return "", nil, false
}

// basetenErrorStructure is the openai.Config.CompatErrorStructure of the
// Baseten models (TS basetenErrorStructure).
func basetenErrorStructure(provider string, err error) (*providererrors.ProviderError, bool) {
	var hs providererrors.HTTPStatusDetails
	if !errwalk.AsTarget(err, &hs) {
		return nil, false
	}
	return providererrors.NewSchemaProviderError(provider, err, basetenErrorSchema), true
}

// basetenDecisionError is basetenFailedResponseHandler
// (createJsonErrorResponseHandler with basetenErrorSchema) for the decision
// model: a failed response whose JSON body matches the schema gives the
// error message and zod's parsed data, anything else the HTTP status text.
// A rejected fetch, an abort and a LoadAPIKeyError are returned unchanged.
func basetenDecisionError(err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp
	}
	if providererrors.IsLoadAPIKeyError(err) {
		return err
	}
	var hs providererrors.HTTPStatusDetails
	if !errwalk.AsTarget(err, &hs) {
		return err // includes the schema failure (Invalid JSON response)
	}
	return providererrors.NewSchemaProviderError(decisionProviderName, err, basetenErrorSchema)
}
