//go:build tsportred

package ai

import (
	"fmt"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/ai/src/util/split-array.test.ts :: should throw InvalidArgumentError for chunk size %s
func TestTSPortCodexSmallInvalidSplitArraySize(t *testing.T) {
	for _, size := range []int{0, -1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			defer func() {
				got, ok := recover().(*providererrors.InvalidArgumentError)
				const want = "Invalid argument for parameter chunkSize: chunkSize must be greater than 0"
				if !ok || got == nil || got.Field != "chunkSize" || got.Value != size || got.Error() != want {
					t.Errorf("panic = %#v, want InvalidArgumentError for size %d with %q", got, size, want)
				}
			}()
			splitByEmbeddingLimits([]string{"1", "2", "3"}, size, 0)
		})
	}
}

// TS: packages/ai/src/util/merge-objects.test.ts :: mergeObjects > should handle undefined inputs
func TestTSPortCodexSmallMergeUndefinedObjects(t *testing.T) {
	one := map[string]interface{}{"a": 1}
	two := map[string]interface{}{"b": 2}
	for _, tc := range []struct {
		name                 string
		target, source, want map[string]interface{}
	}{
		{"BothUndefined", nil, nil, nil},
		{"SourceUndefined", one, nil, one},
		{"TargetUndefined", nil, two, two},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mergeUIMaps(tc.target, tc.source); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("merge = %#v, want %#v", got, tc.want)
			}
		})
	}
}
