package minimax

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A MiniMax video file whose provider reference has no MiniMax file ID is an
// error for every empty shape, never a request with an empty mm_file URL.
func TestCoverage3MiniMaxVideoReference(t *testing.T) {
	shapes := map[string]types.ProviderReference{
		"nil":        nil,
		"empty":      {},
		"otherKey":   {"zz-other-provider": "file-1"},
		"emptyValue": {"minimax": ""},
	}
	for name, ref := range shapes {
		t.Run(name, func(t *testing.T) {
			part := types.FileContent{MediaType: "video/mp4", FileData: types.FileData{Type: types.FileDataTypeReference, Reference: ref}}
			block, err := convertToMiniMaxMediaPart(part)
			var noSuch *providererrors.NoSuchProviderReferenceError
			if !errors.As(err, &noSuch) {
				t.Fatalf("block = %v, err = %v (%T), want NoSuchProviderReferenceError", block, err, err)
			}
		})
	}
	part := types.FileContent{MediaType: "video/mp4", FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"minimax": "file-1"}}}
	if block, err := convertToMiniMaxMediaPart(part); err != nil || block == nil {
		t.Fatalf("a usable reference must resolve: %v %v", block, err)
	}
}
