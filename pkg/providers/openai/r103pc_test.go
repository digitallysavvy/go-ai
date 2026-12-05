package openai

import (
	"testing"
)

type r103pcOpts struct {
	Purpose string `json:"purpose,omitempty"`
}

// A typed nil pointer, nil map or nil slice under providerOptions.openai is
// absent at every entry point that reads it: the Files upload options, the
// Batch options (both keys of an Azure batch) and the Responses validation
// that falls back from the Azure key to the openai key.
func TestR103pcTypedNilOptionsAreAbsent(t *testing.T) {
	var nilMap map[string]interface{}
	nils := map[string]interface{}{"typed nil ptr": (*r103pcOpts)(nil), "nil map": nilMap, "nil slice": []interface{}(nil)}
	for name, v := range nils {
		if _, err := parseOpenAIFilesOptions(map[string]interface{}{"openai": v}); err != nil {
			t.Errorf("files %s: %v", name, err)
		}
		if _, err := openaiBatchOptions("openai", map[string]interface{}{"openai": v}); err != nil {
			t.Errorf("batch %s: %v", name, err)
		}
		if _, err := openaiBatchOptions("azure.openai", map[string]interface{}{"azure": v, "openai": v}); err != nil {
			t.Errorf("azure batch %s: %v", name, err)
		}
		// azure is absent, so the openai options are the ones validated.
		if err := validateResponsesProviderOptions(map[string]interface{}{"azure": v, "openai": map[string]interface{}{"store": "x"}}, "azure"); err == nil {
			t.Errorf("responses %s: invalid openai options not validated after an absent azure value", name)
		}
		if err := validateResponsesProviderOptions(map[string]interface{}{"azure": v, "openai": map[string]interface{}{"store": true}}, "azure"); err != nil {
			t.Errorf("responses %s: %v", name, err)
		}
	}
}
