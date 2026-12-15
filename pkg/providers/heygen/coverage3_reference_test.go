package heygen

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A HeyGen decision file whose provider reference has no HeyGen asset ID is an
// error for every empty shape, never an asset with an empty ID.
func TestCoverage3HeyGenDecisionAssetReference(t *testing.T) {
	shapes := map[string]types.ProviderReference{
		"nil":        nil,
		"empty":      {},
		"otherKey":   {"zz-other-provider": "asset-1"},
		"emptyValue": {"heygen": ""},
	}
	for name, ref := range shapes {
		t.Run(name, func(t *testing.T) {
			file := &types.FileContent{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: ref}}
			_, err := toHeyGenDecisionAsset(file, "image/png", "image")
			var noSuch *providererrors.NoSuchProviderReferenceError
			if !errors.As(err, &noSuch) {
				t.Fatalf("err = %v (%T), want NoSuchProviderReferenceError", err, err)
			}
		})
	}
	file := &types.FileContent{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"heygen": "asset-1"}}}
	asset, err := toHeyGenDecisionAsset(file, "image/png", "image")
	if err != nil {
		t.Fatalf("a usable reference must resolve: %v %v", asset, err)
	}
}
