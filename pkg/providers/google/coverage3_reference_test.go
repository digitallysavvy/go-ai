package google

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A Google Interactions file whose provider reference has no Google file URI
// is an error for every empty shape, never a block with an empty URI.
func TestCoverage3InteractionsFileReference(t *testing.T) {
	shapes := map[string]types.ProviderReference{
		"nil":        nil,
		"empty":      {},
		"otherKey":   {"zz-other-provider": "files/1"},
		"emptyValue": {"google": ""},
	}
	for name, ref := range shapes {
		t.Run(name, func(t *testing.T) {
			part := types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeReference, Reference: ref}}
			block, _, err := fileContentToInteractionBlock(part, "")
			var noSuch *providererrors.NoSuchProviderReferenceError
			if !errors.As(err, &noSuch) {
				t.Fatalf("block = %v, err = %v (%T), want NoSuchProviderReferenceError", block, err, err)
			}
		})
	}
}
