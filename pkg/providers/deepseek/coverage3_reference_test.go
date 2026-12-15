package deepseek

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A DeepSeek Responses image whose provider reference has no DeepSeek file ID
// is an error for every empty shape, never a file_id of "".
func TestCoverage3DeepSeekResponsesImageReference(t *testing.T) {
	shapes := map[string]types.ProviderReference{
		"nil":        nil,
		"empty":      {},
		"otherKey":   {"zz-other-provider": "file-1"},
		"emptyValue": {"deepseek": ""},
	}
	for name, ref := range shapes {
		t.Run(name, func(t *testing.T) {
			part := types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeReference, Reference: ref}}
			block, err := convertDeepSeekResponsesImagePart(part, "deepseek")
			var noSuch *providererrors.NoSuchProviderReferenceError
			if !errors.As(err, &noSuch) {
				t.Fatalf("block = %v, err = %v (%T), want NoSuchProviderReferenceError", block, err, err)
			}
		})
	}
}
